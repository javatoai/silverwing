//go:build windows

package codexdesktop

import (
	"context"
	"errors"
	"path/filepath"

	"silverwing-go/internal/buildinfo"
	"silverwing-go/internal/codexprotocol"
	"silverwing-go/internal/productprofile"
)

func windowsDesktopRelayPath(launcher string) (string, error) {
	helper := filepath.Join(buildinfo.ResourceRoot(launcher), productprofile.ExecutableName+"-updater.exe")
	if windowsCodexGUI(helper) {
		return helper, nil
	}
	// A standalone Windows GUI build also implements the relay entry point.
	if windowsCodexGUI(launcher) {
		return launcher, nil
	}
	return "", errors.New("当前为控制台版 Silverwing，请使用 Windows 图形版启动 Codex")
}

func launchWindowsPackageInUserDesktop(ctx context.Context, identity AppIdentity, relay, launcher string, args []string) error {
	// Explorer and Windows package activation both start a GUI executable.
	// Any console processes needed by the relay are created without a window.
	if !windowsCodexGUI(relay) {
		return errors.New("无法确认 Codex 的无窗口启动助手")
	}
	request, err := encodeWindowsDesktopRelay(windowsDesktopRelayRequest{
		ApplicationID: identity.ApplicationID,
		Launcher:      launcher,
		Arguments:     args,
	})
	if err != nil {
		return err
	}
	return codexprotocol.StartProgramInUserDesktop(ctx, relay, []string{windowsCodexDesktopRelayFlag, request})
}
