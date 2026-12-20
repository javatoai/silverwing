package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"silverwing-go/internal/delivery"
	"silverwing-go/internal/domain"
)

type CLITagTarget struct {
	SelectionKey string              `json:"selectionKey"`
	ServiceID    string              `json:"serviceId"`
	Service      string              `json:"service"`
	RepositoryID string              `json:"repositoryId"`
	ModuleID     string              `json:"moduleId"`
	Module       string              `json:"module"`
	SourceBranch string              `json:"sourceBranch"`
	TargetBranch string              `json:"targetBranch,omitempty"`
	Remote       string              `json:"remote"`
	Mode         domain.TagBuildMode `json:"mode"`
	Selectable   bool                `json:"selectable"`
	Error        string              `json:"error,omitempty"`
}

type CLITagPreflightItem struct {
	Target      CLITagTarget          `json:"target"`
	Preview     delivery.TagPreflight `json:"preview"`
	Error       string                `json:"error,omitempty"`
	OperationID string                `json:"operationId,omitempty"`
	Worktree    string                `json:"worktree,omitempty"`
	BlockedBy   string                `json:"blockedBy,omitempty"`
}

type CLITagPreflightResult struct {
	ID    string
	Items []CLITagPreflightItem
}

type CLITagJobResult struct {
	Task    string          `json:"task"`
	BatchID string          `json:"batchId"`
	Items   []CLITagJobItem `json:"items"`
}

type CLITagJobItem struct {
	OperationID  string      `json:"operationId"`
	SelectionKey string      `json:"selectionKey"`
	Phase        TagJobPhase `json:"phase"`
	Record       *TagRecord  `json:"record"`
	Error        string      `json:"error,omitempty"`
}

type CLITagHistoryQuery struct {
	Task, Batch, Operation string
}

func (a *App) cliTaskConfig(ctx context.Context) (domain.AppConfig, error) {
	pending, err := a.TaskRootMigrationPending(ctx)
	if err != nil {
		return domain.AppConfig{}, err
	}
	if pending != nil && *pending {
		return domain.AppConfig{}, errors.New("任务根目录迁移尚未结束，请先在桌面处理迁移")
	}
	config, err := a.Config.LoadForPreview(ctx)
	if err == nil && strings.TrimSpace(value(config.TaskRoot)) == "" {
		err = errors.New("请先在 Silverwing 中配置任务目录，或用 --conf-dir 指定已配置的主数据目录")
	}
	return config, err
}

// CLI Tag operations are local Git workflows. Never attach the desktop's
// platform client, even when the profile contains valid credentials.
func (a *App) gitTagService(config domain.AppConfig) *delivery.Service {
	service := delivery.NewServiceWithTasks(a.Paths, a.Config, a.Manifests, a.git(config), a.Runner, a.taskService(config))
	service.OnTagPushed = a.rememberTestTag
	return service
}

func (a *App) cliTagTask(ctx context.Context, taskID string) (*delivery.TagTask, TagJobScope, error) {
	config, err := a.cliTaskConfig(ctx)
	if err != nil {
		return nil, TagJobScope{}, err
	}
	entry, err := a.Manifests.LoadTask(value(config.TaskRoot), taskID)
	if err != nil {
		return nil, TagJobScope{}, err
	}
	task, err := a.gitTagService(config).OpenTagTask(taskID)
	if err != nil {
		return nil, TagJobScope{}, err
	}
	scope := TagJobScope{Home: a.Paths.Home, TaskRoot: value(config.TaskRoot), TaskID: taskID,
		TaskPath: entry.Path, TaskCreatedAt: entry.Manifest.CreatedAt, ConfigIdentity: configTagIdentity(config)}
	if !tagTaskMatchesScope(task, scope) {
		return nil, TagJobScope{}, errors.New("任务或配置已变化，请重试")
	}
	return task, scope, nil
}

