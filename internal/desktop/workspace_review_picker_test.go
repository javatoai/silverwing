package desktop

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func TestWorkspaceReviewPickerStaysOpenAndRestoresFocus(t *testing.T) {
	item := application.Workspace{ServiceID: "service", ModuleID: "module", Path: `C:\synthetic\repo`}
	state := &workspaceHistoryState{
		TaskID: "task", ServiceID: item.ServiceID, ModuleID: item.ModuleID, Path: item.Path,
		Mode: "review", Open: true, CompareMode: workspaceReviewCommits, CommitsLoaded: true,
		Commits: []domain.WorkspaceGitCommit{
			{FullHash: "c", ShortHash: "c", Message: "latest", ParentHashes: []string{"b"}},
			{FullHash: "b", ShortHash: "b", Message: "middle", ParentHashes: []string{"a"}},
			{FullHash: "a", ShortHash: "a", Message: "first"},
		},
	}
	s := &app{
		taskUnit:      taskController{state: taskState{tasks: []task{{id: "task", path: `C:\synthetic\task`, workspaces: []application.Workspace{item}}}}},
		workspaceUnit: workspaceController{state: workspaceState{workspaceHistory: state}},
		page:          "tasks",
	}
	t.Cleanup(func() { s.cancelWorkspaceReviewDebounce(state) })
	otherClicks := 0
	tester := ui.NewTester(func() {
		s.renderWorkspaceReviewPage(setTheme(false))
		ui.Button("其他操作").Style(style.Position(style.Absolute), style.Bottom(16), style.Left(16)).OnClick(func() { otherClicks++ })
	}, 1100, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("提交范围：选择提交")
	for _, label := range []string{"a first", "b middle", "c latest"} {
		rect, found := tester.Find(label)
		if !found || rect.W <= 0 || rect.H < workspaceReviewCommitRowHeight {
			t.Fatalf("first-open commit row is not fully visible/clickable: %s found=%t rect=%+v", label, found, rect)
		}
	}
	click("a first")
	if state.StartCommit != "a" || state.EndCommit != "a" || len(state.CommitHashes) != 1 || state.CommitHashes[0] != "a" {
		t.Fatal("first-open A click did not enter the commit selection")
	}
	click("c latest")
	if !state.CommitPickerOpen || state.StartCommit != "a" || state.EndCommit != "c" || len(state.CommitHashes) != 3 {
		t.Fatalf("picker did not keep preview selection A..C open: %#v", state.CommitHashes)
	}
	click("b middle")
	if !state.CommitPickerOpen || state.StartCommit != "b" || state.EndCommit != "b" || len(state.CommitHashes) != 1 {
		t.Fatal("clicking an interior commit did not collapse the range to that commit")
	}
	click("完成")
	tester.MoveTo(ui.Point{X: 1080, Y: 730})
	if state.CommitPickerOpen || !state.Open || !tester.Focused("提交范围：提交 b") {
		t.Fatal("Done did not close only the picker and return focus to its trigger")
	}
	assertWorkspaceFocusRing(t, tester, "提交范围：提交 b", false)
	click("提交范围：提交 b")
	tester.Key(0, ui.KeyEscape)
	tester.MoveTo(ui.Point{X: 1080, Y: 730})
	if state.CommitPickerOpen || !state.Open || !tester.Focused("提交范围：提交 b") {
		t.Fatal("Escape closed the review or did not restore picker trigger focus")
	}
	assertWorkspaceFocusRing(t, tester, "提交范围：提交 b", true)
	click("提交范围：提交 b")
	tester.ClickAt(ui.Point{X: 1080, Y: 730})
	if state.CommitPickerOpen || !state.Open {
		t.Fatal("outside click did not close only the picker")
	}
	assertWorkspaceFocusRing(t, tester, "提交范围：提交 b", false)
	click("提交范围：提交 b")
	click("其他操作")
	if state.CommitPickerOpen || !state.Open || otherClicks != 1 || !tester.Focused("其他操作") {
		t.Fatalf("picker did not leave the other action active: picker=%t, review=%t, clicks=%d, focused=%t",
			state.CommitPickerOpen, state.Open, otherClicks, tester.Focused("其他操作"))
	}
}
