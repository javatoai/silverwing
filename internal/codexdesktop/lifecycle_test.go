package codexdesktop

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"silverwing-go/internal/domain"
)

type desktopFixture struct {
	app         AppIdentity
	processes   []ProcessHandle
	discoverErr error
	findErr     error
	stopHook    func() error
	startHook   func()
	events      []string
	lastLaunch  LaunchSpec
	lastStopped []ProcessHandle
}

func (f *desktopFixture) Discover(context.Context) (AppIdentity, error) {
	return f.app, f.discoverErr
}
func (f *desktopFixture) Find(context.Context, AppIdentity) ([]ProcessHandle, error) {
	return slices.Clone(f.processes), f.findErr
}
func (f *desktopFixture) Start(_ context.Context, spec LaunchSpec) error {
	f.events = append(f.events, "start")
	f.lastLaunch = spec
	if f.startHook != nil {
		f.startHook()
	} else {
		f.processes = []ProcessHandle{f.process(124)}
	}
	return nil
}
func (f *desktopFixture) Stop(_ context.Context, _ AppIdentity, roots []ProcessHandle) error {
	f.events = append(f.events, "stop")
	f.lastStopped = slices.Clone(roots)
	if f.stopHook != nil {
		return f.stopHook()
	}
	f.processes = nil
	return nil
}
func (f *desktopFixture) process(pid int) ProcessHandle {
	return ProcessHandle{PID: pid, Executable: f.app.Executable, StartedAt: time.Unix(int64(pid), 0)}
}

func setupDesktopFixture(t *testing.T, running bool) (*Service, *desktopFixture) {
	t.Helper()
	root := t.TempDir()
	f := &desktopFixture{app: AppIdentity{Executable: filepath.Join(root, "Codex"), WorkingDirectory: root, PackageName: "fixture.codex"}}
	if running {
		f.processes = []ProcessHandle{f.process(123)}
	}
	service := New(f)
	service.probeProxy = func(_ context.Context, endpoint string) error {
		f.events = append(f.events, "probe "+endpoint)
		return nil
	}
	service.pollInterval = time.Millisecond
	return service, f
}

func TestCodexDesktopStatusUsesVerifiedRoots(t *testing.T) {
	ctl, f := setupDesktopFixture(t, false)
	ctx := t.Context()
	if status := ctl.Status(ctx); status.State != StateStopped || status.Identity != "" {
		t.Fatalf("stopped status: %+v", status)
	}
	f.processes = []ProcessHandle{f.process(123), f.process(456)}
	running := ctl.Status(ctx)
	if running.State != StateRunning || running.Identity == "" {
		t.Fatalf("running status: %+v", running)
	}
	slices.Reverse(f.processes)
	f.processes[0].ParentPID = 20
	if status := ctl.Status(ctx); status != running {
		t.Fatalf("process order or parent changed the status: %+v", status)
	}
	f.processes[0].StartedAt = f.processes[0].StartedAt.Add(time.Second)
	if status := ctl.Status(ctx); status.State != StateRunning || status.Identity == running.Identity {
		t.Fatalf("a recycled process ID kept its previous identity: %+v", status)
	}
	f.processes[0].StartedAt = time.Time{}
	if status := ctl.Status(ctx); status.State != StateUnknown || status.Identity != "" || status.Message == "" {
		t.Fatalf("incomplete metadata treated as an identifiable process: %+v", status)
	}
	for _, test := range []struct {
		err   error
		state string
	}{{ErrNotInstalled, StateNotInstalled}, {ErrUnsupported, StateUnsupported}, {errors.New("fixture discovery failure"), StateUnknown}} {
		f.discoverErr = test.err
		if status := ctl.Status(ctx); status.State != test.state || status.Message == "" {
			t.Fatalf("detection error %v showed %+v", test.err, status)
		}
	}
}

func TestCodexDesktopStartRestartAndClose(t *testing.T) {
	ctl, f := setupDesktopFixture(t, false)
	ctx := t.Context()
	cfg := domain.DefaultAppConfig()
	if err := ctl.Start(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	wantEvents := []string{"probe " + domain.DefaultCommandProxyURL, "start"}
	if !slices.Equal(f.events, wantEvents) || f.lastLaunch.Endpoint != domain.DefaultCommandProxyURL {
		t.Fatalf("unexpected default launch: %v %+v", f.events, f.lastLaunch)
	}
	original := ctl.Status(ctx)
	custom := "socks5://proxy.example:19080"
	bypass := "localhost, *.internal.example"
	cfg.CommandProxyURL = &custom
	cfg.CommandProxyNoProxy = &bypass
	cfg.CommandProxyTargets = nil
	f.startHook = func() { f.processes = []ProcessHandle{f.process(432)} }
	if err := ctl.Restart(ctx, cfg, original.Identity); err != nil {
		t.Fatal(err)
	}
	wantEvents = append(wantEvents, "probe "+custom, "stop", "start")
	if len(f.lastStopped) != 1 || f.lastStopped[0].PID != 124 || !slices.Equal(f.events, wantEvents) ||
		f.lastLaunch.Environment["ALL_PROXY"] != custom || f.lastLaunch.NoProxy != "localhost,*.internal.example" {
		t.Fatalf("unexpected restart using saved settings: %v %+v %+v", f.events, f.lastLaunch, f.lastStopped)
	}
	if err := ctl.Close(ctx, original.Identity); !errors.Is(err, errProcessChanged) {
		t.Fatalf("stale confirmation could close the replacement: %v", err)
	}
	replacement := ctl.Status(ctx)
	if replacement.State != StateRunning || original.Identity == replacement.Identity {
		t.Fatalf("restart did not bind to the new desktop instance: %+v", replacement)
	}
	if err := ctl.Close(ctx, replacement.Identity); err != nil {
		t.Fatal(err)
	}
	if status := ctl.Status(ctx); status.State != StateStopped || !slices.Equal(f.events, append(wantEvents, "stop")) {
		t.Fatalf("closing probed the proxy or left the desktop running: %v %+v", f.events, status)
	}
}

func TestCodexDesktopRestartPreservesRunningProcessOnFailedPreflight(t *testing.T) {
	for _, test := range []struct {
		name      string
		configure func(*domain.AppConfig)
		want      string
		probed    bool
	}{
		{"unreachable", func(*domain.AppConfig) {}, "fixture proxy unavailable", true},
		{"cleared", func(cfg *domain.AppConfig) { cfg.CommandProxyURL = nil }, "填写地址", false},
		{"auth", func(cfg *domain.AppConfig) { name := "fixture"; cfg.CommandProxyUsername = &name }, "暂不支持自动代理认证", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctl, f := setupDesktopFixture(t, true)
			before := ctl.Status(t.Context())
			cfg := domain.DefaultAppConfig()
			test.configure(&cfg)
			probed := false
			ctl.probeProxy = func(context.Context, string) error {
				probed = true
				return errors.New("fixture proxy unavailable")
			}
			err := ctl.Restart(t.Context(), cfg, before.Identity)
			if err == nil || !strings.Contains(err.Error(), test.want) || probed != test.probed || len(f.events) != 0 {
				t.Fatalf("restart did not respect the proxy preflight: %v, probed=%t, events=%v", err, probed, f.events)
			}
			if status := ctl.Status(t.Context()); status != before {
				t.Fatalf("preflight changed the running instance: %+v", status)
			}
		})
	}
}

