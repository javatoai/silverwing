package desktop

import (
	"slices"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

// Embedded sources use the same editor without introducing another document or
// save path. Each mounted block retains its editor while search results change.
func renderReadonlyTextEditor(p palette, identity, language, source, label string, zoom float32, find *documentFindState, findKey string) ui.Element {
	root := ui.Box().Key(identity).Style(s.Width(s.Fill), s.MinWidth(0))
	owner := nativeCodePreviewState{}
	view := owner.bind(identity, language, source)
	lang := textEditorLanguage("snippet." + language)
	if lang == nil {
		lang = codeeditor.LanguageNamed(language)
	}
	view.Buffer.SetLanguage(lang)
	view.Label, view.FitContent, view.SoftWrap = label, true, true
	view.Font.Size = textEditorFontSize * max(float32(.5), zoom)
	view.LineHeight = textEditorLineHeight
	view.FindHighlights = readonlyTextFindHighlights(source, find, findKey)
	root.Children(func() {
		editor := TextEditor(p, view).Style(s.Width(s.Fill), s.MinWidth(0))
		if find == nil {
			return
		}
		c := ui.Current()
		type searchUpdate struct {
			revision uint64
			laidOut  bool
		}
		ui.Watch(func() searchUpdate {
			return searchUpdate{find.revision(), view.Viewport().Width > 0}
		}, func(update, _ searchUpdate) {
			c.Post(func() {
				if !editor.Valid() || find.navigation != update.revision {
					return
				}
				highlights := readonlyTextFindHighlights(source, find, findKey)
				if !slices.Equal(view.FindHighlights, highlights) {
					view.FindHighlights = highlights
					view.Refresh()
				}
				if update.laidOut && find.shouldReveal(findKey) {
					hit, _ := find.activeInBlock(findKey)
					start := readonlyTextFindOffset(source, hit.start)
					top, height, _ := view.LineGeometry(view.Buffer.Pos(start).Line)
					editor.Reveal(ui.Rect{Y: float32(top), W: 1, H: height})
				}
			})
		})
	})
	return root
}

func readonlyTextFindHighlights(source string, find *documentFindState, key string) []codeeditor.FindHighlight {
	if find == nil {
		return nil
	}
	var highlights []codeeditor.FindHighlight
	for index, hit := range find.hits {
		if hit.block == key {
			highlights = append(highlights, codeeditor.FindHighlight{
				Start: readonlyTextFindOffset(source, hit.start), End: readonlyTextFindOffset(source, hit.end), Current: index == find.active,
			})
		}
	}
	return highlights
}

func readonlyTextFindOffset(source string, offset int) int {
	return textEditorProjectedByteOffset(source, utf8.RuneCountInString(source[:min(max(offset, 0), len(source))]))
}
