//go:build windows

package codexdesktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"silverwing-go/internal/codexprotocol"
	"silverwing-go/internal/process"
)

const (
	windowsLaunchHelperFlag = "--internal-codex-desktop-launch"
	windowsLaunchPipePrefix = `\\.\pipe\Silverwing.CodexDesktop.`
	windowsLaunchMaxMessage = 8192
)

type windowsLaunchRequest struct {
	Wake     bool
	Endpoint string
	NoProxy  string
	Target   [32]byte
}

type windowsLaunchReply struct {
	Link     string
	PID      uint32
	Existing bool
	Error    string
}

func (windowsCodexPlatform) Start(ctx context.Context, spec LaunchSpec) error {
	request := windowsLaunchRequest{Endpoint: spec.Endpoint, NoProxy: spec.NoProxy, Target: windowsLaunchTarget(spec.Identity), Wake: spec.Wake}
	reply, err := invokeWindowsPackageLaunch(ctx, spec.Identity, request)
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("等待 Windows 激活 Codex 超时，请刷新状态后确认是否已启动")
	}
	if err != nil {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := confirmWindowsCodexLaunch(wait, spec, reply); err != nil {
		return err
	}
	if spec.Wake {
		if reply.Existing {
			return errors.New("Codex 已经启动，未切换连接")
		}
		return waitForWakeConnection(wait, reply.Link)
	}
	return nil
}

func invokeWindowsPackageLaunch(ctx context.Context, identity AppIdentity, request windowsLaunchRequest) (windowsLaunchReply, error) {
	elevated, err := codexprotocol.CurrentProcessElevated()
	if err != nil {
		return windowsLaunchReply{}, fmt.Errorf("无法读取 Silverwing 的运行权限：%w", err)
	}
	var relay string
	if elevated {
		launcher, err := os.Executable()
		if err != nil {
			return windowsLaunchReply{}, err
		}
		relay, err = windowsDesktopRelayPath(launcher)
		if err != nil {
			return windowsLaunchReply{}, err
		}
	}
	return invokeWindowsPackageLaunchWithDesktop(ctx, identity, request, relay)
}

