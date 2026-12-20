package desktop

import (
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/ui"
)

type workspaceReviewDiffRequest struct {
	scope, session string
	change         workspace.CompareChange
	hunk           int
	origin         ui.Element
	popup          *workspaceReviewDiffWindow
}

func workspaceReviewCurrentFile(state *workspaceHistoryState) workspace.CompareChange {
	return workspace.CompareChange{Path: state.SelectedPath, OldPath: state.SelectedOldPath, Kind: string(state.SelectedKind)}
}

func workspaceReviewSameFile(a, b workspace.CompareChange) bool {
	return a.Path == b.Path && a.OldPath == b.OldPath && a.Kind == b.Kind
}

func (s *app) requestWorkspaceReviewDiff(state *workspaceHistoryState, file workspace.CompareChange, hunk int, origin ui.Element) {
	if !s.workspaceReviewPageVisible() || s.workspaceUnit.state.workspaceHistory != state || state.FilesLoading || file.Path == "" {
		return
	}
	if !workspaceReviewSameFile(file, workspaceReviewCurrentFile(state)) {
		s.selectWorkspaceReviewFile(state, file)
	}
	state.pendingReviewDiff = &workspaceReviewDiffRequest{
		scope: workspaceReviewComparisonKey(state), session: state.DiffSessionID,
		change: file, hunk: hunk, origin: origin,
	}
	s.showPendingWorkspaceReviewDiff(state)
}

func (s *app) showPendingWorkspaceReviewDiff(state *workspaceHistoryState) {
	request := state.pendingReviewDiff
	if request == nil || state.PreviewLoading {
		return
	}
	state.pendingReviewDiff = nil
	if s.workspaceUnit.state.workspaceHistory != state || !s.workspaceReviewPageVisible() ||
		request.scope != workspaceReviewComparisonKey(state) || request.session != state.DiffSessionID ||
		!workspaceReviewSameFile(request.change, workspaceReviewCurrentFile(state)) ||
		(request.popup != nil && request.popup != state.ReviewDiffWindow) {
		return
	}
	preview := state.Preview
	if preview == nil {
		preview = &workspace.WorkspaceGitFilePreview{UnavailableReason: firstNonEmpty(state.Error, "文件差异暂不可用。")}
	}
	if popup := request.popup; popup != nil {
		target := newWorkspaceReviewDiffTarget(state, preview, request.hunk)
		popup.window.Update(func() {
			if state.ReviewDiffWindow == popup && workspaceReviewSameFile(request.change, workspaceReviewCurrentFile(state)) &&
				request.scope == workspaceReviewComparisonKey(state) && request.session == state.DiffSessionID {
				popup.bindNavigation(s, state, target)
				popup.showTarget(target, request.hunk)
			}
		})
		return
	}
	s.showWorkspaceReviewDiffWindow(state, preview, request.hunk, func(byPointer bool) {
		s.restoreWorkspaceReviewDiffFocus(state, request, byPointer)
	})
}

func (s *app) restoreWorkspaceReviewDiffFocus(state *workspaceHistoryState, request *workspaceReviewDiffRequest, byPointer bool) {
	if s.workspaceUnit.state.workspaceHistory == state && s.workspaceReviewPageVisible() &&
		request.scope == workspaceReviewComparisonKey(state) && request.origin.Focused() {
		request.origin.Focus(ui.FocusOptions{WithoutIndicator: byPointer, PreventScroll: true})
	}
}

func (s *app) cancelWorkspaceReviewDiff(state *workspaceHistoryState) {
	state.pendingReviewDiff = nil
	s.closeWorkspaceReviewDiffWindow(state)
}
