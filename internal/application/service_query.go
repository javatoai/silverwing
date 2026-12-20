package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
)

// A query is either a configured service selector or an exact desktop
// context captured by serviceScopeForAction. They never fall back to each other.
type ServiceQuery struct {
	Operation, Environment, Selector string
	Namespace, File                  string
	ApprovalID                       int64
	Page, PageSize                   int
	Status, StartDate, EndDate       string
	scope                            *genbuConfigPreviewScope
}

type ServiceReader interface {
	ReadService(context.Context, ServiceQuery) (ServiceReadResult, error)
}

// The application result is not a wire envelope. Each adapter projects only
// the requested value, keeping raw desktop configuration out of JSON.
type ServiceReadResult struct {
	ServiceID, GenbuServiceName string
	Pods                        production.ServicePods
	Overview                    production.ServicePodOverview
	Config                      production.GenbuServiceConfig
	Traffic                     production.GenbuServiceTraffic
	Approvals                   production.GenbuApprovalPage
	Approval                    production.GenbuApprovalDetail
	viewText                    string
}

func (a *App) ReadService(ctx context.Context, q ServiceQuery) (ServiceReadResult, error) {
	client, err := a.genbuClient(ctx)
	if err != nil {
		return ServiceReadResult{}, err
	}
	return a.readService(ctx, q, client)
}

type serviceQueryClient interface {
	taskServiceReader
	serviceDetailsReader
}

type serviceDetailsReader interface {
	CheckScope(context.Context) error
	ReadServiceConfig(context.Context, domain.AppConfig, string, string, string, string) (production.GenbuServiceConfig, error)
	Traffic(context.Context, domain.AppConfig, string, string) (production.GenbuServiceTraffic, error)
	ApprovalList(context.Context, domain.AppConfig, production.GenbuApprovalListRequest) (production.GenbuApprovalPage, error)
	ReadConfigApproval(context.Context, domain.AppConfig, string, string, int64, bool) (production.GenbuApprovalDetail, error)
}

type serviceIdentity func(context.Context) (domain.AppConfig, domain.ServiceConfig, error)

// Bind before waiting, then recheck after admission and after I/O. A queued
// name must never silently switch to a replacement repository or account.
func withServiceRead[T any](ctx context.Context, resolve serviceIdentity, read func(domain.AppConfig, domain.ServiceConfig) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	cfg, service, err := resolve(ctx)
	if err != nil {
		return zero, err
	}
	check := func() (domain.AppConfig, domain.ServiceConfig, error) {
		if err := ctx.Err(); err != nil {
			return domain.AppConfig{}, domain.ServiceConfig{}, err
		}
		latest, current, err := resolve(ctx)
		if err != nil {
			return latest, current, err
		}
		if current.ID != service.ID || current.RepositoryID != service.RepositoryID ||
			current.GenbuServiceName != service.GenbuServiceName || TaskServiceQueryIdentity(latest) != TaskServiceQueryIdentity(cfg) {
			return latest, current, errors.New("服务或 Genbu 配置已变化，请重新查询")
		}
		return latest, current, nil
	}
	release, err := acquireTaskServiceReadSlot(ctx)
	if err != nil {
		return zero, err
	}
	defer release()
	latest, current, err := check()
	if err != nil {
		return zero, err
	}
	result, readErr := read(latest, current)
	if _, _, err := check(); err != nil {
		return zero, err
	}
	if readErr != nil {
		return zero, readErr
	}
	return result, nil
}

func (a *App) resolveServiceQuery(ctx context.Context, q ServiceQuery) (domain.AppConfig, domain.ServiceConfig, error) {
	if q.scope != nil {
		return a.taskServiceIdentity(ctx, *q.scope)
	}
	return a.resolveCLIGenbuService(ctx, q.Selector, q.Operation == "pod-overview" || q.Operation == "traffic")
}

