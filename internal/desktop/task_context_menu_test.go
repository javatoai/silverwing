package desktop

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/editor"
)

func navigationChooseTaskMenu(t *testing.T, tester *ui.Tester, taskTitle, item string) {
	t.Helper()
	if err := tester.RightClick(taskTitle); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem(item); err != nil {
		t.Fatal(err)
	}
}

func mountTaskContextTestScroll(t *testing.T, scroll *ui.ScrollState, y float32) *ui.Tester {
	t.Helper()
	tester := ui.NewTester(func() {
		ui.ScrollView().Style(style.Width(200), style.Height(100)).TrackScroll(scroll).Children(func() {
			ui.Box().Style(style.Height(500), style.NoShrink(true))
		})
	}, 200, 100)
	scroll.ScrollTo(0, y)
	tester.Frame()
	if got := scroll.Y(); got != y {
		t.Fatalf("scroll position before lifecycle operation = %v, want %v", got, y)
	}
	return tester
}

func TestTaskContextMenuKeepsSelectionAndDraft(t *testing.T) {
	s := taskNavigationFixture()
	s.materialsUnit.state.documentPath, s.materialsUnit.state.documentContent, s.materialsUnit.state.documentDirty = "draft.md", "正在输入的草稿", true
	s.materialsUnit.state.documentDrafts["draft.md"], s.materialsUnit.state.documentDirtyMap["draft.md"] = s.materialsUnit.state.documentContent, true
	s.materialsUnit.state.markdown = &markdownEditorState{path: "draft.md", doc: editor.NewDocument(s.materialsUnit.state.documentContent, "menu-composition")}
	s.materialsUnit.state.markdown.doc.SetComposing(true)
	tester := taskNavigationTester(s, 240, 500)
	for _, hidden := range []string{"服务端", "客户端", "其他任务", "置顶", "置顶任务：界面体验"} {
		if tester.HasText(hidden) {
			t.Fatalf("flat task index still displays %q", hidden)
		}
	}
	if err := tester.RightClick("界面体验"); err != nil {
		t.Fatal(err)
	}
	if got := tester.Menu(); !slices.Equal(got, []string{"在 Codex 中打开", "-", refreshAllTaskRequirementStatusesLabel, "同步需求评论", "批量合并主分支", "-", "打开任务目录", "复制任务目录", regenerateTaskInstructionsLabel, "-", "配置任务资料", "-", "置顶任务", "-", "归档任务", "恢复已回收工作区", "-", "删除任务"}) {
		t.Fatalf("active menu: %v", got)
	}
	if err := tester.ChooseMenuItem("置顶任务"); err != nil {
		t.Fatal(err)
	}
	if !s.taskIsPinned(s.taskUnit.state.tasks[1]) || s.taskUnit.state.selected != 0 || s.materialsUnit.state.documentContent != "正在输入的草稿" || !s.materialsUnit.state.documentDirty ||
		s.materialsUnit.state.documentDrafts["draft.md"] != s.materialsUnit.state.documentContent || !s.materialsUnit.state.documentDirtyMap["draft.md"] ||
		!s.materialsUnit.state.markdown.doc.Composing() || len(s.taskNavigationFor().value.Recent) != 0 {
		t.Fatal("context menu changed the open task, composition, draft or visit history")
	}
	navigationChooseTaskMenu(t, tester, "界面体验", "取消置顶")
	if s.taskIsPinned(s.taskUnit.state.tasks[1]) || s.taskUnit.state.selected != 0 {
		t.Fatal("unpin did not stay on the open task")
	}
	// Keyboard menu and the row's far-right area have the same target.
	navigationClick(t, tester, "搜索任务")
	tester.Key(0, ui.KeyDown)
	tester.Key(0, ui.KeyDown)
	tester.Key(ui.Shift, ui.KeyF10)
	if err := tester.ChooseMenuItem("置顶任务"); err != nil {
		t.Fatal(err)
	}
	if !s.taskIsPinned(s.taskUnit.state.tasks[1]) || s.taskUnit.state.selected != 0 {
		t.Fatal("keyboard menu did not use the focused task")
	}
	row, found := tester.Find("界面体验")
	if !found {
		t.Fatal("task row missing")
	}
	tester.RightClickAt(ui.Point{X: row.X + row.W - 2, Y: row.Y + row.H/2})
	if err := tester.ChooseMenuItem("取消置顶"); err != nil {
		t.Fatal(err)
	}
}