func (a *App) cliTagTargets(task *delivery.TagTask) []CLITagTarget {
	manifest, config := task.Manifest(), task.Config()
	out := make([]CLITagTarget, 0, len(manifest.Services))
	for _, w := range manifest.Services {
		row := CLITagTarget{SelectionKey: w.SelectionKey(), ServiceID: w.GroupServiceID, Service: w.ServiceName,
			RepositoryID: w.RepositoryID, ModuleID: w.ModuleID, Module: w.ModuleName, SourceBranch: w.Branch,
			TargetBranch: value(w.TagTargetRef), Remote: w.PushRemote, Mode: w.TagMode}
		if target, err := domain.ResolveEffectiveTagTarget(config, manifest, row.SelectionKey); err == nil {
			row.Selectable, row.Remote, row.TargetBranch = true, target.Remote, value(target.TargetBranch)
		} else {
			row.Error = err.Error()
		}
		out = append(out, row)
	}
	return out
}

func (a *App) CLITagList(ctx context.Context, taskID string) ([]CLITagTarget, error) {
	task, _, err := a.cliTagTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return a.cliTagTargets(task), nil
}

// CLITagReceipt is the local Git push receipt. Deployment and live pipeline
// state require their own verification and are deliberately not projected.
type CLITagReceipt struct {
	OperationID string `json:"operationId"`
	Service     string `json:"service"`
	ModuleID    string `json:"moduleId"`
	Tag         string `json:"tag"`
	Branch      string `json:"sourceBranch"`
	CreatedAt   string `json:"createdAt"`
}

func (a *App) CLITagHistory(ctx context.Context, taskID string) ([]CLITagReceipt, error) {
	task, err := a.commandTask(ctx, TaskLocation{TaskID: taskID})
	if err != nil {
		return nil, err
	}
	history, err := a.gitTagService(task.config).History(ctx, task.Manifest.TaskDirectoryName)
	if err != nil {
		return nil, err
	}
	items := make([]CLITagReceipt, 0, len(history))
	for _, row := range history {
		op := row.Operation
		if op.State != domain.TagOperationSuccess || op.OperationID == "" || strings.TrimSpace(value(op.Tag)) == "" {
			continue
		}
		if _, err := deliveryTimeAtOrAfter(op.CreatedAt, task.Manifest.CreatedAt); err != nil {
			continue
		}
		items = append(items, CLITagReceipt{
			OperationID: op.OperationID, Service: op.ServiceName, ModuleID: op.ModuleID,
			Tag: value(op.Tag), Branch: op.SourceBranch, CreatedAt: op.CreatedAt,
		})
	}
	return items, ctx.Err()
}

func selectCLITagTargets(rows []CLITagTarget, selectors []string, all bool) ([]CLITagTarget, error) {
	if all == (len(selectors) > 0) {
		return nil, errors.New("请指定 --service 或 --all-services，二者只能选一种")
	}
	selected := []CLITagTarget{}
	seen := map[string]bool{}
	for _, selector := range selectors {
		service, module, hasModule := strings.Cut(strings.TrimSpace(selector), ":")
		matches := []CLITagTarget{}
		serviceID := ""
		for _, row := range rows {
			if service == "" || service != row.ServiceID && service != row.Service && service != row.RepositoryID {
				continue
			}
			if hasModule && (module == "" || module != row.ModuleID && module != row.Module) {
				continue
			}
			if serviceID != "" && serviceID != row.ServiceID || hasModule && len(matches) > 0 {
				return nil, fmt.Errorf("服务选择 %q 不唯一，请使用 list 返回的 selectionKey", selector)
			}
			serviceID = row.ServiceID
			if row.Selectable {
				matches = append(matches, row)
			} else if hasModule {
				return nil, fmt.Errorf("%s：%s", selector, row.Error)
			}
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("没有匹配且可构建的服务模块：%s", selector)
		}
		for _, row := range matches {
			if !seen[row.SelectionKey] {
				selected = append(selected, row)
				seen[row.SelectionKey] = true
			}
		}
	}
	if all {
		for _, row := range rows {
			if row.Selectable {
				selected = append(selected, row)
			}
		}
	}
	if len(selected) == 0 {
		return nil, errors.New("当前任务没有可构建的服务模块")
	}
	return selected, nil
}

