package desktop

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

const (
	workspaceDirtyFocusLabel   = "本地未提交 1"
	workspaceDirtyFocusTooltip = "查看暂存、未暂存和未跟踪文件的本地改动"
	workspaceHistoryFocusLabel = "提交历史"
	workspaceHistoryFocusTip   = "查看当前分支相对主分支新增的提交"
)

var workspaceFocusTestOutside = ui.Point{X: 795, Y: 595}

func TestWorkspaceReviewReturnFocusMatchesInput(t *testing.T) {
	for _, tc := range []struct {
		name     string
		returnTo func(*testing.T, *ui.Tester)
		keyboard bool
	}{
		{name: "mouse Back", returnTo: func(t *testing.T, tester *ui.Tester) {
			clickWorkspaceFocusControl(t, tester, "返回任务")
		}},
		{name: "Escape", keyboard: true, returnTo: func(_ *testing.T, tester *ui.Tester) {
			tester.Key(0, ui.KeyEscape)
		}},
		{name: "keyboard Back after pointer focus", keyboard: true, returnTo: func(t *testing.T, tester *ui.Tester) {
			back, found := tester.Find("返回任务")
			if !found {
				t.Fatal("missing return button")
			}
			tester.PressButton(back.Center(), 0, 1)
			tester.MoveTo(workspaceFocusTestOutside)
			tester.ReleaseButton(workspaceFocusTestOutside, 0)
			if !tester.Focused("返回任务") {
				t.Fatal("a cancelled pointer press did not leave focus on the return button")
			}
			assertWorkspaceFocusRing(t, tester, "返回任务", false)
			tester.Key(0, ui.KeyEnter)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tester := workspaceReturnFocusFixture()
			clickWorkspaceFocusControl(t, tester, workspaceDirtyFocusLabel)
			if !tester.HasExactText("返回任务") {
				t.Fatal("local changes did not open the review page")
			}
			tc.returnTo(t, tester)
			tester.MoveTo(workspaceFocusTestOutside)
			tester.Advance(time.Second)
			if tester.HasExactText("返回任务") || !tester.Focused(workspaceDirtyFocusLabel) {
				t.Fatal("return did not restore the workspace card and its local changes focus")
			}
			assertWorkspaceFocusRing(t, tester, workspaceDirtyFocusLabel, tc.keyboard)
			if !tc.keyboard {
				captureDesktopTestFrame(t, tester, "workspace-review-pointer-return")
				assertWorkspaceFocusTooltipRestarts(t, tester, workspaceDirtyFocusLabel, workspaceDirtyFocusTooltip)
			}
			tester.Key(0, ui.KeyTab)
			if !tester.Focused(workspaceHistoryFocusLabel) {
				t.Fatal("Tab did not continue from the restored button")
			}
		})
	}
}

func TestWorkspaceReviewDiffReturnKeepsControlAndMatchesInput(t *testing.T) {
	state := reviewNavigationTestState()
	s, _ := reviewNavigationTestPage(state, 800, 600)
	request := &workspaceReviewDiffRequest{scope: workspaceReviewComparisonKey(state)}
	tester := ui.NewTester(func() {
		p := setTheme(false)
		ui.Column().Style(style.Padding(12), style.Gap(12), style.Background(p.bg), style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			request.origin = workspaceReviewModeChoice("diff-origin", "查看差异", func() bool { return false }, p, func() {}).Tooltip("打开文件差异")
			workspaceReviewModeChoice("other", "其他操作", func() bool { return false }, p, func() {})
		})
	}, 800, 600)

	clickWorkspaceFocusControl(t, tester, "查看差异")
	tester.MoveTo(workspaceFocusTestOutside)
	s.restoreWorkspaceReviewDiffFocus(state, request, false)
	tester.Frame()
	assertWorkspaceFocusRing(t, tester, "查看差异", true)

	s.restoreWorkspaceReviewDiffFocus(state, request, true)
	tester.Advance(time.Second)
	assertWorkspaceFocusRing(t, tester, "查看差异", false)
	if !tester.Focused("查看差异") {
		t.Fatal("mouse close cleared focus instead of hiding its indicator")
	}
	assertWorkspaceFocusTooltipRestarts(t, tester, "查看差异", "打开文件差异")

	clickWorkspaceFocusControl(t, tester, "其他操作")
	s.restoreWorkspaceReviewDiffFocus(state, request, false)
	if !tester.Focused("其他操作") {
		t.Fatal("closing the comparison took focus from a newer control")
	}
}

