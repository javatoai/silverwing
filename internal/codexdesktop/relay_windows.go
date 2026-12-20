//go:build windows

package codexdesktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"silverwing-go/internal/codexprotocol"
	"silverwing-go/internal/process"
)

const (
	windowsCodexDesktopRelayFlag = "--internal-codex-desktop-relay"
	windowsDesktopRelayDataLimit = 8192
)

type windowsDesktopRelayRequest struct {
	Launcher      string
	Arguments     []string
	ApplicationID string
}

func (r windowsDesktopRelayRequest) valid() bool {
	if !filepath.IsAbs(r.Launcher) || !strings.EqualFold(filepath.Ext(r.Launcher), ".exe") ||
		strings.ContainsAny(r.Launcher, "\x00\r\n") ||
		r.ApplicationID != "" && !windowsAppID.MatchString(r.ApplicationID) ||
		len(r.Arguments) == 0 || len(r.Arguments) > 16 {
		return false
	}
	for _, arg := range r.Arguments {
		if strings.ContainsAny(arg, "\x00\r\n") {
			return false
		}
	}
	return true
}

func encodeWindowsDesktopRelay(request windowsDesktopRelayRequest) (string, error) {
	if !request.valid() {
		return "", errors.New("Codex 启动转交参数无效")
	}
	data, err := json.Marshal(request)
	if err != nil || len(data) > windowsDesktopRelayDataLimit {
		return "", errors.New("Codex 启动转交参数过大")
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func decodeWindowsDesktopRelay(encoded string) (windowsDesktopRelayRequest, error) {
	var request windowsDesktopRelayRequest
	if len(encoded) > base64.RawURLEncoding.EncodedLen(windowsDesktopRelayDataLimit) {
		return request, errors.New("Codex 启动转交参数过大")
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || json.Unmarshal(data, &request) != nil || !request.valid() {
		return windowsDesktopRelayRequest{}, errors.New("Codex 启动转交参数无效")
	}
	return request, nil
}

// HandleWindowsDesktopRelay is the early entry point for the windowless GUI helper.
func HandleWindowsDesktopRelay(args []string) (bool, error) {
	if len(args) == 0 || args[0] != windowsCodexDesktopRelayFlag {
		return false, nil
	}
	if len(args) != 2 {
		return true, errors.New("Codex 启动转交参数无效")
	}
	request, err := decodeWindowsDesktopRelay(args[1])
	if err != nil {
		return true, err
	}
	elevated, err := codexprotocol.CurrentProcessElevated()
	if err != nil || elevated {
		return true, errors.New("Codex 启动转交需要普通用户权限")
	}
	if request.ApplicationID == "" {
		return true, runWindowsPackagedRelay(request)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	return true, runWindowsDesktopRelay(ctx, request)
}

func runWindowsDesktopRelay(ctx context.Context, request windowsDesktopRelayRequest) error {
	relay, err := os.Executable()
	if err != nil {
		return err
	}
	applicationID := request.ApplicationID
	request.ApplicationID = ""
	encoded, err := encodeWindowsDesktopRelay(request)
	if err != nil {
		return err
	}
	command, err := windowsCodexPowerShell(ctx, windowsLaunchPackageScript)
	if err != nil {
		return err
	}
	command.Env = append(command.Environ(),
		"SILVERWING_CODEX_PACKAGE_FAMILY="+windowsCodexFamily,
		"SILVERWING_CODEX_APPLICATION="+applicationID,
		"SILVERWING_CODEX_LAUNCHER="+relay,
		"SILVERWING_CODEX_REQUEST="+windows.ComposeCommandLine([]string{windowsCodexDesktopRelayFlag, encoded}),
	)
	if err := command.Run(); err != nil {
		return fmt.Errorf("Windows 未能转交 Codex 包内启动：%w", err)
	}
	return nil
}

func runWindowsPackagedRelay(request windowsDesktopRelayRequest) error {
	family, err := windowsProcessPackageFamily(windows.CurrentProcess())
	if err != nil || family != windowsCodexFamily {
		return errors.New("无法确认 Codex 的包内启动环境")
	}
	// Apply the AppCompat setting only to this child so an installation marked
	// RUNASADMIN can still launch its helper under the ordinary desktop token.
	env := map[string]string{"__COMPAT_LAYER": "RunAsInvoker"}
	command := process.NewDetachedCommandWithEnvironment(request.Launcher, request.Arguments, env, nil)
	command.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:       true,
		CreationFlags:    windows.CREATE_NO_WINDOW,
		NoInheritHandles: true,
	}
	if err := command.Start(); err != nil {
		return fmt.Errorf("Windows 未能启动 Codex 包内助手：%w", err)
	}
	return command.Process.Release()
}
