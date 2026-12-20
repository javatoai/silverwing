package desktop

import (
	"runtime"
	"strings"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const workspaceReviewDiffWindowMode = "review-diff-window"

type workspaceReviewDiffWindow struct {
	window           *mygo.Window
	target           *ui.Signal[*workspaceHistoryState]
	onClose          func(byPointer bool)
	keyboardClose    bool
	navigationQueued bool
	wheel            workspaceReviewDiffWheel
}

func (s *app) showWorkspaceReviewDiffWindow(state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview, hunk int, onClose func(byPointer bool)) {
	if state == nil || s.win == nil || s.win.IsDestroyed() || state.SelectedPath == "" {
		return
	}
	target := newWorkspaceReviewDiffTarget(state, preview, hunk)
	if popup := state.ReviewDiffWindow; popup != nil && !popup.window.IsDestroyed() {
		popup.onClose = onClose
		popup.window.Update(func() {
			if state.ReviewDiffWindow != popup {
				return
			}
			popup.bindNavigation(s, state, target)
			popup.showTarget(target, hunk)
			if popup.window.IsMinimized() {
				popup.window.Restore()
			}
			popup.window.Focus()
		})
		return
	}
	popup := &workspaceReviewDiffWindow{target: ui.NewSignal(target), onClose: onClose}
	state.ReviewDiffWindow = popup
	popup.bindNavigation(s, state, target)
	parent := s.win
	popup.window = mygo.NewWindow(mygo.WindowOptions{
		Parent: parent, Title: workspaceReviewDiffWindowTitle(target),
		Width: 1080, Height: 700, MinWidth: 520, MinHeight: 360,
		Content: ui.View(func() {
			c := ui.Current()
			shell := s.desktopState()
			s.bindDesktopTheme(c, shell, func() *mygo.Window { return popup.window })
			closeFromKeyboard := func() {
				popup.keyboardClose = true
				c.Post(popup.window.Close)
			}
			ui.Shortcut(0, ui.KeyEscape, closeFromKeyboard)
			if runtime.GOOS == "darwin" {
				ui.Shortcut(ui.Super, ui.KeyW, closeFromKeyboard)
			} else {
				ui.Shortcut(ui.Alt, ui.KeyF4, closeFromKeyboard)
			}
			mods, key := workspaceReviewDiffHunkShortcut()
			ui.Shortcut(mods, key, func() { workspaceReviewDiffMoveHunk(popup.target.Peek(), 1) })
			ui.Shortcut(mods|ui.Shift, key, func() { workspaceReviewDiffMoveHunk(popup.target.Peek(), -1) })
			type content struct {
				target       *workspaceHistoryState
				classicWhite bool
			}
			ui.DynamicOn(func() content { return content{popup.target.Get(), shell.usesClassicWhite()} }, func(view content) {
				s.renderWorkspaceReviewDiffTarget(desktopPaletteFor(view.classicWhite), view.target)
			})
		}),
	})
	_ = popup.window.SetIcon(applicationIcon)
	popup.window.OnClosed(func() {
		if state.ReviewDiffWindow != popup {
			return
		}
		state.ReviewDiffWindow = nil
		if request := state.pendingReviewDiff; request != nil && request.popup == popup {
			state.pendingReviewDiff = nil
			state.publishHistoryView()
		}
		if restore := popup.onClose; restore != nil && !parent.IsDestroyed() {
			parent.Update(func() {
				// Restore the control's indicator without activating the owner.
				// Windows may reactivate the owner after this callback.
				if state.ReviewDiffWindow == nil && !parent.IsDestroyed() {
					restore(!popup.keyboardClose)
				}
			})
		}
	})
}

func (s *app) closeWorkspaceReviewDiffWindow(state *workspaceHistoryState) {
	if state == nil {
		return
	}
	if popup := state.ReviewDiffWindow; popup != nil {
		state.ReviewDiffWindow = nil
		popup.window.Destroy()
	}
}

func (popup *workspaceReviewDiffWindow) showTarget(target *workspaceHistoryState, hunk int) {
	current := popup.target.Peek()
	if workspaceDiffRendererKey(current) == workspaceDiffRendererKey(target) && current.Preview == target.Preview && current.Error == target.Error {
		if hunk >= 0 {
			if view := current.NativeDiff; view != nil {
				view.goToHunk(hunk)
				syncWorkspaceNativeHunk(current, view)
			} else if rows := current.DiffRows; rows != nil && rows.goToHunk(hunk) {
				current.DiffHunkIndex, current.DiffHunkSelected = hunk, true
				rows.publishRowsView()
			}
		}
		return
	}
	target.ContextLinesOnly = current.ContextLinesOnly
	popup.window.SetTitle(workspaceReviewDiffWindowTitle(target))
	popup.target.Set(target)
}

func newWorkspaceReviewDiffTarget(state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview, hunk int) *workspaceHistoryState {
	target := &workspaceHistoryState{
		TaskID: state.TaskID, ServiceID: state.ServiceID, ModuleID: state.ModuleID, Path: state.Path,
		Mode: workspaceReviewDiffWindowMode, SelectedPath: state.SelectedPath, SelectedOldPath: state.SelectedOldPath, SelectedKind: state.SelectedKind,
		TaskSessionKey: state.TaskSessionKey, CompareMode: state.CompareMode, IncludeWorkingTree: state.IncludeWorkingTree,
		StartCommit: state.StartCommit, EndCommit: state.EndCommit, SimulateOnMainline: state.SimulateOnMainline,
		BaselineRef: state.BaselineRef, BaseCommit: state.BaseCommit, TargetCommit: state.TargetCommit,
		DiffBaseLabel: state.DiffBaseLabel, DiffTargetLabel: state.DiffTargetLabel,
		SplitRatio: .5, Preview: preview, Error: state.Error,
	}
	if hunk == workspaceReviewDiffLastHunk {
		hunk = workspaceReviewDiffLastHunkIndex(preview)
	}
	if hunk >= 0 {
		saved := workspaceDiffRendererStateFor(target, workspaceDiffRendererKey(target))
		saved.HunkIndex, saved.HunkSelected = hunk, true
	}
	return target
}

func workspaceReviewDiffWindowTitle(state *workspaceHistoryState) string {
	return "Git 对比 · " + workspaceReviewBaseName(state.SelectedPath) + " · Silverwing"
}

func (s *app) renderWorkspaceReviewDiffTarget(p palette, state *workspaceHistoryState) {
	c := ui.Current()
	path := state.SelectedPath
	if state.SelectedOldPath != "" && state.SelectedOldPath != path {
		path = state.SelectedOldPath + " → " + path
	}
	var comparison *workspace.WorkspaceFileComparison
	if state.Preview != nil {
		comparison = state.Preview.Comparison
	}
	notice := workspaceReviewDiffNotice(state)
	ui.Column().Key("workspace-review-diff-window").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.Background(p.bg)).Children(func() {
		ui.Row().Style(style.Height(42), style.Padding(0, 12), style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Gap(10), style.Align(style.Center)).Children(func() {
			renderWorkspaceReviewDiffNavigation(p, state)
			label(path, 12, p.text).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.FontWeight(600), style.Overflow(style.Clip)).Tooltip(path)
			label(workspaceChangeKindLabel(state.SelectedKind), 10, p.muted).Style(style.NoWrap(true), style.NoShrink(true))
			miniButton(p, "workspace-review-copy-context", "copy", "复制对比上下文", false).OnClick(func() {
				c.WriteClipboard(workspaceDiffContextText(state, comparison))
				c.Toast("已复制当前文件的对比上下文，分享前请核对内容")
			})
			if comparison != nil && len(comparison.Rows) > 0 {
				changes := state.historyChanges()
				ui.ButtonBase().Key("workspace-review-diff-context").Style(style.Height(26), style.Padding(0, 8), style.NoShrink(true), style.Radius(6), style.Align(style.Center), style.Background(p.soft), style.Hover(style.Background(p.selected))).
					Label("折叠或展开未改动内容").OnClick(func() {
					state.ContextLinesOnly = !state.ContextLinesOnly
					state.publishHistoryView()
				}).Children(func() {
					ui.Text(func() string {
						changes.Get()
						if state.ContextLinesOnly {
							return "展开未改动内容"
						}
						return "折叠未改动内容"
					}).Style(style.FontSize(11), style.TextColor(p.text), style.NoWrap(true))
				})
			}
		})
		ui.Divider()
		if comparison == nil {
			workspaceDiffHeader(p, state, nil, func() float32 { return .5 }, func(func() float32) {}, func() {})
			body := ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(12))
			if state.OnReviewDiffOverscroll != nil {
				body.OnScroll(state.OnReviewDiffOverscroll)
			}
			body.Children(func() {
				label(notice, 12, p.muted).Style(style.Wrap(true))
			})
			return
		}
		if notice != "" {
			label(notice, 11, p.amber).Style(style.Padding(6, 12), style.Wrap(true))
		}
		s.renderWorkspaceComparison(p, state, comparison, false)
	})
}

