package desktop

import (
	"math"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// Reveal the exact line of a wrapped match using the native text layout.
// React to accepted search navigation and to the first layout of a block.
func revealDocumentFindRichText(element ui.Element, key, text string, baseOffset int, find *documentFindState, scroll *ui.ScrollState) {
	if find == nil {
		return
	}
	size := element.Size()
	type revealState struct {
		width float32
		rev   uint64
	}
	ui.Watch(func() revealState { return revealState{size.Get().Width, find.revision()} }, func(_, _ revealState) {
		applyDocumentFindRichTextReveal(element, key, text, baseOffset, find, scroll)
	})
}

func applyDocumentFindRichTextReveal(element ui.Element, key, text string, baseOffset int, find *documentFindState, scroll *ui.ScrollState) {
	hit, ok := find.activeInBlock(key)
	if find.lastReveal == find.navigation || !ok || hit.start < baseOffset || hit.start >= baseOffset+len(text) {
		return
	}
	local := hit.start - baseOffset
	caret := ui.TextCaretPosition{Index: utf8.RuneCountInString(text[:local]), Affinity: ui.TextDownstream}
	bounds, laidOut := element.TextCaretBounds(caret)
	if !laidOut {
		return
	}
	find.lastReveal = find.navigation
	if scroll == nil || find.viewport.H <= 0 {
		element.ScrollIntoView(ui.ScrollIntoViewOptions{})
		return
	}
	top, bottom := bounds.Y, bounds.Y+bounds.H
	margin := minFloat32(12, find.viewport.H/4)
	delta := float32(0)
	if top < find.viewport.Y+margin {
		delta = top - (find.viewport.Y + margin)
	} else if bottom > find.viewport.Y+find.viewport.H-margin {
		delta = bottom - (find.viewport.Y + find.viewport.H - margin)
	}
	if math.Abs(float64(delta)) > .5 {
		scroll.ScrollBy(0, delta)
	}
}
