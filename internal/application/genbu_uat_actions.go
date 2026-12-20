package application

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"strings"

	"silverwing-go/internal/delivery"
	"silverwing-go/internal/domain"
)

type CLIUATOperationRequest = UATOperationRequest
type CLIUATOperationResult = UATOperationResult

// The caller explicitly chooses preview or submit. A missing preflight on
// submit must never turn an attempted write into a successful preview.
type UATOperator interface {
	PreviewUAT(context.Context, UATOperationRequest) (UATOperationResult, error)
	SubmitUAT(context.Context, UATOperationRequest) (UATOperationResult, error)
}

type UATOperationRequest struct {
	TaskID                          string
	scope                           *genbuConfigPreviewScope
	history                         *uatHistorySelection
	Action, Service, Tag, Preflight string
}

type UATOperationResult struct {
	Action       string `json:"action"`
	Status       string `json:"status"`
	Service      string `json:"service"`
	GenbuService string `json:"genbuService"`
	Environment  string `json:"environment"`
	GroupID      int    `json:"groupId"`
	Group        string `json:"group"`
	Namespace    string `json:"namespace"`
	Tag          string `json:"tag,omitempty"`
	PodCount     int    `json:"podCount"`
	Preflight    string `json:"preflight,omitempty"`
	EnableStatus string `json:"enableStatus,omitempty"`
}

type uatServiceTarget struct {
	ServiceID, Service, GenbuService, RepositoryID, QueryIdentity  string
	TaskPath, TaskCreatedAt, HistoryID, HistoryCreatedAt, ModuleID string
	BatchIdentity                                                  string `json:"batchIdentity,omitempty"`
}

type uatServiceResolver func(context.Context) (domain.AppConfig, uatServiceTarget, error)

func (a *App) PreviewUAT(ctx context.Context, request UATOperationRequest) (UATOperationResult, error) {
	return a.executeUAT(ctx, request, false)
}

func (a *App) SubmitUAT(ctx context.Context, request UATOperationRequest) (UATOperationResult, error) {
	return a.executeUAT(ctx, request, true)
}

func (a *App) executeUAT(ctx context.Context, request UATOperationRequest, submit bool) (UATOperationResult, error) {
	if err := ctx.Err(); err != nil {
		return UATOperationResult{}, err
	}
	client, err := a.genbuClient(ctx)
	if err != nil {
		return UATOperationResult{}, err
	}
	resolve := func(ctx context.Context) (domain.AppConfig, uatServiceTarget, error) {
		if request.history != nil {
			return a.uatTagHistoryTarget(ctx, *request.history, request.Tag)
		}
		cfg, service, err := a.resolveServiceQuery(ctx, ServiceQuery{Selector: request.Service, scope: request.scope})
		if err != nil {
			return cfg, uatServiceTarget{}, err
		}
		cfg, target, err := uatConfiguredTarget(cfg, service)
		if request.scope != nil {
			target.TaskPath, target.TaskCreatedAt = request.scope.Context.TaskPath, request.scope.Context.TaskCreatedAt
		} else if request.TaskID != "" && err == nil {
			t, taskErr := a.loadCommandTask(ctx, TaskLocation{TaskID: request.TaskID})
			if taskErr != nil {
				return cfg, target, taskErr
			}
			if request.Action != "release" || t.Manifest.LifecycleStatus == domain.TaskArchived ||
				!sameTaskContextPath(value(cfg.TaskRoot), value(t.config.TaskRoot)) || TaskServiceQueryIdentity(t.config) != target.QueryIdentity {
				return cfg, target, errors.New("任务或服务配置已变化，不能执行 UAT 发布")
			}
			for _, w := range t.Manifest.Services {
				if w.GroupServiceID == target.ServiceID && w.RepositoryID == target.RepositoryID {
					target.TaskPath, target.TaskCreatedAt = t.Path, t.Manifest.CreatedAt
					return cfg, target, nil
				}
			}
			return cfg, target, errors.New("此服务不属于指定的任务")
		}
		return cfg, target, err
	}
	return a.runUATPodOperation(ctx, request, submit, resolve, client)
}

type uatHistorySelection struct {
	owner                                     TagHistoryScope
	serviceID, moduleID, operationID, groupID string
}

type UATService interface {
	RemoteTagReader
	UATOperator
}

