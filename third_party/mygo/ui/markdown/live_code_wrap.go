package markdown

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type codeWrapAnchor struct{ start, end int }

func codeWrapAnchorAt(document *parser.Document, index int) codeWrapAnchor {
	if syntax, ok := document.CodeSource(index); ok {
		return codeWrapAnchor{syntax.OpeningStart, syntax.OpeningEnd}
	}
	start := document.Block(index).Start
	return codeWrapAnchor{start, start}
}

func (s *EditorState) rememberCodeWrap(index int, wrapped *ui.Signal[bool]) {
	if s.codeWraps == nil {
		s.codeWraps = make(map[codeWrapAnchor]*ui.Signal[bool])
	}
	s.codeWrapVersion = s.snapshot.Version()
	s.codeWraps[codeWrapAnchorAt(s.view.doc, index)] = wrapped
}

// Code cards are recreated as the editor projects a new caret or source.
// Follow the opening delimiter through text edits before building those cards.
func (s *EditorState) syncCodeWraps(document *parser.Document) {
	if len(s.codeWraps) == 0 || s.codeWrapVersion == s.snapshot.Version() {
		return
	}
	changes, latest, ok := s.buffer.ChangesSince(s.codeWrapVersion)
	if latest.Version() != s.snapshot.Version() {
		return
	}
	s.codeWrapVersion = s.snapshot.Version()
	previous := s.codeWraps
	s.codeWraps = nil
	if !ok {
		return
	}
	mapped := make(map[codeWrapAnchor]*ui.Signal[bool], len(previous))
	for anchor, wrapped := range previous {
		var valid = true
		for _, batch := range changes {
			anchor, valid = mapCodeWrapAnchor(anchor, batch)
			if !valid {
				break
			}
		}
		if valid {
			mapped[anchor] = wrapped
		}
	}
	s.codeWraps = make(map[codeWrapAnchor]*ui.Signal[bool], len(mapped))
	for i := 1; i < document.Len() && len(s.codeWraps) < len(mapped); i++ {
		if document.Block(i).Kind != parser.CodeBlock {
			continue
		}
		anchor := codeWrapAnchorAt(document, i)
		if wrapped := mapped[anchor]; wrapped != nil {
			s.codeWraps[anchor] = wrapped
		}
	}
}

func mapCodeWrapAnchor(anchor codeWrapAnchor, changes []editor.Change) (codeWrapAnchor, bool) {
	delta := 0
	for _, change := range changes {
		if change.OldEnd <= anchor.start {
			delta = change.NewEnd - change.OldEnd
			continue
		}
		if change.OldStart >= anchor.end {
			break
		}
		return codeWrapAnchor{}, false
	}
	return codeWrapAnchor{anchor.start + delta, anchor.end + delta}, true
}
