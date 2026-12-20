//go:build windows

package codexdesktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"silverwing-go/internal/process"
	"silverwing-go/internal/storage"
)

// Windows Electron uses a named pipe for Node's local WebSocket transport.
// Codex's native app-server uses AF_UNIX. Bridge those two local transports
// for the desktop lifetime without decoding chat or persisting any messages.
type wakeTransport struct {
	id, home, socket, url string
	listener              net.Listener
	peer                  func(net.Conn) bool
	ctx                   context.Context
	cancel                context.CancelFunc
	stopped               chan struct{}
	release               func()
	clients               sync.WaitGroup
	mu                    sync.Mutex
	connections           int
}

func waitForWakeConnection(ctx context.Context, id string) error {
	home, err := os.UserHomeDir()
	if err != nil || len(id) != 24 {
		return errors.New("无法核对即时唤醒连接")
	}
	home = filepath.Join(home, ".codex")
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		if WakeSocket(home) == wakeSocket(home, id) {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("Codex 已启动，但尚未确认即时唤醒连接。请在独立监督中查看状态")
		case <-tick.C:
		}
	}
}

// Validate before a confirmed restart closes the old desktop, then recheck
// inside the Windows package using that process's own environment.
func (windowsCodexPlatform) checkWakeLaunch(app AppIdentity) error {
	_, _, err := desktopWakePaths(app)
	return err
}

func desktopWakePaths(app AppIdentity) (string, string, error) {
	for _, key := range []string{"CODEX_APP_SERVER_WS_URL", "CODEX_CLI_PATH", "CODEX_APP_SERVER_FORCE_CLI"} {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return "", "", errors.New("已配置其他 Codex 连接方式，保留原设置。请使用普通启动")
		}
	}
	dir, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(dir) {
		return "", "", errors.New("无法确认当前用户的 Codex 目录")
	}
	home := filepath.Join(dir, ".codex")
	if custom := os.Getenv("CODEX_HOME"); custom != "" && !sameWindowsPath(custom, home) {
		return "", "", errors.New("Codex 用户目录与桌面端不一致，未切换连接")
	}
	exe, err := windowsBundledCLI(app)
	return home, exe, err
}

func newDesktopWake(ctx context.Context, app AppIdentity, spec LaunchSpec) (*wakeTransport, error) {
	home, exe, err := desktopWakePaths(app)
	if err != nil {
		return nil, err
	}
	login, err := processWindowsLogin(windows.CurrentProcess())
	if err != nil {
		return nil, err
	}
	server := process.Spec{
		Executable: exe, Directory: app.WorkingDirectory,
		Arguments: []string{"app-server"}, Env: spec.Environment,
		RemoveEnv: append(append([]string{}, spec.UnsetEnvironment...), "CODEX_HOME", "CODEX_SQLITE_HOME", "CODEX_API_KEY", "OPENAI_API_KEY", "OPENAI_BASE_URL", "CODEX_THREAD_ID", "CODEX_SESSION_ID", "__COMPAT_LAYER"),
	}
	return startWakeTransport(ctx, home, server, login, func(c net.Conn) bool { return desktopPeer(c, app, login) })
}

func desktopPeer(conn net.Conn, app AppIdentity, login windowsLogin) bool {
	pipe, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return false
	}
	var pid uint32
	if windows.GetNamedPipeClientProcessId(windows.Handle(pipe.Fd()), &pid) != nil || pid <= 4 {
		return false
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(proc)
	other, err := processWindowsLogin(proc)
	if err != nil || other != login {
		return false
	}
	binary, err := windowsProcessPath(proc)
	if err != nil || !sameWindowsPath(binary, app.Executable) {
		return false
	}
	family, err := windowsProcessPackageFamily(proc)
	return err == nil && family == app.PackageFamily
}

