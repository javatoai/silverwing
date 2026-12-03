package codexdesktop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"golang.org/x/sys/unix"

	"silverwing-go/internal/process"
)

type darwinPlatform struct{}

func NewPlatform() Platform { return darwinPlatform{} }

type darwinRegisteredCodex struct {
	pid                int
	bundle, executable string
}

const darwinProcessZombie = 5 // XNU SZOMB

func (darwinPlatform) Find(ctx context.Context, identity AppIdentity) ([]ProcessHandle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if identity.PackageName != darwinCodexBundleID {
		return nil, ErrNotInstalled
	}
	apps, err := darwinCodexApplications()
	if err != nil {
		return nil, err
	}
	var handles []ProcessHandle
	for _, app := range apps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if darwinCodexBundleForExecutable(app.executable) == "" {
			continue
		}
		handle, err := darwinCodexProcess(app.pid)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		bundle, err := filepath.EvalSymlinks(app.bundle)
		if err != nil || darwinCodexBundleForExecutable(handle.Executable) != bundle || !darwinSameExecutable(handle.Executable, app.executable) {
			return nil, errors.New("无法核对正在运行的 Codex 桌面进程")
		}
		handles = append(handles, handle)
	}
	if len(handles) == 0 {
		return darwinCodexBeforeRegistration(ctx, identity.Executable)
	}
	return handles, ctx.Err()
}

// The main executable can be running before it appears in AppKit. Use the
// confirmed installation path during that gap so another launch is not queued.
func darwinCodexBeforeRegistration(ctx context.Context, executable string) ([]ProcessHandle, error) {
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Geteuid())
	if err != nil {
		return nil, fmt.Errorf("读取当前用户的 macOS 进程失败：%w", err)
	}
	var found []ProcessHandle
	for i := range processes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		proc := &processes[i].Proc
		pid := int(proc.P_pid)
		if pid <= 1 || pid == os.Getpid() || proc.P_stat == darwinProcessZombie || !darwinCodexMainName(unix.ByteSliceToString(proc.P_comm[:])) {
			continue
		}
		handle, err := darwinCodexProcess(pid)
		if err == nil && handle.Executable == executable {
			found = append(found, handle)
		}
	}
	return found, ctx.Err()
}

func (darwinPlatform) Start(ctx context.Context, spec LaunchSpec) error {
	bundle := darwinCodexBundleForExecutable(spec.Identity.Executable)
	installed, err := readDarwinCodexBundle(ctx, bundle)
	if err != nil {
		return err
	}
	if installed != spec.Identity {
		return errors.New("Codex 安装位置已变化，请重新检测后启动")
	}
	if running, err := (darwinPlatform{}).Find(ctx, installed); err != nil || len(running) != 0 {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	command := process.NewDetachedCommandWithEnvironment(installed.Executable, spec.Arguments, spec.Environment, spec.UnsetEnvironment)
	command.Dir = installed.WorkingDirectory
	// Codex keeps running after the Silverwing window or process exits.
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return fmt.Errorf("启动 Codex 失败：%w", err)
	}
	go func() { _ = command.Wait() }()
	return nil
}

func (darwinPlatform) Stop(ctx context.Context, identity AppIdentity, confirmed []ProcessHandle) error {
	if identity.PackageName != darwinCodexBundleID {
		return ErrNotInstalled
	}
	for _, expected := range confirmed {
		if err := ctx.Err(); err != nil {
			return err
		}
		if expected.PID <= 1 || expected.PID == os.Getpid() || expected.StartedAt.IsZero() || darwinCodexBundleForExecutable(expected.Executable) == "" {
			return errors.New("无法核对待关闭的 Codex 桌面进程")
		}
		if err := requestDarwinCodexQuit(ctx, expected); err != nil {
			return err
		}
	}
	return nil
}

