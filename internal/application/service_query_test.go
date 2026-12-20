package application

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
)

type testServiceClient struct {
	serviceDetailsReader
	taskServiceReader
}

func (c testServiceClient) ReadServiceConfig(context.Context, domain.AppConfig, string, string, string, string) (production.GenbuServiceConfig, error) {
	return production.GenbuServiceConfig{Text: "[redacted]"}, nil
}

type testServiceReader func(context.Context, ServiceQuery) (ServiceReadResult, error)

func (r testServiceReader) ReadService(ctx context.Context, q ServiceQuery) (ServiceReadResult, error) {
	return r(ctx, q)
}

func (a *App) taskServicesActionWithReader(ctx context.Context, action Action, reader taskServiceReader) (ActionResult, error) {
	adapter := testServiceReader(func(ctx context.Context, q ServiceQuery) (ServiceReadResult, error) {
		client, err := a.genbuClient(ctx)
		if err != nil {
			return ServiceReadResult{}, err
		}
		return a.readService(ctx, q, testServiceClient{client, reader})
	})
	result, err, _ := ExecuteServiceRead(ctx, adapter, action)
	return result, err
}

func TestDesktopServiceOverviewAdapter(t *testing.T) {
	app, action := taskServicesFixture(t)
	action.Kind = "task.services.pod-overview"
	calls := 0
	runtime := taskServicesFake{overview: func(_ context.Context, env, name string) (production.ServicePodOverview, error) {
		calls++
		if env != "uat" || name != "alias" {
			t.Fatalf("wrong service %s/%s", env, name)
		}
		return production.ServicePodOverview{Service: name, Environment: env}, nil
	}}
	adapter := testServiceReader(func(ctx context.Context, q ServiceQuery) (ServiceReadResult, error) {
		client, err := app.genbuClient(ctx)
		if err != nil {
			return ServiceReadResult{}, err
		}
		return app.readService(ctx, q, testServiceClient{client, runtime})
	})
	ui, err, handled := ExecuteServiceRead(t.Context(), adapter, action)
	if err != nil || !handled {
		t.Fatal(err)
	}
	overview := ui.Data.(TaskServicePodOverviewResult).Overview
	if calls != 1 || overview.Service != "alias" || overview.Environment != "uat" {
		t.Fatalf("unexpected result: %d %v", calls, overview)
	}
}

func TestDesktopServiceConfigProjection(t *testing.T) {
	app, action := taskServicesFixture(t)
	action.Kind = "task.services.config"
	const raw = "only-for-the-local-view"
	client, err := app.genbuClient(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	runtime := taskServicesFake{config: func(context.Context, string, string, string) (string, error) { return raw, nil }}
	adapter := testServiceReader(func(ctx context.Context, q ServiceQuery) (ServiceReadResult, error) {
		return app.readService(ctx, q, testServiceClient{client, runtime})
	})
	ui, err, handled := ExecuteServiceRead(t.Context(), adapter, action)
	if err != nil || !handled || ui.Data.(TaskServiceConfigResult).Text != raw {
		t.Fatalf("desktop projection: %v, %v", handled, err)
	}
	payload, err := json.Marshal(ui.Data)
	if err != nil || bytes.Contains(payload, []byte(raw)) {
		t.Fatalf("unexpected config in JSON: %v", err)
	}
}

func TestSharedServiceReadRejectsChangedRepository(t *testing.T) {
	for _, changeAt := range []int{2, 3} {
		checks, reads := 0, 0
		resolve := func(context.Context) (domain.AppConfig, domain.ServiceConfig, error) {
			checks++
			service := domain.ServiceConfig{ID: "service", RepositoryID: "original", GenbuServiceName: "alias"}
			if checks >= changeAt {
				service.RepositoryID = "replaced"
			}
			return domain.AppConfig{}, service, nil
		}
		result, err := withServiceRead(t.Context(), resolve, func(domain.AppConfig, domain.ServiceConfig) (string, error) { reads++; return "stale", nil })
		if err == nil || result != "" || reads != changeAt-2 {
			t.Fatalf("change at check %d: result %q, reads %d, err %v", changeAt, result, reads, err)
		}
	}
}