// The previous helper keeps its lock through the four-second desktop handoff
// period. Wait for it to drain without removing or taking over a live lock.
func acquireWakeLock(ctx context.Context, home string) (func(), error) {
	wait, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	path := filepath.Join(home, wakeMarker+".lock")
	for {
		if wait.Err() != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("即时唤醒连接仍被占用，请等待之前的 Codex 完全退出")
		}
		release, err := storage.AcquireLock(path)
		if !errors.Is(err, storage.ErrLockBusy) {
			return release, err
		}
		select {
		case <-wait.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func startWakeTransport(startup context.Context, home string, server process.Spec, login windowsLogin, peer func(net.Conn) bool) (*wakeTransport, error) {
	var nonce [12]byte
	rand.Read(nonce[:])
	id := hex.EncodeToString(nonce[:])
	socket := wakeSocket(home, id)
	if !filepath.IsAbs(home) || strings.HasPrefix(home, `\\`) || len(socket) >= 108 {
		return nil, errors.New("Codex 目录不适用于本机即时唤醒连接")
	}
	if info, err := os.Lstat(filepath.Dir(socket)); err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
		return nil, errors.New("即时唤醒目录必须是本机目录")
	}
	release, err := acquireWakeLock(startup, home)
	if err != nil {
		return nil, err
	}
	name := `\\.\pipe\Silverwing.CodexWake.` + rand.Text()
	pipe, err := winio.ListenPipe(name, &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;" + login.user + ")S:(ML;;NW;;;ME)",
		InputBufferSize:    65536, OutputBufferSize: 65536,
	})
	if err != nil {
		release()
		return nil, errors.New("无法创建当前用户专用的 Codex 连接")
	}
	ctx, cancel := context.WithCancel(context.Background())
	// The URL's hostname keeps the desktop's WebSocket client local. The
	// Windows path starts with /\ so Node opens a pipe, not a network port.
	w := &wakeTransport{id: id, home: home, socket: socket, url: "ws+unix://localhost/" + name[1:] + ":/rpc",
		listener: pipe, peer: peer, ctx: ctx, cancel: cancel, stopped: make(chan struct{}), release: release}
	server.Arguments = append(server.Arguments, "--listen", "unix://"+filepath.ToSlash(socket))
	server.Timeout = time.Duration(math.MaxInt64)
	server.MaxStdoutBytes, server.MaxStderrBytes = 1024, 1024
	go func() {
		defer close(w.stopped)
		defer cancel()
		_, _ = process.NewRunner().Run(ctx, server)
	}()
	ready, stop := context.WithTimeout(startup, 8*time.Second)
	defer stop()
	poll := time.NewTicker(40 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			w.close()
			return nil, errors.New("Codex 本机服务未能启动，未打开桌面端")
		case <-ready.Done():
			w.close()
			return nil, errors.New("等待 Codex 本机服务就绪超时")
		case <-poll.C:
			if i, err := os.Lstat(socket); err == nil && i.Mode()&os.ModeSocket != 0 {
				return w, nil
			}
		}
	}
}

func (w *wakeTransport) close() {
	w.cancel()
	_ = w.listener.Close()
	w.clients.Wait()
	<-w.stopped
	if file, err := os.Lstat(w.socket); err == nil && file.Mode()&os.ModeSocket != 0 {
		_ = os.Remove(w.socket)
	}
	w.release()
}

// The packaged launcher may hand off to another process. Only the desktop
// transport survives that handoff; it owns neither a timer nor a reviewer.
func (w *wakeTransport) run(desktop *exec.Cmd) {
	defer w.close()
	go func() {
		_ = desktop.Wait()
		for {
			select {
			case <-w.ctx.Done():
				return
			case <-time.After(4 * time.Second):
				w.mu.Lock()
				idle := w.connections == 0
				w.mu.Unlock()
				if idle {
					w.cancel()
					return
				}
			}
		}
	}()
	w.accept()
}

func (w *wakeTransport) accept() {
	stop := context.AfterFunc(w.ctx, func() { _ = w.listener.Close() })
	defer stop()
	for {
		conn, err := w.listener.Accept()
		if err != nil {
			return
		}
		if !w.peer(conn) {
			_ = conn.Close()
			continue
		}
		w.clients.Go(func() { w.forward(conn) })
	}
}

func (w *wakeTransport) forward(client net.Conn) {
	defer client.Close()
	remote, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(w.ctx, "unix", w.socket)
	if err != nil {
		return
	}
	defer remote.Close()
	closeBoth := func() { _ = client.Close(); _ = remote.Close() }
	cancel := context.AfterFunc(w.ctx, closeBoth)
	defer cancel()
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		defer closeBoth()
		_, _ = io.Copy(remote, client)
	}()
	defer func() { closeBoth(); <-sent }()
	// Advertise the connection only after a successful WebSocket upgrade.
	_ = remote.SetReadDeadline(time.Now().Add(15 * time.Second))
	var prefix [12]byte
	if _, err := io.ReadFull(remote, prefix[:]); err != nil {
		return
	}
	_ = remote.SetReadDeadline(time.Time{})
	if _, err = client.Write(prefix[:]); err != nil {
		return
	}
	if string(prefix[:]) == "HTTP/1.1 101" {
		w.connected(1)
		defer w.connected(-1)
	}
	_, _ = io.Copy(client, remote)
}

func (w *wakeTransport) connected(delta int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.connections += delta
	file := filepath.Join(w.home, wakeMarker)
	if delta > 0 && w.connections == 1 {
		_ = storage.WriteFileAtomic(file, []byte(w.id), 0600)
	} else if w.connections == 0 {
		if data, err := os.ReadFile(file); err == nil && string(data) == w.id {
			_ = os.Remove(file)
		}
	}
}
