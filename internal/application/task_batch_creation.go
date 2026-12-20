package application

import (
	"context"
	"errors"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

type TaskBatchCreator interface {
	CreateTaskBatch(context.Context, TaskBatchCreateRequest, func(TaskBatchCreateProgress)) ([]TaskBatchRowResult, error)
}

type TaskBatchRow = workspace.RequirementTaskBatchRow

type TaskBatchCreateRequest struct {
	Rows []TaskBatchRow
	// Pass the task root shown when the selection opened. An empty value uses
	// the current root at submission.
	ExpectedTaskRoot            string
	ExpectedRequirementIdentity string
	ScheduleCodexFirstMessage   func(TaskCodexFirstMessageJob)
}

type TaskBatchRowResult struct {
	Index  int
	Row    TaskBatchRow
	Result OperationResult[domain.TaskManifest]
	Err    error
}

type TaskBatchCreateProgress struct {
	Index    int
	Total    int
	Creation *workspace.TaskCreationProgress
	Result   *TaskBatchRowResult
}

var _ TaskBatchCreator = (*App)(nil)

// CreateTaskBatch validates the submission before making changes, then creates
// one task at a time. The result keeps earlier completions when the context or
// the configured task root changes between rows. Indices are zero-based.
func (a *App) CreateTaskBatch(ctx context.Context, request TaskBatchCreateRequest, progress func(TaskBatchCreateProgress)) ([]TaskBatchRowResult, error) {
	if err := operationContextError(ctx); err != nil {
		return nil, err
	}
	if len(request.Rows) == 0 {
		return nil, errors.New("请至少选择一条需求")
	}
	config, err := a.Config.Load()
	if err != nil {
		return nil, err
	}
	configuredRoot := func() (string, error) {
		current, err := a.Config.Load()
		return value(current.TaskRoot), err
	}
	rows, err := a.taskService(config).PrepareRequirementTaskBatch(ctx, config, request.ExpectedTaskRoot, request.Rows, configuredRoot)
	if err != nil {
		return nil, err
	}
	results := make([]TaskBatchRowResult, 0, len(rows))
	for index, row := range rows {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		result := TaskBatchRowResult{Index: index, Row: TaskBatchRow{
			FolderName: row.Request.FolderName, RequirementLink: row.Request.RequirementLink, FeatureBranch: row.Request.FeatureBranch,
		}, Err: row.Err}
		if result.Err == nil {
			if err := a.validateTaskBatchRequirementIdentity(ctx, request.ExpectedRequirementIdentity); err != nil {
				return results, err
			}
			var forward func(workspace.TaskCreationProgress)
			if progress != nil {
				forward = func(event workspace.TaskCreationProgress) {
					progress(TaskBatchCreateProgress{Index: index, Total: len(rows), Creation: &event})
				}
			}
			result.Result, result.Err = a.CreateTask(ctx, TaskCreateRequest{
				CreateTaskRequest: row.Request, ScheduleCodexFirstMessage: request.ScheduleCodexFirstMessage,
			}, forward)
		}
		results = append(results, result)
		rowErr := result.Err
		if progress != nil {
			progress(TaskBatchCreateProgress{Index: index, Total: len(rows), Result: &result})
		}
		if errors.Is(rowErr, workspace.ErrRequirementTaskBatchRootChanged) {
			return results, rowErr
		}
	}
	return results, ctx.Err()
}

func (a *App) validateTaskBatchRequirementIdentity(ctx context.Context, expected string) error {
	if expected == "" {
		return nil
	}
	current, err := a.RequirementIdentity(ctx)
	if err != nil {
		return err
	}
	if current.State != RequirementIdentityAuthenticated || current.Identity != expected {
		return &RequirementIdentityChangedError{Snapshot: current}
	}
	return nil
}
