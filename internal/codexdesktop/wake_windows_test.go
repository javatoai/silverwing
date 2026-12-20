//go:build windows

package codexdesktop

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/net/websocket"
	"golang.org/x/sys/windows"
	"silverwing-go/internal/process"
	"silverwing-go/internal/storage"
)

func TestWakeRejectsStaleSocket(t *testing.T) {
	home, err := os.MkdirTemp("", "sw-link-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	id := "0123456789abcdef01234567"
	path := wakeSocket(home, id)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	socket, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err = os.WriteFile(filepath.Join(home, wakeMarker), []byte(id), 0600); err != nil {
		t.Fatal(err)
	}
	if WakeSocket(home) != "" {
		t.Fatal("old marker and unowned socket appeared to be a live connection")
	}
}

func TestWakeColdStartOnly(t *testing.T) {
	for _, running := range []bool{false, true} {
		ctl, f := setupDesktopFixture(t, running)
		err := ctl.StartWithWake(t.Context(), running)
		if running {
			if err == nil || len(f.events) != 0 || len(f.processes) != 1 || f.processes[0].PID != 123 {
				t.Fatal("modified a running desktop", f.events)
			}
		} else if err != nil || !f.lastLaunch.Wake || len(f.events) != 1 || f.events[0] != "start" ||
			f.lastLaunch.Endpoint != "" || len(f.lastLaunch.Arguments) != 0 || len(f.lastLaunch.Environment) != 0 ||
			!slices.Contains(f.lastLaunch.UnsetEnvironment, "HTTPS_PROXY") || !slices.Contains(f.lastLaunch.UnsetEnvironment, "http_proxy") {
			t.Fatal("expected one cold start without a proxy", err, f.events)
		}
	}
}

func TestWakeLocalProxyPreflightAndLaunch(t *testing.T) {
	ctrl, f := setupDesktopFixture(t, false)
	const proxy = "http://127.0.0.1:7897"
	if err := ctrl.StartWithWake(t.Context(), true); err != nil || !slices.Equal(f.events, []string{"probe " + proxy, "start"}) {
		t.Fatal("expected proxy check before launch", err, f.events)
	}
	spec := f.lastLaunch
	if !spec.Wake || spec.Endpoint != proxy || !slices.Contains(spec.Arguments, "--proxy-server="+proxy) ||
		!slices.Contains(spec.Arguments, "--proxy-bypass-list=localhost,127.0.0.1,::1") || spec.Environment["NO_PROXY"] != "localhost,127.0.0.1,::1" {
		t.Fatalf("incomplete wake proxy settings: %+v", spec)
	}
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if spec.Environment[key] != proxy {
			t.Fatal("wrong proxy for server", key)
		}
	}
	ctrl, f = setupDesktopFixture(t, false)
	ctrl.probeProxy = func(context.Context, string) error { return errors.New("port closed") }
	err := ctrl.StartWithWake(t.Context(), true)
	if err == nil || !strings.Contains(err.Error(), "127.0.0.1:7897") || !strings.Contains(err.Error(), "用代理启动") || len(f.events) != 0 {
		t.Fatal("failed preflight should explain the switch and prevent direct launch", err, f.events)
	}
}

func TestWakeRestartKeepsProxyAndRechecksOriginal(t *testing.T) {
	ctx := t.Context()
	for _, useProxy := range []bool{true, false} {
		ctl, f := setupDesktopFixture(t, true)
		original := ctl.Status(ctx)
		if err := ctl.RestartWithWake(ctx, useProxy, original.Identity); err != nil {
			t.Fatal(err)
		}
		want := []string{"stop", "start"}
		endpoint := ""
		if useProxy {
			endpoint = "http://127.0.0.1:7897"
			want = append([]string{"probe " + endpoint}, want...)
		}
		if !slices.Equal(f.events, want) || !f.lastLaunch.Wake || f.lastLaunch.Endpoint != endpoint ||
			len(f.lastStopped) != 1 || f.lastStopped[0].PID != 123 || ctl.Status(ctx).Identity == original.Identity {
			t.Fatalf("unexpected wake restart: %v %+v", f.events, f.lastLaunch)
		}
		if err := ctl.RestartWithWake(ctx, useProxy, original.Identity); !errors.Is(err, errProcessChanged) || !slices.Equal(f.events, want) {
			t.Fatalf("stale confirmation reused: %v %v", err, f.events)
		}
	}
	ctl, f := setupDesktopFixture(t, true)
	original := ctl.Status(ctx)
	ctl.probeProxy = func(context.Context, string) error { return errors.New("proxy down") }
	if err := ctl.RestartWithWake(ctx, true, original.Identity); err == nil || len(f.events) != 0 || ctl.Status(ctx) != original {
		t.Fatalf("failed preflight closed desktop: %v %v", err, f.events)
	}
	ctl.probeProxy = func(context.Context, string) error {
		f.processes[0] = f.process(222)
		return nil
	}
	if err := ctl.RestartWithWake(ctx, true, original.Identity); !errors.Is(err, errProcessChanged) || len(f.events) != 0 {
		t.Fatalf("replaced desktop was closed: %v %v", err, f.events)
	}
	ctl, f = setupDesktopFixture(t, true)
	f.stopHook = func() error {
		f.processes = []ProcessHandle{f.process(333)}
		return nil
	}
	if err := ctl.RestartWithWake(ctx, false, ctl.Status(ctx).Identity); err == nil || !slices.Equal(f.events, []string{"stop"}) {
		t.Fatalf("external launch must not be reported as a wake restart: %v %v", err, f.events)
	}
}

