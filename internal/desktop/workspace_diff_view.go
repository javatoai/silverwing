package desktop

import (
	"strconv"
	"strings"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type workspaceDiffIdentity struct {
	comparison       *workspace.WorkspaceFileComparison
	path             string
	kind             domain.WorkspaceGitFileChangeKind
	language         workspace.WorkspaceFileLanguage
	oldContent       *workspace.WorkspaceFilePreviewContent
	newContent       *workspace.WorkspaceFilePreviewContent
	oldText          string
	newText          string
	oldTruncated     bool
	newTruncated     bool
	comparisonCutoff bool
}

// workspaceDiffRendererState is deliberately only the user's reading state.
// It never retains the rendered source text or MyGO buffers, so changing
// files cannot keep whole historical snapshots alive in the session cache.
type workspaceDiffRendererState struct {
	NativeOldX, NativeNewX float32
	NativeScrollY          float64
	HasNativeScroll        bool
	RowsOldX, RowsNewX     float32
	RowsScrollY            float32
	HasRowsScroll          bool
	RowsAnchorSource       int
	RowsAnchorFraction     float32
	RowsAnchorValid        bool
	RowsExpanded           []workspaceDiffSourceRange
	RowsContextOnly        bool
	RowsChangedOnly        bool
	RowsActive             bool
	HunkIndex              int
	HunkSelected           bool
	InitialPositioned      bool
	Collapsed              bool
	CollapseKnown          bool
	NativeRestorePending   bool
	NativeRestoreVertical  bool
	NativeRestoreCursor    int
	NativeRestoreSide      editor.DiffSide
}

func (identity workspaceDiffIdentity) matches(other workspaceDiffIdentity) bool {
	return identity.comparison == other.comparison && identity.path == other.path && identity.kind == other.kind && identity.language == other.language &&
		identity.oldContent == other.oldContent && identity.newContent == other.newContent &&
		identity.oldText == other.oldText && identity.newText == other.newText &&
		identity.oldTruncated == other.oldTruncated && identity.newTruncated == other.newTruncated &&
		identity.comparisonCutoff == other.comparisonCutoff
}

func workspaceDiffRendererKey(state *workspaceHistoryState) string {
	if state == nil {
		return ""
	}
	return strings.Join([]string{
		state.TaskSessionKey,
		workspaceReviewComparisonKey(state),
		state.SelectedOldPath,
		state.SelectedPath,
		string(state.SelectedKind),
	}, "\x00")
}

func workspaceDiffRendererStateFor(state *workspaceHistoryState, key string) *workspaceDiffRendererState {
	if state == nil || key == "" {
		return nil
	}
	if state.DiffRendererStates == nil {
		state.DiffRendererStates = make(map[string]*workspaceDiffRendererState)
	}
	if saved := state.DiffRendererStates[key]; saved != nil {
		return saved
	}
	saved := &workspaceDiffRendererState{}
	state.DiffRendererStates[key] = saved
	return saved
}

func (state *workspaceHistoryState) activateWorkspaceDiffRenderer(key string) *workspaceDiffRendererState {
	if state == nil || key == "" {
		return nil
	}
	if state.ActiveDiffRendererKey != key {
		state.ActiveDiffRendererKey = key
		if saved := workspaceDiffRendererStateFor(state, key); saved != nil {
			state.DiffHunkIndex = saved.HunkIndex
			state.DiffHunkSelected = saved.HunkSelected
		}
	}
	return workspaceDiffRendererStateFor(state, key)
}

func (state *workspaceHistoryState) saveActiveWorkspaceDiffRenderer() {
	if state == nil || state.ActiveDiffRendererKey == "" {
		return
	}
	saved := workspaceDiffRendererStateFor(state, state.ActiveDiffRendererKey)
	if saved == nil {
		return
	}
	if view := state.NativeDiff; view != nil {
		syncWorkspaceNativeHunk(state, view)
		saved.RowsActive = false
		if !view.singlePane {
			state.SplitRatio = firstNonZeroSplitRatio(view.view.SplitPercent/100, state.SplitRatio)
		}
		if !saved.NativeRestorePending {
			position := view.view.ScrollPosition()
			saved.NativeOldX, saved.NativeNewX, saved.NativeScrollY = position.OldX, position.NewX, position.Y
			saved.HasNativeScroll = true
		}
		saved.InitialPositioned = view.positioned
		saved.Collapsed, saved.CollapseKnown = view.collapsed, view.collapseKnown
	} else if view := state.DiffRows; view != nil {
		saved.RowsActive = true
		saved.RowsOldX, saved.RowsNewX = view.lastSharedX, view.lastSharedX
		saved.RowsScrollY = view.lastSharedY
		saved.HasRowsScroll = true
		saved.RowsAnchorSource, saved.RowsAnchorFraction = view.sourceAnchor()
		saved.RowsAnchorValid = len(view.rows) > 0
		saved.RowsExpanded = append([]workspaceDiffSourceRange(nil), view.expanded...)
		saved.RowsContextOnly, saved.RowsChangedOnly = view.contextOnly, view.changedOnly
	}
	saved.HunkIndex = state.DiffHunkIndex
	saved.HunkSelected = state.DiffHunkSelected
}

func (state *workspaceHistoryState) resetWorkspaceDiffView() {
	if state == nil {
		return
	}
	state.saveActiveWorkspaceDiffRenderer()
	state.NativeDiff = nil
	state.NativeDiffIdentity = nil
	state.DiffHunkIndex = 0
	state.DiffHunkSelected = false
	state.ActiveDiffRendererKey = ""
}

// workspaceNativeDiffView opts in only when the service returned both exact,
// complete sources and the synchronous MyGO diff stays within the same bounds
// as the developer-tools diff view. Every other comparison keeps its row data.
func (s *app) workspaceNativeDiffView(state *workspaceHistoryState, comparison *workspace.WorkspaceFileComparison) *diffNativeViewState {
	if state == nil || comparison == nil {
		return nil
	}
	language := workspace.WorkspaceFileLanguageFromPath(state.SelectedPath)
	if state.Preview != nil {
		language = state.Preview.Language
	}
	identity := workspaceDiffIdentity{
		comparison:       comparison,
		path:             state.SelectedPath,
		kind:             state.SelectedKind,
		language:         language,
		oldContent:       comparison.OldContent,
		newContent:       comparison.NewContent,
		comparisonCutoff: comparison.Truncated,
	}
	if comparison.OldContent != nil {
		identity.oldText = comparison.OldContent.Text
		identity.oldTruncated = comparison.OldContent.Truncated
	}
	if comparison.NewContent != nil {
		identity.newText = comparison.NewContent.Text
		identity.newTruncated = comparison.NewContent.Truncated
	}
	if state.NativeDiffIdentity == nil || !state.NativeDiffIdentity.matches(identity) {
		state.resetWorkspaceDiffView()
		state.NativeDiffIdentity = &identity
	}
	rendererKey := workspaceDiffRendererKey(state)
	saved := state.activateWorkspaceDiffRenderer(rendererKey)

	singlePane := state.SelectedKind == domain.WorkspaceGitAdded && state.Mode != workspaceReviewDiffWindowMode
	// Source CHANGED_LINES is a strict row filter, not collapsed context.
	// The existing numbered row renderer preserves the service line numbers.
	if state.ChangedLinesOnly && state.SelectedKind != domain.WorkspaceGitAdded {
		if state.NativeDiff != nil {
			state.saveActiveWorkspaceDiffRenderer()
		}
		state.NativeDiff = nil
		return nil
	}
	sources := workspaceNativeDiffSourcesForKind
	if state.Mode == workspaceReviewDiffWindowMode {
		sources = workspaceReviewDiffWindowSources
	}
	oldText, newText, eligible := sources(comparison, state.SelectedKind)
	if !eligible {
		state.NativeDiff = nil
		return nil
	}
	if state.NativeDiff == nil {
		state.NativeDiff = newDiffNativeViewState(oldText, newText)
		state.NativeDiff.view.ScrollPastEnd = state.Mode != workspaceReviewDiffWindowMode
		if state.Mode == workspaceReviewDiffWindowMode {
			mods, key := workspaceReviewDiffHunkShortcut()
			// Let the popup take these two keys after focus settles in a pane.
			state.NativeDiff.view.Bindings = []editor.Binding{{Mods: mods, Key: key}, {Mods: mods | ui.Shift, Key: key}}
		}
		state.NativeDiff.view.KeepScrollbars = true
		if hunks, ok := workspacePreparedDiffHunks(comparison); ok {
			state.NativeDiff.view.SetPreparedHunks(hunks)
		}
		state.NativeDiff.view.SplitPercent = 100 * firstNonZeroSplitRatio(state.SplitRatio, .5)
		if saved != nil {
			saved.NativeRestorePending = false
			state.NativeDiff.view.ExpandUnchanged = !saved.Collapsed
			if saved.HunkSelected && !singlePane {
				// Initialize before GoToHunk so the SDK restores the caret now,
				// rather than queuing it after this frame's saved scroll.
				state.NativeDiff.view.Run(editor.MoveDocStart)
				state.NativeDiff.goToHunk(saved.HunkIndex)
			}
			if saved.HasNativeScroll {
				position := editor.DiffScrollPosition{OldX: saved.NativeOldX, NewX: saved.NativeNewX}
				if !saved.RowsActive {
					position.Y = saved.NativeScrollY
				}
				state.NativeDiff.view.SetScrollPosition(position)
				// GoToHunk also reveals its caret. Restore pixels after that
				// first layout, unless a new input has moved the caret meanwhile.
				if saved.HunkSelected && !singlePane {
					saved.NativeRestorePending = true
					saved.NativeRestoreVertical = !saved.RowsActive
					saved.NativeRestoreCursor, saved.NativeRestoreSide = state.NativeDiff.view.Cursor(), state.NativeDiff.view.ActiveSide()
				}
			}
			state.NativeDiff.positioned = saved.InitialPositioned || saved.HunkSelected
			state.NativeDiff.collapsed, state.NativeDiff.collapseKnown = saved.Collapsed, saved.CollapseKnown
		}
		syntax := workspaceFilePreviewLanguage(state.SelectedPath, language)
		state.NativeDiff.view.Old.SetLanguage(syntax)
		state.NativeDiff.view.New.SetLanguage(syntax)
	}
	state.NativeDiff.singlePane = singlePane
	state.SplitRatio = firstNonZeroSplitRatio(state.NativeDiff.view.SplitPercent/100, state.SplitRatio)
	return state.NativeDiff
}

// workspacePreparedDiffHunks projects the already computed Git rows onto
// the native buffers using the line ranges of MyGO's read-only diff.
func workspacePreparedDiffHunks(comparison *workspace.WorkspaceFileComparison) ([]editor.DiffHunk, bool) {
	if comparison == nil || comparison.Truncated {
		return nil, false
	}
	hunks := make([]editor.DiffHunk, 0)
	a, b := 0, 0
	var pending *editor.DiffHunk
	flush := func() {
		if pending != nil {
			pending.OldEnd, pending.NewEnd = a, b
			hunks = append(hunks, *pending)
			pending = nil
		}
	}
	for _, row := range comparison.Rows {
		if row.OldLine != nil && row.OldLine.LineNumber != a+1 || row.NewLine != nil && row.NewLine.LineNumber != b+1 {
			return nil, false
		}
		if workspaceComparisonRowChanged(row) {
			if pending == nil {
				pending = &editor.DiffHunk{OldStart: a, NewStart: b}
			}
		} else {
			flush()
		}
		if row.OldLine != nil {
			a++
		}
		if row.NewLine != nil {
			b++
		}
	}
	flush()
	return hunks, true
}

func workspaceNativeDiffSources(comparison *workspace.WorkspaceFileComparison) (oldText, newText string, ok bool) {
	return workspaceNativeDiffSourcesForKind(comparison, "")
}

func workspaceNativeDiffSourcesForKind(comparison *workspace.WorkspaceFileComparison, kind domain.WorkspaceGitFileChangeKind) (oldText, newText string, ok bool) {
	if comparison == nil || comparison.Truncated {
		return "", "", false
	}
	if kind == domain.WorkspaceGitAdded {
		if comparison.NewContent == nil || comparison.NewContent.Truncated {
			return "", "", false
		}
		return "", comparison.NewContent.Text, nativeDiffTextEligible(comparison.NewContent.Text)
	}
	if comparison.OldContent == nil || comparison.NewContent == nil || comparison.OldContent.Truncated || comparison.NewContent.Truncated {
		return "", "", false
	}
	oldText, newText = comparison.OldContent.Text, comparison.NewContent.Text
	return oldText, newText, nativeDiffTextEligible(oldText, newText)
}

func nativeDiffTextEligible(texts ...string) bool {
	bytes, lines := 0, 0
	for _, text := range texts {
		if strings.ContainsRune(text, '\r') {
			return false
		}
		bytes += len(text)
		lines += nativeDiffLineCount(text)
	}
	return bytes <= nativeDiffMaxBytes && lines <= nativeDiffMaxLines
}

func firstNonZeroSplitRatio(values ...float32) float32 {
	for _, value := range values {
		if value > 0 && value < 1 {
			return value
		}
	}
	return .5
}

func (s *app) renderWorkspaceNativeComparison(p palette, state *workspaceHistoryState, view *diffNativeViewState) {
	if state == nil || view == nil {
		return
	}
	singlePane := view.singlePane
	if !view.positioned {
		if singlePane {
			view.view.SetScrollPosition(editor.DiffScrollPosition{})
		} else if view.hunkCount() > 0 {
			view.view.Run(editor.MoveDocStart)
			view.goToHunk(0)
		}
		view.positioned = true
	}
	syncWorkspaceNativeHunk(state, view)
	observe := func() {
		ui.Watch(view.view.Viewport, func(reading, _ editor.DiffViewport) {
			if state.NativeDiff != view {
				return
			}
			if reading.Height > 0 {
				restoreWorkspaceNativeScroll(state, view)
			}
			state.saveActiveWorkspaceDiffRenderer()
		})
	}
	if singlePane {
		view.render(p, false, false)
		observe()
		return
	}
	view.view.SplitPercent = 100 * firstNonZeroSplitRatio(state.SplitRatio, view.view.SplitPercent/100)
	changes := state.historyChanges()
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Background(p.surface), style.Radius(7)).Children(func() {
		renderWorkspaceNativeControls(p, state, view)
		if state.Mode == workspaceReviewDiffWindowMode {
			mods, key := workspaceReviewDiffHunkShortcut()
			pane := ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
			pane.OnShortcut(mods, key, func() { workspaceReviewDiffMoveHunk(state, 1) })
			pane.OnShortcut(mods|ui.Shift, key, func() { workspaceReviewDiffMoveHunk(state, -1) })
			if overscroll := state.OnReviewDiffOverscroll; overscroll != nil {
				// The SDK handles scrolls over its panes and separators first.
				pane.OnScroll(func(event ui.ScrollEvent) bool { return scrollWorkspaceReviewNativeDiff(&view.view, event, overscroll) })
			}
			pane.Children(func() { view.render(p, state.ContextLinesOnly, false) })
			state.publishHistoryView()
		} else {
			view.render(p, state.ContextLinesOnly, false)
		}
		observe()
		ui.Watch(func() bool {
			changes.Get()
			return state.ContextLinesOnly
		}, func(collapse, _ bool) {
			if collapse != view.collapsed {
				view.applyOptions(p, collapse, false)
				view.view.Refresh()
			}
		})
	})
}

