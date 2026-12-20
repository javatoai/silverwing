package platform

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"silverwing-go/internal/storage"
)

func buildCLIBundleFixture(t *testing.T) []byte {
	t.Helper()
	source := t.TempDir()
	writeCLIBundleFixture(t, filepath.Join(source, "go.mod"), []byte("module silverwing-go\n\ngo 1.25\n"))
	writeCLIBundleFixture(t, filepath.Join(source, "cmd", "sw", "main.go"), []byte("package main\nfunc main(){}\n"))
	output := filepath.Join(source, "sw"+cliExecutableExtension())
	build := exec.Command("go", "build", "-o", output, "./cmd/sw")
	build.Dir = source
	if log, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build sw fixture: %v\n%s", err, log)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeCLIBundleFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

func requireCLIBundleFixture(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if !bytes.Equal(got, want) || err != nil {
		t.Fatalf("file %s changed: size=%d err=%v", path, len(got), err)
	}
}

func TestCLIBundleManagedLifecycle(t *testing.T) {
	binary := buildCLIBundleFixture(t)
	updated := append(slices.Clone(binary), []byte("new build")...)
	ctx := context.Background()
	name := "sw" + cliExecutableExtension()
	fixture := func(t *testing.T) (*Service, cliBundleLocations) {
		dir := t.TempDir()
		locations := cliBundleLocations{
			installed: filepath.Join(dir, ".local", "bin", name),
			bundled:   filepath.Join(dir, "package", name),
		}
		writeCLIBundleFixture(t, locations.bundled, binary)
		return NewService(storage.NewPaths(dir), nil, nil), locations
	}

	t.Run("first run checks and installs only sw", func(t *testing.T) {
		s, locations := fixture(t)
		home := filepath.Dir(filepath.Dir(filepath.Dir(locations.installed)))
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		t.Setenv("PATH", filepath.Dir(locations.bundled))
		entry := filepath.Join(home, ".agents", "skills", "silverwing-tag", "SKILL.md")
		customSkill := []byte("custom skill")
		writeCLIBundleFixture(t, entry, customSkill)
		check := func() CLIBundleStatus {
			t.Helper()
			data, err := s.Execute(ctx, "cli.bundle.status", map[string]any{"artifact": "cli"})
			if err != nil {
				t.Fatal(err)
			}
			status := data.(CLIBundleStatus)
			if status.DefaultCLIPath != locations.installed || status.ExternalCLIPath != locations.bundled ||
				status.SkillPath != "" || status.DefaultSkillPath != "" {
				t.Fatalf("wrong CLI-only detection: %+v", status)
			}
			return status
		}
		if check().CLIPath != "" {
			t.Fatal("a Skill or external sw was mistaken for the managed CLI")
		}
		if _, err := os.Stat(locations.installed); !os.IsNotExist(err) {
			t.Fatal("detection wrote the CLI", err)
		}
		result, err := s.installCLIBundleCLI(ctx, locations, "", func(_ context.Context, path string) (string, error) {
			if path != locations.installed {
				t.Fatalf("unexpected PATH registration %q", path)
			}
			return "ready", nil
		})
		if err != nil || result.PATHMessage != "ready" || check().CLIPath != locations.installed {
			t.Fatalf("CLI install failed: %+v, %v", result, err)
		}
		requireCLIBundleFixture(t, entry, customSkill)
		requireCLIBundleFixture(t, locations.installed, binary)
		requireCLIBundleFixture(t, locations.bundled, binary)
	})

	t.Run("install and confirmed update", func(t *testing.T) {
		s, locations := fixture(t)
		calls := 0
		content := binary
		register := func(_ context.Context, installed string) (string, error) {
			calls++
			if installed != locations.installed {
				t.Fatalf("wrong registration: %s", installed)
			}
			requireCLIBundleFixture(t, installed, content)
			return "用户 PATH 已就绪", nil
		}
		install := func(expected string) (CLIBundleInstallResult, error) {
			return s.installCLIBundleCLI(ctx, locations, expected, register)
		}
		first, err := install("")
		if err != nil || first.PATHMessage != "用户 PATH 已就绪" || calls != 1 ||
			first.Status == nil || first.Status.CLIPath != locations.installed || first.Status.UninstallToken == "" {
			t.Fatalf("first install: %+v calls=%d err=%v", first, calls, err)
		}
		if same, err := install(""); err != nil || same.PATHMessage == "" || calls != 2 {
			t.Fatalf("reinstall did not check PATH: %+v calls=%d err=%v", same, calls, err)
		}
		content = updated
		writeCLIBundleFixture(t, locations.bundled, content)
		pending, err := install("")
		if err != nil || pending.Replacement == "" || pending.PATHMessage != "" || calls != 2 {
			t.Fatalf("unconfirmed overwrite registered PATH: %+v calls=%d err=%v", pending, calls, err)
		}
		requireCLIBundleFixture(t, locations.installed, binary)
		if replaced, err := install(pending.Replacement); err != nil || replaced.Replacement != "" || replaced.PATHMessage == "" || calls != 3 {
			t.Fatalf("confirmed overwrite did not register PATH: %+v calls=%d err=%v", replaced, calls, err)
		}
	})

	t.Run("installation retries after PATH fails", func(t *testing.T) {
		s, locations := fixture(t)
		neighbor := filepath.Join(filepath.Dir(locations.installed), "another-tool")
		writeCLIBundleFixture(t, neighbor, []byte("shared tool"))
		failPath := true
		register := func(_ context.Context, installed string) (string, error) {
			requireCLIBundleFixture(t, installed, binary)
			if failPath {
				return "", errors.New("注册表访问被拒绝")
			}
			return "已在用户 PATH 中", nil
		}
		result, err := s.installCLIBundleCLI(ctx, locations, "", register)
		if err != nil || !strings.Contains(result.PATHMessage, "注册表访问被拒绝") ||
			result.Status.CLIPath != locations.installed {
			t.Fatalf("partial installation: %+v err=%v", result, err)
		}
		failPath = false
		result, err = s.installCLIBundleCLI(ctx, locations, "", register)
		if err != nil || result.PATHMessage != "已在用户 PATH 中" || result.Status.CLIPath != locations.installed {
			t.Fatalf("install retry: %+v err=%v", result, err)
		}
		requireCLIBundleFixture(t, neighbor, []byte("shared tool"))
		uninstalled, err := s.uninstallCLIBundleCLI(ctx, locations, result.Status.UninstallToken)
		if err != nil || uninstalled.RemovedPath != locations.installed || uninstalled.Status.CLIPath != "" {
			t.Fatalf("uninstall new binary: %+v err=%v", uninstalled, err)
		}
		requireCLIBundleFixture(t, neighbor, []byte("shared tool"))
		requireCLIBundleFixture(t, locations.bundled, binary)
	})

	t.Run("uninstall only after confirmation", func(t *testing.T) {
		s, locations := fixture(t)
		writeCLIBundleFixture(t, locations.installed, binary)
		if _, err := s.Execute(ctx, "cli.bundle.uninstall", map[string]any{"confirmed": false}); err == nil {
			t.Fatal("uninstall ran without confirmation")
		}
		requireCLIBundleFixture(t, locations.installed, binary)
		before := s.readCLIBundleStatus(locations)
		if before.CLIPath != locations.installed || before.UninstallToken == "" {
			t.Fatalf("wrong installation status: %+v", before)
		}
		result, err := s.uninstallCLIBundleCLI(ctx, locations, before.UninstallToken)
		if err != nil || result.RemovedPath != locations.installed || result.Status.CLIPath != "" {
			t.Fatalf("uninstall binary: %+v err=%v", result, err)
		}
		requireCLIBundleFixture(t, locations.bundled, binary)
	})

	t.Run("file replacement invalidates uninstall even with same contents", func(t *testing.T) {
		s, locations := fixture(t)
		writeCLIBundleFixture(t, locations.installed, binary)
		status := s.readCLIBundleStatus(locations)
		next := locations.installed + ".next"
		writeCLIBundleFixture(t, next, binary)
		if err := os.Remove(locations.installed); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, locations.installed); err != nil {
			t.Fatal(err)
		}
		if _, err := s.uninstallCLIBundleCLI(ctx, locations, status.UninstallToken); err == nil {
			t.Fatal("replaced binary was removed by stale confirmation")
		}
		requireCLIBundleFixture(t, locations.installed, binary)
	})

	t.Run("external discovery and packaged copy are never owned", func(t *testing.T) {
		s, locations := fixture(t)
		external := filepath.Join(t.TempDir(), name)
		writeCLIBundleFixture(t, external, binary)
		t.Setenv("PATH", filepath.Dir(external))
		// A record written by an older version must confer no management rights.
		writeCLIBundleFixture(t, filepath.Join(s.paths.Home, "sw-installed-path"), []byte(external))
		status := s.readCLIBundleStatus(locations)
		if status.CLIPath != "" || status.ExternalCLIPath != external || status.UninstallToken != "" {
			t.Fatalf("external path treated as managed: %+v", status)
		}
		if _, err := s.uninstallCLIBundleCLI(ctx, locations, "invalid"); err == nil {
			t.Fatal("uninstall accepted without a managed installation")
		}
		requireCLIBundleFixture(t, locations.bundled, binary)
		requireCLIBundleFixture(t, external, binary)
	})

	t.Run("unrelated default occupant remains untouched", func(t *testing.T) {
		s, locations := fixture(t)
		occupant := []byte("other tool")
		writeCLIBundleFixture(t, locations.installed, occupant)
		if _, err := s.installCLIBundleCLI(ctx, locations, "", nil); err == nil {
			t.Fatal("accepted install over an unrelated file")
		}
		requireCLIBundleFixture(t, locations.installed, occupant)
	})
}