func renderWorkspaceReviewDiffNavigation(p palette, state *workspaceHistoryState) {
	adjacent := func(direction int) bool {
		return state.CanNavigateReviewDiff != nil && state.CanNavigateReviewDiff(direction)
	}
	loading := func() bool {
		return state.ReviewDiffNavigationLoading != nil && state.ReviewDiffNavigationLoading()
	}
	button := func(key, image, name, tip string, enabled func() bool, click func()) {
		b := ui.ButtonBase().Key(key).Label(name).Tooltip(tip).FocusRing(true).
			Disabled(func() bool { return !enabled() }).Style(style.Width(26), style.Height(26), style.Radius(6),
			style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.soft)), style.Disabled(style.Opacity(.45)))
		b.Children(func() { icon(image, 15, p.text) })
		b.OnClick(click)
	}
	ui.Row().Style(style.Gap(3), style.NoShrink(true), style.Align(style.Center)).Children(func() {
		button("workspace-diff-hunk-previous", "chevron-up", "上一处", "上一处改动，文件开头继续到上一个文件", func() bool {
			return !loading() && workspaceReviewDiffCanMoveHunk(state, -1, adjacent(-1))
		}, func() { workspaceReviewDiffMoveHunk(state, -1) })
		button("workspace-diff-hunk-next", "chevron", "下一处", "下一处改动，文件末尾继续到下一个文件", func() bool {
			return !loading() && workspaceReviewDiffCanMoveHunk(state, 1, adjacent(1))
		}, func() { workspaceReviewDiffMoveHunk(state, 1) })
		ui.Text(func() string {
			if loading() {
				return "正在读取…"
			}
			return workspaceReviewDiffHunkLabel(state)
		}).Style(style.MinWidth(48), style.FontSize(10), style.NoWrap(true), style.TextColor(p.muted))
	})
	ui.Row().Style(style.Gap(3), style.NoShrink(true), style.Align(style.Center)).Children(func() {
		button("workspace-review-diff-file-previous", "chevron-left", "上一个文件", "上一个文件", func() bool { return adjacent(-1) }, func() { state.NavigateReviewDiff(-1) })
		button("workspace-review-diff-file-next", "chevron-right", "下一个文件", "下一个文件", func() bool { return adjacent(1) }, func() { state.NavigateReviewDiff(1) })
	})
}

