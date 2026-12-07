package codexdesktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSelectBundledCLIRejectsMissingAndAmbiguousFiles(t *testing.T) {
	root := t.TempDir()
	first, second := "codex", "codex-alternate"
	native := func(string) bool { return true }
	if _, err := selectBundledCLI(root, []string{first, second}, native); err == nil {
		t.Fatal("accepted an absent executable")
	}
	if err := os.WriteFile(filepath.Join(root, first), []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(filepath.Join(root, first))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := selectBundledCLI(root, []string{first, second}, native); err != nil || got != want {
		t.Fatalf("bundled CLI = %q, %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(root, second), []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := selectBundledCLI(root, []string{first, second}, native); err == nil {
		t.Fatal("chose between different bundled executables")
	}
	if _, err := selectBundledCLI(root, []string{first}, func(string) bool { return false }); err == nil {
		t.Fatal("accepted a non-native executable")
	}
}

func TestSelectBundledCLIFollowsOnlyAliasesWithinBundle(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "external")
	inside := filepath.Join(root, "native-cli")
	for _, path := range []string{outside, inside} {
		if err := os.WriteFile(path, []byte("fixture"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for alias, target := range map[string]string{"outside-alias": outside, "inside-alias": inside} {
		if err := os.Symlink(target, filepath.Join(root, alias)); err != nil {
			t.Skipf("cannot create test alias: %v", err)
		}
	}
	native := func(string) bool { return true }
	if _, err := selectBundledCLI(root, []string{"outside-alias"}, native); err == nil {
		t.Fatal("accepted an alias outside the desktop installation")
	}
	want, err := filepath.EvalSymlinks(inside)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := selectBundledCLI(root, []string{"inside-alias", "native-cli"}, native); err != nil || got != want {
		t.Fatalf("different names for the same bundled CLI: %q, %v", got, err)
	}
}
