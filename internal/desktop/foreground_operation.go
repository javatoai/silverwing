package desktop

import (
	"context"
	"errors"
	"sync"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"
	"silverwing-go/internal/workspace"
)

type foregroundOperation struct {
	action            application.Action
	backend           application.Backend
	target            *taskMenuRequest
	materials         materialsOperation
	terminals         *taskTerminalDelete
	migrationProgress func(workspace.TaskRootMigrationProgress)
	creationProgress  func(workspace.TaskCreationProgress)
	scheduleCodex     func(application.TaskCodexFirstMessageJob)
	complete          func(application.ActionResult, error, error)
}

type foregroundResult struct {
	result     application.ActionResult
	err        error
	dispatched bool
	snapshot   actionSnapshot
}

func (s *app) foregroundGroup() *asyncjob.Group {
	if s.foregroundJobs == nil {
		s.foregroundJobs = &asyncjob.Group{}
	}
	return s.foregroundJobs
}

func (s *app) drainForegroundOperations() error {
	jobs := s.foregroundGroup()
	jobs.Close()
	return runFeatureCleanup(featureCleanupStep{"退出前任务操作未完成", 15 * time.Second, jobs.Wait})
}

func (s *app) startForegroundOperation(action application.Action, target *taskMenuRequest, complete func(application.ActionResult, error, error)) error {
	plan, err := s.captureMarkdownTaskRootMigration(action)
	if err != nil {
		return err
	}
	jobs := s.foregroundGroup()
	lease, err := jobs.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return err
	}
	ctx := lease.Context()
	op := &foregroundOperation{
		action: action, backend: s.backend, target: target, complete: complete,
		materials: s.pauseOperationMaterials(action, plan),
	}
	s.cancelOperation = lease.Cancel
	s.busy = true
	s.operation = actionLabel(action.Kind)
	s.operationKind = action.Kind
	s.operationCancelling = false
	s.lastError = ""
	s.lastMessage = ""

	if action.Kind == "task.delete" {
		op.terminals = s.prepareTaskTerminalDelete(action.TaskID)
	}
	progress, finishProgress := s.taskRootMigrationProgressUpdates(ctx, action)
	op.migrationProgress = progress
	op.creationProgress = s.taskCreationProgressUpdates(ctx, action)
	if action.Kind == "task.create" {
		op.scheduleCodex = s.taskCodexFirstMessageScheduler()
	}
	window := s.win
	if action.Kind == "service.add-repositories" && window != nil {
		ctx = application.WithRepositoryProgress(ctx, func(message string) {
			if !window.IsDestroyed() {
				s.postDesktop(window, func() {
					if ctx.Err() == nil && s.operationKind == action.Kind && !s.operationCancelling {
						s.operation = message
					}
				})
			}
		})
	}
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		defer finishProgress()
		out := s.runForegroundOperation(ctx, op)
		if window == nil || window.IsDestroyed() {
			op.materials.abandon(action.Kind, out)
			return
		}
		// The window may stop pumping posts between dispatch and delivery.
		// A queued callback and shutdown must never settle the same lease twice.
		deliverForegroundResult(jobs, window.Update, func() {
			if window.IsDestroyed() || s.win != window {
				op.materials.abandon(action.Kind, out)
				return
			}
			s.finishForegroundOperation(op, out)
		}, func() { op.materials.abandon(action.Kind, out) })
	}()
	return nil
}

func deliverForegroundResult(jobs *asyncjob.Group, update func(func()), apply, abandon func()) {
	var once sync.Once
	done := make(chan struct{})
	if !jobs.Post(func(f func()) bool { update(f); return true }, func() {
		once.Do(func() { defer close(done); apply() })
	}) {
		abandon()
		return
	}
	select {
	case <-done:
	case <-jobs.Closing():
		once.Do(abandon)
	}
}

// Worker order is intentional: autosaves need access to the backend, so the
// exclusive gate is acquired only after file and terminal cleanup.
func (s *app) runForegroundOperation(ctx context.Context, op *foregroundOperation) foregroundResult {
	if err := op.materials.files.wait(ctx); err != nil {
		return foregroundResult{err: err}
	}
	if err := op.terminals.wait(ctx); err != nil {
		return foregroundResult{err: err}
	}
	if err := op.materials.prepare(ctx, s, op.action); err != nil {
		return foregroundResult{err: err}
	}
	if err := s.acquireBackend(ctx); err != nil {
		return foregroundResult{err: err}
	}
	defer s.releaseBackend()
	if err := op.target.validate(ctx); err != nil {
		return foregroundResult{err: err}
	}
	if err := ctx.Err(); err != nil {
		return foregroundResult{err: err}
	}

	out := foregroundResult{dispatched: true}
	if typed, ok := op.backend.(application.TaskRootMigrationDispatcher); ok && op.action.Kind == "migration.apply" {
		out.result, out.err = typed.DispatchTaskRootMigration(ctx, op.action, op.migrationProgress)
	} else {
		out.result, out.err = executeTaskOperation(ctx, op.backend, op.action, op.creationProgress, op.scheduleCodex)
	}
	out.snapshot = readActionSnapshot(ctx, op.backend, op.action.Kind, out.err, op.materials.migration != nil)
	return out
}

// UI settlement is also the boundary observed by archive batch deletion.
// Its next operation must see released barriers and the reconciled snapshot.
func (s *app) finishForegroundOperation(op *foregroundOperation, out foregroundResult) {
	action := op.action
	draftErr := op.materials.finishDraft(action.Kind, out)
	defer func() {
		op.materials.resume(s)
		joined := errors.Join(out.err, out.snapshot.err)
		s.finishTaskRootChangeAction(action, out.result, joined)
		s.finishMeegleProjectPickerSave(action, out.result, out.err, out.snapshot.err)
		s.finishSettingsAutosaveAction(action, out.result, joined)
		if op.complete != nil {
			op.complete(out.result, out.err, out.snapshot.err)
		}
		if draftErr != nil {
			s.lastError = "仓库已切换，原仓库草稿状态需要检查：" + draftErr.Error()
		}
		if s.win != nil && !s.win.IsDestroyed() {
			s.refreshDesktop()
		}
	}()
	s.busy = false
	op.terminals.release()
	s.operation, s.operationKind = "", ""
	s.operationCancelling = false
	s.cancelOperation = nil
	if !s.acceptTaskMenuResult(op.target, action, out) {
		return
	}
	if s.finishSettingsLogsAction(action, out.result, out.err) {
		return
	}
	if settingsExtensionRead(action) && !s.settingsExtensionActionRelevant(action) {
		return
	}
	committed := op.materials.finishMigration(&out)
	if out.err != nil {
		if !s.reconcileFailedActionSnapshot(action, &out, committed) {
			s.presentForegroundFailure(action, out.result, out.err)
		}
		return
	}
	s.presentForegroundSuccess(action, out.result)
	s.reconcileActionSnapshot(action, out.result, out.snapshot)
}
