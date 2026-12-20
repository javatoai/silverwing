package application

import (
	"context"
	"slices"
)

// TagJobRequest is the immutable input to the desktop queue and sw retry.
// A desktop batch reuses the exact delivery plan reviewed in the dialog.
type TagJobRequest struct {
	Kind, TaskID, OperationID string
	PreflightID               string
	Batch                     bool
	SelectionKeys             []string
	AllServices               bool
}

type TagJobSubmitter interface {
	SubmitTagJob(context.Context, TagJobScope, string, TagJobRequest) (TagJobSnapshot, error)
}

func TagJobRequestFromAction(action Action) TagJobRequest {
	keys := slices.Clone(historyOperationIDs(action.Payload["selectionKeys"]))
	if action.ServiceID != "" {
		keys = []string{action.ServiceID + ":" + action.ModuleID}
	}
	return TagJobRequest{Kind: action.Kind, TaskID: action.TaskID, OperationID: textPayload(action, "operationId"),
		PreflightID: textPayload(action, "preflightId"), Batch: boolPayload(action, "batch"), SelectionKeys: keys, AllServices: boolPayload(action, "allServices")}
}

func (a *App) StartTagJob(ctx context.Context, scope TagJobScope, action Action) (TagJobSnapshot, error) {
	return a.SubmitTagJob(ctx, scope, "", TagJobRequestFromAction(action))
}

func (a *App) AppendTagJob(ctx context.Context, scope TagJobScope, id string, action Action) (TagJobSnapshot, error) {
	return a.appendTagJob(ctx, scope, id, TagJobRequestFromAction(action))
}

func (a *App) SubmitTagJob(ctx context.Context, scope TagJobScope, appendID string, request TagJobRequest) (TagJobSnapshot, error) {
	if appendID != "" {
		return a.appendTagJob(ctx, scope, appendID, request)
	}
	return a.startTagJob(ctx, scope, request)
}

// Both entry points verify the complete opened snapshot before using its
// worktrees. The directory name alone is not a task incarnation.
func tagTaskMatchesScope(task tagTaskRunner, scope TagJobScope) bool {
	return configTagIdentity(task.Config()) == scope.ConfigIdentity && task.Manifest().CreatedAt == scope.TaskCreatedAt &&
		sameTagHistoryTaskPath(task.Directory(), scope.TaskPath)
}