var (
	darwinCodexAppKitOnce sync.Once
	darwinCodexAppKitErr  error
	darwinCodexLibOnce    sync.Once
	darwinCodexLibErr     error
	darwinCodexPIDPath    func(int32, unsafe.Pointer, uint32) int32

	darwinSelAlloc              = objc.RegisterName("alloc")
	darwinSelInit               = objc.RegisterName("init")
	darwinSelDrain              = objc.RegisterName("drain")
	darwinSelStringWithUTF8     = objc.RegisterName("stringWithUTF8String:")
	darwinSelUTF8String         = objc.RegisterName("UTF8String")
	darwinSelAppsWithBundle     = objc.RegisterName("runningApplicationsWithBundleIdentifier:")
	darwinSelAppWithPID         = objc.RegisterName("runningApplicationWithProcessIdentifier:")
	darwinSelCount              = objc.RegisterName("count")
	darwinSelObjectAtIndex      = objc.RegisterName("objectAtIndex:")
	darwinSelIsTerminated       = objc.RegisterName("isTerminated")
	darwinSelPID                = objc.RegisterName("processIdentifier")
	darwinSelBundleURL          = objc.RegisterName("bundleURL")
	darwinSelExecutableURL      = objc.RegisterName("executableURL")
	darwinSelFileRepresentation = objc.RegisterName("fileSystemRepresentation")
	darwinSelBundleIdentifier   = objc.RegisterName("bundleIdentifier")
	darwinSelTerminate          = objc.RegisterName("terminate")
)