func (a *App) readService(ctx context.Context, q ServiceQuery, client serviceQueryClient) (ServiceReadResult, error) {
	if q.Environment != "uat" && q.Environment != "prod" {
		return ServiceReadResult{}, errors.New("服务环境必须为 UAT 或 PROD")
	}
	resolve := func(ctx context.Context) (domain.AppConfig, domain.ServiceConfig, error) {
		return a.resolveServiceQuery(ctx, q)
	}
	return withServiceRead(ctx, resolve, func(cfg domain.AppConfig, service domain.ServiceConfig) (ServiceReadResult, error) {
		if err := client.CheckScope(ctx); err != nil {
			return ServiceReadResult{}, err
		}
		result, err := queryService(ctx, client, cfg, service, q)
		if scopeErr := client.CheckScope(ctx); scopeErr != nil {
			return ServiceReadResult{}, scopeErr
		}
		return result, err
	})
}

func queryService(ctx context.Context, client serviceQueryClient, cfg domain.AppConfig, service domain.ServiceConfig, q ServiceQuery) (ServiceReadResult, error) {
	env, name := q.Environment, service.GenbuServiceName
	result := ServiceReadResult{ServiceID: service.ID, GenbuServiceName: name}
	var err error
	switch q.Operation {
	case "pods":
		result.Pods, err = client.Pods(ctx, cfg, env, name)
	case "pod-overview":
		result.Overview, err = client.PodOverview(ctx, cfg, env, name)
	case "config":
		if q.scope != nil {
			result.viewText, err = client.ViewServiceConfig(ctx, cfg, env, name, q.Namespace)
		} else {
			result.Config, err = client.ReadServiceConfig(ctx, cfg, env, name, q.Namespace, q.File)
		}
	case "traffic":
		result.Traffic, err = client.Traffic(ctx, cfg, env, name)
	case "approvals":
		result.Approvals, err = client.ApprovalList(ctx, cfg, production.GenbuApprovalListRequest{
			Environment: env, Service: name, Status: q.Status, Type: "7", StartDate: q.StartDate, EndDate: q.EndDate, Page: q.Page, PageSize: q.PageSize,
		})
	case "approval", "approval-diff":
		result.Approval, err = client.ReadConfigApproval(ctx, cfg, env, name, q.ApprovalID, q.Operation == "approval-diff")
	default:
		return ServiceReadResult{}, errors.New("不支持的服务查询")
	}
	return result, err
}

// ExecuteServiceRead adapts only the three read actions. Editing, approval
// and release operations keep their own authorization and confirmation paths.
func ExecuteServiceRead(ctx context.Context, reader ServiceReader, action Action) (ActionResult, error, bool) {
	operation := taskServiceOperation(action.Kind)
	switch operation {
	case "pods", "pod-overview", "config":
	default:
		return ActionResult{}, nil, false
	}
	scope, err := serviceScopeForAction(action)
	if err != nil {
		return ActionResult{}, err, true
	}
	ns := strings.TrimSpace(textPayload(action, "namespace"))
	if operation == "config" && ns != "" && (len(ns) > 63 || !taskServiceNamespace.MatchString(ns)) {
		return ActionResult{}, errors.New("namespace 格式无效"), true
	}
	data, err := reader.ReadService(ctx, ServiceQuery{Operation: operation, Environment: scope.Environment, Namespace: ns, scope: &scope})
	if err != nil {
		return ActionResult{}, err, true
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	var result ActionResult
	switch operation {
	case "pods":
		result.Data = TaskServicePodsResult{ServiceID: data.ServiceID, GenbuServiceName: data.GenbuServiceName, Environment: scope.Environment, FetchedAt: stamp, Pods: data.Pods.Pods, Incomplete: data.Pods.Incomplete}
	case "pod-overview":
		result.Data = TaskServicePodOverviewResult{ServiceID: data.ServiceID, GenbuServiceName: data.GenbuServiceName, Environment: scope.Environment, FetchedAt: stamp, Overview: data.Overview}
	case "config":
		result.Data = TaskServiceConfigResult{ServiceID: data.ServiceID, GenbuServiceName: data.GenbuServiceName, Environment: scope.Environment, FetchedAt: stamp, Namespace: ns, Text: data.viewText}
	}
	return result, nil, true
}