func TestTaskContextMenuArchiveAndDeleteTarget(t *testing.T) {
	s := taskNavigationFixture()
	s.win = &mygo.Window{}
	tester := taskNavigationTester(s, 240, 500)
	navigationChooseTaskMenu(t, tester, "界面体验", "归档任务")
	if s.taskUnit.state.selected != 0 || s.confirmationDialog == nil {
		t.Fatal("archiving another row did not open its confirmation independently")
	}
	// Cancel the confirmation; opening deletion must likewise use the clicked row.
	s.cancelConfirmationDialog()
	navigationChooseTaskMenu(t, tester, "界面体验", "删除任务")
	if s.taskUnit.state.taskDeleteDialog == nil || s.taskUnit.state.taskDeleteDialog.TaskID != s.taskUnit.state.tasks[1].id || s.taskUnit.state.selected != 0 {
		t.Fatal("delete dialog targeted the current task instead of the context row")
	}
	s.observeTaskDeleteRiskJobs()
	if s.taskUnit.state.taskDeleteDialog == nil {
		t.Fatal("non-current task delete dialog was dismissed")
	}
	s.closeTaskDeleteDialog()
	s.page, s.taskUnit.state.selected = "archive", 3
	tester = taskNavigationTester(s, 240, 500)
	if err := tester.RightClick("已归档任务"); err != nil {
		t.Fatal(err)
	}
	if got := tester.Menu(); !slices.Equal(got, []string{"在 Codex 中打开", "-", "关联需求", refreshAllTaskRequirementStatusesLabel, "同步需求评论", "批量合并主分支", "-", "打开任务目录", "复制任务目录", regenerateTaskInstructionsLabel, "-", "准备本地任务资料", "-", "置顶任务", "-", "恢复归档", "恢复已回收工作区", "-", "删除任务"}) {
		t.Fatalf("archive menu: %v", got)
	}
}

func TestTaskContextMenuRejectsChangedHome(t *testing.T) {
	s := taskNavigationFixture()
	tester := taskNavigationTester(s, 240, 500)
	if err := tester.RightClick("界面体验"); err != nil {
		t.Fatal(err)
	}
	s.snapshot.Home = t.TempDir()
	if err := tester.ChooseMenuItem("置顶任务"); err != nil {
		t.Fatal(err)
	}
	if s.taskIsPinned(s.taskUnit.state.tasks[1]) {
		t.Fatal("a late menu choice acted in a different application home")
	}
}

func TestTaskContextMenuRejectsChangedTargetAndBusyMutations(t *testing.T) {
	for _, change := range []string{"created", "path", "removed", "root", "page", "requirement", "materials", "busy"} {
		t.Run(change, func(t *testing.T) {
			s := taskNavigationFixture()
			s.win = &mygo.Window{}
			tester := taskNavigationTester(s, 240, 500)
			if err := tester.RightClick("界面体验"); err != nil {
				t.Fatal(err)
			}
			switch change {
			case "created":
				s.taskUnit.state.tasks[1].createdAt = "replacement"
			case "path":
				s.taskUnit.state.tasks[1].path = "moved"
			case "removed":
				s.taskUnit.state.tasks = append(s.taskUnit.state.tasks[:1], s.taskUnit.state.tasks[2:]...)
			case "root":
				s.settingsUnit.state.configJSON = `{"taskRoot":"moved"}`
			case "page":
				s.page = "archive"
			case "requirement":
				s.taskUnit.state.tasks[1].requirementURL = "https://example.invalid/another"
			case "materials":
				s.taskUnit.state.tasks[1].materialsPath = "another-materials-dir"
			case "busy":
				s.busy = true
			}
			// A disabled or vanished item may be rejected by the framework itself.
			_ = tester.ChooseMenuItem("归档任务")
			if s.confirmationDialog != nil || s.taskUnit.state.selected != 0 || len(s.taskNavigationFor().value.Recent) != 0 {
				t.Fatal("stale or busy context action was accepted")
			}
		})
	}
}