func workspaceDiffSideLabels(state *workspaceHistoryState, comparison *workspace.WorkspaceFileComparison) (string, string) {
	oldTitle, newTitle := "HEAD（修改前）", "工作区（当前）"
	if state != nil {
		switch state.CompareMode {
		case workspaceReviewMainline:
			oldTitle = "主分支基线"
			if state.Mode == workspaceReviewDiffWindowMode && !state.IncludeWorkingTree {
				newTitle = "当前提交"
			}
		case workspaceReviewCommits:
			oldTitle = "范围起点"
			newTitle = "所选提交"
			if state.Mode == workspaceReviewDiffWindowMode && state.SimulateOnMainline {
				oldTitle, newTitle = "主分支基线", "模拟结果"
			}
		case workspaceReviewUncommitted:
			oldTitle, newTitle = "HEAD（修改前）", "工作区（当前）"
		}
	}
	if comparison != nil {
		if comparison.OldContent != nil {
			switch comparison.OldContent.Origin {
			case workspace.PreviewOriginMainline:
				oldTitle = "主分支基线"
			case workspace.PreviewOriginBaseline:
				oldTitle = "范围起点"
			case workspace.PreviewOriginHead:
				oldTitle = "HEAD（修改前）"
			}
		}
		if comparison.NewContent != nil {
			switch comparison.NewContent.Origin {
			case workspace.PreviewOriginSelectedCommits:
				newTitle = "所选提交"
			case workspace.PreviewOriginWorktree:
				newTitle = "工作区（当前）"
			case workspace.PreviewOriginHead:
				newTitle = "当前提交"
			case workspace.PreviewOriginSimulated:
				newTitle = "模拟结果"
			}
		}
	}
	if state != nil {
		if state.DiffBaseLabel != "" {
			oldTitle = state.DiffBaseLabel
		}
		if state.DiffTargetLabel != "" {
			newTitle = state.DiffTargetLabel
		}
	}
	if state != nil && state.Mode == workspaceReviewDiffWindowMode {
		if state.SelectedKind == domain.WorkspaceGitAdded || state.SelectedKind == domain.WorkspaceGitUntracked {
			oldTitle += "（文件不存在）"
		} else if comparison == nil || comparison.OldContent == nil {
			oldTitle += "（内容不可用）"
		}
		if state.SelectedKind == domain.WorkspaceGitDeleted {
			newTitle += "（文件已删除）"
		} else if comparison == nil || comparison.NewContent == nil {
			newTitle += "（内容不可用）"
		}
	} else if comparison != nil {
		if comparison.OldContent == nil {
			oldTitle += "（文件不存在）"
		}
		if comparison.NewContent == nil {
			newTitle += "（文件已删除）"
		}
	}
	return oldTitle, newTitle
}

