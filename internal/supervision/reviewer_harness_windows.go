package supervision

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

//go:embed reviewer_harness.cjs
var reviewerHarness []byte

func reviewWithHarness(ctx context.Context, messages reviewerMessages) ([]byte, error) {
	return runHarness(ctx, harnessExecutable(), messages, false)
}

func harnessExecutable() string {
	appData := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(appData) {
		return ""
	}
	installation := filepath.Join(appData, "Programs", "DeepSeek Harness")
	executable := filepath.Join(installation, "DeepSeek Harness.exe")
	archive := filepath.Join(installation, "resources", "app.asar")
	for _, component := range []string{executable, archive} {
		if stat, err := os.Stat(component); err != nil || !stat.Mode().IsRegular() {
			return ""
		}
	}
	return executable
}

func probeHarness(ctx context.Context) (path, version string, ready bool) {
	path = harnessExecutable()
	if path == "" {
		return
	}
	version = harnessVersion(path)
	data, err := runHarness(ctx, path, reviewerMessages{}, true)
	var status struct {
		Ready bool `json:"ready"`
	}
	if err == nil && json.Unmarshal(data, &status) == nil {
		ready = status.Ready
	}
	return
}

func harnessVersion(path string) string {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 || size > 1<<20 {
		return ""
	}
	buf := make([]byte, size)
	block := unsafe.Pointer(&buf[0])
	var info *windows.VS_FIXEDFILEINFO
	var n uint32
	if windows.GetFileVersionInfo(path, 0, size, block) != nil ||
		windows.VerQueryValue(block, "\\", unsafe.Pointer(&info), &n) != nil ||
		info == nil || uintptr(n) < unsafe.Sizeof(*info) || info.Signature != 0xfeef04bd {
		return ""
	}
	ms, ls := info.ProductVersionMS, info.ProductVersionLS
	return fmt.Sprintf("%d.%d.%d.%d", ms>>16, uint16(ms), ls>>16, uint16(ls))
}

func runHarness(ctx context.Context, executable string, messages reviewerMessages, probe bool) ([]byte, error) {
	if executable == "" {
		return nil, errReviewerHarnessUnavailable
	}
	archive := filepath.Join(filepath.Dir(executable), "resources", "app.asar")

	home := os.Getenv("DSH_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return nil, errReviewerHarnessUnavailable
		}
		home = filepath.Join(userHome, ".dsh")
	}
	if !filepath.IsAbs(home) {
		return nil, errReviewerHarnessUnavailable
	}
	credentials := filepath.Join(home, ".credentials.yaml")
	credentialGuard, err := protectReviewerCredentials(credentials)
	if err != nil {
		return nil, errReviewerHarnessUnavailable
	}
	defer syscall.CloseHandle(credentialGuard)

	scratch, err := os.MkdirTemp("", "silverwing-review-")
	if err != nil {
		return nil, errReviewerHarnessUnavailable
	}
	defer os.RemoveAll(scratch)
	runner := filepath.Join(scratch, "reviewer.cjs")
	if os.WriteFile(runner, reviewerHarness, 0o600) != nil {
		return nil, errReviewerHarnessUnavailable
	}
	serialized, err := json.Marshal(messages)
	if err != nil {
		return nil, errReviewerRequest
	}
	args := []string{"--expose-internals", runner, archive, credentials, reviewerModel}
	if probe {
		args = append(args, "--status")
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = scratch
	cmd.Env = []string{
		"ELECTRON_RUN_AS_NODE=1",
		"SystemRoot=" + os.Getenv("SystemRoot"),
		"DSH_HOME=" + scratch, "USERPROFILE=" + scratch, "HOME=" + scratch,
		"LOCALAPPDATA=" + scratch, "APPDATA=" + scratch,
		"TEMP=" + scratch, "TMP=" + scratch,
	}
	cmd.Stdin = bytes.NewReader(serialized)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.WaitDelay = 100 * time.Millisecond
	var output reviewerOutput
	cmd.Stdout = &output
	err = cmd.Run()
	if err == nil && !output.overflow {
		return output.buffer.Bytes(), nil
	}
	if err == nil {
		return nil, errReviewerResponse
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return nil, errReviewerHarnessUnavailable
	}
	switch exit.ExitCode() {
	case 20:
		return nil, errReviewerHarnessUnavailable
	case 21:
		return nil, ErrUnavailable
	case 22:
		return nil, errReviewerResponse
	default:
		return nil, errReviewerRequest
	}
}

// Hold the existing store open without reading it and deny writes or replacement
// while the Harness authenticator uses it. An invalid grant cannot sign out Desktop.
func protectReviewerCredentials(path string) (syscall.Handle, error) {
	credentialPath, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return syscall.InvalidHandle, err
	}
	return syscall.CreateFile(credentialPath, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
}

type reviewerOutput struct {
	buffer   bytes.Buffer
	overflow bool
}

func (output *reviewerOutput) Write(p []byte) (int, error) {
	if output.buffer.Len()+len(p) > reviewerResponseLimit {
		output.overflow = true
		return len(p), nil
	}
	return output.buffer.Write(p)
}
