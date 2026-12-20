package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"silverwing-go/internal/storage"
	"silverwing-go/skills"
)

func TestCLIBundleAllLifecycle(t *testing.T) {
	ctx := context.Background()
	binary := buildCLIBundleFixture(t)
	name := "sw" + cliExecutableExtension()
	setup := func(t *testing.T) (*Service, cliBundleLocations, string) {
		t.Helper()
		root := t.TempDir()
		loc := cliBundleLocations{
			installed: filepath.Join(root, ".local", "bin", name),
			bundled:   filepath.Join(root, "package", name),
		}
		writeCLIBundleFixture(t, loc.bundled, binary)
		entry := filepath.Join(root, ".agents", "skills", "silverwing-tag", "SKILL.md")
		return NewService(storage.NewPaths(root), nil, nil), loc, entry
	}
	absent := func(t *testing.T, path string) {
		t.Helper()
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s absent: %v", path, err)
		}
	}
	ref := func(entry string) string { return filepath.Join(filepath.Dir(entry), "references", "read-only.md") }
	register := func(context.Context, string) (string, error) { return "PATH ready", nil }
	status := func(t *testing.T, service *Service, loc cliBundleLocations, entry string) CLIBundleStatus {
		t.Helper()
		result, err := service.readCLIBundleStatusAt(loc, entry)
		if err != nil {
			t.Fatalf("read install status: %v", err)
		}
		return result
	}

	t.Run("fresh install, repair, removal", func(t *testing.T) {
		service, loc, entry := setup(t)
		external := filepath.Join(t.TempDir(), name)
		writeCLIBundleFixture(t, external, binary)
		t.Setenv("PATH", filepath.Dir(external))
		writeCLIBundleFixture(t, filepath.Join(filepath.Dir(loc.installed), "shared-tool"), []byte("neighbor"))
		custom := filepath.Join(filepath.Dir(entry), "references", "my-notes.md")
		writeCLIBundleFixture(t, custom, []byte("personal reference"))
		before := status(t, service, loc, entry)
		if before.DefaultCLIPath != loc.installed || before.DefaultSkillPath != entry ||
			before.ExternalCLIPath != external || before.BundleUninstallToken != "" {
			t.Fatalf("unexpected absent status: %+v", before)
		}

		for i := 0; i < 2; i++ {
			result, err := service.installFullCLIBundle(ctx, loc, entry, "", register)
			if err != nil || result.Replacement != "" || result.PATHMessage != "PATH ready" ||
				result.Status == nil || result.Status.CLIPath != loc.installed ||
				result.Status.SkillPath != entry || len(result.Status.UninstallTargets) != 7 {
				t.Fatalf("combined install %d: %+v, %v", i, result, err)
			}
			for _, resource := range []string{"SKILL.md", "references/dragon.md", "references/read-only.md", "references/tag-build.md", "references/task-worktree.md", "references/uat.md"} {
				contents, err := skills.SilverwingTag.ReadFile("silverwing-tag/" + resource)
				if err != nil {
					t.Fatal(err)
				}
				requireCLIBundleFixture(t, filepath.Join(filepath.Dir(entry), filepath.FromSlash(resource)), contents)
			}
			if i == 0 {
				if err := os.Remove(ref(entry)); err != nil {
					t.Fatal(err)
				}
			}
		}
		before = status(t, service, loc, entry)
		result, err := service.uninstallFullCLIBundle(ctx, loc, entry, before.BundleUninstallToken)
		if err != nil || result.Status.CLIPath != "" || result.Status.SkillPath != "" ||
			result.Status.BundleUninstallToken != "" || len(result.RemovedPaths) != len(before.UninstallTargets) {
			t.Fatalf("combined uninstall: %+v, %v", result, err)
		}
		for _, target := range before.UninstallTargets {
			absent(t, target)
		}
		requireCLIBundleFixture(t, filepath.Join(filepath.Dir(loc.installed), "shared-tool"), []byte("neighbor"))
		requireCLIBundleFixture(t, custom, []byte("personal reference"))
		requireCLIBundleFixture(t, external, binary)
		requireCLIBundleFixture(t, loc.bundled, binary)
		if got := os.Getenv("PATH"); got != filepath.Dir(external) {
			t.Fatalf("uninstall rewrote PATH: %q", got)
		}
	})

	t.Run("one reinstall confirmation covers both targets", func(t *testing.T) {
		service, loc, entry := setup(t)
		olderBinary := append(slices.Clone(binary), []byte("older sw")...)
		writeCLIBundleFixture(t, loc.installed, olderBinary)
		writeCLIBundleFixture(t, entry, []byte("existing skill"))
		preview, err := service.installFullCLIBundle(ctx, loc, entry, "", register)
		if err != nil || preview.Replacement == "" {
			t.Fatalf("combined replacement confirmation: %+v, %v", preview, err)
		}
		requireCLIBundleFixture(t, loc.installed, olderBinary)
		requireCLIBundleFixture(t, entry, []byte("existing skill"))
		absent(t, ref(entry))

		writeCLIBundleFixture(t, ref(entry), []byte("new reference"))
		if _, err := service.installFullCLIBundle(ctx, loc, entry, preview.Replacement, register); err == nil {
			t.Fatal("a changed Skill reference did not invalidate the CLI confirmation")
		}
		requireCLIBundleFixture(t, loc.installed, olderBinary)
		requireCLIBundleFixture(t, ref(entry), []byte("new reference"))
		preview, err = service.installFullCLIBundle(ctx, loc, entry, "", register)
		if err != nil || preview.Replacement == "" {
			t.Fatalf("recheck combined confirmation: %+v, %v", preview, err)
		}
		if _, err := service.installFullCLIBundle(ctx, loc, entry, preview.Replacement, register); err != nil {
			t.Fatal(err)
		}
		requireCLIBundleFixture(t, loc.installed, binary)
		if data, err := skills.SilverwingTag.ReadFile("silverwing-tag/SKILL.md"); err != nil {
			t.Fatal(err)
		} else {
			requireCLIBundleFixture(t, entry, data)
		}
	})

	t.Run("partial Skill and stale or canceled uninstall", func(t *testing.T) {
		service, loc, entry := setup(t)
		known := ref(entry)
		writeCLIBundleFixture(t, known, []byte("orphaned installed reference"))
		before := status(t, service, loc, entry)
		if before.CLIPath != "" || before.SkillPath != "" || before.BundleUninstallToken == "" ||
			!slices.Equal(before.UninstallTargets, []string{known}) {
			t.Fatalf("leftover reference not manageable: %+v", before)
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := service.uninstallFullCLIBundle(canceled, loc, entry, before.BundleUninstallToken); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled uninstall: %v", err)
		}
		writeCLIBundleFixture(t, loc.installed, binary)
		if _, err := service.uninstallFullCLIBundle(ctx, loc, entry, before.BundleUninstallToken); err == nil {
			t.Fatal("uninstall confirmation accepted a newly installed sw")
		}
		requireCLIBundleFixture(t, known, []byte("orphaned installed reference"))
		requireCLIBundleFixture(t, loc.installed, binary)

		before = status(t, service, loc, entry)
		writeCLIBundleFixture(t, known, []byte("changed during confirmation"))
		if _, err := service.uninstallFullCLIBundle(ctx, loc, entry, before.BundleUninstallToken); err == nil {
			t.Fatal("uninstall confirmation accepted changed Skill contents")
		}
		requireCLIBundleFixture(t, loc.installed, binary)
		requireCLIBundleFixture(t, known, []byte("changed during confirmation"))
		before = status(t, service, loc, entry)
		if _, err := service.uninstallFullCLIBundle(ctx, loc, entry, before.BundleUninstallToken); err != nil {
			t.Fatal(err)
		}
		absent(t, known)
		absent(t, loc.installed)
	})

	t.Run("preflight failure does not install the other target", func(t *testing.T) {
		service, loc, entry := setup(t)
		writeCLIBundleFixture(t, loc.installed, []byte("not a Silverwing executable"))
		if _, err := service.installFullCLIBundle(ctx, loc, entry, "", register); err == nil {
			t.Fatal("combined install accepted an unrelated sw")
		}
		absent(t, entry)
		requireCLIBundleFixture(t, loc.installed, []byte("not a Silverwing executable"))
		if err := os.Remove(loc.installed); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(ref(entry), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := service.installFullCLIBundle(ctx, loc, entry, "", register); err == nil {
			t.Fatal("combined install accepted a non-file Skill reference")
		}
		absent(t, loc.installed)
		absent(t, entry)
	})
}
