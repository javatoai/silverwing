package desktop

import (
	"time"

	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/ui"
)

const workspaceReviewDiffLastHunk = -2

func (popup *workspaceReviewDiffWindow) bindNavigation(s *app, owner, target *workspaceHistoryState) {
	loading := func() bool {
		owner.historyChanges().Get()
		return popup.navigationQueued || owner.pendingReviewDiff != nil && owner.pendingReviewDiff.popup == popup
	}
	next := func(direction int) (workspace.CompareChange, bool) {
		var empty workspace.CompareChange
		if owner.ReviewDiffWindow != popup || popup.target.Peek() != target || !s.workspaceReviewPageVisible() || owner.FilesLoading ||
			target.CompareMode != owner.CompareMode || target.BaseCommit != owner.BaseCommit || target.TargetCommit != owner.TargetCommit {
			return empty, false
		}
		return workspaceReviewDiffAdjacentFile(workspaceReviewNavigation(owner).rows(owner), workspaceReviewCurrentFile(target), direction)
	}
	target.ReviewDiffNavigationLoading = loading
	target.CanNavigateReviewDiff = func(direction int) bool {
		if loading() {
			return false
		}
		_, ok := next(direction)
		return ok
	}
	target.NavigateReviewDiff = func(direction int) bool {
		if loading() {
			return false
		}
		if _, ok := next(direction); !ok {
			return false
		}
		popup.navigationQueued = true
		s.win.Update(func() {
			defer owner.publishHistoryView()
			popup.navigationQueued = false
			file, ok := next(direction)
			if !ok || loading() {
				return
			}
			if !workspaceReviewSameFile(file, workspaceReviewCurrentFile(owner)) {
				s.selectWorkspaceReviewFile(owner, file)
			}
			hunk := -1
			if direction < 0 {
				hunk = workspaceReviewDiffLastHunk
			}
			owner.pendingReviewDiff = &workspaceReviewDiffRequest{
				scope: workspaceReviewComparisonKey(owner), session: owner.DiffSessionID,
				change: file, hunk: hunk, popup: popup,
			}
			s.showPendingWorkspaceReviewDiff(owner)
		})
		return true
	}
	target.OnReviewDiffOverscroll = func(event ui.ScrollEvent) bool {
		return popup.wheel.navigate(ui.Current().Now(), event, target.NavigateReviewDiff)
	}
}

func workspaceReviewDiffAdjacentFile(rows []workspaceReviewNavigationRow, current workspace.CompareChange, direction int) (workspace.CompareChange, bool) {
	for _, row := range rows {
		if row.Directory == nil && workspaceReviewSameFile(row.File, current) {
			if index, ok := workspaceReviewNextFileRow(rows, current, direction > 0); ok {
				return rows[index].File, true
			}
			break
		}
	}
	return workspace.CompareChange{}, false
}

func workspaceReviewDiffLastHunkIndex(preview *workspace.WorkspaceGitFilePreview) int {
	index := -1
	if preview == nil || preview.Comparison == nil {
		return index
	}
	inHunk := false
	for _, row := range preview.Comparison.Rows {
		changed := workspaceComparisonRowChanged(row)
		if changed && !inHunk {
			index++
		}
		inHunk = changed
	}
	return index
}

type workspaceReviewDiffWheel struct {
	until     time.Time
	direction int
}

func (wheel *workspaceReviewDiffWheel) navigate(now time.Time, event ui.ScrollEvent, move func(int) bool) bool {
	if event.Mods != 0 || event.DY == 0 || max(event.DX, -event.DX) >= max(event.DY, -event.DY) {
		return false
	}
	if event.Momentum {
		return true
	}
	direction := 1
	if event.DY < 0 {
		direction = -1
	}
	// Consume the rest of a wheel burst after changing files. A new gesture
	// or a reversal can navigate again, even if the next file fits the pane.
	const wheelPause = 260 * time.Millisecond
	if direction == wheel.direction && now.Before(wheel.until) {
		wheel.until = now.Add(wheelPause)
		return true
	}
	if !move(direction) {
		return false
	}
	wheel.direction, wheel.until = direction, now.Add(wheelPause)
	return true
}
