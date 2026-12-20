package codexdesktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestDarwinCodexBundleMainExecutable(t *testing.T) {
	for _, test := range []struct {
		name, bundleID, executable string
		wantInstalled              bool
	}{
		{"Codex.app", darwinCodexBundleID, "Codex", true},
		{"ChatGPT.app", darwinCodexBundleID, "ChatGPT", true},
		{"ChatGPT Classic.app", "com.openai.chat", "ChatGPT", false},
		{"Traversal.app", darwinCodexBundleID, "../MacOS/Codex", false},
		{"Helper.app", darwinCodexBundleID, "Codex Helper", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			fixture := filepath.Join(root, test.name)
			macOS := filepath.Join(fixture, "Contents", "MacOS")
			if err := os.MkdirAll(macOS, 0o700); err != nil {
				t.Fatal(err)
			}
			entry := filepath.Join(macOS, filepath.Base(test.executable))
			if err := os.WriteFile(entry, []byte("fixture"), 0o700); err != nil {
				t.Fatal(err)
			}
			plist := darwinCodexFixturePlist(test.bundleID, test.executable)
			if err := os.WriteFile(filepath.Join(fixture, "Contents", "Info.plist"), plist, 0o600); err != nil {
				t.Fatal(err)
			}
			identity, err := readDarwinCodexBundle(context.Background(), fixture)
			if !test.wantInstalled {
				if err == nil {
					t.Fatalf("unexpected desktop executable: %+v", identity)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			actualEntry, err := filepath.EvalSymlinks(entry)
			if err != nil {
				t.Fatal(err)
			}
			if identity.Executable != actualEntry || identity.PackageName != darwinCodexBundleID || identity.ApplicationID != test.executable {
				t.Fatalf("unexpected app identity %+v", identity)
			}
		})
	}
}

func TestDarwinCodexBundleRejectsSymlinkOutsidePackage(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(root, "Codex.app")
	macOS := filepath.Join(bundle, "Contents", "MacOS")
	if err := os.MkdirAll(macOS, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "Codex")
	if err := os.WriteFile(outside, []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(macOS, "Codex")); err != nil {
		t.Fatal(err)
	}
	if identity, err := darwinCodexIdentity(bundle, darwinCodexFixturePlist(darwinCodexBundleID, "Codex")); err == nil {
		t.Fatalf("launched from outside bundle: %+v", identity)
	}
}

func TestDarwinCodexProcessReadsIdentityOfCurrentUser(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := darwinCodexProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if handle.PID != os.Getpid() || handle.StartedAt.IsZero() || handle.Executable != executable {
		t.Fatalf("unexpected current process identity: %+v", handle)
	}
	if bundle := darwinCodexBundleForExecutable(handle.Executable); bundle != "" {
		t.Fatalf("ordinary process qualified as Codex desktop: %s", bundle)
	}
	beforeRegistration, err := darwinCodexBeforeRegistration(context.Background(), executable)
	if err != nil || len(beforeRegistration) != 0 {
		t.Fatalf("desktop search matched the ordinary test process: %+v, %v", beforeRegistration, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := NewPlatform().Start(ctx, LaunchSpec{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("launch did not respect cancellation: %v", err)
	}
}

func darwinCodexFixturePlist(id, entry string) []byte {
	return fmt.Appendf(nil, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>%s</string>
<key>CFBundleExecutable</key><string>%s</string>
<key>Fixture</key><dict><key>CFBundleIdentifier</key><string>com.openai.chat</string></dict>
</dict></plist>`, id, entry)
}
