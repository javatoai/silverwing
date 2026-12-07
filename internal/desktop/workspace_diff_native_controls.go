package desktop

import (
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// The SDK's caret is the common navigation state for mouse selection, find,
// go-to-line, keyboard shortcuts and toolbar buttons. CurrentHunk also counts
// the preceding change while the caret is in unchanged source.
func syncWorkspaceNativeHunk(state *workspaceHistoryState, view *diffNativeViewState) bool {
	if state == nil || view == nil {
		return false
	}
	index, _ := view.view.CurrentHunk()
	selected := index >= 0
	changed := state.DiffHunkIndex != index || state.DiffHunkSelected != selected
	state.DiffHunkIndex, state.DiffHunkSelected = index, selected
	return changed
}

func restoreWorkspaceNativeScroll(state *workspaceHistoryState, view *diffNativeViewState) {
	saved := workspaceDiffRendererStateFor(state, state.ActiveDiffRendererKey)
	if saved == nil || !saved.NativeRestorePending {
		return
	}
	saved.NativeRestorePending = false
	if view.view.Cursor() != saved.NativeRestoreCursor || view.view.ActiveSide() != saved.NativeRestoreSide {
		return // An input since file restoration owns the new reading position.
	}
	position := view.view.ScrollPosition()
	position.OldX, position.NewX = saved.NativeOldX, saved.NativeNewX
	if saved.NativeRestoreVertical {
		position.Y = saved.NativeScrollY
	}
	view.view.SetScrollPosition(position)
}

func renderWorkspaceNativeControls(p palette, state *workspaceHistoryState, view *diffNativeViewState) {
	comparison := state.Preview.Comparison
	ratio := func() float32 { return firstNonZeroSplitRatio(view.view.Viewport().SplitPercent/100, state.SplitRatio) }
	hasHunks := func() bool { return view.view.Viewport().HunkCount > 0 }
	previousKey, nextKey, findKey := "Shift+Alt+F5", "Alt+F5", "Ctrl+F"
	if runtime.GOOS == "darwin" {
		previousKey, nextKey, findKey = "Shift+Cmd+F8", "Cmd+F8", "Cmd+F"
	}
	run := func(command editor.Command) {
		if view.view.Run(command) && (command == editor.PreviousHunk || command == editor.NextHunk) {
			view.view.Focus()
		}
	}
	workspaceDiffHeader(p, state, comparison, ratio, func(width func() float32) {
		workspaceDiffHunkButton("workspace-diff-hunk-previous", "上一处", p, hasHunks, func() {
			run(editor.PreviousHunk)
		}).Tooltip("上一处（" + previousKey + "，循环跳转）")
		ui.Text(func() string {
			reading := view.view.Viewport()
			switch {
			case reading.HunkCount == 0:
				return "无差异块"
			case reading.Hunk >= 0:
				return formatWorkspaceDiffCount(reading.Hunk+1) + " / " + formatWorkspaceDiffCount(reading.HunkCount)
			default:
				return formatWorkspaceDiffCount(reading.HunkCount) + " 处差异"
			}
		}).Style(s.FontSize(10), s.TextColor(p.muted), s.NoWrap(true), s.NoShrink(true))
		workspaceDiffHunkButton("workspace-diff-hunk-next", "下一处", p, hasHunks, func() {
			run(editor.NextHunk)
		}).Tooltip("下一处（" + nextKey + "，循环跳转）")
		ui.Show(func() bool { return width() >= 500 }, func() {
			ui.Text(func() string { added, _ := view.stats(); return "+" + formatWorkspaceDiffCount(added) }).
				Style(s.FontSize(10), s.TextColor(p.green), s.NoWrap(true), s.NoShrink(true))
			ui.Text(func() string { _, removed := view.stats(); return "−" + formatWorkspaceDiffCount(removed) }).
				Style(s.FontSize(10), s.TextColor(p.danger), s.NoWrap(true), s.NoShrink(true))
		})
	}, func() {
		workspaceNativeReadingButton(p, "workspace-native-find", "查找", "查找当前侧文本（"+findKey+"）").OnClick(func() {
			run(editor.Find)
		})
		workspaceNativeReadingButton(p, "workspace-native-goto-line", "跳到行", "跳到当前侧原始行（Ctrl+G）").OnClick(func() {
			run(editor.GoToLine)
		})
	})
}

func workspaceNativeReadingButton(p palette, key, title, tooltip string) ui.Element {
	button := ui.ButtonBase().Key(key).Style(
		s.Height(24), s.Padding(0, 8), s.NoShrink(true), s.Radius(6), s.Align(s.Center),
		s.Background(p.surface), s.Hover(s.Background(p.selected)),
	).Label(title).Tooltip(tooltip)
	button.Children(func() { label(title, 10, p.text).Style(s.NoWrap(true)) })
	return button
}
