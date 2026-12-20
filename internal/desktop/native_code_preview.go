package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

// nativeCodePreviewState owns one bounded, read-only editor for one visible
// document. Its owner can remount the same state without losing navigation.
type nativeCodePreviewState struct {
	identity string
	source   string
	view     *codeeditor.State
}

func (s *nativeCodePreviewState) bind(identity, filename, source string) *codeeditor.State {
	if s.view == nil || s.identity != identity || s.source != source {
		buffer := codeeditor.NewBufferPreservingLineEndings(source)
		buffer.SetLanguage(textEditorLanguage(filename))
		s.view = &codeeditor.State{
			Buffer:      buffer,
			ReadOnly:    true,
			LineNumbers: codeeditor.LineNumbersOn,
			Label:       filename,
		}
		s.identity, s.source = identity, source
	}
	s.view.ReadOnly = true
	s.view.LineNumbers = codeeditor.LineNumbersOn
	return s.view
}

func renderNativeCodePreview(p palette, owner *nativeCodePreviewState, identity, filename, source, key string) ui.Element {
	return renderNativeCodePreviewView(p, owner.bind(identity, filename, source), key)
}

func renderNativeCodePreviewView(p palette, view *codeeditor.State, key string, theme ...*codeeditor.Theme) ui.Element {
	return nativeCodePreviewFrame(p, key).Children(func() {
		TextEditor(p, view, theme...).Style(style.Grow(1), style.Width(style.Fill))
	})
}

func nativeCodePreviewFrame(p palette, key string) ui.Element {
	return ui.Box().Key(key).Style(style.Width(style.Fill), style.MinHeight(0), style.Padding(5), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8))
}
