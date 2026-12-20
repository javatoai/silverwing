package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
	"silverwing-go/internal/filelanguage"
)

const textEditorFontSize float32 = 13
const textEditorLineHeight float32 = 20.0 / textEditorFontSize

// TextEditor is the shared native source editor. Its owner keeps the State and
// Buffer: rendering and successful saves never replace their navigation,
// selections, composition or undo history. Options remain the owner's, with a
// common font, line height and theme colors bound by MyGo.
//
// A supplied theme lets a projection add its own token marks to the shared
// palette. Buffer offsets, including selections, are UTF-8 byte offsets.
func TextEditor(p palette, state *codeeditor.State, theme ...*codeeditor.Theme) ui.Element {
	if state.Buffer != nil {
		language := state.Buffer.Language()
		if language != nil && language.Tokenizer != nil {
			if background := textEditorBackgroundLanguage(language); background != language {
				state.Buffer.SetLanguage(background)
			}
		}
	}
	if state.Font.Family == "" {
		state.Font.Family = "monospace"
	}
	if state.Font.Size == 0 {
		state.Font.Size = textEditorFontSize
	}
	if state.LineHeight == 0 {
		state.LineHeight = textEditorLineHeight
	}
	state.Theme = textEditorTheme(p)
	if len(theme) > 0 && theme[0] != nil {
		state.Theme = theme[0]
	}
	return codeeditor.View(state)
}

func textEditorBackgroundLanguage(language *codeeditor.Language) *codeeditor.Language {
	if language == nil || language.Tokenizer == nil {
		return language
	}
	if _, custom := language.Tokenizer.(codeeditor.HighlighterFunc); custom {
		return language
	}
	copy := *language
	copy.Tokenizer = codeeditor.HighlighterFunc(func(snapshot codeeditor.Snapshot, invalidate func()) codeeditor.Highlighter {
		return codeeditor.NewBackgroundTokenHighlighter(language.Tokenizer, snapshot, invalidate)
	})
	return &copy
}

// textEditorLanguage keeps ordinary files and Git previews on the same language
// mapping. Unknown extensions deliberately have no highlighter.
func textEditorLanguage(filename string) *codeeditor.Language {
	return workspaceFilePreviewLanguage(filename, filelanguage.SourceEditorOverride(filename))
}

// textEditorTheme uses the application's reading surface and syntax colors.
func textEditorTheme(p palette) *codeeditor.Theme {
	color := func(light, classic, dark string) s.Color {
		if p.classicWhite {
			return s.Hex(classic)
		}
		return s.LightDark(s.Hex(light), s.Hex(dark))
	}
	ink := func(light, dark float32) s.Color {
		return s.LightDark(s.RGBA(0, 0, 0, light), s.RGBA(255, 255, 255, dark))
	}
	accent := func(light, classic, dark float32) s.Color {
		if p.classicWhite {
			return p.blue.Alpha(classic)
		}
		return s.LightDark(p.blue.Alpha(light), p.blue.Alpha(dark))
	}
	find := s.LightDark(s.RGBA(179, 133, 67, .22), s.RGBA(232, 184, 109, .2))
	currentFind := s.LightDark(s.RGBA(179, 133, 67, .36), s.RGBA(232, 184, 109, .38))
	inserted := s.LightDark(s.Hex("#20523d"), p.green)
	if p.classicWhite {
		find, currentFind = s.RGBA(230, 160, 40, .22), s.RGBA(230, 160, 40, .42)
		inserted = p.green
	}
	theme := &codeeditor.Theme{
		Background: color("#e8ebef", "#fcfcfd", "#18181d"), Text: color("#232a34", "#2a2a33", "#d6d6de"),
		LineNumber: color("#4d596b", "#858591", "#858592"), ActiveLineNumber: color("#3c485a", "#4a4a55", "#b9b9c6"),
		ActiveLine: ink(.03, .035),
		Selection:  accent(.17, .22, .28), InactiveSelection: accent(.10, .11, .13), Cursor: p.blue,
		IndentGuide: ink(.09, .08), ActiveIndentGuide: ink(.24, .22),
		WrapGuide: ink(.07, .06), Whitespace: color("#667181", "#93939f", "#8c8c99"),
		MatchingBracket: ink(.28, .3), Occurrence: ink(.065, .075),
		Match: find, CurrentMatch: currentFind,
		Added: p.green, Deleted: p.danger, Modified: p.blue,
	}
	keyword := color("#54407e", "#7c3bd6", "#b99cf7")
	typ := color("#235667", "#0a708b", "#7dcfe0")
	function := color("#314e7a", "#2a5bd7", "#8fb4ff")
	str := color("#345536", "#367b24", "#a9d48f")
	number := color("#754125", "#b24d16", "#f2a679")
	comment := color("#435062", "#6c6c79", "#8b8b98")
	tag := color("#82364c", "#c8264f", "#f590a8")
	for kind, value := range map[codeeditor.TokenKind]s.Color{
		codeeditor.TokenKeyword: keyword, codeeditor.TokenType: typ,
		codeeditor.TokenFunction: function, codeeditor.TokenString: str,
		codeeditor.TokenNumber: number, codeeditor.TokenConstant: number,
		codeeditor.TokenComment: comment, codeeditor.TokenOperator: color("#435164", "#555a6b", "#a0a5b8"),
		codeeditor.TokenPunctuation: color("#424e63", "#646879", "#8a8e9e"), codeeditor.TokenTag: tag,
		codeeditor.TokenAttribute: color("#6f4727", "#975e0a", "#e8c482"), codeeditor.TokenProperty: function,
		codeeditor.TokenEscape: typ, codeeditor.TokenMeta: keyword, codeeditor.TokenRegexp: str,
		codeeditor.TokenHeading: function, codeeditor.TokenCode: str, codeeditor.TokenLink: function,
		codeeditor.TokenText: theme.Text, codeeditor.TokenVariable: theme.Text,
		codeeditor.TokenInserted: inserted, codeeditor.TokenDeleted: tag, codeeditor.TokenInvalid: tag,
	} {
		theme.Tokens[kind].Color = value
	}
	theme.Tokens[codeeditor.TokenHeading].Bold = true
	theme.Tokens[codeeditor.TokenStrong].Bold = true
	theme.Tokens[codeeditor.TokenEmphasis].Italic = true
	return theme
}