func TestTaskArchiveConfirmationUsesCapturedTarget(t *testing.T) {
	for _, change := range []string{"none", "recreated", "path", "home", "root", "page", "archived", "removed", "busy"} {
		t.Run(change, func(t *testing.T) {
			s := taskNavigationFixture()
			target := s.taskUnit.state.tasks[1]
			scope, ok := s.taskArchiveScope(target)
			if !ok {
				t.Fatal("non-current archive target was rejected")
			}
			switch change {
			case "recreated":
				s.taskUnit.state.tasks[1].createdAt = "replacement"
			case "path":
				s.taskUnit.state.tasks[1].path = "moved"
			case "home":
				s.snapshot.Home = "another-home"
			case "root":
				s.settingsUnit.state.configJSON = `{"taskRoot":"another-root"}`
			case "page":
				s.page = "archive"
			case "archived":
				s.taskUnit.state.tasks[1].archived = true
			case "removed":
				s.taskUnit.state.tasks = append(s.taskUnit.state.tasks[:1], s.taskUnit.state.tasks[2:]...)
			case "busy":
				s.busy = true
			}
			action, accepted := s.taskArchiveConfirmationAction(scope)
			if accepted != (change == "none") || accepted && (action.TaskID != target.id || action.Path != target.path) {
				t.Fatalf("confirmation for %s: accepted=%t action=%+v", change, accepted, action)
			}
		})
	}
}

func TestTaskDeleteRiskScopeForNonCurrentTarget(t *testing.T) {
	s := taskNavigationFixture()
	s.openTaskDeleteDialog(s.taskUnit.state.tasks[1])
	dialog := s.taskUnit.state.taskDeleteDialog
	if dialog == nil {
		t.Fatal("missing delete dialog")
	}
	dialog.Error, dialog.Loading = "", false
	action := application.Action{Kind: "task.delete-risks", TaskID: dialog.TaskID, Path: dialog.TaskPath,
		Payload: map[string]any{"taskDeleteRequestID": fmt.Sprint(dialog.RequestID)}}
	job, err := s.beginTaskDeleteRiskJob(action)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { job.cancel(); s.completeTaskDeleteRiskJob(job) })
	s.finishTaskDeleteRiskJob(job, application.ActionResult{Data: []domain.DeleteRisk{}}, nil)
	dialog.ExternalWindowsClosed = true
	confirmation, ok := s.taskDeleteConfirmationAction()
	if !ok || confirmation.TaskID != s.taskUnit.state.tasks[1].id || s.taskUnit.state.selected != 0 {
		t.Fatal("successful inspection did not enable deletion of the context target")
	}
	s.settingsUnit.state.configJSON = `{"taskRoot":"changed"}`
	s.observeTaskDeleteRiskJobs()
	if dialog.RiskScope != nil || dialog.Error == "" {
		t.Fatal("changed application context did not invalidate the completed inspection")
	}
	if _, ok := s.taskDeleteConfirmationAction(); ok {
		t.Fatal("stale inspection allowed confirmation")
	}
	s.taskUnit.state.selected = 2
	s.observeTaskDeleteRiskJobs()
	if s.taskUnit.state.taskDeleteDialog != nil {
		t.Fatal("explicit task navigation did not dismiss deletion")
	}
}

func TestStaleDeleteSubmissionClosesOnlyItsOwnDialog(t *testing.T) {
	s := taskNavigationFixture()
	target := s.taskUnit.state.tasks[1]
	s.materialsUnit.state.documentContent, s.materialsUnit.state.documentDirty = "保留当前草稿", true
	s.materialsUnit.state.documentDrafts["draft.md"], s.materialsUnit.state.documentDirtyMap["draft.md"] = s.materialsUnit.state.documentContent, true
	s.openTaskDeleteDialog(target)
	old := s.taskUnit.state.taskDeleteDialog
	old.Submitting, old.Loading = true, true
	staleAction := application.Action{Kind: "task.delete", TaskID: old.TaskID, Path: old.TaskPath,
		Payload: map[string]any{"taskDeleteRequestID": fmt.Sprint(old.RequestID)}}
	s.closeStaleTaskDeleteSubmission(staleAction)
	if s.taskUnit.state.taskDeleteDialog != nil {
		t.Fatal("stale submission left its old dialog in submitting state")
	}

	s.openTaskDeleteDialog(target)
	newer := s.taskUnit.state.taskDeleteDialog
	newer.Submitting, newer.Loading = true, true
	s.closeStaleTaskDeleteSubmission(staleAction)
	if s.taskUnit.state.taskDeleteDialog != newer || !newer.Submitting || !newer.Loading {
		t.Fatal("stale submission closed or reset a newer delete dialog")
	}
	if s.materialsUnit.state.documentContent != "保留当前草稿" || !s.materialsUnit.state.documentDirty || s.materialsUnit.state.documentDrafts["draft.md"] != s.materialsUnit.state.documentContent {
		t.Fatal("stale delete cleanup changed the current draft")
	}
}

