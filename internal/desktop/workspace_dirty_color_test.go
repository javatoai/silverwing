package desktop

import (
	"fmt"
	"image/color"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func TestWorkspaceDirtySummaryColorsByCount(test *testing.T) {
	for _, dark := range []bool{false, true} {
		themeName := "light"
		if dark {
			themeName = "dark"
		}
		test.Run(themeName, func(test *testing.T) {
			state := workspaceDirtyColorApp([]int{0, 1, 12})
			tester := workspaceDirtyColorTester(state, dark, 640, []int{0, 1, 12})
			palette := colors(dark)
			for _, count := range []int{0, 1, 12} {
				text := fmt.Sprintf("本地未提交 %d", count)
				background, foreground := palette.surface, palette.text
				if count > 0 {
					background, foreground = palette.amberBg, palette.amber
				}
				assertWorkspaceControlColors(test, tester, text, background, foreground)
			}
			assertWorkspaceControlColors(test, tester, "提交历史", palette.surface, palette.text)
			assertWorkspaceControlColors(test, tester, "已推送", palette.soft, palette.muted)
			saveFrameworkReadingFixture(test, tester, "workspace-dirty-colors-"+themeName)
		})
	}
}

func TestWorkspaceDirtySummaryInteractionColors(test *testing.T) {
	for _, dark := range []bool{false, true} {
		test.Run(fmt.Sprintf("dark-%t", dark), func(test *testing.T) {
			state := workspaceDirtyColorApp([]int{1})
			tester := workspaceDirtyColorTester(state, dark, 640, []int{1})
			palette := colors(dark)
			text := "本地未提交 1"
			rect, found := tester.Find(text)
			if !found {
				test.Fatal("missing local diff button")
			}
			tester.MoveTo(rect.Center())
			assertWorkspaceControlColors(test, tester, text, palette.soft, palette.amber)
			tester.PressButton(rect.Center(), 0, 1)
			assertWorkspaceControlColors(test, tester, text, palette.selected, palette.amber)
			outside := ui.Point{X: 639, Y: 359}
			tester.MoveTo(outside)
			tester.ReleaseButton(outside, 0)
			state.busy = true
			state.refreshDesktop()
			tester.Frame()
			rect, _ = tester.Find("本地未提交 1")
			disabledForeground := s.RGB(
				uint8((int(palette.surface.R)+int(palette.muted.R))/2),
				uint8((int(palette.surface.G)+int(palette.muted.G))/2),
				uint8((int(palette.surface.B)+int(palette.muted.B))/2),
			)
			assertWorkspaceControlColors(test, tester, "本地未提交 1", palette.surface, disabledForeground)
			if button, ok := tester.AccessByRole(ui.RoleButton, text); !ok || !button.Disabled {
				test.Fatal("busy local diff button is not disabled in the accessibility tree")
			}
			tester.MoveTo(rect.Center())
			assertWorkspaceControlColors(test, tester, "本地未提交 1", palette.surface, disabledForeground)
			tester.PressButton(rect.Center(), 0, 1)
			assertWorkspaceControlColors(test, tester, "本地未提交 1", palette.surface, disabledForeground)
			tester.ReleaseButton(rect.Center(), 0)
			tester.ClickAt(rect.Center())
			if state.workspaceUnit.state.workspaceHistory != nil {
				test.Fatal("busy local diff button opened the review")
			}
		})
	}
}

func TestWorkspaceDirtySummaryRefreshAndReviewFocusReturn(test *testing.T) {
	item := application.Workspace{ID: "workspace", ServiceID: "service", ModuleID: "module", Path: `C:\synthetic\dirty-refresh`}
	taskItem := task{id: "task", path: `C:\synthetic\task`, createdAt: "created", groupID: "group", workspaces: []application.Workspace{item}}
	state := &app{
		taskUnit: taskController{state: taskState{selected: 0,
			tasks: []task{taskItem}}},
		settingsUnit: settingsController{state: settingsState{configJSON: `{}`}},
		workspaceUnit: workspaceController{state: workspaceState{workspaceGit: &workspaceGitState{health: map[string]domain.WorkspaceGitHealth{workspaceHealthPathKey(item.Path): {
			State: domain.WorkspaceGitReady, DirtyFileCount: 1, PushState: domain.LocalPushPushed,
		}}}}},
		page:     "tasks",
		snapshot: application.Snapshot{Home: `C:\synthetic\home`},
	}
	tester := ui.NewTester(func() {
		palette := setTheme(false)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.DynamicOn(state.desktopState().page.Get, func(page desktopPageKey) {
				if page.workspaceReview != nil {
					state.renderWorkspaceReviewPage(palette)
					return
				}
				state.workspaceHealthLine(palette, taskItem, item, "refresh-focus")
			})
		})
	}, 640, 400)
	assertWorkspaceControlColors(test, tester, "本地未提交 1", colors(false).amberBg, colors(false).amber)
	if err := tester.Click("本地未提交 1"); err != nil {
		test.Fatal(err)
	}
	review := state.workspaceUnit.state.workspaceHistory
	if review == nil || review.CompareMode != workspaceReviewUncommitted {
		test.Fatal("nonzero local count did not open local-only review")
	}
	state.backWorkspaceReview(review)
	tester.Frame()
	tester.Frame()
	if state.workspaceUnit.state.workspaceReviewFocusReturn != nil || !tester.Focused("本地未提交 1") {
		test.Fatal("back did not restore focus to the local diff button")
	}

	health := state.workspaceUnit.state.workspaceGit.health[workspaceHealthPathKey(item.Path)]
	health.DirtyFileCount = 0
	state.workspaceUnit.state.workspaceGit.health[workspaceHealthPathKey(item.Path)] = health
	state.refreshDesktop()
	tester.Frame()
	if tester.HasText("本地未提交 1") {
		test.Fatal("refresh retained the stale local change count")
	}
	tester.MoveTo(ui.Point{X: 639, Y: 399})
	assertWorkspaceControlColors(test, tester, "本地未提交 0", colors(false).surface, colors(false).text)
}

