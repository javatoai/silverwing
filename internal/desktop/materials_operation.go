package desktop

import (
	"context"
	"fmt"

	"silverwing-go/internal/application"
	"silverwing-go/internal/editor"
)

// File mutations (including document.rename) own their own save leases in
// materials_file_jobs. This guard coordinates operations that can replace or
// remove an entire materials root.
type materialsOperation struct {
	plan       *markdownTaskRootMigrationPlan
	draft      *documentsGitDraftPlan
	watch      *materialsLiveRefreshBarrier
	files      *materialsFileJobBarrier
	migration  *markdownTaskRootMigrationLease
	draftLease *editor.AutosaveLease
}

func (s *app) materialsOperationBlocked(action application.Action) bool {
	if !s.materialsGitRunning() {
		return false
	}
	switch action.Kind {
	case "migration.apply", "migration.recover", "task.delete", "workspace.remove", "config.materials-root.save", "config.task-root.save":
		return true
	case "config.documents-git.bind", "config.documents-git.unbind":
		return materialsMutationNeedsWatchBarrier(action)
	}
	return false
}

// Called on the UI thread only after the operation has been admitted.
func (s *app) pauseOperationMaterials(action application.Action, plan *markdownTaskRootMigrationPlan) materialsOperation {
	return materialsOperation{
		plan:  plan,
		draft: s.documentsGitDraftPlan(action),
		watch: s.pauseMaterialsLiveRefresh(action),
		files: s.pauseMaterialsFileJobs(action),
	}
}

// File and terminal workers must have drained before recapturing the draft
// identities. Do not take the backend gate while waiting for autosaves.
func (m *materialsOperation) prepare(ctx context.Context, s *app, action application.Action) error {
	plan, err := s.settleMaterialsBeforeRootAction(ctx, action, m.files, m.plan)
	if err != nil {
		return err
	}
	if plan != nil {
		m.migration, err = s.prepareMarkdownTaskRootMigration(ctx, plan)
		if err != nil {
			return err
		}
	}
	if err = m.watch.wait(ctx); err != nil {
		return err
	}
	m.draftLease, err = m.draft.prepare(ctx)
	return err
}

func (m *materialsOperation) finishDraft(kind string, out foregroundResult) error {
	return m.draft.finish(m.draftLease, kind, out.result, out.err)
}

func (m *materialsOperation) finishMigration(out *foregroundResult) bool {
	committed, err := completeMarkdownTaskRootDispatch(m.migration, out.result, out.dispatched, out.snapshot.value, out.snapshot.err, out.err)
	if err != nil {
		if out.err == nil {
			out.err = err
		} else {
			out.err = fmt.Errorf("%w；%v", out.err, err)
		}
	}
	return committed
}

func (m *materialsOperation) resume(s *app) {
	s.resumeMaterialsFileJobs(m.files)
	s.resumeMaterialsLiveRefresh(m.watch)
}

// On shutdown there is no presentation state to restore. Settle only the
// thread-safe leases against the actual dispatch and snapshot evidence.
func (m *materialsOperation) abandon(kind string, out foregroundResult) {
	_ = m.finishDraft(kind, out)
	m.files.Abandon()
	abandonMarkdownTaskRootDispatch(m.migration, out.result, out.dispatched, out.snapshot.value, out.snapshot.err)
}
