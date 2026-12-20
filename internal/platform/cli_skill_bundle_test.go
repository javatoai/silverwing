package platform

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"silverwing-go/internal/storage"
	"silverwing-go/skills"
)

func TestCLISkillBundleInstallsEmbeddedReferencesAndRepairsMissingFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ctx := context.Background()
	service := NewService(storage.NewPaths(t.TempDir()), nil, nil)
	install := func() CLIBundleInstallResult {
		t.Helper()
		data, err := service.Execute(ctx, "cli.bundle.install", map[string]any{"artifact": "skill", "confirmed": true})
		if err != nil {
			t.Fatal(err)
		}
		result := data.(CLIBundleInstallResult)
		if result.Replacement != "" {
			t.Fatal("the fresh or repair install asked to replace an existing document")
		}
		return result
	}
	entry := filepath.Join(home, ".agents", "skills", "silverwing-tag", "SKILL.md")
	if got := install().Path; got != entry {
		t.Fatalf("installed %s, want %s", got, entry)
	}
	embedded, err := fs.Sub(skills.SilverwingTag, "silverwing-tag")
	if err != nil {
		t.Fatal(err)
	}
	entryContents, err := fs.ReadFile(embedded, "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	requireCLIBundleFixture(t, entry, entryContents)
	references, err := fs.ReadDir(embedded, "references")
	if err != nil || len(references) != 5 {
		t.Fatalf("embedded references = %v, err = %v", references, err)
	}
	for _, ref := range references {
		name := "references/" + ref.Name()
		contents, err := fs.ReadFile(embedded, name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(entryContents), name) {
			t.Fatalf("entry doesn't link to reference %s", name)
		}
		requireCLIBundleFixture(t, filepath.Join(filepath.Dir(entry), filepath.FromSlash(name)), contents)
	}
	missing := references[0].Name()
	missingPath := filepath.Join(filepath.Dir(entry), "references", missing)
	if err := os.Remove(missingPath); err != nil {
		t.Fatal(err)
	}
	install()
	restored, err := fs.ReadFile(embedded, "references/"+missing)
	if err != nil {
		t.Fatal(err)
	}
	requireCLIBundleFixture(t, missingPath, restored)
}

func TestCLISkillBundleConfirmsLegacyAndRejectsStaleReference(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ctx := context.Background()
	service := NewService(storage.NewPaths(t.TempDir()), nil, nil)
	entry := filepath.Join(home, ".agents", "skills", "silverwing-tag", "SKILL.md")
	oldContents := []byte("legacy entry with inline documentation")
	writeCLIBundleFixture(t, entry, oldContents)

	status, err := service.cliBundleStatus(ctx)
	if err != nil || status.SkillPath != entry {
		t.Fatalf("legacy Skill upgrade unavailable: %+v, %v", status, err)
	}
	install := func(expected string) (CLIBundleInstallResult, error) {
		data, err := service.Execute(ctx, "cli.bundle.install", map[string]any{
			"artifact": "skill", "confirmed": true, "expectedReplacement": expected,
		})
		if err != nil {
			return CLIBundleInstallResult{}, err
		}
		return data.(CLIBundleInstallResult), nil
	}
	first, err := install("")
	if err != nil || first.Replacement == "" {
		t.Fatalf("legacy replacement confirmation: %+v, %v", first, err)
	}
	refDir := filepath.Join(filepath.Dir(entry), "references")
	if _, err := os.Stat(refDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preparing confirmation created references: %v", err)
	}
	existing := filepath.Join(refDir, "read-only.md")
	unmanaged := filepath.Join(refDir, "my-notes.md")
	userRef := []byte("changed while confirmation was open")
	writeCLIBundleFixture(t, existing, userRef)
	writeCLIBundleFixture(t, unmanaged, []byte("personal notes"))
	if _, err := install(first.Replacement); err == nil {
		t.Fatal("stale confirmation accepted a newly created managed reference")
	}
	requireCLIBundleFixture(t, entry, oldContents)
	requireCLIBundleFixture(t, existing, userRef)
	if _, err := os.Stat(filepath.Join(refDir, "dragon.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale confirmation wrote another reference: %v", err)
	}
	current, err := install("")
	if err != nil || current.Replacement == "" || current.Replacement == first.Replacement {
		t.Fatalf("new confirmation missing: %+v, %v", current, err)
	}
	if _, err := install(current.Replacement); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"SKILL.md", "references/read-only.md"} {
		contents, err := skills.SilverwingTag.ReadFile("silverwing-tag/" + name)
		if err != nil {
			t.Fatal(err)
		}
		requireCLIBundleFixture(t, filepath.Join(filepath.Dir(entry), filepath.FromSlash(name)), contents)
	}
	requireCLIBundleFixture(t, unmanaged, []byte("personal notes"))
}

func TestCLISkillBundleRejectsUnsafeTargetsAndCancellation(t *testing.T) {
	ctx := context.Background()
	entry := filepath.Join(t.TempDir(), "silverwing-tag", "SKILL.md")
	bundle := fstest.MapFS{
		"SKILL.md":        {Data: []byte("new entry")},
		"references/a.md": {Data: []byte("a")},
		"references/b.md": {Data: []byte("b")},
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := writeCLISkillBundle(canceled, entry, bundle, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled install result: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(entry)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled install created the Skill directory: %v", err)
	}

	oldContents := []byte("previous entry")
	writeCLIBundleFixture(t, entry, oldContents)
	preview, err := writeCLISkillBundle(ctx, entry, bundle, "")
	if err != nil || preview.Replacement == "" {
		t.Fatalf("replacement confirmation: %+v, %v", preview, err)
	}
	refDir := filepath.Join(filepath.Dir(entry), "references")
	if err := os.MkdirAll(filepath.Join(refDir, "b.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := writeCLISkillBundle(ctx, entry, bundle, preview.Replacement); err == nil {
		t.Fatal("installed over a non-file reference")
	}
	requireCLIBundleFixture(t, entry, oldContents)
	if _, err := os.Stat(filepath.Join(refDir, "a.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a different reference was written after preflight failed: %v", err)
	}
}

func TestCLISkillRoutesPlatformActionsToNativeCommands(t *testing.T) {
	var documents strings.Builder
	err := fs.WalkDir(skills.SilverwingTag, "silverwing-tag", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := skills.SilverwingTag.ReadFile(name)
		if err != nil {
			return err
		}
		for _, removed := range []string{"sw service ", "sw uat ", "sw dragon ", "sw tag remote-list", "sw tag query", "sw tag logs", "--namespace"} {
			if strings.Contains(string(content), removed) {
				t.Errorf("%s recommends removed command %q", name, removed)
			}
		}
		documents.Write(content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sw worktree request", "--wait --json", "sw tag status", "genbu query-service-pods", "genbu query-tag", "genbu help release-pods", "dragon test-approval", "dragon-cli"} {
		if !strings.Contains(documents.String(), want) {
			t.Errorf("missing guidance for %q", want)
		}
	}
}