func TestDeleteConfirmationDispatchesScopedActionAfterRiskApproval(t *testing.T) {
	s, backend := taskMenuFixture(t)
	target := s.taskUnit.state.tasks[1]
	s.openTaskDeleteDialog(target)
	dialog := s.taskUnit.state.taskDeleteDialog
	if dialog == nil {
		t.Fatal("missing delete dialog")
	}
	dialog.Error, dialog.Loading = "", false
	riskAction := application.Action{Kind: "task.delete-risks", TaskID: dialog.TaskID, Path: dialog.TaskPath,
		Payload: map[string]any{"taskDeleteRequestID": fmt.Sprint(dialog.RequestID)}}
	job, err := s.beginTaskDeleteRiskJob(riskAction)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.completeTaskDeleteRiskJob(job) })
	s.finishTaskDeleteRiskJob(job, application.ActionResult{Data: []domain.DeleteRisk{}}, nil)
	dialog.ExternalWindowsClosed = true
	s.confirmTaskDelete()

	select {
	case action := <-backend.calls:
		if action.Kind != "task.delete" || action.TaskID != target.id || action.Path != target.path ||
			payloadString(action.Payload, "taskDeleteCreatedAt") != target.createdAt {
			t.Fatalf("delete confirmation lost its target identity: %+v", action)
		}
		if _, ok := action.Payload[applicationTaskContextPayloadKey].(map[string]any); !ok {
			t.Fatal("approved delete did not carry the private application/task scope")
		}
		forceDiscard, ok := action.Payload["forceDiscard"].(bool)
		if !ok || forceDiscard || payloadString(action.Payload, "taskDeleteRequestID") == "" {
			t.Fatal("delete confirmation lost its risk/force-discard authorization fields")
		}
	case <-time.After(time.Second):
		t.Fatal("approved delete was not dispatched")
	}
}

func TestTaskRestorationKeepsArchiveBrowsingState(t *testing.T) {
	s := taskNavigationFixture()
	s.page, s.taskUnit.state.selected = "archive", 3
	state := s.taskIndexBrowsingFor(true)
	state.search = "归档"
	scroll := state.scroll
	tester := mountTaskContextTestScroll(t, scroll, 120)
	s.taskNavigationFor().value.Recent = []string{taskNavigationKey(s.taskUnit.state.tasks[3])}
	legacyRecent := slices.Clone(s.taskNavigationFor().value.Recent)
	s.taskUnit.state.tasks[3].archived = false
	s.taskUnit.state.selected = -1
	s.applyTaskLifecycleSnapshotSelection(application.Action{Kind: "task.restore", TaskID: s.taskUnit.state.tasks[3].id}, application.ActionResult{})
	tester.Frame()
	if s.page != "archive" || s.taskUnit.state.selected != -1 || state.search != "归档" || s.taskIndexBrowsingFor(true).scroll != scroll || scroll.Y() != 120 ||
		state.revealTaskKey != "" || !slices.Equal(s.taskNavigationFor().value.Recent, legacyRecent) {
		t.Fatal("restoration opened the restored task or reset archive browsing")
	}
}

func TestSettleMaterialsBeforeRootActionUsesHeadlessSchedulerSeam(t *testing.T) {
	if _, err := (&app{}).settleMaterialsBeforeRootAction(context.Background(), application.Action{Kind: "task.delete"}, &materialsFileJobBarrier{}, nil); err == nil {
		t.Fatal("root action proceeded without a live window or injected scheduler")
	}

	s := &app{
		taskUnit: taskController{state: taskState{taskContextUpdate: func(update func()) { update() }}},
	}
	barrier := &materialsFileJobBarrier{owner: s.ensureMaterialsFileJobs()}
	if _, err := s.settleMaterialsBeforeRootAction(context.Background(), application.Action{Kind: "task.delete"}, barrier, nil); err != nil {
		t.Fatalf("headless scheduler did not settle the materials barrier: %v", err)
	}
}

