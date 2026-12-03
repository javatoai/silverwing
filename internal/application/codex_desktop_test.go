package application

import (
	"context"
	"errors"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

type codexDesktopFixture struct {
	calls    []string
	identity string
	config   domain.AppConfig
}

func (fixture *codexDesktopFixture) Status(context.Context) CodexDesktopStatus {
	return CodexDesktopStatus{State: "running", Identity: "observed"}
}

func (fixture *codexDesktopFixture) Start(_ context.Context, config domain.AppConfig) error {
	fixture.calls = append(fixture.calls, "start")
	fixture.config = config
	return nil
}

func (fixture *codexDesktopFixture) Restart(_ context.Context, config domain.AppConfig, identity string) error {
	fixture.calls = append(fixture.calls, "restart")
	fixture.config, fixture.identity = config, identity
	return nil
}

func (fixture *codexDesktopFixture) Close(_ context.Context, identity string) error {
	fixture.calls = append(fixture.calls, "close")
	fixture.identity = identity
	return nil
}

func TestCodexDesktopDispatchUsesSavedProxyAndConfirmedObservation(t *testing.T) {
	ctx := context.Background()
	app, err := newApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fixture := &codexDesktopFixture{}
	app.codexDesktop = fixture
	status, err := app.Dispatch(ctx, Action{Kind: "codex.desktop.status"})
	if err != nil || status.Data != (CodexDesktopStatus{State: "running", Identity: "observed"}) {
		t.Fatalf("status did not return the process observation: %#v, %v", status, err)
	}
	for _, kind := range []string{"codex.desktop.restart", "codex.desktop.close"} {
		for _, payload := range []map[string]any{{"identity": "observed"}, {"confirmed": true}} {
			if _, err := app.Dispatch(ctx, Action{Kind: kind, Payload: payload}); err == nil {
				t.Fatalf("%s accepted an incomplete confirmation", kind)
			}
		}
	}
	if len(fixture.calls) != 0 {
		t.Fatal("an incomplete confirmation reached the controller")
	}

	if _, err := app.Dispatch(ctx, Action{Kind: "codex.desktop.start"}); err != nil || value(fixture.config.CommandProxyURL) != domain.DefaultCommandProxyURL {
		t.Fatalf("start did not read the default proxy: %v", err)
	}
	config, err := app.Config.Load()
	if err != nil {
		t.Fatal(err)
	}
	endpoint, bypass := "socks5://127.0.0.1:8111", "*.example.test"
	config.CommandProxyURL, config.CommandProxyNoProxy = &endpoint, &bypass
	config.CommandProxyTargets = []domain.CommandProxyTarget{}
	if err := app.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{"identity": "observed", "confirmed": true, "proxyUrl": "http://injected.invalid:80"}
	if _, err := app.Dispatch(ctx, Action{Kind: "codex.desktop.restart", Payload: payload}); err != nil ||
		fixture.identity != "observed" || value(fixture.config.CommandProxyURL) != endpoint || value(fixture.config.CommandProxyNoProxy) != bypass {
		t.Fatalf("restart did not use the saved proxy and confirmed process: %v", err)
	}
	app.Config = nil // Close requires a process identity, even without proxy settings.
	if _, err := app.Dispatch(ctx, Action{Kind: "codex.desktop.close", Payload: payload}); err != nil || len(fixture.calls) != 3 || fixture.calls[2] != "close" {
		t.Fatalf("confirmed close needed proxy settings: %v", err)
	}
}

func TestCodexDesktopOperationLockIsExclusive(t *testing.T) {
	cache := t.TempDir()
	first, err := lockCodexDesktop(cache)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(first)
	if second, err := lockCodexDesktop(cache); !errors.Is(err, storage.ErrLockBusy) {
		if err == nil {
			second()
		}
		t.Fatalf("another window acquired the same operation lock: %v", err)
	}
	first()
	second, err := lockCodexDesktop(cache)
	if err != nil {
		t.Fatal(err)
	}
	second()
}