// ExecuteUATAction translates the desktop boundary once for native and
// legacy hosts. A malformed or retired desktop scope cannot become a selector.
func ExecuteUATAction(ctx context.Context, service UATService, action Action) (ActionResult, error, bool) {
	switch action.Kind {
	case "task.services.uat-tags", "task.services.uat-preview", "task.services.uat-submit",
		"service.runtime.uat-tags", "service.runtime.uat-preview", "service.runtime.uat-submit",
		"tag.history.uat-preview", "tag.history.uat-submit":
	default:
		return ActionResult{}, nil, false
	}
	if raw, ok := action.Payload["environment"]; ok {
		if env, ok := raw.(string); !ok || !strings.EqualFold(env, "uat") {
			return ActionResult{}, errors.New("此操作仅支持 UAT"), true
		}
	}
	request := UATOperationRequest{Action: textPayload(action, "operation"), Tag: textPayload(action, "tag"), Preflight: textPayload(action, "preflight")}
	if strings.HasPrefix(action.Kind, "tag.history.") {
		if request.Action != "release" {
			return ActionResult{}, errors.New("Tag 历史仅支持发布到 UAT"), true
		}
		request.history = &uatHistorySelection{owner: tagHistoryScopeFromAction(action), serviceID: action.ServiceID, moduleID: action.ModuleID, operationID: textPayload(action, "operationId")}
	} else {
		action.Payload = maps.Clone(action.Payload)
		if action.Payload == nil {
			action.Payload = make(map[string]any)
		}
		action.Payload["environment"] = "uat"
		scope, err := serviceScopeForAction(action)
		if err != nil {
			return ActionResult{}, err, true
		}
		if scope.Context.Archived {
			return ActionResult{}, errors.New("已归档的任务不能执行 UAT 操作"), true
		}
		request.scope = &scope
	}
	if taskServiceOperation(action.Kind) == "uat-tags" {
		page, err := numberPayload(action, "page")
		if err != nil {
			return ActionResult{}, err, true
		}
		result, err := service.ReadRemoteTag(ctx, RemoteTagRequest{Command: "remote-list", scope: request.scope, Page: page, Keyword: textPayload(action, "keyword")})
		if err != nil {
			return ActionResult{}, err, true
		}
		if result.Page == nil {
			return ActionResult{}, errors.New("缺少远端 Tag 列表"), true
		}
		return ActionResult{Data: *result.Page}, nil, true
	}
	var result UATOperationResult
	var err error
	if strings.HasSuffix(action.Kind, ".uat-submit") {
		result, err = service.SubmitUAT(ctx, request)
	} else {
		result, err = service.PreviewUAT(ctx, request)
	}
	if result.Status == "" {
		return ActionResult{}, err, true
	}
	return ActionResult{Data: result}, err, true
}

func uatConfiguredTarget(cfg domain.AppConfig, service domain.ServiceConfig) (domain.AppConfig, uatServiceTarget, error) {
	if err := validateConfiguredGenbuService(service); err != nil {
		return cfg, uatServiceTarget{}, err
	}
	return cfg, uatServiceTarget{ServiceID: service.ID, Service: service.DisplayName, GenbuService: service.GenbuServiceName,
		RepositoryID: service.RepositoryID, QueryIdentity: TaskServiceQueryIdentity(cfg)}, nil
}

func (a *App) uatTagHistoryTarget(ctx context.Context, selection uatHistorySelection, tag string) (domain.AppConfig, uatServiceTarget, error) {
	cfg, err := a.Config.LoadForPreview(ctx)
	if err != nil {
		return cfg, uatServiceTarget{}, err
	}
	task, err := a.loadTagHistoryTask(cfg, selection.owner, true)
	if err != nil {
		return cfg, uatServiceTarget{}, err
	}

	if task.LifecycleStatus == domain.TaskArchived {
		return cfg, uatServiceTarget{}, errors.New("已归档的任务不能执行 UAT 操作")
	}
	path := filepath.Join(*cfg.TaskRoot, task.TaskDirectoryName)
	op, err := delivery.ReadTagHistoryOperation(path, selection.operationID)
	if err != nil {
		return cfg, uatServiceTarget{}, err
	}
	if selection.groupID != "" && uatTagBatchGroupID(op) != selection.groupID {
		return cfg, uatServiceTarget{}, errors.New("Tag 记录已移出当前批次，请刷新 Tag 历史")
	}
	if selection.serviceID == "" || selection.moduleID == "" || selection.serviceID != op.GroupServiceID || selection.moduleID != op.ModuleID || tag != value(op.Tag) ||
		!domain.TagGenbuProbeEligible(op.State, tag) {
		return cfg, uatServiceTarget{}, errors.New("当前 Tag 记录身份不匹配或尚未构建成功，请刷新 Tag 历史")
	}
	service, err := cfg.Service(op.GroupServiceID)
	if err != nil {
		return cfg, uatServiceTarget{}, err
	}
	switch op.GenbuStatus.ForProbeService(service.GenbuServiceName).BuildEvidence() {
	case domain.GenbuSuccess:
	case domain.GenbuUnknown:
		return cfg, uatServiceTarget{}, errors.New("构建状态待核实，请刷新 Tag 历史")
	default:
		return cfg, uatServiceTarget{}, errors.New("当前 Tag 尚未构建成功，请刷新 Tag 历史")
	}
	if op.RepositoryID != service.RepositoryID {
		return cfg, uatServiceTarget{}, errors.New("Tag 记录的仓库已变化，请刷新 Tag 历史")
	}
	for _, ws := range task.Services {
		if ws.GroupServiceID == service.ID && ws.ModuleID == op.ModuleID && ws.RepositoryID == op.RepositoryID {
			cfg, target, err := uatConfiguredTarget(cfg, service)
			target.TaskPath, target.TaskCreatedAt = path, task.CreatedAt
			target.HistoryID, target.HistoryCreatedAt, target.ModuleID = op.OperationID, op.CreatedAt, op.ModuleID
			return cfg, target, err
		}
	}
	return cfg, uatServiceTarget{}, errors.New("Tag 记录的服务模块已从任务移除，请刷新 Tag 历史")
}
