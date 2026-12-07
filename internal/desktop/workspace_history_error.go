package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The diagnostic scrolls separately from the retry button.
const workspaceHistoryPageErrorHeight float32 = 64

type workspaceHistoryDiagnosticState struct {
	message string
	scrolls map[string]*ui.ScrollState
}

func (s *app) renderWorkspaceHistoryPageError(p palette, state *workspaceHistoryState, key string) {
	changes := state.historyChanges()
	ui.DynamicOn(func() string { changes.Get(); return state.HistoryPageError }, func(message string) {
		diagnostic := &state.HistoryPageDiagnostic
		if diagnostic.message != message {
			diagnostic.message = message
			diagnostic.scrolls = nil
		}
		if message == "" {
			return
		}
		if diagnostic.scrolls == nil {
			diagnostic.scrolls = make(map[string]*ui.ScrollState)
		}
		scroll := diagnostic.scrolls[key]
		if scroll == nil {
			scroll = ui.NewScrollState()
			diagnostic.scrolls[key] = scroll
		}
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Height(workspaceHistoryPageErrorHeight), style.NoShrink(true), style.Gap(8), style.Padding(8, 10), style.Radius(8), style.Background(p.amberBg), style.Align(style.Center), style.Overflow(style.Clip)).Children(func() {
			ui.ScrollView().Key(key+"-history-diagnostic").Style(style.Grow(1), style.MinWidth(0), style.Height(workspaceHistoryPageErrorHeight-16)).TrackScroll(scroll).
				Label("提交历史错误详情").Children(func() {
				label("提交历史读取失败："+message, 11, p.danger).Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true)).Selectable()
			})
			ui.Row().Style(style.NoShrink(true), style.Align(style.Center)).Children(func() {
				action(key+"-history-retry", "refresh", "重试提交历史", p, false).
					Disabled(func() bool { changes.Get(); return state.HistoryLoading }).
					OnClick(func() { s.retryWorkspaceHistoryPage(state) })
			})
		})
	})
}