func withDarwinCodexAppKit(run func(appClass objc.ID) error) error {
	darwinCodexAppKitOnce.Do(func() {
		_, darwinCodexAppKitErr = purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	})
	if darwinCodexAppKitErr != nil {
		return fmt.Errorf("无法载入 macOS 应用管理接口：%w", darwinCodexAppKitErr)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	poolClass := objc.GetClass("NSAutoreleasePool")
	appClass := objc.GetClass("NSRunningApplication")
	if poolClass == 0 || appClass == 0 {
		return errors.New("macOS 应用管理接口不可用")
	}
	pool := objc.Send[objc.ID](objc.ID(poolClass), darwinSelAlloc)
	pool = objc.Send[objc.ID](pool, darwinSelInit)
	if pool == 0 {
		return errors.New("无法读取 macOS 运行中的应用")
	}
	defer objc.Send[objc.ID](pool, darwinSelDrain)
	return run(objc.ID(appClass))
}

func darwinCodexApplications() ([]darwinRegisteredCodex, error) {
	var result []darwinRegisteredCodex
	err := withDarwinCodexAppKit(func(appClass objc.ID) error {
		bundleID := objc.Send[objc.ID](objc.ID(objc.GetClass("NSString")), darwinSelStringWithUTF8, darwinCodexBundleID)
		if bundleID == 0 {
			return errors.New("无法识别 macOS 的 Codex 应用标识")
		}
		apps := objc.Send[objc.ID](appClass, darwinSelAppsWithBundle, bundleID)
		if apps == 0 {
			return errors.New("macOS 未返回 Codex 应用状态")
		}
		for index, count := uint(0), objc.Send[uint](apps, darwinSelCount); index < count; index++ {
			app := objc.Send[objc.ID](apps, darwinSelObjectAtIndex, index)
			if app == 0 || objc.Send[uint8](app, darwinSelIsTerminated) != 0 {
				continue
			}
			pid := int(objc.Send[int32](app, darwinSelPID))
			if pid <= 1 || pid == os.Getpid() {
				continue
			}
			bundleURL := objc.Send[objc.ID](app, darwinSelBundleURL)
			executableURL := objc.Send[objc.ID](app, darwinSelExecutableURL)
			bundle := objc.Send[string](bundleURL, darwinSelFileRepresentation)
			executable := objc.Send[string](executableURL, darwinSelFileRepresentation)
			if bundle == "" || executable == "" {
				if _, err := darwinCodexProcessInfo(pid); errors.Is(err, os.ErrNotExist) {
					continue
				}
				return errors.New("macOS 未返回运行中 Codex 的应用路径")
			}
			result = append(result, darwinRegisteredCodex{pid: pid, bundle: bundle, executable: executable})
		}
		return nil
	})
	slices.SortFunc(result, func(a, b darwinRegisteredCodex) int { return cmp.Compare(a.executable, b.executable) })
	return result, err
}

func requestDarwinCodexQuit(ctx context.Context, expected ProcessHandle) error {
	return withDarwinCodexAppKit(func(appClass objc.ID) error {
		app := objc.Send[objc.ID](appClass, darwinSelAppWithPID, int32(expected.PID))
		current, err := darwinCodexProcess(expected.PID)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if current.Executable != expected.Executable || !current.StartedAt.Equal(expected.StartedAt) {
			return errors.New("Codex 进程已变化，请重新检测后关闭")
		}
		if app == 0 {
			return errors.New("Codex 桌面应用仍在启动，请稍后重试")
		}
		identifier := objc.Send[objc.ID](app, darwinSelBundleIdentifier)
		bundleID := objc.Send[string](identifier, darwinSelUTF8String)
		if bundleID != darwinCodexBundleID {
			return errors.New("macOS 无法确认 Codex 桌面进程")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// The NSRunningApplication instance identifies this launch even if the
		// PID is recycled after the libproc checks. Ask it to quit normally.
		if objc.Send[uint8](app, darwinSelTerminate) == 0 {
			if _, err := darwinCodexProcessInfo(expected.PID); errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return errors.New("macOS 未接受 Codex 退出请求")
		}
		return nil
	})
}

func darwinCodexProcess(pid int) (ProcessHandle, error) {
	info, err := darwinCodexProcessInfo(pid)
	if err != nil {
		return ProcessHandle{}, err
	}
	executable, err := darwinCodexProcessPath(pid)
	latest, checkErr := darwinCodexProcessInfo(pid)
	if checkErr != nil {
		return ProcessHandle{}, checkErr
	}
	if err != nil {
		return ProcessHandle{}, err
	}
	if info.Proc.P_starttime != latest.Proc.P_starttime {
		return ProcessHandle{}, errors.New("读取期间 Codex 进程身份已变化")
	}
	return ProcessHandle{
		PID: pid, ParentPID: int(latest.Eproc.Ppid),
		StartedAt:  time.Unix(latest.Proc.P_starttime.Sec, int64(latest.Proc.P_starttime.Usec)*int64(time.Microsecond)).UTC(),
		Executable: executable,
	}, nil
}

func darwinCodexProcessInfo(pid int) (*unix.KinfoProc, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		// Signal zero checks existence. It never asks the process to exit.
		if errors.Is(unix.Kill(pid, 0), unix.ESRCH) {
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("读取 macOS 进程身份失败：%w", err)
	}
	if info.Proc.P_stat == darwinProcessZombie || info.Eproc.Pcred.P_ruid != uint32(os.Getuid()) || info.Eproc.Ucred.Uid != uint32(os.Geteuid()) {
		return nil, os.ErrNotExist
	}
	started := info.Proc.P_starttime
	if int(info.Proc.P_pid) != pid || started.Sec <= 0 || started.Usec < 0 || started.Usec >= 1_000_000 {
		return nil, errors.New("macOS 未返回有效的 Codex 进程身份")
	}
	return info, nil
}

func darwinCodexProcessPath(pid int) (string, error) {
	darwinCodexLibOnce.Do(func() {
		library, err := purego.Dlopen("/usr/lib/libproc.dylib", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			darwinCodexLibErr = err
			return
		}
		address, err := purego.Dlsym(library, "proc_pidpath")
		if err != nil {
			_ = purego.Dlclose(library)
			darwinCodexLibErr = err
			return
		}
		purego.RegisterFunc(&darwinCodexPIDPath, address)
	})
	if darwinCodexLibErr != nil {
		return "", fmt.Errorf("无法载入 macOS 进程路径接口：%w", darwinCodexLibErr)
	}
	buffer := make([]byte, 4096)
	length := darwinCodexPIDPath(int32(pid), unsafe.Pointer(&buffer[0]), uint32(len(buffer)))
	if length <= 0 || int(length) > len(buffer) {
		return "", errors.New("无法读取 Codex 进程的真实路径")
	}
	return filepath.EvalSymlinks(strings.TrimRight(string(buffer[:length]), "\x00"))
}
