package markdown

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type editorInputKind uint8

const (
	editorKeyDown editorInputKind = iota + 1
	editorText
	editorCommand
	editorPointerDown
	editorPointerMove
	editorPointerUp
	editorScroll
	editorSelect
)

type editorInputEvent struct {
	Kind           editorInputKind
	Key            ui.Key
	Mods           ui.Modifiers
	X, Y           float32
	Button, Clicks int
	Text           string
	Start, End     int
}

func (s *EditorState) pointer(ev ui.PointerEvent) {
	var kind editorInputKind
	switch ev.Kind {
	case ui.PointerPress:
		kind = editorPointerDown
	case ui.PointerMove:
		kind = editorPointerMove
	case ui.PointerRelease:
		kind = editorPointerUp
	case ui.PointerCancel:
		s.dragging, s.linkPress, s.pressedLink = false, false, nil
		s.pressedTask = nil
		s.invalidate()
		return
	default:
		return
	}
	revision := s.revision.Peek()
	taken := s.input(editorInputEvent{Kind: kind, Mods: ev.Mods, X: ev.X, Y: ev.Y, Button: ev.Button, Clicks: ev.Clicks})
	if s.focusRequest {
		s.focusRequest = false
		s.Focus()
	}
	if taken && s.revision.Peek() == revision {
		switch {
		case kind == editorPointerUp:
			s.invalidate()
		case s.dragging:
			// Keep pointer-capture geometry stable until release, while
			// repainting the selection over the currently visible text.
			for _, run := range s.runs {
				if run.rect.Y+run.rect.H > s.rect.Y && run.rect.Y < s.rect.Y+s.rect.H {
					run.element.Repaint()
				}
			}
			s.root.Repaint()
		}
	}
}

func (s *EditorState) activateLink(in parser.Inline, mods ui.Modifiers) {
	anchor := s.root
	if r := s.sourceCaretRun(in.Start); r != nil && r.element.Valid() {
		anchor = r.element
	}
	if s.opts.OnLinkClick != nil && s.opts.OnLinkClick(in, mods, anchor) {
		return
	}
	if s.view.o.OnLink != nil {
		s.view.o.OnLink(in.Dest)
	} else if ui.SafeToOpen(in.Dest) {
		s.services.OpenURL(in.Dest)
	}
}

func (c *editorInputClient) ReadOnly() bool      { return c.state.opts.ReadOnly }
func (c *editorInputClient) NoInputMethod() bool { return false }

func (c *editorInputClient) Command(name string, run bool) bool {
	s := c.state
	switch name {
	case "copy", "selectAll":
	case "cut", "paste", "pasteAndMatchStyle", "delete", "undo", "redo":
		if s.opts.ReadOnly {
			return false
		}
	default:
		return false
	}
	if !run {
		return true
	}
	return s.input(editorInputEvent{Kind: editorCommand, Text: name})
}