func TestWorkspaceHistoryReturnFocusMatchesInput(t *testing.T) {
	for _, tc := range []struct {
		name         string
		close        func(*testing.T, *ui.Tester)
		openWithKeys bool
		keyboard     bool
	}{
		{name: "close button", close: func(t *testing.T, tester *ui.Tester) {
			clickWorkspaceFocusControl(t, tester, "关闭")
		}},
		{name: "backdrop after keyboard open", openWithKeys: true, close: func(_ *testing.T, tester *ui.Tester) {
			tester.ClickAt(workspaceFocusTestOutside)
		}},
		{name: "Escape after mouse open", keyboard: true, close: func(_ *testing.T, tester *ui.Tester) {
			tester.Key(0, ui.KeyEscape)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tester := workspaceReturnFocusFixture()
			if tc.openWithKeys {
				focusWorkspaceReturnControl(t, tester, workspaceHistoryFocusLabel)
				tester.Key(0, ui.KeyEnter)
			} else {
				clickWorkspaceFocusControl(t, tester, workspaceHistoryFocusLabel)
			}
			if !tester.HasExactText("主分支 origin/main 之后的提交") {
				t.Fatal("history did not open its dialog")
			}
			tc.close(t, tester)
			tester.MoveTo(workspaceFocusTestOutside)
			tester.Advance(time.Second)
			if tester.HasExactText("关闭") || !tester.Focused(workspaceHistoryFocusLabel) {
				t.Fatal("closing history did not restore focus")
			}
			assertWorkspaceFocusRing(t, tester, workspaceHistoryFocusLabel, tc.keyboard)
			if !tc.keyboard {
				assertWorkspaceFocusTooltipRestarts(t, tester, workspaceHistoryFocusLabel, workspaceHistoryFocusTip)
			}
		})
	}
}

func TestWorkspaceReviewTaskSwitchLeavesFocusWithNewTarget(t *testing.T) {
	tester := workspaceReturnFocusFixture()
	clickWorkspaceFocusControl(t, tester, workspaceDirtyFocusLabel)
	clickWorkspaceFocusControl(t, tester, "任务乙")
	if tester.HasExactText(workspaceDirtyFocusLabel) || !tester.HasExactText("本地未提交 2") || !tester.Focused("任务乙") {
		t.Fatal("switching tasks must discard the old review and keep the new task button focused")
	}
	clickWorkspaceFocusControl(t, tester, "任务甲")
	if !tester.HasExactText(workspaceDirtyFocusLabel) || !tester.Focused("任务甲") {
		t.Fatal("the old review moved focus to a remounted workspace card")
	}
}

