//go:build windows

package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"silverwing-go/internal/storage"
)

func TestCLIBundleUninstallPreservesLockedExecutable(t *testing.T) {
	root := t.TempDir()
	locations := cliBundleLocations{
		installed: filepath.Join(root, ".local", "bin", "sw.exe"),
		bundled:   filepath.Join(root, "package", "sw.exe"),
	}
	s := NewService(storage.NewPaths(root), nil, nil)
	binary := buildCLIBundleFixture(t)
	writeCLIBundleFixture(t, locations.installed, binary)
	status := s.readCLIBundleStatus(locations)
	name, err := windows.UTF16PtrFromString(locations.installed)
	if err != nil {
		t.Fatal(err)
	}
	locked, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, uninstallErr := s.uninstallCLIBundleCLI(context.Background(), locations, status.UninstallToken)
	if err := windows.CloseHandle(locked); err != nil {
		t.Fatal(err)
	}
	if uninstallErr == nil || !strings.Contains(uninstallErr.Error(), "关闭正在使用 sw 的命令") {
		t.Fatalf("missing actionable sharing error: %v", uninstallErr)
	}
	requireCLIBundleFixture(t, locations.installed, binary)
	if _, err := s.uninstallCLIBundleCLI(context.Background(), locations, status.UninstallToken); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(locations.installed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sw survived retry: %v", err)
	}
}

func TestCLIBundleAllUninstallReportsUnreadableTarget(t *testing.T) {
	root := t.TempDir()
	loc := cliBundleLocations{
		installed: filepath.Join(root, ".local", "bin", "sw.exe"),
		bundled:   filepath.Join(root, "package", "sw.exe"),
	}
	service := NewService(storage.NewPaths(root), nil, nil)
	entry := filepath.Join(root, ".agents", "skills", "silverwing-tag", "SKILL.md")
	binary := buildCLIBundleFixture(t)
	writeCLIBundleFixture(t, loc.installed, binary)
	writeCLIBundleFixture(t, entry, []byte("installed skill"))
	status, err := service.readCLIBundleStatusAt(loc, entry)
	if err != nil || status.BundleUninstallToken == "" {
		t.Fatalf("initial status: %+v, %v", status, err)
	}
	check := func(path, component string) {
		t.Helper()
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		detected, readErr := service.readCLIBundleStatusAt(loc, entry)
		_, removeErr := service.uninstallFullCLIBundle(context.Background(), loc, entry, status.BundleUninstallToken)
		if err := windows.CloseHandle(handle); err != nil {
			t.Fatal(err)
		}
		if detected.BundleUninstallToken != "" || !errors.Is(readErr, windows.ERROR_SHARING_VIOLATION) || !strings.Contains(readErr.Error(), component) {
			t.Fatalf("unreadable target got a token or no error: %+v, %v", detected, readErr)
		}
		if !errors.Is(removeErr, windows.ERROR_SHARING_VIOLATION) || !strings.Contains(removeErr.Error(), component) {
			t.Fatalf("unreadable target silently ignored: %v", removeErr)
		}
		requireCLIBundleFixture(t, loc.installed, binary)
		requireCLIBundleFixture(t, entry, []byte("installed skill"))
	}
	check(loc.installed, "sw")
	check(entry, "silverwing-tag")
	if _, err := service.uninstallFullCLIBundle(context.Background(), loc, entry, status.BundleUninstallToken); err != nil {
		t.Fatalf("retry after releasing the lock: %v", err)
	}
}
