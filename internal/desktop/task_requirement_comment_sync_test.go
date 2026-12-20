package desktop

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

type taskRequirementCommentSyncTestBackend struct {
	application.Backend
	status          application.TaskRequirementCommentSyncStatus
	path            string
	created         string
	retries         int
	completeOnRetry bool
}

func (*taskRequirementCommentSyncTestBackend) StartTaskRequirementCommentSync() {}
func (*taskRequirementCommentSyncTestBackend) CloseTaskRequirementCommentSync(context.Context) error {
	return nil
}
func (*taskRequirementCommentSyncTestBackend) TaskRequirementCommentSyncChanges() <-chan struct{} {
	return nil
}
func (b *taskRequirementCommentSyncTestBackend) TaskRequirementCommentSyncStatus(path, created string) application.TaskRequirementCommentSyncStatus {
	if path == b.path && created == b.created {
		return b.status
	}
	return application.TaskRequirementCommentSyncStatus{}
}
func (b *taskRequirementCommentSyncTestBackend) RetryTaskRequirementCommentSync(path, created string) error {
	if path != b.path || created != b.created {
		panic("retry used the wrong task identity")
	}
	b.retries++
	if !b.completeOnRetry {
		b.status.State, b.status.Message = "pending", ""
	}
	return nil
}

func taskRequirementCommentSyncFixture() (*app, *task, *taskRequirementCommentSyncTestBackend) {
	s := taskNavigationFixture()
	target := &s.taskUnit.state.tasks[1]
	target.path = "task-ui-path"
	target.requirementURL = "https://project.feishu.cn/obt/userstory/detail/1720002"
	backend := &taskRequirementCommentSyncTestBackend{path: target.path, created: target.createdAt,
		status: application.TaskRequirementCommentSyncStatus{State: "uncertain", RequirementURL: target.requirementURL, Message: "发送结果暂无法核对"}}
	s.backend = backend
	s.taskUnit.state.requirementCommentSync = &taskRequirementCommentSyncView{}
	return s, target, backend
}

func TestTaskRequirementCommentSyncRetryKeepsContextSelection(t *testing.T) {
	s, target, backend := taskRequirementCommentSyncFixture()
	s.observeTaskRequirementCommentSync()
	var toasts []ui.Toast
	window := ui.NewTester(func() {
		ui.Current().SetMenuPresentation(ui.PopoverMenus)
		p := setTheme(false)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.taskIndex(p) })
		bindRequirementRefreshTestNotifications(s, &toasts, s.renderTaskRequirementCommentSyncNotifications)
	}, 640, 500)
	if len(toasts) != 1 || toasts[0].Type != "error" || !strings.Contains(toasts[0].Title, target.title) || !strings.Contains(toasts[0].Title, backend.status.Message) {
		t.Fatalf("missing task-specific failure: %+v", toasts)
	}
	if toasts[0].Action != "关闭" {
		t.Fatal("background sync failure could not be dismissed")
	}
	if err := window.RightClick(target.title); err != nil {
		t.Fatal(err)
	}
	if err := window.Click("同步需求评论"); err != nil {
		t.Fatal(err)
	}
	if backend.retries != 1 || s.taskUnit.state.selected != 0 || len(toasts) != 0 {
		t.Fatalf("retry changed selection or kept the resolved toast: retries=%d selected=%d toasts=%+v", backend.retries, s.taskUnit.state.selected, toasts)
	}
	backend.status.State = "failed"
	if err := window.RightClick(target.title); err != nil {
		t.Fatal(err)
	}
	target.requirementURL = "https://project.feishu.cn/obt/userstory/detail/1720003"
	if err := window.Click("同步需求评论"); err != nil {
		t.Fatal(err)
	}
	if backend.retries != 1 {
		t.Fatal("a stale menu retried after the task requirement changed")
	}
	backend.status.State, backend.status.Message = "conflict", "任务或关联需求已变化"
	s.observeTaskRequirementCommentSync()
	s.refreshDesktop()
	window.Frame()
	if len(toasts) != 1 || !strings.Contains(toasts[0].Title, backend.status.Message) || toasts[0].Action != "关闭" {
		t.Fatalf("association conflict should remain visible: %+v", toasts)
	}
}