func workspaceReviewDiffNotice(state *workspaceHistoryState) string {
	if state.Preview == nil {
		if state.Error != "" {
			return state.Error
		}
		return "无法读取文件差异。"
	}
	preview := state.Preview
	if preview.UnavailableReason != "" {
		return preview.UnavailableReason
	}
	if preview.Comparison == nil && preview.Content != nil && preview.Content.Truncated {
		return "文件超过预览上限，无法生成完整左右对比。"
	}
	if preview.Notice != "" {
		if preview.Comparison == nil {
			if reason, found := strings.CutSuffix(preview.Notice, "，已显示可读取的文件内容。"); found {
				return reason + "。"
			}
		}
		return preview.Notice
	}
	if preview.Comparison == nil {
		return "无法生成文件差异。"
	}
	return workspaceFilePreviewTruncationMessage(preview, workspace.PreviewComparison)
}

// The task comparison window keeps both panes even when a file has only one
// version. A nil side here means the path was added or deleted, not a failed read.
func workspaceReviewDiffWindowSources(comparison *workspace.WorkspaceFileComparison, kind domain.WorkspaceGitFileChangeKind) (string, string, bool) {
	switch kind {
	case domain.WorkspaceGitAdded, domain.WorkspaceGitUntracked:
		return workspaceNativeDiffSourcesForKind(comparison, domain.WorkspaceGitAdded)
	case domain.WorkspaceGitDeleted:
		if comparison.OldContent != nil && !comparison.OldContent.Truncated && !comparison.Truncated {
			return comparison.OldContent.Text, "", nativeDiffTextEligible(comparison.OldContent.Text)
		}
		return "", "", false
	default:
		return workspaceNativeDiffSources(comparison)
	}
}