type TagBatchRequest struct {
	Task, Preflight string
	Services        []string
	AllServices     bool
}

func (a *App) resolveTagBatch(ctx context.Context, req TagBatchRequest) (*delivery.TagTask, []CLITagTarget, error) {
	task, _, err := a.cliTagTask(ctx, req.Task)
	if err != nil {
		return nil, nil, err
	}
	rows, err := selectCLITagTargets(a.cliTagTargets(task), req.Services, req.AllServices)
	return task, rows, err
}

func (a *App) PrepareTagBatch(ctx context.Context, req TagBatchRequest) (CLITagPreflightResult, error) {
	task, rows, err := a.resolveTagBatch(ctx, req)
	if err != nil {
		return CLITagPreflightResult{}, err
	}
	plan, err := task.PrepareBatch(ctx, req.Preflight, cliTagKeys(rows), req.AllServices)
	out := CLITagPreflightResult{ID: plan.ID, Items: make([]CLITagPreflightItem, 0, len(plan.Items))}
	for i, item := range plan.Items {
		out.Items = append(out.Items, CLITagPreflightItem{Target: rows[i], Preview: item.Preview, Error: item.Error,
			OperationID: item.OperationID, Worktree: item.Worktree, BlockedBy: item.BlockedBy})
	}
	return out, err
}

func (a *App) BuildTagBatch(ctx context.Context, req TagBatchRequest) (CLITagJobResult, error) {
	task, rows, err := a.resolveTagBatch(ctx, req)
	if err != nil {
		return CLITagJobResult{}, err
	}
	reports, err := task.ApplyBatch(ctx, req.Preflight, cliTagKeys(rows), req.AllServices)
	out := CLITagJobResult{Task: req.Task}
	if len(reports) > 0 {
		out.BatchID = req.Preflight
	}
	for _, report := range reports {
		op := report.Operation
		record := tagRecord(req.Task, report)
		item := CLITagJobItem{OperationID: op.OperationID, SelectionKey: op.GroupServiceID + ":" + op.ModuleID, Record: &record}
		switch {
		case op.State == domain.TagOperationSuccess:
			item.Phase = TagJobPhaseCompleted
		case op.BlockedBy != "":
			item.Phase = TagJobPhaseBlocked
		default:
			item.Phase, item.Error = TagJobPhaseFailed, value(op.Message)
		}
		out.Items = append(out.Items, item)
	}
	return out, err
}

func cliTagKeys(rows []CLITagTarget) []string {
	keys := make([]string, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, row.SelectionKey)
	}
	return keys
}

func (a *App) CLITagRetry(ctx context.Context, taskID, operationID string) (CLITagJobResult, error) {
	taskID, records, err := a.findCLITagHistory(ctx, CLITagHistoryQuery{Task: taskID, Operation: operationID})
	if err != nil {
		return CLITagJobResult{}, err
	}
	if records[0].Operation.State == domain.TagOperationSuccess {
		return CLITagJobResult{}, errors.New("此 Git Tag 操作已完成。如需创建新 Tag，请重新预检")
	}
	_, scope, err := a.cliTagTask(ctx, taskID)
	if err != nil {
		return CLITagJobResult{}, err
	}
	result, err := a.runCLITagJob(ctx, scope, TagJobRequest{Kind: "tag.retry", TaskID: taskID, OperationID: operationID})
	result.BatchID = value(records[0].Operation.BatchID)
	return result, err
}