func workspaceReturnFocusFixture() *ui.Tester {
	first := application.Workspace{ID: "workspace", ServiceID: "service", ModuleID: "module", Path: `C:\synthetic\focus-first`, Branch: "feature/review"}
	second := first
	second.Path = `C:\synthetic\focus-second`
	state := &app{
		page: "tasks",
		taskUnit: taskController{state: taskState{tasks: []task{
			{id: "first", path: `C:\synthetic\task-first`, createdAt: "first", workspaces: []application.Workspace{first}},
			{id: "second", path: `C:\synthetic\task-second`, createdAt: "second", workspaces: []application.Workspace{second}},
		}}},
		settingsUnit: settingsController{state: settingsState{configJSON: `{}`}},
		workspaceUnit: workspaceController{state: workspaceState{workspaceGit: &workspaceGitState{health: map[string]domain.WorkspaceGitHealth{
			workspaceHealthPathKey(first.Path):  {State: domain.WorkspaceGitReady, DirtyFileCount: 1, PushState: domain.LocalPushPushed},
			workspaceHealthPathKey(second.Path): {State: domain.WorkspaceGitReady, DirtyFileCount: 2, PushState: domain.LocalPushPushed},
		}}}},
		snapshot: application.Snapshot{
			Home:     `C:\synthetic\home`,
			Services: []application.Service{{ID: "service", Name: "project", MasterBranch: "origin/main"}},
		},
	}
	return ui.NewTester(func() {
		p := setTheme(false)
		shell := state.desktopState()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.bg), style.Padding(12), style.Gap(12)).Children(func() {
			ui.Row().Style(style.Gap(8)).Children(func() {
				ui.Button("任务甲").OnClick(func() { state.openTaskIndex(0) })
				ui.Button("任务乙").OnClick(func() { state.openTaskIndex(1) })
			})
			ui.DynamicOn(shell.page.Get, func(page desktopPageKey) {
				if page.workspaceReview != nil {
					state.renderWorkspaceReviewPage(p)
					return
				}
				ui.DynamicOn(shell.route.Get, func(_ desktopRoute) {
					taskItem := state.taskUnit.currentTask()
					state.workspaceHealthLine(p, taskItem, taskItem.workspaces[0], "review-focus")
				})
			})
		})
		desktopLayer(shell, func() *workspaceHistoryState { return state.workspaceUnit.state.workspaceHistory }, func() {
			state.renderWorkspaceHistoryDialog(p)
		})
	}, 800, 600)
}

func clickWorkspaceFocusControl(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	if err := tester.Click(label); err != nil {
		t.Fatal(err)
	}
}

func focusWorkspaceReturnControl(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	if err := tester.Focus(label); err != nil {
		t.Fatal(err)
	}
}

func assertWorkspaceFocusRing(t *testing.T, tester *ui.Tester, label string, visible bool) {
	t.Helper()
	button, found := tester.Find(label)
	if !found {
		t.Fatalf("cannot find %q to verify focus appearance", label)
	}
	theme := nativeDesktopTheme(false)
	ring := theme.Focus.Over(theme.Background)
	expected := color.RGBA{R: ring.R, G: ring.G, B: ring.B, A: ring.A}
	frame := tester.Image()
	matching := 0
	bounds := frame.Bounds()
	for y := max(bounds.Min.Y, int(button.Y)-4); y < min(bounds.Max.Y, int(button.Y+button.H)+4); y++ {
		for x := max(bounds.Min.X, int(button.X)-4); x < min(bounds.Max.X, int(button.X+button.W)+4); x++ {
			if frame.RGBAAt(x, y) == expected {
				matching++
			}
		}
	}
	if actual := matching >= 4; actual != visible {
		t.Errorf("%q has visible focus ring = %t (%d matching pixels), want %t", label, actual, matching, visible)
	}
}

func assertWorkspaceFocusTooltipRestarts(t *testing.T, tester *ui.Tester, label, tooltip string) {
	t.Helper()
	if tester.HasExactText(tooltip) {
		t.Error("the pointer is outside, but the opener shows its focus tooltip")
	}
	if err := tester.Hover(label); err != nil {
		t.Fatal(err)
	}
	tester.Advance(100 * time.Millisecond)
	if tester.HasExactText(tooltip) {
		t.Error("the restored opener's hover tooltip opened before the usual delay")
	}
	tester.Advance(700 * time.Millisecond)
	if !tester.HasExactText(tooltip) {
		t.Error("the opener no longer shows its hover tooltip")
	}
}
