package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/workspace"
)

// Keep version identity aligned with the actual split. Navigation belongs to
// the old half and reading actions to the new half when both have enough room.
// Narrow/extreme splits retain a separate action row instead of clipping labels.
func workspaceDiffHeader(p palette, state *workspaceHistoryState, comparison *workspace.WorkspaceFileComparison, ratio func() float32, navigation func(func() float32), reading func()) ui.Element {
	c := ui.Current()
	header := ui.Column().Key("workspace-diff-header").Style(s.Width(s.Fill), s.MinWidth(0), s.NoShrink(true), s.Gap(0), s.Background(p.soft)).Label("差异阅读操作栏")
	size := header.Size()
	width := func() float32 {
		if measured := size.Get().Width; measured > 0 {
			return measured
		}
		return c.Size().Get().Width
	}
	oldWidth := func() s.Length { return s.Percent(ratio() * 100) }
	compact := ui.NewMemo(func() bool {
		part, width := ratio(), width()
		return min(width*part, width*(1-part)) >= 280
	})
	oldTitle, newTitle := workspaceDiffSideLabels(state, comparison)
	header.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Height(22), s.NoShrink(true), s.Align(s.Center),
			s.When(compact, s.Height(30))).Children(func() {
			ui.Row().Style(s.Width(oldWidth), s.MinWidth(0), s.NoShrink(true), s.Padding(0, 6), s.Gap(5), s.Align(s.Center)).Children(func() {
				label(oldTitle, 10, p.muted).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Overflow(s.Clip)).Tooltip(workspaceDiffSideTooltip(state, comparison, true))
				ui.Show(compact, func() { navigation(width) })
			})
			ui.Box().Style(s.Width(1), s.NoShrink(true), s.Background(p.line))
			ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(0, 6), s.Gap(5), s.Align(s.Center)).Children(func() {
				label(newTitle, 10, p.muted).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Overflow(s.Clip)).Tooltip(workspaceDiffSideTooltip(state, comparison, false))
				ui.Show(compact, reading)
			})
		})
		ui.Show(func() bool { return !compact.Get() }, func() {
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Height(30), s.NoShrink(true), s.Padding(0, 6), s.Gap(5), s.Align(s.Center)).Children(func() {
				navigation(width)
				ui.Spacer()
				reading()
			})
		})
	})
	return header
}