func (a *App) runCLITagJob(ctx context.Context, scope TagJobScope, request TagJobRequest) (CLITagJobResult, error) {
	snapshot, err := a.SubmitTagJob(ctx, scope, "", request)
	if err != nil {
		return CLITagJobResult{}, err
	}
	accept := func(current TagJobSnapshot) { snapshot = current }
	err = a.WatchTagJob(ctx, scope, snapshot.ID, snapshot.Sequence, accept)
	if ctx.Err() != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		err = errors.Join(err, a.CancelTagJob(cleanup, scope, snapshot.ID),
			a.WatchTagJob(cleanup, scope, snapshot.ID, snapshot.Sequence, accept))
	}
	if snapshot.Error != "" {
		err = errors.Join(err, errors.New(snapshot.Error))
	}
	items := make([]CLITagJobItem, 0, len(snapshot.Items))
	for _, item := range snapshot.Items {
		items = append(items, CLITagJobItem{OperationID: item.OperationID, SelectionKey: item.SelectionKey,
			Phase: item.Phase, Record: item.Record, Error: item.Error})
	}
	return CLITagJobResult{Task: scope.TaskID, BatchID: snapshot.BatchID, Items: items}, err
}

func (a *App) findCLITagHistory(ctx context.Context, query CLITagHistoryQuery) (string, []delivery.TagOperationReport, error) {
	if (query.Batch == "") == (query.Operation == "") {
		return "", nil, errors.New("请指定一个 --batch 或 --operation")
	}
	config, err := a.cliTaskConfig(ctx)
	if err != nil {
		return "", nil, err
	}
	folders := []string{query.Task}
	if query.Task == "" {
		tasks, err := a.Manifests.List(value(config.TaskRoot))
		if err != nil {
			return "", nil, err
		}
		folders = folders[:0]
		for _, entry := range tasks {
			folders = append(folders, entry.Manifest.TaskDirectoryName)
		}
	}
	service := a.gitTagService(config)
	var found string
	var matches []delivery.TagOperationReport
	for _, folder := range folders {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		if _, err := a.Manifests.LoadTask(value(config.TaskRoot), folder); err != nil {
			return "", nil, err
		}
		records, err := service.History(ctx, folder)
		if err != nil {
			return "", nil, err
		}
		for _, record := range records {
			op := record.Operation
			if query.Batch != "" && value(op.BatchID) == query.Batch || query.Operation != "" && op.OperationID == query.Operation {
				if found != "" && found != folder {
					return "", nil, errors.New("历史 ID 匹配多个任务，请指定 --task")
				}
				found = folder
				matches = append(matches, record)
			}
		}
	}
	if len(matches) == 0 {
		return "", nil, errors.New("找不到对应 Tag 批次或操作，请检查 ID 和任务目录")
	}
	return found, matches, nil
}

func (a *App) CLITagStatus(ctx context.Context, query CLITagHistoryQuery) ([]delivery.TagObservation, error) {
	folder, records, err := a.findCLITagHistory(ctx, query)
	if err != nil {
		return nil, err
	}
	task, _, err := a.cliTagTask(ctx, folder)
	if err != nil {
		return nil, err
	}
	out := make([]delivery.TagObservation, 0, len(records))
	var queryErr error
	for _, row := range records {
		observation, err := task.ObserveGit(ctx, row.Operation.OperationID)
		if err != nil {
			queryErr = errors.Join(queryErr, err)
			row.Operation.BuildStatus = domain.BuildStatus{}
			observation = delivery.TagObservation{TagOperationReport: delivery.DescribeTagOperation(row.Operation, folder), Git: delivery.TagPushStatus{State: "UNKNOWN", Error: err.Error()}}
		}
		out = append(out, observation)
	}
	return out, errors.Join(queryErr, ctx.Err())
}

func deliveryTimeAtOrAfter(raw, boundary string) (time.Time, error) {
	at, err := domain.ParseSilverWingTime(raw)
	if err != nil {
		return time.Time{}, err
	}
	since, err := domain.ParseSilverWingTime(boundary)
	if err != nil {
		return time.Time{}, err
	}
	if at.Before(since) {
		return time.Time{}, errors.New("记录时间早于归属范围")
	}
	return at, nil
}
