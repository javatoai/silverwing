package markdownui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type embeddedLine struct {
	number, offset int
	text           string
}

// ContentOnly leaves scrolling with its host, including raw metadata navigation.
func (s *ReaderState) renderEmbeddedSource() {
	find := s.find
	view := find.view()
	source := ui.NewMemo(func() string {
		return strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s.presentation.Get().document.Source)
	})
	lines := ui.NewMemoFunc(func() []embeddedLine {
		offset := 0
		result := make([]embeddedLine, 0, strings.Count(source.Get(), "\n")+1)
		for number, text := range strings.Split(source.Get(), "\n") {
			result = append(result, embeddedLine{number + 1, offset, text})
			offset += len(text) + 1
		}
		return result
	}, nil)
	ui.Column().Key("embedded-markdown-source").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(0)).Selectable().
		ContextMenu(func(menu *ui.Menu) { menu.EditItems(); s.native.ContextMenu(menu) }).Children(func() {
		ui.For(lines, func(line embeddedLine) int { return line.number }, func(line embeddedLine) {
			el := ui.Spans(func() []ui.Span {
				return highlight([]ui.Span{{Text: line.text}}, 0, foldedMatches(line.text, view.query.Get()), style.RGBA(242, 178, 41, .35))
			}).Style(style.Font("monospace"), style.FontSize(14*s.zoom), style.MinHeight(20*s.zoom),
				style.Width(style.Fill), style.MinWidth(0), style.Wrap(true))
			size := el.Size()
			ui.Watch(func() [3]uint64 {
				height := uint64(max(0, size.Get().Height))
				return [3]uint64{height, view.position.Get().Request, s.presentation.Get().reveal}
			}, func(v, _ [3]uint64) {
				if v[0] == 0 {
					return
				}
				if s.revealLine > 0 || s.revealFragment != "" {
					at, ok := locationOffset(source.Peek(), s.revealLine, 1, s.revealFragment)
					if ok && at >= line.offset && at <= line.offset+len(line.text) {
						el.ScrollIntoView(ui.ScrollIntoViewOptions{})
						s.revealLine, s.revealFragment = 0, ""
					}
				}
				if hit, ok := find.revealFor(s.document.ID); ok && hit.start >= line.offset && hit.start <= line.offset+len(line.text) {
					el.ScrollIntoView(ui.ScrollIntoViewOptions{})
					find.revealed(hit)
				}
			})
		})
	})
}
