package desktop

import (
	"path/filepath"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Shared by unknown formats and failed native previews. The view knows nothing
// about task validation or the platform launcher; its owner supplies the action.
func materialsPreviewFallback(p palette, path, reason string, busy func() bool, open func()) {
	disabled := func() bool { return open == nil || busy() }
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(12), style.Padding(24)).Children(func() {
		icon("file", 28, p.muted)
		label(filepath.Base(path), 14, p.text).Style(style.FontWeight(600), style.Wrap(true))
		label(reason, 13, p.muted).Style(style.Wrap(true))
		action("materials-preview-open-external", "arrow", "使用系统应用打开", p, false).Disabled(disabled).
			OnClick(func() {
				if !disabled() {
					open()
				}
			})
	})
}

func (s *app) renderMaterialsPreviewFallback(p palette, reason string) {
	changes := s.desktopState().changes
	busy := func() bool {
		changes.Get()
		return s.materialsSystemOpenBusy(nil)
	}
	materialsPreviewFallback(p, s.materialsUnit.state.documentPath, reason, busy, func() {
		s.act("document.open", s.taskUnit.currentTask().id, "", "", s.materialsUnit.state.documentPath, "", nil)
	})
}
