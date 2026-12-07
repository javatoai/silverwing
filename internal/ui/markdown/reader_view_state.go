package markdownui

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	code "github.com/egoist/mygo/ui/editor"
)

// ReaderViewState contains only presentation values. Hosts can retain it while
// releasing the reader's resources; it never grants access to a document path.
type ReaderViewState struct {
	DocumentID                   string
	Mode                         Mode
	Zoom                         float32
	ScrollX, ScrollY             float32
	SourceScrollX, SourceScrollY float32
}

func (s *ReaderState) GetViewState() ReaderViewState {
	if s == nil {
		return ReaderViewState{}
	}
	x, y := s.sourceScroll.X, float32(s.sourceScroll.Y)
	if s.sourceView != nil {
		position := s.sourceView.ScrollPosition()
		x, y = float32(position.X), float32(position.Y)
	}
	scrollX, scrollY := s.previewScroll()
	return ReaderViewState{DocumentID: s.document.ID, Mode: s.mode, Zoom: s.zoom,
		ScrollX: scrollX, ScrollY: scrollY, SourceScrollX: x, SourceScrollY: y}
}

func (s *ReaderState) RestoreViewState(state ReaderViewState) error {
	if s == nil || s.closed {
		return ErrClosed
	}
	if state.DocumentID != s.document.ID {
		return ErrStale
	}
	if state.Mode != Preview && state.Mode != Source {
		return fmt.Errorf("unknown read-only Markdown mode %d", state.Mode)
	}
	for _, value := range []float32{state.Zoom, state.ScrollX, state.ScrollY, state.SourceScrollX, state.SourceScrollY} {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return fmt.Errorf("invalid Markdown reader viewport")
		}
	}
	if state.Zoom <= 0 {
		return fmt.Errorf("invalid Markdown reader zoom")
	}
	s.SetMode(state.Mode)
	s.zoom = min(3, max(.5, state.Zoom))
	s.restorePreviewScroll(state.ScrollX, state.ScrollY)
	s.sourceScroll = code.ScrollPosition{X: max(0, state.SourceScrollX), Y: float64(max(0, state.SourceScrollY))}
	if s.sourceView != nil {
		s.sourceView.SetScrollPosition(s.sourceScroll)
	}
	s.publish()
	return nil
}

func (s *ReaderState) previewScroll() (float32, float32) {
	if s.restoreScroll != nil {
		return s.restoreScroll.X, s.restoreScroll.Y
	}
	return s.scroll.X(), s.scroll.Y()
}

func (s *ReaderState) restorePreviewScroll(x, y float32) {
	x, y = max(0, x), max(0, y)
	s.restoreScroll = &ui.Point{X: x, Y: y}
	s.scroll.ScrollTo(x, y)
}

func (s *ReaderState) ensureSourceView() {
	if s.sourceView != nil {
		return
	}
	s.sourceView = &code.State{Buffer: code.NewBufferPreservingLineEndings(s.document.Source), ReadOnly: true, Label: "Markdown 源码只读预览", NoScrollPastEnd: true}
	s.sourceView.SetScrollPosition(s.sourceScroll)
}
