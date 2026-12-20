package desktop

import (
	"testing"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func TestCompletedTaskArchiveOnlyOffersCompletedTasksAndShowsPendingReview(t *testing.T) {
	s := taskNavigationFixture()
	s.backend = requirementBatchTestBackend{}
	item := &s.taskUnit.state.tasks[0]
	item.path, item.status = t.TempDir(), "已完成"
	owner := worktreeOwner(*item)
	s.workspaceUnit.state.worktreeNotices = &worktreeNotices{profile: s.snapshot.ProfileID}
	s.applyWorktreeNotices(s.workspaceUnit.state.worktreeNotices, map[application.WorktreeOwner][]application.WorktreeRequest{
		owner: {{ID: "request-1", BatchID: "batch", ServiceID: "billing", ModuleID: "api"}},
	})
	tester := taskNavigationTester(s, 280, 500)
	if err := tester.Click("批量归档已结束任务"); err != nil {
		t.Fatal(err)
	}
	index := s.taskIndexBrowsingFor(false)
	dialog := index.completedArchive
	captureDesktopTestFrame(t, tester, "task-archive-preview-narrow")
	if dialog == nil || len(dialog.rows) != 1 || dialog.rows[0].scope.taskID != item.id {
		t.Fatalf("unexpected archive items: %+v", dialog)
	}
	if tester.Checked("选择归档 "+item.title) || !tester.HasText("1 项 Worktree 申请待审核") {
		t.Fatal("archiving must be opt-in and show a pending application")
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	if index.completedArchive != nil {
		t.Fatal("closed dialog retained its selection")
	}
}

func TestCompletedTaskArchiveRechecksStatusBeforeDispatch(t *testing.T) {
	s := taskNavigationFixture()
	s.backend = requirementBatchTestBackend{}
	item := &s.taskUnit.state.tasks[0]
	item.path, item.status = t.TempDir(), "已完成"
	tester := taskNavigationTester(s, 320, 500)
	if err := tester.Click("批量归档已结束任务"); err != nil {
		t.Fatal(err)
	}
	dialog := s.taskIndexBrowsingFor(false).completedArchive
	if dialog == nil || len(dialog.rows) != 1 {
		t.Fatal("missing archive preview")
	}
	row := dialog.rows[0]
	row.checked.Set(true)
	item.status = "进行中"
	tester.Frame()
	if err := tester.Click("归档所选（1）"); err != nil {
		t.Fatal(err)
	}
	if dialog.running.Peek() || row.result.Peek() != "已跳过，任务状态已变化" || item.archived {
		t.Fatalf("stale task was not skipped: %q", row.result.Peek())
	}
}

func TestTaskDefaultBranchSuggestionDoesNotGuessBetweenModules(t *testing.T) {
	workspace := application.Workspace{Strategy: string(domain.WorkspaceStandardWorktree), State: string(domain.WorkspaceReady), Branch: "feature/reuse"}
	item := task{workspaces: []application.Workspace{workspace, {
		Strategy: string(domain.WorkspaceIndependentClone), State: string(domain.WorkspaceReady), Branch: "main",
	}}}
	if got := suggestedTaskDefaultBranch(item); got != workspace.Branch {
		t.Fatalf("unexpected suggestion %q", got)
	}
	workspace.Branch = "feature/second"
	item.workspaces = append(item.workspaces, workspace)
	if got := suggestedTaskDefaultBranch(item); got != "" {
		t.Fatalf("conflicting workspace branches supplied a default %q", got)
	}
}
