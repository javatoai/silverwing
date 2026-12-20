package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) renderCodexAIBinding(p palette, state *codexAIState) {
	changed := s.desktopState().changes
	ui.DynamicOn(func() *codexAIRequest { changed.Get(); return state.requests["bind"] }, func(request *codexAIRequest) {
		if request == nil {
			return
		}
		canceling := func() bool { changed.Get(); return request.cancelRequested }
		ui.Row().Key("codex-ai-operation-bind").Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(func() string {
				if canceling() {
					return "正在取消，请等待清理完成…"
				}
				return "正在保存 Codex 关联…"
			}).Style(style.FontSize(10), style.TextColor(p.muted), style.Grow(1))
			codexAIAction("codex-ai-cancel-operation-bind", "close", "取消操作", p, false, canceling).OnClick(func() {
				if s.codexAIIdentityCurrent(state) && state.requests["bind"] == request && !request.cancelRequested {
					request.cancelRequested = true
					request.cancel()
					s.refreshDesktop()
				}
			})
		})
	})
}