func workspaceDiffSideTooltip(state *workspaceHistoryState, comparison *workspace.WorkspaceFileComparison, old bool) string {
	oldTitle, newTitle := workspaceDiffSideLabels(state, comparison)
	parts := []string{newTitle}
	if old {
		parts[0] = oldTitle
	}
	if state != nil {
		if old {
			if state.BaselineRef != "" {
				parts = append(parts, "主分支引用："+state.BaselineRef)
			}
			if state.BaseCommit != "" {
				parts = append(parts, "基准提交："+state.BaseCommit)
			}
		} else if state.TargetCommit != "" {
			parts = append(parts, "目标快照："+state.TargetCommit)
		}
	}
	return strings.Join(parts, "\n")
}

func workspaceDiffHunkButton(key, text string, p palette, enabled func() bool, clicked func()) ui.Element {
	button := ui.ButtonBase().Key(key).Style(
		style.Width(26), style.Height(24), style.Align(style.Center), style.Justify(style.Center), style.Radius(6),
		style.Background(p.surface), style.Hover(style.Background(p.selected)), style.Disabled(style.Background(p.soft)),
	).Label(text).Tooltip(text).Disabled(func() bool { return !enabled() }).OnClick(clicked)
	button.Children(func() {
		name := "chevron-right"
		if text == "上一处" {
			name = "chevron-left"
		}
		icon(name, 14, p.text)
	})
	return button
}

func formatWorkspaceDiffCount(count int) string {
	return strconv.Itoa(count)
}