func TestCodexDesktopRestartChecksInstanceAfterProxyPreflight(t *testing.T) {
	ctl, f := setupDesktopFixture(t, true)
	confirmed := ctl.Status(t.Context())
	ctl.probeProxy = func(context.Context, string) error {
		f.processes[0].StartedAt = f.processes[0].StartedAt.Add(time.Second)
		return nil
	}
	err := ctl.Restart(t.Context(), domain.DefaultAppConfig(), confirmed.Identity)
	if !errors.Is(err, errProcessChanged) || len(f.events) != 0 {
		t.Fatalf("restart acted on a replaced process: %v %v", err, f.events)
	}
}

func TestCodexDesktopOperationsYieldToExternalStart(t *testing.T) {
	t.Run("during-proxy-check", func(t *testing.T) {
		ctl, f := setupDesktopFixture(t, false)
		ctl.probeProxy = func(context.Context, string) error {
			f.processes = []ProcessHandle{f.process(432)}
			return nil
		}
		if err := ctl.Start(t.Context(), domain.DefaultAppConfig()); err != nil || len(f.events) != 0 {
			t.Fatalf("start repeated an external launch: %v %v", err, f.events)
		}
	})
	t.Run("while-exiting", func(t *testing.T) {
		ctl, f := setupDesktopFixture(t, true)
		original := ctl.Status(t.Context())
		f.stopHook = func() error {
			f.processes = []ProcessHandle{f.process(432)}
			return nil
		}
		err := ctl.Restart(t.Context(), domain.DefaultAppConfig(), original.Identity)
		replacement := ctl.Status(t.Context())
		if err != nil || slices.Contains(f.events, "start") || replacement.State != StateRunning || replacement.Identity == original.Identity {
			t.Fatalf("restart interfered with the externally launched instance: %v %v %+v", err, f.events, replacement)
		}
	})
}

func TestCodexDesktopStopTimeoutPreventsRestart(t *testing.T) {
	ctl, f := setupDesktopFixture(t, true)
	ctl.stopTimeout = 15 * time.Millisecond
	original := ctl.Status(t.Context())
	f.stopHook = func() error { return nil }
	err := ctl.Restart(t.Context(), domain.DefaultAppConfig(), original.Identity)
	if !errors.Is(err, context.DeadlineExceeded) || slices.Contains(f.events, "start") || ctl.Status(t.Context()) != original {
		t.Fatalf("restart acted before the previous instance exited: %v %v", err, f.events)
	}
}

func TestCodexDesktopLaunchTimeoutDoesNotRetrySpawn(t *testing.T) {
	ctl, f := setupDesktopFixture(t, false)
	ctl.startTimeout = 15 * time.Millisecond
	f.startHook = func() {}
	err := ctl.Start(t.Context(), domain.DefaultAppConfig())
	if !errors.Is(err, context.DeadlineExceeded) || !slices.Equal(f.events, []string{"probe " + domain.DefaultCommandProxyURL, "start"}) {
		t.Fatalf("launched process was not verified or was spawned twice: %v %v", err, f.events)
	}
}

func TestCodexDesktopSerializesConcurrentStart(t *testing.T) {
	ctl, f := setupDesktopFixture(t, false)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	probeStarted := make(chan struct{})
	allowStart := make(chan struct{})
	var once sync.Once
	ctl.probeProxy = func(ctx context.Context, _ string) error {
		once.Do(func() { close(probeStarted) })
		select {
		case <-allowStart:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	done := make(chan error, 2)
	go func() { done <- ctl.Start(ctx, domain.DefaultAppConfig()) }()
	select {
	case <-probeStarted:
	case err := <-done:
		t.Fatalf("start returned before checking the proxy: %v", err)
	case <-ctx.Done():
		t.Fatal("start did not reach the proxy check")
	}
	go func() { done <- ctl.Start(ctx, domain.DefaultAppConfig()) }()
	close(allowStart)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(f.events, []string{"start"}) {
		t.Fatalf("concurrent starts spawned %v", f.events)
	}
}
