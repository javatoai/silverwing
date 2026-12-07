package desktop

import (
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func normalizeNativeRichTextSpans(text string, spans []ui.Span) []ui.Span {
	copySpans := cloneNativeRichTextSpans(spans)
	if richTextSpansText(copySpans) == text {
		return copySpans
	}
	if text == "" {
		return nil
	}
	return []ui.Span{{Text: text}}
}

func cloneNativeRichTextSpans(spans []ui.Span) []ui.Span {
	return slices.Clone(spans)
}

func richTextSpansText(spans []ui.Span) string {
	var text strings.Builder
	for _, span := range spans {
		text.WriteString(span.Text)
	}
	return text.String()
}

func equalNativeRichTextSpans(a, b []ui.Span) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !equalNativeRichTextSpanStyle(a[i], b[i]) || a[i].Text != b[i].Text {
			return false
		}
	}
	return true
}

func equalNativeRichTextSpanStyle(a, b ui.Span) bool {
	return a.Style == b.Style && a.ObjectWidth == b.ObjectWidth &&
		a.ObjectHeight == b.ObjectHeight && a.ObjectDescent == b.ObjectDescent
}

// Keep equal constant run styles reusable. MyGo bundles compare by identity.
type nativeRichSpanStyle struct {
	family                    string
	size                      float32
	weight                    int
	color, background         s.Color
	italic, strike, underline bool
}

var nativeRichSpanStyles = struct {
	sync.Mutex
	values map[nativeRichSpanStyle]s.Attr
}{values: make(map[nativeRichSpanStyle]s.Attr)}

func (look nativeRichSpanStyle) attribute() s.Attr {
	nativeRichSpanStyles.Lock()
	defer nativeRichSpanStyles.Unlock()
	attr, ok := nativeRichSpanStyles.values[look]
	if !ok {
		attr = s.Of(s.Font(look.family), s.FontSize(look.size), s.FontWeight(look.weight),
			s.TextColor(look.color), s.Background(look.background), s.Italic(look.italic),
			s.Strikethrough(look.strike), s.Underline(look.underline))
		nativeRichSpanStyles.values[look] = attr
	}
	return attr
}

// The native shaper counts runes. Input services and the document model use
// UTF-16. Keep this translation at the editor's geometry boundary.
type nativeRichTextShape interface {
	CaretAt(ui.TextCaretPosition) (x, y, height float32)
	PositionAt(x, y float32) ui.TextCaretPosition
	MoveCaret(ui.TextCaretPosition, int) ui.TextCaretPosition
	PreviousBoundary(int) int
	NextBoundary(int) int
}

type nativeRichTextLayout struct {
	shape         nativeRichTextShape
	width, height float32
	zoom          float32
	units         []int
	selection     func(int, int) []ui.Rect
	paint         func(*ui.Painter, float32, float32, s.Color)
}

func shapeNativeRichText(text string, spans []ui.Span, font ui.Font, lineHeight, width, zoom float32) *nativeRichTextLayout {
	attrs := s.Of(s.Font(font.Family), s.FontSize(font.Size), s.FontWeight(font.Weight),
		s.Italic(font.Italic), s.FontFeatures(font.Features), s.LineHeight(lineHeight))
	layout := ui.ShapeRichText(spans, attrs, width/zoom)
	units := make([]int, 1, 1+utf8.RuneCountInString(text))
	unit := 0
	for _, r := range text {
		unit++
		if r > 0xFFFF {
			unit++
		}
		units = append(units, unit)
	}
	return &nativeRichTextLayout{
		shape: layout, width: layout.Width * zoom, height: layout.Height * zoom, units: units, zoom: zoom,
		selection: func(start, end int) []ui.Rect {
			formed := layout.Selection(start, end)
			rects := make([]ui.Rect, 0, len(formed))
			for _, r := range formed {
				rects = append(rects, ui.Rect{X: r.X * zoom, Y: r.Y * zoom, W: r.W * zoom, H: r.H * zoom})
			}
			return rects
		},
		paint: func(p *ui.Painter, x, y float32, color s.Color) {
			if zoom == 1 {
				p.TextSpans(layout, spans, x, y, color)
				return
			}
			p.Transform(ui.Scaling(zoom, zoom).Around(x, y), func() {
				p.TextSpans(layout, spans, x, y, color)
			})
		},
	}
}

func (l *nativeRichTextLayout) runeAt(unit int) int {
	i := sort.SearchInts(l.units, unit)
	if i < len(l.units) && l.units[i] == unit {
		return i
	}
	return max(0, i-1)
}

func (l *nativeRichTextLayout) unitAt(index int) int {
	return l.units[max(0, min(index, len(l.units)-1))]
}

func (l *nativeRichTextLayout) Size() (float32, float32) {
	return l.width, l.height
}

func (l *nativeRichTextLayout) CaretAt(position ui.TextCaretPosition) ui.Rect {
	position.Index = l.runeAt(position.Index)
	x, y, height := l.shape.CaretAt(position)
	return ui.Rect{X: x * l.zoom, Y: y * l.zoom, W: 1, H: height * l.zoom}
}

func (l *nativeRichTextLayout) PositionAt(point ui.Point) ui.TextCaretPosition {
	position := l.shape.PositionAt(point.X/l.zoom, point.Y/l.zoom)
	position.Index = l.unitAt(position.Index)
	return position
}

func (l *nativeRichTextLayout) IndexAt(point ui.Point) int {
	return l.PositionAt(point).Index
}