func TestWakeLockWaitsForPreviousHelper(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, wakeMarker+".lock")
	old, err := storage.AcquireLock(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if release, err := acquireWakeLock(ctx, home); !errors.Is(err, context.DeadlineExceeded) {
		if release != nil {
			release()
		}
		old()
		t.Fatalf("live lock was replaced or wait was not cancellable: %v", err)
	}
	done := make(chan struct{})
	go func() {
		time.Sleep(150 * time.Millisecond)
		old()
		close(done)
	}()
	next, err := acquireWakeLock(t.Context(), home)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	defer next()
	if extra, err := storage.AcquireLock(path); !errors.Is(err, storage.ErrLockBusy) {
		if extra != nil {
			extra()
		}
		t.Fatalf("new lock not held exclusively: %v", err)
	}
}

func TestWakeNativePipe(t *testing.T) {
	cli := os.Getenv("SILVERWING_STEER_TEST_CODEX_EXE")
	if cli == "" {
		t.Skip("requires an installed native Codex executable")
	}
	if !filepath.IsAbs(cli) {
		t.Fatal("invalid native CLI")
	}
	root, err := os.MkdirTemp("", "sw-wake-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	home := filepath.Join(root, ".codex")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	login, err := processWindowsLogin(windows.CurrentProcess())
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 22*time.Second)
	defer stop()
	var allow atomic.Bool
	spec := process.Spec{Executable: cli, Directory: root, Arguments: []string{"app-server", "--disable", "plugins"},
		Env: map[string]string{"CODEX_HOME": home, "CODEX_SQLITE_HOME": home, "USERPROFILE": root, "HOME": root, "APPDATA": root, "LOCALAPPDATA": root,
			"HTTPS_PROXY": "http://127.0.0.1:1", "HTTP_PROXY": "http://127.0.0.1:1", "NO_PROXY": "localhost,127.0.0.1", "OTEL_SDK_DISABLED": "true"},
		RemoveEnv: []string{"CODEX_API_KEY", "OPENAI_API_KEY", "OPENAI_BASE_URL", "CODEX_THREAD_ID", "CODEX_SESSION_ID"}}
	// Model a sidebar restart with the real app-server in an isolated home.
	// A short-lived fixture replaces the desktop so the user's Codex stays open.
	old, err := startWakeTransport(ctx, home, spec, login, func(net.Conn) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	desktop := exec.CommandContext(ctx, os.Args[0], "--fixture-codex-resident", "--exit")
	desktop.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := desktop.Start(); err != nil {
		old.close()
		t.Fatal(err)
	}
	drained := make(chan struct{})
	go func() { defer close(drained); old.run(desktop) }()
	defer func() { old.cancel(); <-drained }()
	w, err := startWakeTransport(ctx, home, spec, login, func(c net.Conn) bool {
		pipe, ok := c.(interface{ Fd() uintptr })
		var pid uint32
		return ok && windows.GetNamedPipeClientProcessId(windows.Handle(pipe.Fd()), &pid) == nil && pid == windows.GetCurrentProcessId() && allow.Load()
	})
	if err != nil {
		t.Fatal(err)
	}
	end := make(chan struct{})
	go func() { defer close(end); w.accept() }()
	defer func() { w.cancel(); <-end; w.close() }()
	if _, err := os.Lstat(old.socket); !os.IsNotExist(err) || old.socket == w.socket {
		t.Fatal("new helper started without retiring the previous connection")
	}
	name := `\` + strings.TrimSuffix(strings.TrimPrefix(w.url, "ws+unix://localhost/"), ":/rpc")
	dial := func() net.Conn {
		conn, err := winio.DialPipeContext(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		return conn
	}
	unknown := dial()
	if _, err := unknown.Read(make([]byte, 1)); err == nil || WakeSocket(home) != "" {
		t.Fatal("unverified peer accepted")
	}
	unknown.Close()
	allow.Store(true)
	for range 2 {
		conn := dial()
		cfg, err := websocket.NewConfig("ws://localhost/rpc", "http://localhost")
		if err != nil {
			t.Fatal(err)
		}
		ws, err := websocket.NewClient(cfg, conn)
		if err != nil {
			t.Fatal(err)
		}
		if err := websocket.JSON.Send(ws, map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"clientInfo": map[string]string{"name": "sw-local-wake", "version": "1"}}}); err != nil {
			t.Fatal(err)
		}
		var out struct {
			Result struct {
				Home string `json:"codexHome"`
			} `json:"result"`
		}
		if err := websocket.JSON.Receive(ws, &out); err != nil || !sameWindowsPath(out.Result.Home, home) || WakeSocket(home) != w.socket {
			t.Fatalf("mismatched server home or local endpoint %v", err)
		}
		_ = ws.Close()
		deadline := time.Now().Add(2 * time.Second)
		for WakeSocket(home) != "" && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if WakeSocket(home) != "" {
			t.Fatal("advertised a disconnected instance")
		}
	}
	conn := dial()
	w.cancel()
	if _, err := io.ReadFull(conn, make([]byte, 1)); err == nil {
		t.Fatal("live transport after shutdown")
	}
	_ = conn.Close()
}