func TestTaskDeleteLateRiskResultCannotEnableConfirmation(t *testing.T) {
	for _, change := range []string{"created", "path", "archived", "removed", "home", "root", "page", "selection"} {
		t.Run(change, func(t *testing.T) {
			s := taskNavigationFixture()
			s.openTaskDeleteDialog(s.taskUnit.state.tasks[1])
			dialog := s.taskUnit.state.taskDeleteDialog
			dialog.Error = ""
			job, err := s.beginTaskDeleteRiskJob(application.Action{Kind: "task.delete-risks", TaskID: dialog.TaskID, Path: dialog.TaskPath,
				Payload: map[string]any{"taskDeleteRequestID": fmt.Sprint(dialog.RequestID)}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { job.cancel(); s.completeTaskDeleteRiskJob(job) })
			switch change {
			case "created":
				s.taskUnit.state.tasks[1].createdAt = "replacement"
			case "path":
				s.taskUnit.state.tasks[1].path = "moved"
			case "archived":
				s.taskUnit.state.tasks[1].archived = true
			case "removed":
				s.taskUnit.state.tasks = append(s.taskUnit.state.tasks[:1], s.taskUnit.state.tasks[2:]...)
			case "home":
				s.snapshot.Home = "other-home"
			case "root":
				s.settingsUnit.state.configJSON = `{"taskRoot":"other-root"}`
			case "page":
				s.page = "archive"
			case "selection":
				s.taskUnit.state.selected = 2
			}
			s.observeTaskDeleteRiskJobs()
			s.finishTaskDeleteRiskJob(job, application.ActionResult{Data: []domain.DeleteRisk{}}, nil)
			dialog.ExternalWindowsClosed = true
			if _, allowed := s.taskDeleteConfirmationAction(); allowed {
				t.Fatal("late delete inspection enabled a stale confirmation")
			}
		})
	}
}

func TestTaskLifecycleSnapshotPreservesUnrelatedDraftAndArchiveRoute(t *testing.T) {
	s := taskNavigationFixture()
	s.page, s.taskUnit.state.selected = "archive", 3
	s.taskUnit.state.tasks = append(s.taskUnit.state.tasks, task{id: "archive-next", title: "已归档的其他任务", createdAt: "next", archived: true})
	state := s.taskIndexBrowsingFor(true)
	state.search = "已归档"
	scroll := state.scroll
	tester := mountTaskContextTestScroll(t, scroll, 50)
	s.materialsUnit.state.documentPath, s.materialsUnit.state.documentContent, s.materialsUnit.state.documentDirty = "draft.md", "保留草稿", true
	s.materialsUnit.state.documentDrafts["draft.md"] = s.materialsUnit.state.documentContent
	snapshot := application.Snapshot{ConfigJSON: `{}`, Groups: s.snapshot.Groups}
	for index, item := range s.taskUnit.state.tasks {
		snapshot.Tasks = append(snapshot.Tasks, application.Task{ID: item.id, Title: item.title, Path: item.path,
			CreatedAt: item.createdAt, Archived: item.archived && index != len(s.taskUnit.state.tasks)-1, GroupID: item.groupID})
	}
	// Restore another archived task. The current archived task and draft survive.
	s.applySnapshot(snapshot)
	s.applyTaskLifecycleSnapshotSelection(application.Action{Kind: "task.restore", TaskID: "archive-next"}, application.ActionResult{})
	tester.Frame()
	if s.taskUnit.currentTask().id != "task-archived" || s.page != "archive" || s.materialsUnit.state.documentContent != "保留草稿" ||
		!s.materialsUnit.state.documentDirty || s.materialsUnit.state.documentDrafts["draft.md"] != s.materialsUnit.state.documentContent ||
		state.search != "已归档" || s.taskIndexBrowsingFor(true).scroll != scroll || scroll.Y() != 50 {
		t.Fatal("restoring a different task changed archive selection, browsing or the current draft")
	}
	// Restore the last matching archive: remain in the category with empty detail.
	snapshot.Tasks[3].Archived = false
	s.applySnapshot(snapshot)
	s.applyTaskLifecycleSnapshotSelection(application.Action{Kind: "task.restore", TaskID: "task-archived"}, application.ActionResult{})
	if s.page != "archive" || s.taskUnit.state.selected != -1 || state.search != "已归档" || state.revealTaskKey != "" {
		t.Fatal("restoring the last archive navigated away or selected a hidden task")
	}
}

func TestTaskLifecycleSelectionUsesFilteredNeighbors(t *testing.T) {
	for _, mode := range []string{"next", "previous", "empty", "non-current", "pinned"} {
		t.Run(mode, func(t *testing.T) {
			s := taskNavigationFixture()
			s.taskUnit.state.selected = 1
			next := slices.Clone(s.taskUnit.state.tasks)
			next[1].archived = true
			want := 2
			switch mode {
			case "previous":
				s.taskUnit.state.selected = 4
				next = next[:4]
				want = 2
			case "empty":
				s.taskIndexBrowsingFor(false).search = "UI-7"
				want = -1
			case "non-current":
				s.taskUnit.state.selected = 0
				want = 0
			case "pinned":
				s.setTaskPinned(s.taskUnit.state.tasks[4], true)
				s.setTaskPinned(s.taskUnit.state.tasks[1], true)
				want = 4
			}
			if got := s.taskLifecycleSnapshotIndex(next); got != want {
				t.Fatalf("%s selection = %d, want %d", mode, got, want)
			}
		})
	}
}

func TestTaskContextMenuThemedLayout(t *testing.T) {
	for _, width := range []int{160, 240, 340} {
		for _, dark := range []bool{false, true} {
			for _, archived := range []bool{false, true} {
				t.Run(fmt.Sprintf("%d-dark-%t-archive-%t", width, dark, archived), func(t *testing.T) {
					s := taskNavigationFixture()
					s.dark = dark
					title := "界面体验"
					lifecycleLabel := "归档任务"
					if archived {
						s.page, s.taskUnit.state.selected = "archive", 3
						title, lifecycleLabel = "已归档任务", "恢复归档"
					}
					tester := ui.NewTester(func() {
						p := setTheme(dark)
						ui.Current().SetMenuPresentation(ui.PopoverMenus)
						ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.taskIndex(p) })
					}, float32(width), 520)
					if err := tester.RightClick(title); err != nil {
						t.Fatal(err)
					}
					tester.Frame()
					for _, label := range []string{"同步需求评论", "置顶任务", lifecycleLabel, "删除任务"} {
						bounds, found := tester.Find(label)
						if !found || bounds.X < 0 || bounds.Y < 0 || bounds.X+bounds.W > float32(width) || bounds.Y+bounds.H > 520 {
							t.Fatalf("context item %q is clipped: %+v texts=%q native=%q", label, bounds, tester.Texts(), tester.Menu())
						}
					}
					captureDesktopTestFrame(t, tester, fmt.Sprintf("task-context-%d-dark-%t-archive-%t", width, dark, archived))
					navigationClick(t, tester, "置顶任务")
					tester.Frame()
					index := 1
					if archived {
						index = 3
					}
					if !s.taskIsPinned(s.taskUnit.state.tasks[index]) {
						t.Fatalf("the themed popup did not activate its context target: texts=%q", tester.Texts())
					}
				})
			}
		}
	}
}

