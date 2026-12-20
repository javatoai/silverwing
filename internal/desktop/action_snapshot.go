package desktop

import (
	"context"
	"fmt"
	"time"

	"silverwing-go/internal/application"
)

type actionSnapshot struct {
	value application.Snapshot
	err   error
}

func reloadsSnapshot(kind string) bool {
	return application.DescribeAction(kind).ReloadSnapshot
}

// Called only after dispatch, while holding the backend gate. A cancellation
// can arrive after a durable write. Reconcile those actions with a bounded
// read even when the caller's context is no longer usable.
func readActionSnapshot(ctx context.Context, reader snapshotReader, kind string, operationErr error, migrating bool) actionSnapshot {
	descriptor := application.DescribeAction(kind)
	if !migrating && !descriptor.RefreshOnError && !(operationErr == nil && descriptor.ReloadSnapshot) {
		return actionSnapshot{}
	}
	if (operationErr != nil && (settingsExtensionSourceSaveAction(kind) || migrating)) ||
		(kind == "task.delete" && ctx.Err() != nil) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
	}
	snapshot, err := reader.Snapshot(ctx)
	return actionSnapshot{value: snapshot, err: err}
}

// Some failed operations still persist changes, such as a failed tool launch
// or a completed task removal followed by a backup cleanup error.
func (s *app) reconcileFailedActionSnapshot(action application.Action, out *foregroundResult, migrationCommitted bool) bool {
	snapshot := out.snapshot
	valid := snapshot.err == nil && snapshot.value.ConfigJSON != ""
	if settingsExtensionSourceSaveAction(action.Kind) {
		if valid {
			s.applySnapshot(snapshot.value)
			s.reconcileSettingsExtensionSourceSave(action, snapshot.value, out.err)
		} else {
			s.settingsExtensionSourceRecoveryFailure(action, out.err, snapshot.err)
		}
		return true
	}
	if valid && (migrationCommitted || application.DescribeAction(action.Kind).RefreshOnError) {
		s.applySnapshot(snapshot.value)
	}
	if action.Kind == "task.delete" && snapshot.err != nil {
		out.err = fmt.Errorf("%w；刷新任务列表失败：%v", out.err, snapshot.err)
	}
	return false
}

func (s *app) reconcileActionSnapshot(action application.Action, result application.ActionResult, snapshot actionSnapshot) {
	if snapshot.err != nil {
		s.lastError = "操作已完成，但刷新数据失败：" + snapshot.err.Error()
		return
	}
	if !reloadsSnapshot(action.Kind) {
		return
	}
	s.applySnapshot(snapshot.value)
	if action.Kind == "service.add-repositories" {
		batch := s.workspaceUnit.state.repositoryBatchResult
		if batch.ExistingService != "" && len(batch.Skipped) == 1 && len(batch.Added) == 0 {
			s.workspaceUnit.state.repositoryBatchResultOpen = false
			s.openServiceEditor(batch.ExistingService, "basic")
		}
	}
	if action.Kind == "workspace.merge-batch" {
		s.reconcileWorkspaceMergeBatchAfterSnapshot()
	}
	s.afterSettingsCLIPathSave(action)
	s.applyTaskSnapshotSelection(action, result)
	s.applyTaskLifecycleSnapshotSelection(action, result)
	if refreshesWorkspaceHealth(action.Kind) || taskAppendRefreshesWorkspaceHealth(action.Kind) {
		s.requestWorkspaceGitStatus(true)
	}
}
