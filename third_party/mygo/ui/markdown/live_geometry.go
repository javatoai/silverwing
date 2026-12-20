package markdown

import (
	"sort"

	"github.com/egoist/mygo/internal/text"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// editorTextLayout translates the UTF-16 geometry used by the input
// method client to the native 1.0 text shaper's rune coordinates.
type editorTextLayout struct {
	native *text.Layout
	units  []int
}

func shapeEditorText(spans []ui.Span, font ui.Font, lineHeight float32, shape ui.TextShape, units []int) *editorTextLayout {
	attrs := style.Of(style.Font(font.Family), style.FontSize(font.Size), style.FontWeight(style.Weight(font.Weight)),
		style.Italic(font.Italic), style.LineHeight(lineHeight))
	return &editorTextLayout{ui.ShapeRichTextWith(spans, attrs, shape), units}
}

func (l *editorTextLayout) runeAt(unit int) int {
	k := sort.SearchInts(l.units, unit)
	if k < len(l.units) && l.units[k] == unit {
		return k
	}
	return max(k-1, 0)
}

func (l *editorTextLayout) unitAt(runeIndex int) int {
	return l.units[max(0, min(runeIndex, len(l.units)-1))]
}

func (l *editorTextLayout) CaretAt(p ui.TextCaretPosition) ui.Rect {
	p.Index = l.runeAt(p.Index)
	x, y, h := l.native.CaretAt(p)
	return ui.Rect{X: x, Y: y, W: 1, H: h}
}

func (l *editorTextLayout) PositionAt(p ui.Point) ui.TextCaretPosition {
	pos := l.native.PositionAt(p.X, p.Y)
	pos.Index = l.unitAt(pos.Index)
	return pos
}

func (l *editorTextLayout) MoveCaret(p ui.TextCaretPosition, direction int) ui.TextCaretPosition {
	p.Index = l.runeAt(p.Index)
	pos := l.native.MoveCaret(p, direction)
	pos.Index = l.unitAt(pos.Index)
	return pos
}

func (l *editorTextLayout) PreviousBoundary(unit int) int {
	return l.unitAt(l.native.PreviousBoundary(l.runeAt(unit)))
}

func (l *editorTextLayout) NextBoundary(unit int) int {
	return l.unitAt(l.native.NextBoundary(l.runeAt(unit)))
}

func (l *editorTextLayout) SelectionRects(r ui.TextInputRange) []ui.Rect {
	rects := l.native.Selection(l.runeAt(r.Start), l.runeAt(r.End))
	if len(rects) == 0 {
		return nil
	}
	result := make([]ui.Rect, len(rects))
	for i, rect := range rects {
		result[i] = ui.Rect{X: rect.X, Y: rect.Y, W: rect.W, H: rect.H}
	}
	return result
}