func workspaceDirtyColorApp(counts []int) *app {
	health := make(map[string]domain.WorkspaceGitHealth, len(counts))
	for index, count := range counts {
		item := application.Workspace{Path: fmt.Sprintf(`C:\synthetic\dirty-%d`, index)}
		health[workspaceHealthPathKey(item.Path)] = domain.WorkspaceGitHealth{
			State: domain.WorkspaceGitReady, DirtyFileCount: count, PushState: domain.LocalPushPushed,
		}
	}
	return &app{
		workspaceUnit: workspaceController{state: workspaceState{workspaceGit: &workspaceGitState{health: health}}},
	}
}

func workspaceDirtyColorTester(state *app, dark bool, width int, counts []int) *ui.Tester {
	return ui.NewTester(func() {
		palette := setTheme(dark)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
			for index := range counts {
				item := application.Workspace{Path: fmt.Sprintf(`C:\synthetic\dirty-%d`, index)}
				ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(8), s.BorderWidth(1), s.BorderColor(palette.line), s.Radius(8), s.Background(palette.surface)).Children(func() {
					label(fmt.Sprintf("工作区 %d", index+1), 12, palette.text)
					state.workspaceHealthLine(palette, task{}, item, fmt.Sprintf("dirty-%d", index))
				})
			}
		})
	}, float32(width), 360)
}

func assertWorkspaceControlColors(test *testing.T, tester *ui.Tester, text string, background, foreground s.Color) {
	test.Helper()
	rect, found := tester.Find(text)
	if !found {
		test.Fatalf("missing workspace control %q", text)
	}
	column := int(math.Round(float64(rect.X))) + 4
	row := int(math.Round(float64(rect.Y + rect.H/2)))
	actualBackground := tester.Image().RGBAAt(column, row)
	wantBackground := color.RGBA{R: background.R, G: background.G, B: background.B, A: background.A}
	if actualBackground != wantBackground {
		test.Fatalf("%q background=%v, want %v", text, actualBackground, wantBackground)
	}
	if !workspaceControlHasForeground(tester, rect, foreground) {
		test.Fatalf("%q does not render foreground color %v", text, foreground)
	}
}

func workspaceControlHasForeground(tester *ui.Tester, rect ui.Rect, foreground s.Color) bool {
	frame := tester.Image()
	expected := color.RGBA{R: foreground.R, G: foreground.G, B: foreground.B, A: foreground.A}
	for column := int(math.Round(float64(rect.X))) + 9; column < int(math.Round(float64(rect.X+rect.W)))-9; column++ {
		for row := int(math.Round(float64(rect.Y))) + 1; row < int(math.Round(float64(rect.Y+rect.H)))-1; row++ {
			pixel := frame.RGBAAt(column, row)
			if pixel.A == expected.A &&
				math.Abs(float64(pixel.R)-float64(expected.R)) <= 1 &&
				math.Abs(float64(pixel.G)-float64(expected.G)) <= 1 &&
				math.Abs(float64(pixel.B)-float64(expected.B)) <= 1 {
				return true
			}
		}
	}
	return false
}