func TestTaskRequirementCommentSyncFeedbackFollowsVisibleTask(t *testing.T) {
	s, target, backend := taskRequirementCommentSyncFixture()
	s.observeTaskRequirementCommentSync()
	var toasts []ui.Toast
	window := ui.NewTester(func() {
		p := setTheme(false)
		shell := s.desktopState()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.DynamicOn(func() string {
				shell.changes.Get()
				return taskNavigationKey(s.taskUnit.currentTask())
			}, func(string) {
				scroll := s.taskWorkspaceDetailScroll(s.taskUnit.currentTask())
				ui.ScrollView().TrackScroll(scroll).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					s.taskHeader(p)
					ui.Column().Style(style.Height(400), style.NoShrink(true))
				})
			})
		})
		bindRequirementRefreshTestNotifications(s, &toasts, s.renderTaskRequirementCommentSyncNotifications)
	}, 360, 240)
	if len(toasts) != 1 {
		t.Fatalf("background failure missing: %+v", toasts)
	}
	s.taskUnit.state.selected = 1
	s.refreshDesktop()
	window.Frame()
	if !window.HasText("评论同步未完成") || !window.HasText(backend.status.Message) || len(toasts) != 0 {
		t.Fatalf("visible task should show its error beside the requirement link: texts=%v toasts=%+v", window.Texts(), toasts)
	}
	captureDesktopTestFrame(t, window, "task-comment-sync-failed-narrow")
	scroll := s.taskWorkspaceDetailScroll(*target)
	scroll.ScrollTo(0, 160)
	window.Frame()
	window.Frame()
	if len(toasts) != 1 {
		t.Fatalf("a scrolled task header hid the background failure notification: scroll=%v/%v, inline=%q", scroll.Y(), scroll.MaxY(), s.taskUnit.state.requirementCommentSync.inlineFailureKey)
	}
	scroll.ScrollTo(0, 0)
	window.Frame()
	s.taskUnit.state.selected = 0
	s.refreshDesktop()
	window.Frame()
	if _, inlineRetry := window.Find("重试同步"); inlineRetry || len(toasts) != 1 {
		t.Fatalf("moving away lost the background failure or showed it under another task: texts=%v toasts=%+v", window.Texts(), toasts)
	}
	s.taskUnit.state.selected = 1
	s.refreshDesktop()
	window.Frame()
	if err := window.Click("重试同步"); err != nil {
		bounds, _ := window.Find("重试同步")
		t.Fatalf("%v (retry bounds=%v, scroll=%v)", err, bounds, scroll.Y())
	}
	if backend.retries != 1 || !window.HasText("评论同步中") || window.HasText("评论同步未完成") || len(toasts) != 0 {
		t.Fatalf("missing inline retry feedback: retries=%d texts=%v toasts=%+v", backend.retries, window.Texts(), toasts)
	}
	backend.status.State, backend.status.CommentID, backend.status.Revision = "synced", "comment-1", 1
	s.observeTaskRequirementCommentSync()
	s.refreshDesktop()
	window.Frame()
	if !window.HasText("评论已同步") || window.HasText("评论同步中") || len(toasts) != 0 {
		t.Fatalf("success should appear only beside the task's requirement link: texts=%v toasts=%+v", window.Texts(), toasts)
	}
	captureDesktopTestFrame(t, window, "task-comment-sync-success-narrow")
	window.Advance(taskRequirementCommentSyncSuccessDuration + time.Second)
	if window.HasText("评论已同步") || !window.HasText(target.requirementURL) {
		t.Fatal("success persisted after its timeout or hid the requirement link")
	}
}

func TestTaskRequirementCommentSyncFeedbackHandlesImmediateRetryCompletion(t *testing.T) {
	s, target, backend := taskRequirementCommentSyncFixture()
	s.taskUnit.state.selected = 1
	backend.status.State, backend.status.Message = "synced", ""
	backend.completeOnRetry = true
	s.observeTaskRequirementCommentSync()
	window := ui.NewTester(func() { s.taskHeader(setTheme(false)) }, 380, 200)
	if window.HasText("评论已同步") {
		t.Fatal("an already synchronized task showed a recent completion on load")
	}
	s.retryTaskRequirementCommentSync(*target)
	s.refreshDesktop()
	window.Frame()
	if backend.retries != 1 || !window.HasText("评论已同步") {
		t.Fatal("a completed retry without a new comment revision lost its success feedback")
	}
}

func TestTaskRequirementCommentSyncRetryIsAlwaysVisible(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		unlinked    bool
		canChoose   bool
	}{
		{name: "never synced", canChoose: true},
		{name: "synced", state: "synced", canChoose: true},
		{name: "pending", state: "pending"},
		{name: "syncing", state: "syncing"},
		{name: "unlinked", unlinked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, target, backend := taskRequirementCommentSyncFixture()
			backend.status.State = tc.state
			if tc.unlinked {
				target.requirementURL = ""
			}
			window := taskNavigationTester(s, 640, 500)
			if err := window.RightClick(target.title); err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(window.Menu(), "同步需求评论") {
				t.Fatalf("missing retry item in menu: %v", window.Menu())
			}
			err := window.ChooseMenuItem("同步需求评论")
			if tc.canChoose {
				if err != nil || backend.retries != 1 {
					t.Fatalf("retry did not queue: %v, attempts %d", err, backend.retries)
				}
			} else if err == nil || backend.retries != 0 {
				t.Fatalf("unavailable retry was actionable: %v, attempts %d", err, backend.retries)
			}
		})
	}
}

func TestTaskRequirementCommentSyncRefreshesOnlyMatchingCommentReaders(t *testing.T) {
	s, target, backend := taskRequirementCommentSyncFixture()
	reader := s.requirementReader(target.id, target.requirementURL)
	other := s.requirementReader("other", "https://project.feishu.cn/obt/userstory/detail/1720004")
	sameLink := s.requirementReader("", target.requirementURL+"?view=test")
	reader.body = &application.RequirementContent{Body: "需求正文"}
	reader.comments, other.comments = &application.RequirementComments{}, &application.RequirementComments{}
	draft := &requirementCommentComposer{url: target.requirementURL, body: "未提交评论", dirty: true, open: true}
	s.requirementUnit.state.commentComposers = &requirementCommentComposers{active: draft}
	s.observeTaskRequirementCommentSync()
	backend.status.State, backend.status.CommentID, backend.status.Revision = "synced", "comment-1", 1
	s.observeTaskRequirementCommentSync()
	if !reader.commentsDirty || !sameLink.commentsDirty || other.commentsDirty || reader.body.Body != "需求正文" || !draft.open || !draft.dirty || draft.body != "未提交评论" {
		t.Fatal("confirmed sync did not selectively refresh matching comments while preserving the document and draft")
	}
	reader.commentsDirty = false
	s.observeTaskRequirementCommentSync()
	if reader.commentsDirty {
		t.Fatal("reading the same publish revision dirtied the comments again")
	}
	backend.status.Revision++
	s.observeTaskRequirementCommentSync()
	if !reader.commentsDirty || other.commentsDirty {
		t.Fatal("a later update reusing the same comment ID did not invalidate its comments")
	}
}
