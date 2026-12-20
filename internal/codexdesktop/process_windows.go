//go:build windows

package codexdesktop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsLogin struct {
	user    string
	session uint32
}

func processWindowsLogin(handle windows.Handle) (windowsLogin, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(handle, windows.TOKEN_QUERY, &token); err != nil {
		return windowsLogin{}, err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return windowsLogin{}, err
	}
	login := windowsLogin{user: user.User.Sid.String()}
	var size uint32
	err = windows.GetTokenInformation(token, windows.TokenSessionId, (*byte)(unsafe.Pointer(&login.session)), 4, &size)
	return login, err
}

func (windowsCodexPlatform) Find(ctx context.Context, identity AppIdentity) ([]ProcessHandle, error) {
	if !validWindowsCodexIdentity(identity) {
		return nil, errors.New("无法确认 Codex 桌面入口")
	}
	login, err := processWindowsLogin(windows.CurrentProcess())
	if err != nil {
		return nil, err
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	entries := []ProcessHandle{}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snapshot, &entry); ; err = windows.Process32Next(snapshot, &entry) {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return entries, nil
		}
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), filepath.Base(identity.Executable)) || entry.ProcessID == windows.GetCurrentProcessId() {
			continue
		}
		proc, observed, err := openWindowsCodexRoot(entry.ProcessID, identity, login)
		if err != nil {
			return nil, fmt.Errorf("无法确认 Codex 桌面进程：%w", err)
		}
		if proc != 0 {
			windows.CloseHandle(proc)
			observed.ParentPID = int(entry.ParentProcessID)
			entries = append(entries, observed)
		}
	}
}

func validWindowsCodexIdentity(identity AppIdentity) bool {
	base := filepath.Base(identity.Executable)
	return filepath.IsAbs(identity.Executable) && (strings.EqualFold(base, "Codex.exe") || strings.EqualFold(base, "ChatGPT.exe")) &&
		identity.PackageName == windowsCodexName && identity.PackageFamily == windowsCodexFamily && windowsAppID.MatchString(identity.ApplicationID)
}

func openWindowsCodexRoot(pid uint32, identity AppIdentity, login windowsLogin) (windows.Handle, ProcessHandle, error) {
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		var session uint32
		sessionErr := windows.ProcessIdToSessionId(pid, &session)
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || sessionErr == nil && session != login.session {
			return 0, ProcessHandle{}, nil
		}
		return 0, ProcessHandle{}, err
	}
	observed, root, err := inspectWindowsCodexRoot(proc, pid, identity, login)
	if !root || err != nil {
		windows.CloseHandle(proc)
		return 0, ProcessHandle{}, err
	}
	return proc, observed, nil
}

func inspectWindowsCodexRoot(proc windows.Handle, pid uint32, identity AppIdentity, login windowsLogin) (ProcessHandle, bool, error) {
	fail := func(err error) (ProcessHandle, bool, error) {
		if windowsProcessExitedDuringInspection(proc, err) {
			return ProcessHandle{}, false, nil
		}
		return ProcessHandle{}, false, err
	}
	path, err := windowsProcessPath(proc)
	if err != nil {
		return fail(err)
	}
	if !sameWindowsPath(path, identity.Executable) || windowsProcessExited(proc) {
		return ProcessHandle{}, false, nil
	}
	actualLogin, err := processWindowsLogin(proc)
	if err != nil {
		return fail(err)
	}
	if actualLogin != login {
		return ProcessHandle{}, false, nil
	}
	commandLine, err := windowsProcessCommandLine(proc)
	if err != nil {
		return fail(err)
	}
	isRoot, err := windowsCodexRootCommand(commandLine)
	if err != nil {
		return fail(err)
	}
	if !isRoot {
		return ProcessHandle{}, false, nil
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(proc, &created, &exited, &kernel, &user); err != nil {
		return fail(err)
	}
	if windowsProcessExited(proc) {
		return ProcessHandle{}, false, nil
	}
	return ProcessHandle{PID: int(pid), StartedAt: time.Unix(0, created.Nanoseconds()).UTC(), Executable: path}, true, nil
}

func windowsProcessExited(proc windows.Handle) bool {
	state, err := windows.WaitForSingleObject(proc, 0)
	return err == nil && state == windows.WAIT_OBJECT_0
}

func windowsProcessExitedDuringInspection(proc windows.Handle, inspectErr error) bool {
	if windowsProcessExited(proc) {
		return true
	}
	// Windows can deny access to image metadata before the exit is signaled.
	// Check the same process for the terminating status before waiting on it.
	if errors.Is(inspectErr, windows.ERROR_ACCESS_DENIED) {
		var size uint32
		inspectErr = windows.NtQueryInformationProcess(proc, windows.ProcessCommandLineInformation, nil, 0, &size)
	}
	if !errors.Is(inspectErr, windows.STATUS_PROCESS_IS_TERMINATING) {
		return false
	}
	state, err := windows.WaitForSingleObject(proc, 50)
	return err == nil && state == windows.WAIT_OBJECT_0
}

func waitForWindowsProcessExit(ctx context.Context, proc windows.Handle) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		state, err := windows.WaitForSingleObject(proc, 50)
		if err != nil {
			return err
		}
		switch state {
		case windows.WAIT_OBJECT_0:
			return nil
		case uint32(windows.WAIT_TIMEOUT):
			continue
		default:
			return fmt.Errorf("等待进程退出失败（状态 %d）", state)
		}
	}
}