func (l *nativeRichTextLayout) MoveCaret(position ui.TextCaretPosition, direction int) ui.TextCaretPosition {
	position.Index = l.runeAt(position.Index)
	next := l.shape.MoveCaret(position, direction)
	next.Index = l.unitAt(next.Index)
	return next
}

func (l *nativeRichTextLayout) PreviousBoundary(unit int) int {
	return l.unitAt(l.shape.PreviousBoundary(l.runeAt(unit)))
}

func (l *nativeRichTextLayout) NextBoundary(unit int) int {
	return l.unitAt(l.shape.NextBoundary(l.runeAt(unit)))
}

func (l *nativeRichTextLayout) SelectionRects(r ui.TextInputRange) []ui.Rect {
	if r.Start == r.End {
		return nil
	}
	return l.selection(l.runeAt(r.Start), l.runeAt(r.End))
}

func normalizeNativeRichTextRange(text string, r ui.TextInputRange) ui.TextInputRange {
	limit := ui.UTF16Len(text)
	a, b := max(0, min(r.Start, limit)), max(0, min(r.End, limit))
	if a > b {
		a, b = b, a
	}
	startByte, endByte := ui.UTF16ByteOffset(text, a), ui.UTF16ByteOffset(text, b)
	return ui.TextInputRange{Start: ui.UTF16Len(text[:startByte]), End: ui.UTF16Len(text[:endByte])}
}

func replaceNativeRichTextSpans(text string, spans []ui.Span, start, end int, replacement string) []ui.Span {
	spans = normalizeNativeRichTextSpans(text, spans)
	startByte, endByte := ui.UTF16ByteOffset(text, start), ui.UTF16ByteOffset(text, end)
	style := nativeRichTextStyleAt(spans, startByte)
	result := make([]ui.Span, 0, len(spans)+2)
	appendNativeRichTextSlice(&result, spans, 0, startByte, false)
	if replacement != "" {
		style.Text = replacement
		result = append(result, style)
	}
	appendNativeRichTextSlice(&result, spans, endByte, len(text), false)
	result = mergeNativeRichTextSpans(result)
	candidate := text[:startByte] + replacement + text[endByte:]
	if richTextSpansText(result) != candidate {
		return normalizeNativeRichTextSpans(candidate, nil)
	}
	return result
}

func nativeRichTextStyleAt(spans []ui.Span, byteOffset int) ui.Span {
	if len(spans) == 0 {
		return ui.Span{}
	}
	position := 0
	for i, span := range spans {
		end := position + len(span.Text)
		if byteOffset <= end || i == len(spans)-1 {
			span.Text = ""
			return span
		}
		position = end
	}
	return ui.Span{}
}

func appendNativeRichTextSlice(dst *[]ui.Span, spans []ui.Span, startByte, endByte int, marked bool) {
	if startByte >= endByte {
		return
	}
	position := 0
	for _, span := range spans {
		spanStart, spanEnd := position, position+len(span.Text)
		position = spanEnd
		left, right := max(startByte, spanStart), min(endByte, spanEnd)
		if left >= right {
			continue
		}
		part := span
		part.Text = span.Text[left-spanStart : right-spanStart]
		if marked {
			part.Style = s.Of(part.Style, s.WavyUnderline(true))
		}
		*dst = append(*dst, part)
	}
}

func nativeRichTextMarkedSpans(text string, spans []ui.Span, mark *ui.TextInputRange) []ui.Span {
	spans = normalizeNativeRichTextSpans(text, spans)
	if mark == nil || mark.Start >= mark.End {
		return spans
	}
	r := normalizeNativeRichTextRange(text, *mark)
	startByte, endByte := ui.UTF16ByteOffset(text, r.Start), ui.UTF16ByteOffset(text, r.End)
	result := make([]ui.Span, 0, len(spans)+2)
	appendNativeRichTextSlice(&result, spans, 0, startByte, false)
	appendNativeRichTextSlice(&result, spans, startByte, endByte, true)
	appendNativeRichTextSlice(&result, spans, endByte, len(text), false)
	return mergeNativeRichTextSpans(result)
}

func mergeNativeRichTextSpans(spans []ui.Span) []ui.Span {
	if len(spans) < 2 {
		return spans
	}
	merged := make([]ui.Span, 0, len(spans))
	for _, span := range spans {
		if span.Text == "" {
			continue
		}
		if n := len(merged); n > 0 && equalNativeRichTextSpanStyle(merged[n-1], span) {
			merged[n-1].Text += span.Text
			continue
		}
		merged = append(merged, span)
	}
	return merged
}

func nativeRichTextDiff(oldText, newText string) (start, end int, replacement string, changed bool) {
	if oldText == newText {
		return 0, 0, "", false
	}
	oldRunes, newRunes := []rune(oldText), []rune(newText)
	prefix := 0
	for prefix < len(oldRunes) && prefix < len(newRunes) && oldRunes[prefix] == newRunes[prefix] {
		prefix++
	}
	oldEnd, newEnd := len(oldRunes), len(newRunes)
	for oldEnd > prefix && newEnd > prefix && oldRunes[oldEnd-1] == newRunes[newEnd-1] {
		oldEnd--
		newEnd--
	}
	start = ui.UTF16Len(string(oldRunes[:prefix]))
	end = ui.UTF16Len(string(oldRunes[:oldEnd]))
	replacement = string(newRunes[prefix:newEnd])
	return start, end, replacement, true
}

func absNativeRichTextFloat(value float32) float32 { return float32(math.Abs(float64(value))) }

func nativeRichTextUTF16Length(text string) int { return len(utf16.Encode([]rune(text))) }

func nativeRichTextValidSpanText(text string) bool { return utf8.ValidString(text) }
