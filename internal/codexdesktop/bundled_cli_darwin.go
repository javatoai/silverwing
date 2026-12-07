package codexdesktop

import (
	"context"
	"debug/macho"
	"errors"
	"os"
	"path/filepath"

	"github.com/ebitengine/purego/objc"
)

var (
	darwinSelSharedWorkspace         = objc.RegisterName("sharedWorkspace")
	darwinSelURLWithString           = objc.RegisterName("URLWithString:")
	darwinSelURLForApplicationToOpen = objc.RegisterName("URLForApplicationToOpenURL:")
)

func discoverBundledCLI(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// A side-by-side installation may differ from the registered link handler.
	// Resolve the app that will actually receive the handoff.
	var bundle string
	err := withDarwinCodexAppKit(func(objc.ID) error {
		workspace := objc.Send[objc.ID](objc.ID(objc.GetClass("NSWorkspace")), darwinSelSharedWorkspace)
		text := objc.Send[objc.ID](objc.ID(objc.GetClass("NSString")), darwinSelStringWithUTF8, "codex://threads/new")
		uri := objc.Send[objc.ID](objc.ID(objc.GetClass("NSURL")), darwinSelURLWithString, text)
		application := objc.Send[objc.ID](workspace, darwinSelURLForApplicationToOpen, uri)
		if application == 0 {
			return errors.New("未找到可打开 Codex 深链的桌面应用")
		}
		bundle = objc.Send[string](application, darwinSelFileRepresentation)
		return nil
	})
	if err != nil {
		return "", err
	}
	app, err := readDarwinCodexBundle(ctx, bundle)
	if err != nil {
		return "", err
	}
	return selectBundledCLI(app.WorkingDirectory, []string{
		filepath.Join("Contents", "Resources", "codex"),
		filepath.Join("Contents", "Resources", "codex-cli", "CodexCLI.app", "Contents", "MacOS", "codex"),
	}, darwinCLIExecutable)
}

func darwinCLIExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm()&0o111 == 0 {
		return false
	}
	if binary, err := macho.Open(path); err == nil {
		defer binary.Close()
		return binary.Type == macho.TypeExec
	}
	binary, err := macho.OpenFat(path)
	if err != nil {
		return false
	}
	defer binary.Close()
	for _, arch := range binary.Arches {
		if arch.Type != macho.TypeExec {
			return false
		}
	}
	return len(binary.Arches) > 0
}