func TestTaskContextMenuExpandsAllActions(t *testing.T) {
	for _, height := range []int{560, 760} {
		for _, archived := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-archive-%t", height, archived), func(t *testing.T) {
				s, _ := taskMenuFixture(t)
				s.win = &mygo.Window{}
				index := 1
				if archived {
					index, s.page, s.taskUnit.state.selected = 3, "archive", 3
				}
				target := s.taskUnit.state.tasks[index]
				tester := ui.NewTester(func() {
					p := setTheme(archived)
					ui.Current().SetMenuPresentation(ui.PopoverMenus)
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.taskIndex(p) })
				}, 340, float32(height))
				if err := tester.RightClick(target.title); err != nil {
					t.Fatal(err)
				}
				top, topVisible := tester.Find("在 Codex 中打开")
				bottom, bottomVisible := tester.Find("删除任务")
				if !topVisible || !bottomVisible || top.Y < 0 || bottom.Y+bottom.H > float32(height) {
					t.Fatalf("whole task menu is not in the window: first=%+v last=%+v", top, bottom)
				}
				tester.Scroll(ui.Point{X: top.X + 10, Y: top.Y + top.H/2}, 0, 1000)
				// Move off the menu before settling so the native tooltip does not
				// share the menu item's title when looking up its bounds.
				tester.MoveTo(ui.Point{X: 1, Y: 1})
				tester.Advance(time.Second)
				if after, found := tester.Find("在 Codex 中打开"); !found || after != top {
					t.Fatalf("task menu still scrolls: first item %+v -> %+v", top, after)
				}
				if err := tester.Click("删除任务"); err != nil {
					t.Fatal(err)
				}
				if dialog := s.taskUnit.state.taskDeleteDialog; dialog == nil || dialog.TaskID != target.id {
					t.Fatal("clicking the bottom item did not open the target task's confirmation")
				}
			})
		}
	}
}
