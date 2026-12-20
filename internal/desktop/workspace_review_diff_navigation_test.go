package desktop

import (
	"slices"
	"testing"
	"time"

	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/ui"
)

func TestWorkspaceReviewDiffNavigationFollowsVisibleFiles(t *testing.T) {
	first := workspace.CompareChange{Path: "first.go", Kind: "MODIFIED"}
	renamed := workspace.CompareChange{Path: "src/new.go", OldPath: "src/old.go", Kind: "RENAMED"}
	last := workspace.CompareChange{Path: "src/last.bin", Kind: "MODIFIED"}
	rows := []workspaceReviewNavigationRow{{File: first}, {Directory: &workspaceReviewTreeDirectory{}}, {File: renamed}, {File: last}}
	for _, tc := range []struct {
		from, want workspace.CompareChange
		direction  int
	}{
		{first, renamed, 1},
		{renamed, first, -1},
		{renamed, last, 1},
		{first, workspace.CompareChange{}, -1},
		{last, workspace.CompareChange{}, 1},
		{workspace.CompareChange{Path: renamed.Path}, workspace.CompareChange{}, 1},
	} {
		got, ok := workspaceReviewDiffAdjacentFile(rows, tc.from, tc.direction)
		if ok != (tc.want.Path != "") || !workspaceReviewSameFile(tc.want, got) {
			t.Errorf("navigate %v from %v yielded %v, %t; want %v", tc.direction, tc.from, got, ok, tc.want)
		}
	}
}

func TestWorkspaceReviewDiffWheelRequiresANewGestureAfterCrossing(t *testing.T) {
	var wheel workspaceReviewDiffWheel
	now := time.Unix(1, 0)
	var moves []int
	move := func(direction int) bool { moves = append(moves, direction); return true }
	for _, event := range []ui.ScrollEvent{
		{DX: 2}, {DX: 2, DY: 1}, {DY: 2, Mods: ui.Shift}, {DY: 2, Mods: ui.Ctrl},
	} {
		if wheel.navigate(now, event, move) {
			t.Errorf("overscroll took horizontal or modified input: %+v", event)
		}
	}
	wheel.navigate(now, ui.ScrollEvent{DY: 12, Momentum: true}, move)
	wheel.navigate(now, ui.ScrollEvent{DY: 12}, move)
	wheel.navigate(now.Add(100*time.Millisecond), ui.ScrollEvent{DY: 12}, move)
	wheel.navigate(now.Add(300*time.Millisecond), ui.ScrollEvent{DY: 12}, move)
	wheel.navigate(now.Add(310*time.Millisecond), ui.ScrollEvent{DY: -12}, move)
	wheel.navigate(now.Add(time.Second), ui.ScrollEvent{DY: -12}, move)
	if want := []int{1, -1, -1}; !slices.Equal(moves, want) {
		t.Fatalf("wheel navigations = %v, want %v", moves, want)
	}
}
