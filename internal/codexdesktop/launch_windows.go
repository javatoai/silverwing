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
	"silverwing-go/internal/process"
)

const (
	windowsLaunchHelperFlag = "--internal-codex-desktop-launch"
	windowsLaunchPipePrefix = `\\.\pipe\Silverwing.CodexDesktop.`
	windowsLaunchMaxMessage = 8192
)

type windowsLaunchRequest struct {
	Endpoint string
	NoProxy  string
	Target   [32]byte
}

type windowsLaunchReply struct {
	Error string
}

func (windowsCodexPlatform) Start(ctx context.Context, spec LaunchSpec) error {
	request := windowsLaunchRequest{Endpoint: spec.Endpoint, NoProxy: spec.NoProxy, Target: windowsLaunchTarget(spec.Identity)}
	return invokeWindowsPackageLaunch(ctx, spec.Identity, request)
}

func invokeWindowsPackageLaunch(ctx context.Context, identity AppIdentity, request windowsLaunchRequest) error {
	if !validWindowsCodexIdentity(identity) {
		return errors.New("无法确认 Codex 桌面入口")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	login, err := processWindowsLogin(windows.CurrentProcess())
	if err != nil {
		return err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	requestID := hex.EncodeToString(nonce[:])
	pipe, err := createWindowsLaunchPipe(requestID, login)
	if err != nil {
		return fmt.Errorf("创建 Codex 启动连接失败：%w", err)
	}
	defer windows.CloseHandle(pipe)
	launcher, err := os.Executable()
	if err != nil {
		return err
	}
	command, err := windowsCodexPowerShell(ctx, windowsLaunchPackageScript)
	if err != nil {
		return err
	}
	command.Env = append(command.Environ(),
		"SILVERWING_CODEX_PACKAGE_FAMILY="+identity.PackageFamily,
		"SILVERWING_CODEX_APPLICATION="+identity.ApplicationID,
		"SILVERWING_CODEX_LAUNCHER="+launcher,
		"SILVERWING_CODEX_REQUEST="+windowsLaunchHelperFlag+" "+requestID,
	)
	if err := command.Start(); err != nil {
		return fmt.Errorf("无法请求 Windows 启动 Codex：%w", err)
	}
	activation := make(chan error, 1)
	go func() { activation <- command.Wait() }()
	if err := connectWindowsLaunchPipe(ctx, pipe, activation); err != nil {
		return fmt.Errorf("等待 Windows 包内启动失败：%w", err)
	}
	var helperPID uint32
	if err := windows.GetNamedPipeClientProcessId(pipe, &helperPID); err != nil {
		return err
	}
	if err := checkWindowsLaunchPeer(helperPID, login, launcher, windowsCodexFamily); err != nil {
		return err
	}
	if err := writeWindowsLaunchMessage(ctx, pipe, request); err != nil {
		return err
	}
	var reply windowsLaunchReply
	if err := readWindowsLaunchMessage(ctx, pipe, &reply); err != nil {
		return fmt.Errorf("没有收到 Codex 启动结果：%w", err)
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	return nil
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
	var reply windowsLaunchReply
	if err := startWindowsCodexFromPackage(ctx, request); err != nil {
		reply.Error = err.Error()
	}
	return writeWindowsLaunchMessage(ctx, pipe, reply)
}

func startWindowsCodexFromPackage(ctx context.Context, request windowsLaunchRequest) error {
	location, err := windowsPackageString(func(length *uint32, value *uint16) syscall.Errno {
		status, _, _ := windowsCurrentPackagePath.Call(uintptr(unsafe.Pointer(length)), uintptr(unsafe.Pointer(value)))
		return syscall.Errno(status)
	})
	if err != nil {
		return errors.New("无法读取 Codex 当前安装位置")
	}
	identity, err := windowsCodexIdentity(location)
	if err != nil {
		return err
	}
	if request.Target != windowsLaunchTarget(identity) {
		return errors.New("Codex 安装信息已变化，请重新检测")
	}
	spec, err := NewLaunchSpec(identity, request.Endpoint, request.NoProxy)
	if err != nil {
		return err
	}
	// Codex may have been opened externally during package activation.
	alreadyRunning, err := (windowsCodexPlatform{}).Find(ctx, identity)
	if err != nil || len(alreadyRunning) != 0 {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	command := process.NewDetachedCommandWithEnvironment(identity.Executable, spec.Arguments, spec.Environment, spec.UnsetEnvironment)
	command.Dir = identity.WorkingDirectory
	command.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags:    windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
		NoInheritHandles: true,
	}
	if err := command.Start(); err != nil {
		// Do not echo command-line flags or execution environment in failures.
		return errors.New("Windows 未能启动 Codex 桌面程序")
	}
	return command.Process.Release()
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
	security, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + login.user + ")")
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