func invokeWindowsPackageLaunchWithDesktop(ctx context.Context, identity AppIdentity, request windowsLaunchRequest, relay string) (windowsLaunchReply, error) {
	if !validWindowsCodexIdentity(identity) {
		return windowsLaunchReply{}, errors.New("无法确认 Codex 桌面入口")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	login, err := processWindowsLogin(windows.CurrentProcess())
	if err != nil {
		return windowsLaunchReply{}, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return windowsLaunchReply{}, err
	}
	requestID := hex.EncodeToString(nonce[:])
	pipe, err := createWindowsLaunchPipe(requestID, login)
	if err != nil {
		return windowsLaunchReply{}, fmt.Errorf("创建 Codex 启动连接失败：%w", err)
	}
	defer windows.CloseHandle(pipe)
	launcher, err := os.Executable()
	if err != nil {
		return windowsLaunchReply{}, err
	}
	activation := make(chan error, 1)
	arguments := windowsLaunchHelperFlag + " " + requestID
	if relay != "" {
		if err := launchWindowsPackageInUserDesktop(ctx, identity, relay, launcher, []string{windowsLaunchHelperFlag, requestID}); err != nil {
			return windowsLaunchReply{}, err
		}
		activation <- nil
		close(activation)
	} else {
		command, err := windowsCodexPowerShell(ctx, windowsLaunchPackageScript)
		if err != nil {
			return windowsLaunchReply{}, err
		}
		command.Env = append(command.Environ(),
			"SILVERWING_CODEX_PACKAGE_FAMILY="+identity.PackageFamily,
			"SILVERWING_CODEX_APPLICATION="+identity.ApplicationID,
			"SILVERWING_CODEX_LAUNCHER="+launcher,
			"SILVERWING_CODEX_REQUEST="+arguments,
		)
		if err := command.Start(); err != nil {
			return windowsLaunchReply{}, fmt.Errorf("无法请求 Windows 启动 Codex：%w", err)
		}
		go func() {
			activation <- command.Wait()
			close(activation)
		}()
	}
	if err := connectWindowsLaunchPipe(ctx, pipe, activation); err != nil {
		return windowsLaunchReply{}, fmt.Errorf("等待 Windows 包内启动失败：%w", err)
	}
	var helperPID uint32
	if err := windows.GetNamedPipeClientProcessId(pipe, &helperPID); err != nil {
		return windowsLaunchReply{}, err
	}
	if err := checkWindowsLaunchPeer(helperPID, login, launcher, windowsCodexFamily); err != nil {
		return windowsLaunchReply{}, err
	}
	if err := writeWindowsLaunchMessage(ctx, pipe, request); err != nil {
		return windowsLaunchReply{}, err
	}
	var reply windowsLaunchReply
	if err := readWindowsLaunchMessage(ctx, pipe, &reply); err != nil {
		return windowsLaunchReply{}, fmt.Errorf("没有收到 Codex 启动结果：%w", err)
	}
	if reply.Error != "" {
		return windowsLaunchReply{}, errors.New(reply.Error)
	}
	if reply.PID <= 4 {
		return windowsLaunchReply{}, errors.New("Windows 的 Codex 启动回执缺少进程标识")
	}
	// Let PowerShell finish package activation before canceling its context.
	select {
	case err := <-activation:
		if err != nil {
			return windowsLaunchReply{}, fmt.Errorf("Windows 未能完成 Codex 包激活：%w", err)
		}
		return reply, nil
	case <-ctx.Done():
		return windowsLaunchReply{}, ctx.Err()
	}
}

func confirmWindowsCodexLaunch(ctx context.Context, spec LaunchSpec, reply windowsLaunchReply) error {
	login, err := processWindowsLogin(windows.CurrentProcess())
	if err != nil {
		return err
	}
	target, openErr := windows.OpenProcess(windows.SYNCHRONIZE, false, reply.PID)
	if openErr == nil {
		defer windows.CloseHandle(target)
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		exists, matches, err := windowsLaunchProcessProxy(reply.PID, spec, login)
		switch {
		case err != nil:
			return err
		case matches:
			return nil
		case exists && reply.Existing:
			return errors.New("Codex 已在运行，启动参数与当前网络代理设置不一致")
		case exists:
			return errors.New("Codex 已启动，但启动参数与当前网络代理设置不一致")
		}

		// A short-lived process can hand off to another desktop process. Check
		// the replacement without starting a second instance.
		roots, err := (windowsCodexPlatform{}).Find(ctx, spec.Identity)
		if err != nil && ctx.Err() == nil {
			return err
		}
		otherRoot := false
		for _, root := range roots {
			if uint32(root.PID) == reply.PID {
				continue
			}
			exists, matches, err := windowsLaunchProcessProxy(uint32(root.PID), spec, login)
			if err != nil {
				return err
			}
			if matches {
				return nil
			}
			otherRoot = otherRoot || exists
		}
		if otherRoot {
			return errors.New("Codex 已在运行，启动参数与当前网络代理设置不一致")
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return errors.New("已取消确认 Codex 桌面进程")
	}
	if errors.Is(openErr, windows.ERROR_INVALID_PARAMETER) || target != 0 && windowsProcessExited(target) {
		if reply.Existing {
			return errors.New("检测到的 Codex 桌面进程已经退出，请重新启动")
		}
		return errors.New("Codex 桌面进程在启动后退出，请在 Codex 中检查启动错误")
	}
	return errors.New("等待 Codex 桌面进程确认超时，请刷新状态后检查是否已启动")
}

func windowsLaunchProcessProxy(pid uint32, spec LaunchSpec, login windowsLogin) (exists, matches bool, err error) {
	handle, _, err := openWindowsCodexRoot(pid, spec.Identity, login)
	if err != nil {
		return false, false, fmt.Errorf("无法确认 Codex 桌面进程：%w", err)
	}
	if handle == 0 {
		return false, false, nil
	}
	defer windows.CloseHandle(handle)
	line, err := windowsProcessCommandLine(handle)
	if windowsProcessExited(handle) {
		return false, false, nil
	}
	if err != nil {
		return true, false, errors.New("无法读取 Codex 桌面进程的代理启动参数")
	}
	args, err := windows.DecomposeCommandLine(line)
	if err != nil || len(args) == 0 {
		return true, false, errors.New("无法解析 Codex 桌面进程的代理启动参数")
	}
	var endpoint, bypass string
	for _, arg := range args[1:] {
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "/") {
			continue
		}
		option, value, _ := strings.Cut(arg, "=")
		switch strings.ToLower(strings.TrimLeft(option, "-/")) {
		case "proxy-server":
			endpoint = value
		case "proxy-bypass-list":
			bypass = value
		case "no-proxy-server", "proxy-auto-detect", "proxy-pac-url":
			return true, false, nil
		}
	}
	return true, endpoint == spec.Endpoint && bypass == spec.NoProxy, nil
}

// HandlePackagedLaunch is called before the desktop and profile are initialized.
// A request selects only a private pipe. The Windows package provides its own
// trusted manifest and the helper derives the executable and all arguments.
func HandlePackagedLaunch(args []string) (bool, error) {
	if len(args) == 0 || args[0] != windowsLaunchHelperFlag {
		return false, nil
	}
	if len(args) != 2 || !validWindowsLaunchRequestID(args[1]) {
		return true, errors.New("Codex 包内启动请求无效")
	}
	return true, handleWindowsLaunch(args[1])
}

func handleWindowsLaunch(requestID string) error {
	family, err := windowsProcessPackageFamily(windows.CurrentProcess())
	if err != nil || family != windowsCodexFamily {
		return errors.New("无法确认 Codex 的包内启动环境")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	pipe, err := openWindowsLaunchPipe(requestID)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(pipe)
	var serverPID uint32
	if err := windows.GetNamedPipeServerProcessId(pipe, &serverPID); err != nil {
		return err
	}
	login, err := processWindowsLogin(windows.CurrentProcess())
	if err != nil {
		return err
	}
	launcher, err := os.Executable()
	if err != nil {
		return err
	}
	if err := checkWindowsLaunchPeer(serverPID, login, launcher, ""); err != nil {
		return err
	}
	var request windowsLaunchRequest
	if err := readWindowsLaunchMessage(ctx, pipe, &request); err != nil {
		return err
	}
	var keepAlive func()
	reply, err := startWindowsCodexFromPackage(ctx, request, &keepAlive)
	if err != nil {
		reply.Error = err.Error()
	}
	err = writeWindowsLaunchMessage(ctx, pipe, reply)
	if keepAlive != nil {
		// This process belongs to the launched desktop. It transports only
		// desktop bytes. It never starts a Silverwing window or a reviewer.
		cancel()
		keepAlive()
	}
	return err
}

func startWindowsCodexFromPackage(ctx context.Context, request windowsLaunchRequest, keepAlive *func()) (windowsLaunchReply, error) {
	elevated, err := codexprotocol.CurrentProcessElevated()
	if err != nil || elevated {
		return windowsLaunchReply{}, errors.New("无法用普通用户权限启动 Codex，代理环境可能因 Windows 重新启动 Codex 而丢失")
	}
	location, err := windowsPackageString(func(length *uint32, value *uint16) syscall.Errno {
		status, _, _ := windowsCurrentPackagePath.Call(uintptr(unsafe.Pointer(length)), uintptr(unsafe.Pointer(value)))
		return syscall.Errno(status)
	})
	if err != nil {
		return windowsLaunchReply{}, errors.New("无法读取 Codex 当前安装位置")
	}
	identity, err := windowsCodexIdentity(location)
	if err != nil {
		return windowsLaunchReply{}, err
	}
	if request.Target != windowsLaunchTarget(identity) {
		return windowsLaunchReply{}, errors.New("Codex 安装信息已变化，请重新检测")
	}
	var spec LaunchSpec
	if request.Wake {
		spec, err = newWakeLaunchSpec(identity, request.Endpoint != "")
		if err == nil && (request.Endpoint != spec.Endpoint || request.NoProxy != spec.NoProxy) {
			return windowsLaunchReply{}, errors.New("即时唤醒的启动代理设置不一致，请重新启动")
		}
	} else {
		spec, err = NewLaunchSpec(identity, request.Endpoint, request.NoProxy)
	}
	if err != nil {
		return windowsLaunchReply{}, err
	}
	// Codex may have been opened externally during package activation.
	alreadyRunning, err := (windowsCodexPlatform{}).Find(ctx, identity)
	if err != nil {
		return windowsLaunchReply{}, err
	}
	if len(alreadyRunning) != 0 {
		return windowsLaunchReply{PID: uint32(alreadyRunning[0].PID), Existing: true}, nil
	}
	if err := ctx.Err(); err != nil {
		return windowsLaunchReply{}, err
	}
	var transport *wakeTransport
	if request.Wake {
		transport, err = newDesktopWake(ctx, identity, spec)
		if err != nil {
			return windowsLaunchReply{}, err
		}
		// Another launcher may have opened a desktop while the previous
		// transport was draining. Never attach it to our replacement service.
		roots, findErr := (windowsCodexPlatform{}).Find(ctx, identity)
		if findErr != nil || len(roots) != 0 || ctx.Err() != nil {
			transport.close()
			if findErr != nil {
				return windowsLaunchReply{}, findErr
			}
			if ctx.Err() != nil {
				return windowsLaunchReply{}, ctx.Err()
			}
			return windowsLaunchReply{PID: uint32(roots[0].PID), Existing: true}, nil
		}
		spec.Environment["CODEX_APP_SERVER_WS_URL"] = transport.url
	}
	command := process.NewDetachedCommandWithEnvironment(identity.Executable, spec.Arguments, spec.Environment, append(spec.UnsetEnvironment, "__COMPAT_LAYER"))
	command.Dir = identity.WorkingDirectory
	command.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags:    windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
		NoInheritHandles: true,
	}
	if err := command.Start(); err != nil {
		if transport != nil {
			transport.close()
		}
		// Do not echo command-line flags or execution environment in failures.
		return windowsLaunchReply{}, errors.New("Windows 未能启动 Codex 桌面程序")
	}
	pid := uint32(command.Process.Pid)
	if transport != nil {
		*keepAlive = func() { transport.run(command) }
		return windowsLaunchReply{PID: pid, Link: transport.id}, nil
	}
	return windowsLaunchReply{PID: pid}, command.Process.Release()
}

func windowsLaunchTarget(identity AppIdentity) [32]byte {
	path := strings.ToLower(filepath.Clean(strings.TrimPrefix(identity.Executable, `\\?\`)))
	return sha256.Sum256([]byte(path + "\x00" + identity.ApplicationID + "\x00" + identity.PackageFamily))
}

var (
	windowsGetPackageFamily   = windowsPkgDLL.NewProc("GetPackageFamilyName")
	windowsCurrentPackagePath = windowsPkgDLL.NewProc("GetCurrentPackagePath")
)

func windowsProcessPackageFamily(process windows.Handle) (string, error) {
	return windowsPackageString(func(length *uint32, value *uint16) syscall.Errno {
		status, _, _ := windowsGetPackageFamily.Call(uintptr(process), uintptr(unsafe.Pointer(length)), uintptr(unsafe.Pointer(value)))
		return syscall.Errno(status)
	})
}

func windowsPackageString(read func(*uint32, *uint16) syscall.Errno) (string, error) {
	var length uint32
	if status := read(&length, nil); status != windows.ERROR_INSUFFICIENT_BUFFER {
		return "", status
	}
	if length < 2 || length > 32768 {
		return "", errors.New("Windows 包信息大小无效")
	}
	value := make([]uint16, length)
	if status := read(&length, &value[0]); status != 0 {
		return "", status
	}
	return windows.UTF16ToString(value), nil
}

func checkWindowsLaunchPeer(pid uint32, login windowsLogin, executable, family string) error {
	if pid <= 4 || pid == windows.GetCurrentProcessId() {
		return errors.New("Codex 启动连接的另一端无效")
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	peerLogin, err := processWindowsLogin(handle)
	if err != nil || peerLogin != login {
		return errors.New("Codex 启动连接来自不同的 Windows 用户或会话")
	}
	path, err := windowsProcessPath(handle)
	if err != nil || !sameWindowsPath(path, executable) {
		return errors.New("Codex 启动连接无法确认 Silverwing 进程身份")
	}
	if family != "" {
		actual, err := windowsProcessPackageFamily(handle)
		if err != nil || family != actual {
			return errors.New("Codex 启动连接来自不同的 Windows 安装包")
		}
	}
	return nil
}

func validWindowsLaunchRequestID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func createWindowsLaunchPipe(requestID string, login windowsLogin) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(windowsLaunchPipePrefix + requestID)
	if err != nil {
		return 0, err
	}
	security, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + login.user + ")S:(ML;;NW;;;ME)")
	if err != nil {
		return 0, err
	}
	attributes := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: security}
	return windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_MESSAGE|windows.PIPE_READMODE_MESSAGE|windows.PIPE_NOWAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		1, windowsLaunchMaxMessage, windowsLaunchMaxMessage, 0, &attributes)
}

func openWindowsLaunchPipe(requestID string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(windowsLaunchPipePrefix + requestID)
	if err != nil {
		return 0, err
	}
	pipe, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	if err != nil {
		return 0, err
	}
	mode := uint32(windows.PIPE_READMODE_MESSAGE | windows.PIPE_NOWAIT)
	if err := windows.SetNamedPipeHandleState(pipe, &mode, nil, nil); err != nil {
		windows.CloseHandle(pipe)
		return 0, err
	}
	return pipe, nil
}

func connectWindowsLaunchPipe(ctx context.Context, pipe windows.Handle, activation <-chan error) error {
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := windows.ConnectNamedPipe(pipe, nil)
		if err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			return nil
		}
		if !errors.Is(err, windows.ERROR_PIPE_LISTENING) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-activation:
			if err != nil {
				return fmt.Errorf("Windows 未能激活 Codex 安装包：%w", err)
			}
			activation = nil
		case <-ticker.C:
		}
	}
}

func readWindowsLaunchMessage(ctx context.Context, pipe windows.Handle, value any) error {
	var data [windowsLaunchMaxMessage]byte
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var size uint32
		err := windows.ReadFile(pipe, data[:], &size, nil)
		if err == nil && size > 0 {
			return json.Unmarshal(data[:size], value)
		}
		if err != nil && !errors.Is(err, windows.ERROR_NO_DATA) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func writeWindowsLaunchMessage(ctx context.Context, pipe windows.Handle, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > windowsLaunchMaxMessage {
		return errors.New("Codex 启动请求过大")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var size uint32
	if err := windows.WriteFile(pipe, data, &size, nil); err != nil {
		return err
	}
	if int(size) != len(data) {
		return errors.New("无法传输完整的 Codex 启动消息")
	}
	return nil
}

const windowsLaunchPackageScript = `Invoke-CommandInDesktopPackage -PackageFamilyName $env:SILVERWING_CODEX_PACKAGE_FAMILY -AppId $env:SILVERWING_CODEX_APPLICATION -Command $env:SILVERWING_CODEX_LAUNCHER -Args $env:SILVERWING_CODEX_REQUEST -PreventBreakaway`