func TestCLIBundleInstallRequiresCurrentOverwriteConfirmation(t *testing.T) {
	s := NewService(storage.NewPaths(t.TempDir()), nil, nil)
	ctx := context.Background()
	if _, err := s.Execute(ctx, "cli.bundle.install", map[string]any{"artifact": "skill"}); err == nil {
		t.Fatal("installation started without an explicit click")
	}
	path := filepath.Join(t.TempDir(), ".agents", "skills", "silverwing-tag", "SKILL.md")
	install := func(content, expected string) (CLIBundleInstallResult, error) {
		return s.installCLIBundleFile(ctx, path, []byte(content), 0o644, expected)
	}
	requireContent := func(expected string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != expected {
			t.Fatalf("installed content %q, wanted %q: %v", data, expected, err)
		}
	}
	first, err := install("initial", "")
	if err != nil || first.Path != path || first.Replacement != "" {
		t.Fatal(first, err)
	}
	same, err := install("initial", "")
	if err != nil || same.Replacement != "" {
		t.Fatal(same, err)
	}
	replace, err := install("updated", "")
	if err != nil || replace.Replacement == "" {
		t.Fatal(replace, err)
	}
	requireContent("initial")
	if err := os.WriteFile(path, []byte("user edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := install("updated", replace.Replacement); err == nil {
		t.Fatal("stale confirmation replaced newer content")
	}
	requireContent("user edit")
	replace, err = install("updated", "")
	if err != nil || replace.Replacement == "" {
		t.Fatal(replace, err)
	}
	if _, err := install("updated", replace.Replacement); err != nil {
		t.Fatal(err)
	}
	requireContent("updated")
}

func TestCLIBundleStatusRejectsAnUnrelatedSW(t *testing.T) {
	s := NewService(storage.NewPaths(t.TempDir()), nil, nil)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	name := "sw"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("unrelated command"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	result, err := s.Execute(context.Background(), "cli.bundle.status", nil)
	if err != nil || result.(CLIBundleStatus).CLIPath != "" {
		t.Fatal("an unrelated command was reported installed", result, err)
	}
}