func windowsProcessPath(proc windows.Handle) (string, error) {
	for capacity := 512; capacity <= 32768; capacity *= 2 {
		path := make([]uint16, capacity)
		size := uint32(capacity)
		err := windows.QueryFullProcessImageName(proc, 0, &path[0], &size)
		if err == nil {
			return windows.UTF16ToString(path[:size]), nil
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
			return "", err
		}
	}
	return "", errors.New("进程路径长度超出系统限制")
}

func sameWindowsPath(left, right string) bool {
	return left != "" && right != "" && strings.EqualFold(filepath.Clean(strings.TrimPrefix(left, `\\?\`)), filepath.Clean(strings.TrimPrefix(right, `\\?\`)))
}

func windowsProcessCommandLine(proc windows.Handle) (string, error) {
	var size uint32
	err := windows.NtQueryInformationProcess(proc, windows.ProcessCommandLineInformation, nil, 0, &size)
	if !errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) && !errors.Is(err, windows.STATUS_BUFFER_TOO_SMALL) {
		return "", fmt.Errorf("无法读取进程启动参数长度：%w", err)
	}
	if size < uint32(unsafe.Sizeof(windows.NTUnicodeString{})) || size > 128<<10 {
		return "", errors.New("进程启动参数大小无效")
	}
	payload := make([]byte, size)
	if err := windows.NtQueryInformationProcess(proc, windows.ProcessCommandLineInformation, unsafe.Pointer(&payload[0]), size, &size); err != nil {
		return "", err
	}
	line := (*windows.NTUnicodeString)(unsafe.Pointer(&payload[0]))
	base, start := uintptr(unsafe.Pointer(&payload[0])), uintptr(unsafe.Pointer(line.Buffer))
	if line.Length == 0 || line.Length%2 != 0 || start < base || start-base+uintptr(line.Length) > uintptr(len(payload)) {
		return "", errors.New("进程启动参数格式无效")
	}
	return line.String(), nil
}

func windowsCodexRootCommand(commandLine string) (bool, error) {
	args, err := windows.DecomposeCommandLine(commandLine)
	if err != nil || len(args) == 0 {
		return false, errors.New("无法解析 Codex 桌面进程的启动参数")
	}
	for _, arg := range args[1:] {
		if arg == "--type" || strings.HasPrefix(arg, "--type=") {
			return false, nil
		}
	}
	return true, nil
}

var (
	windowsUserDLL = windows.NewLazySystemDLL("user32.dll")
	windowsVisible = windowsUserDLL.NewProc("IsWindowVisible")
	windowsPost    = windowsUserDLL.NewProc("PostMessageW")
	windowsPkgDLL  = windows.NewLazySystemDLL("kernel32.dll")
)

type windowsCloseTarget struct {
	pid      uint32
	proc     windows.Handle
	started  time.Time
	visible  bool
	posted   bool
	closeErr error
}

// Stop first requests a normal window close. The Windows app can retain a
// background process after its last window closes. End only that verified root.
func (windowsCodexPlatform) Stop(ctx context.Context, identity AppIdentity, handles []ProcessHandle) error {
	targets := make(map[uint32]*windowsCloseTarget, len(handles))
	defer closeWindowsCodexTargets(targets)
	return requestWindowsCodexStop(ctx, identity, handles, targets)
}

func (windowsCodexPlatform) stopAndWait(ctx context.Context, identity AppIdentity, handles []ProcessHandle) error {
	targets := make(map[uint32]*windowsCloseTarget, len(handles))
	defer closeWindowsCodexTargets(targets)
	if err := requestWindowsCodexStop(ctx, identity, handles, targets); err != nil {
		return fmt.Errorf("关闭 Codex 桌面端失败：%w", err)
	}
	for _, target := range targets {
		if err := waitForWindowsProcessExit(ctx, target.proc); err != nil {
			return fmt.Errorf("未能确认 Codex 桌面端已退出：%w", err)
		}
	}
	return nil
}

func closeWindowsCodexTargets(targets map[uint32]*windowsCloseTarget) {
	for _, target := range targets {
		windows.CloseHandle(target.proc)
	}
}

func requestWindowsCodexStop(ctx context.Context, identity AppIdentity, handles []ProcessHandle, targets map[uint32]*windowsCloseTarget) error {
	if !validWindowsCodexIdentity(identity) {
		return errors.New("无法确认 Codex 桌面入口")
	}
	login, err := processWindowsLogin(windows.CurrentProcess())
	if err != nil {
		return err
	}
	for _, expected := range handles {
		if expected.PID <= 0 || expected.PID == int(windows.GetCurrentProcessId()) || expected.StartedAt.IsZero() || !sameWindowsPath(expected.Executable, identity.Executable) {
			return errors.New("Codex 桌面进程已变化，请重新检测")
		}
		pid := uint32(expected.PID)
		if targets[pid] != nil {
			return errors.New("Codex 桌面进程身份重复，请重新检测")
		}
		proc, observed, err := openWindowsCodexRoot(pid, identity, login)
		if err != nil {
			return err
		}
		if proc == 0 {
			continue
		}
		if !expected.StartedAt.Equal(observed.StartedAt) {
			windows.CloseHandle(proc)
			return errors.New("Codex 桌面进程已重新启动，请重新检测")
		}
		targets[pid] = &windowsCloseTarget{pid: pid, proc: proc, started: observed.StartedAt}
	}
	if len(targets) == 0 {
		return nil
	}
	if err := scanWindowsCodexWindows(ctx, targets, true); err != nil {
		return err
	}
	for _, target := range targets {
		if target.visible && !target.posted && target.closeErr != nil && !windowsProcessExited(target.proc) {
			return fmt.Errorf("无法请求 Codex 退出：%w", target.closeErr)
		}
	}
	if err := waitForWindowsCodexWindowClose(ctx, targets); err != nil {
		return err
	}
	if err := scanWindowsCodexWindows(ctx, targets, false); err != nil {
		return err
	}
	for _, target := range targets {
		if !target.visible && !windowsProcessExited(target.proc) {
			if err := terminateWindowsBackgroundCodex(ctx, identity, login, target); err != nil {
				return err
			}
		}
	}
	return nil
}

func waitForWindowsCodexWindowClose(ctx context.Context, targets map[uint32]*windowsCloseTarget) error {
	grace := time.NewTimer(1500 * time.Millisecond)
	defer grace.Stop()
	check := time.NewTicker(50 * time.Millisecond)
	defer check.Stop()
	for {
		allExited := true
		for _, target := range targets {
			if !windowsProcessExited(target.proc) {
				allExited = false
				break
			}
		}
		if allExited {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-grace.C:
			return nil
		case <-check.C:
		}
	}
}

func terminateWindowsBackgroundCodex(ctx context.Context, identity AppIdentity, login windowsLogin, target *windowsCloseTarget) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, target.pid)
	if err != nil {
		if windowsProcessExited(target.proc) {
			return nil
		}
		return fmt.Errorf("无法退出后台的 Codex：%w", err)
	}
	defer windows.CloseHandle(proc)
	observed, root, err := inspectWindowsCodexRoot(proc, target.pid, identity, login)
	if windowsProcessExited(target.proc) {
		return nil
	}
	if err != nil {
		return err
	}
	if !root || !observed.StartedAt.Equal(target.started) {
		return errProcessChanged
	}
	if err := scanWindowsCodexWindows(ctx, map[uint32]*windowsCloseTarget{target.pid: target}, false); err != nil {
		return err
	}
	if target.visible {
		// A window or confirmation appeared while the app was closing.
		return nil
	}
	if err := windows.TerminateProcess(proc, 0); err != nil && !windowsProcessExited(proc) {
		return fmt.Errorf("无法退出后台的 Codex：%w", err)
	}
	return nil
}

func scanWindowsCodexWindows(ctx context.Context, targets map[uint32]*windowsCloseTarget, postClose bool) error {
	for _, target := range targets {
		target.visible = false
	}
	request := windowsCloseRequest{ctx: ctx, targets: targets, postClose: postClose}
	if err := windows.EnumWindows(windowsCloseCallback, unsafe.Pointer(&request)); err != nil {
		return err
	}
	return ctx.Err()
}

type windowsCloseRequest struct {
	ctx       context.Context
	targets   map[uint32]*windowsCloseTarget
	postClose bool
}

var windowsCloseCallback = syscall.NewCallback(func(hwnd windows.HWND, param unsafe.Pointer) uintptr {
	const wmClose = 0x0010
	request := (*windowsCloseRequest)(param)
	if request.ctx.Err() != nil {
		return 1
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil {
		return 1
	}
	target := request.targets[pid]
	if target == nil || windowsProcessExited(target.proc) {
		return 1
	}
	visible, _, _ := windowsVisible.Call(uintptr(hwnd))
	if visible == 0 {
		return 1
	}
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || pid != target.pid || windowsProcessExited(target.proc) {
		return 1
	}
	target.visible = true
	if !request.postClose {
		return 1
	}
	if result, _, err := windowsPost.Call(uintptr(hwnd), wmClose, 0, 0); result != 0 {
		target.posted = true
	} else {
		target.closeErr = err
	}
	return 1
})
