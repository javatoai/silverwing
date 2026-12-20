package desktop

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func workspaceContinuousDiffTester(state *workspaceHistoryState) *ui.Tester {
	s := &app{}
	return ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			s.renderWorkspaceComparison(setTheme(false), state, state.Preview.Comparison, false)
		})
	}, 900, 460)
}

func TestWorkspaceReviewDiffHunksContinueAcrossFiles(t *testing.T) {
	for _, tc := range []struct{ name, separator string }{{"native", "\n"}, {"CRLF rows", "\r\n"}} {
		t.Run(tc.name, func(t *testing.T) {
			state := workspaceRowsControlsFixture(100, []int{8, 70}, tc.separator, 0)
			state.Mode = workspaceReviewDiffWindowMode
			var transitions []int
			state.NavigateReviewDiff = func(direction int) bool {
				transitions = append(transitions, direction)
				return true
			}
			tester := workspaceContinuousDiffTester(state)
			if label := workspaceReviewDiffHunkLabel(state); label != "1 / 2" {
				t.Fatalf("initial change label = %q", label)
			}
			if workspaceReviewDiffCanMoveHunk(state, -1, false) || !workspaceReviewDiffCanMoveHunk(state, -1, true) {
				t.Fatal("previous change at first change must depend on the previous file")
			}
			workspaceReviewDiffMoveHunk(state, 1)
			tester.Frame()
			if state.DiffHunkIndex != 1 || len(transitions) != 0 || workspaceReviewDiffHunkLabel(state) != "2 / 2" {
				t.Fatal("next change must reach the current file's second change first")
			}
			if state.NativeDiff != nil && state.NativeDiff.view.ScrollY() <= 0 || state.DiffRows != nil && state.DiffRows.newScroll.Y() <= 0 {
				t.Fatal("next change did not scroll its rows into view")
			}
			if workspaceReviewDiffCanMoveHunk(state, 1, false) || !workspaceReviewDiffCanMoveHunk(state, 1, true) {
				t.Fatal("next change at last change must depend on the next file")
			}
			mods, key := workspaceReviewDiffHunkShortcut()
			tester.Key(mods, key)
			if state.DiffHunkIndex != 1 || !slices.Equal(transitions, []int{1}) {
				t.Fatalf("next shortcut at last change moved to hunk %d, transitions %v", state.DiffHunkIndex, transitions)
			}
			tester.Key(mods|ui.Shift, key)
			if state.DiffHunkIndex != 0 || len(transitions) != 1 {
				t.Fatal("previous shortcut must reach the current file's first change first")
			}
			tester.Key(mods|ui.Shift, key)
			if state.DiffHunkIndex != 0 || !slices.Equal(transitions, []int{1, -1}) {
				t.Fatalf("previous shortcut at first change moved to hunk %d, transitions %v", state.DiffHunkIndex, transitions)
			}
			for _, label := range []string{"上一处", "下一处", "2 / 2"} {
				if tester.HasText(label) {
					t.Fatalf("the comparison content duplicated %q from the popup toolbar", label)
				}
			}
		})
	}
}

func TestWorkspaceReviewDiffWithNoHunksCanMoveAcrossFiles(t *testing.T) {
	state := &workspaceHistoryState{Mode: workspaceReviewDiffWindowMode}
	if workspaceReviewDiffCanMoveHunk(state, 1, false) || !workspaceReviewDiffCanMoveHunk(state, 1, true) {
		t.Fatal("a file without text differences must be navigable when another file follows it")
	}
	var step int
	state.NavigateReviewDiff = func(direction int) bool { step = direction; return true }
	workspaceReviewDiffMoveHunk(state, 1)
	if step != 1 || workspaceReviewDiffHunkLabel(state) != "无差异块" {
		t.Fatal("next change did not skip the no-hunk renderer")
	}
}

func TestWorkspaceReviewDiffWheelReachesFileEdges(t *testing.T) {
	for _, tc := range []struct{ name, separator string }{{"native", "\n"}, {"CRLF rows", "\r\n"}} {
		t.Run(tc.name, func(t *testing.T) {
			state := workspaceRowsControlsFixture(100, []int{15, 70}, tc.separator, 0)
			state.Mode = workspaceReviewDiffWindowMode
			var edgeEvents []float32
			state.OnReviewDiffOverscroll = func(event ui.ScrollEvent) bool {
				edgeEvents = append(edgeEvents, event.DY)
				return true
			}
			tester := workspaceContinuousDiffTester(state)
			point := ui.Point{X: 720, Y: 220}
			tester.Scroll(point, 0, 20)
			tester.Scroll(point, 0, 100000)
			if len(edgeEvents) != 0 {
				t.Fatalf("ordinary scrolling, including the last move to the edge, called overscroll %v", edgeEvents)
			}
			tester.Scroll(point, 0, 40)
			if !slices.Equal(edgeEvents, []float32{40}) {
				t.Fatalf("the next downward wheel at the file end did not reach navigation: %v", edgeEvents)
			}
			tester.Scroll(point, 0, -100000)
			tester.Scroll(point, 0, -40)
			if !slices.Equal(edgeEvents, []float32{40, -40}) {
				t.Fatalf("the next upward wheel at the file start did not reach navigation: %v", edgeEvents)
			}
		})
	}
}
