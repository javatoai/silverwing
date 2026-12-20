package markdown

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func isEditorContainer(kind parser.Kind) bool {
	return kind == parser.List || kind == parser.Item || kind == parser.Quote
}

// Containers retain their layout while individual leaves reveal source. Empty
// items are leaves too: their literal marker is an editable source range.
func (s *EditorState) walkEditingBlocks(parent int, visit func(int) bool) bool {
	d := s.view.doc
	for i := parent + 1; i < d.Block(parent).Next; i = d.Block(i).Next {
		b := d.Block(i)
		if isEditorContainer(b.Kind) && b.Next > i+1 {
			if !s.walkEditingBlocks(i, visit) {
				return false
			}
		} else if !visit(i) {
			return false
		}
	}
	return true
}

// The Editor uses source indentation and literal prefixes rather than the
// reader's generated numbering and item margins. Every child keeps the native
// block renderer; only simple text leaves split at physical source lines.
func (s *EditorState) containerBlock(i int, base spanStyle) {
	d := s.view.doc
	b := d.Block(i)
	start, end := s.blockRange(b)
	col := ui.Column().Key(start).Style(style.AlignSelf(style.Stretch))
	if b.Kind == parser.List {
		col.Role(ui.RoleList)
	} else if b.Kind == parser.Item {
		col.Role(ui.RoleListItem)
	} else if b.Kind == parser.Quote {
		base.color = s.view.th.QuoteText
		col.Style(style.BorderWidth(style.Pad(0, 0, 0, s.view.th.QuoteBarWidth).Logical()), style.BorderColor(s.view.th.QuoteBar), style.TextColor(base.color))
	}
	col.Children(func() {
		at, composed := start, false
		for j := i + 1; j < b.Next; j = d.Block(j).Next {
			if !s.projectionCurrent() {
				return
			}
			child := d.Block(j)
			a, z := s.blockRange(child)
			// A replacement crossing child boundaries is one virtual source
			// run, never duplicated under the still-parsed original children.
			crosses := s.composing && a < s.activeEnd && z > s.activeStart &&
				(s.activeStart < a || s.activeEnd > z)
			if crosses {
				if !composed {
					if at < s.activeStart {
						s.sourceBlock(at, s.activeStart, 0)
					}
					s.sourceBlock(s.activeStart, s.activeEnd, 0)
					composed = true
				}
				at = max(at, z, s.activeEnd)
				continue
			}
			if a > at {
				s.sourceBlock(at, a, 0)
			}
			if isEditorContainer(child.Kind) {
				s.containerBlock(j, base)
			} else if s.codeKeepsCard(j) {
				s.renderedBlock(j, base)
			} else if s.opts.InPlaceTables && child.Kind == parser.Table {
				if s.tableKeepsGrid(j) {
					s.tableBlock(j, base)
				} else {
					s.sourceBlock(a, z, j)
				}
			} else if s.opts.RenderedLinks && (child.Kind == parser.Paragraph || child.Kind == parser.Heading) && s.blockHasLinks(j) && !s.composing {
				s.renderedBlock(j, base)
			} else if child.Kind == parser.Paragraph || child.Kind == parser.Heading {
				s.containerText(j, base)
			} else if a == s.activeStart && z == s.activeEnd {
				s.sourceBlock(a, z, j)
			} else {
				s.renderedBlock(j, base)
			}
			at = max(at, z)
		}
		if !s.projectionCurrent() {
			return
		}
		if at < end || b.Next == i+1 {
			s.sourceBlock(at, end, 0)
		}
	})
}

func (s *EditorState) renderedBlock(i int, base spanStyle) {
	start, end := s.blockRange(s.view.doc.Block(i))
	wrap := ui.Column().Key(start).Style(style.AlignSelf(style.Stretch))
	b := &editorBlock{start: s.virtualOffset(start, false), end: s.virtualOffset(end, true), element: wrap}
	s.blocks = append(s.blocks, b)
	wrap.Draw(func(_ *ui.Painter, r ui.Rect) { b.rect = r })
	wrap.Children(func() {
		prefixEnd := s.view.doc.Block(i).Start
		if prefixEnd <= start {
			if s.imageCompositionLeaf(i) {
				s.renderImageComposition(i, base)
			} else {
				s.view.editBlock(i, false, base)
			}
			return
		}
		// Complex native children still need the source prefix which their
		// parser content excludes. Source expansion owns that prefix itself.
		th := &s.view.th
		color := base.color
		if color == (Color{}) {
			color = th.Text
		}
		ui.Row().Style(style.Align(style.Start), style.AlignSelf(style.Stretch)).Children(func() {
			s.literalRun(start, prefixEnd, ui.Font{Family: th.Font, Size: th.FontSize}, color, th.LineHeight).Style(style.NoShrink(true), style.NoWrap(true))
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0)).Children(func() {
				if s.imageCompositionLeaf(i) {
					s.renderImageComposition(i, base)
				} else {
					s.view.editBlock(i, false, base)
				}
			})
		})
	})
}

func (s *EditorState) containerText(i int, base spanStyle) {
	d, th := s.view.doc, &s.view.th
	b := d.Block(i)
	start, end := s.blockRange(b)
	active := start == s.activeStart && end == s.activeEnd
	if active && s.composing && (strings.Contains(s.source[s.composeStart:s.composeEnd], "\n") || strings.Contains(s.compose, "\n")) {
		// The parser still describes the committed physical rows. A virtual
		// replacement that removes/adds rows must be shaped once as a whole.
		s.sourceBlock(start, end, i)
		return
	}
	if b.Kind == parser.Heading {
		h := th.Headings[b.Level-1]
		base.weight, base.size, base.color = h.Weight, th.em(h.Size), h.Color
	}
	p := s.view.para(i, base)
	// Media and custom block links keep their existing native structure.
	// Source expansion of these complex leaves is intentionally local.
	complex := imagesOnly(d.Inlines(i))
	for _, pc := range p.pieces {
		if s.view.kindOf(p, pc)&(pieceImage|pieceBlockLink) != 0 {
			complex = true
			break
		}
	}
	if complex {
		if active && !(s.opts.InPlaceImages && s.blockHasImages(i)) {
			s.sourceBlock(start, end, i)
		} else {
			s.renderedBlock(i, base)
		}
		return
	}
	font := ui.Font{Family: th.Font, Size: th.FontSize, Weight: int(base.weight)}
	if base.size != 0 {
		font.Size = base.size
	}
	color := base.color
	if color == (Color{}) {
		color = th.Text
	}
	spans := p.spans
	projection := s.paragraphMap(i, p)
	text, mapped := projection.text, projection.boundaries
	// Logical byte offsets, not source byte offsets, are passed to OnText.
	runeBytes := projection.bytes
	group := ui.Column().Key(start).Style(style.AlignSelf(style.Stretch))
	if b.Kind == parser.Heading {
		group.Role(ui.RoleHeading).Level(b.Level)
		if th.Headings[b.Level-1].Rule {
			group.Style(style.BorderWidth(0, 0, 1, 0), style.BorderColor(th.Rule), style.Padding(0, 0, th.em(.3), 0))
		}
	}
	group.Children(func() {
		line, cursor := 0, 0
		spanIndex, spanStart := 0, 0
		for at := start; at < end; line++ {
			lineEnd := end
			if n := strings.IndexByte(s.source[at:end], '\n'); n >= 0 {
				lineEnd = at + n
			}
			body := b.Start
			if line < d.LineCount(i) {
				_, body = d.Line(i, line)
			}
			if line == 0 && b.Kind == parser.Heading {
				body = b.Start // the heading's own # stays in the source body
			}
			body = max(at, min(body, lineEnd))
			from := cursor
			for from < len(mapped)-1 && (mapped[from] < body || text[runeBytes[from]:runeBytes[from+1]] == "\n") {
				from++
			}
			to := from
			for to < len(mapped)-1 && mapped[to] < lineEnd && text[runeBytes[to]:runeBytes[to+1]] != "\n" {
				to++
			}
			cursor = to
			part := sliceEditorSpans(spans, runeBytes[from], runeBytes[to], &spanIndex, &spanStart)
			s.containerTextRow(i, at, body, lineEnd, active, font, color, part, runeBytes[from], from, to, p)
			at = lineEnd + 1
		}
	})
}

func (s *EditorState) containerTextRow(block, start, body, end int, active bool, font ui.Font, color Color, part []ui.Span, offset, runeStart, runeEnd int, p *para) {
	lh := s.view.th.LineHeight
	row := ui.Row().Key(start).Style(style.Align(style.Start), style.AlignSelf(style.Stretch))
	b := &editorBlock{start: s.virtualOffset(start, false), end: s.virtualOffset(end, true), element: row}
	s.blocks = append(s.blocks, b)
	row.Draw(func(_ *ui.Painter, r ui.Rect) { b.rect = r })
	row.Children(func() {
		// Prefixes use the body's font so heading prefixes and their content
		// have one baseline. Mapping remains exact for every prefix byte.
		if body > start {
			s.literalRun(start, body, font, color, lh).Style(style.NoShrink(true), style.NoWrap(true))
		}
		if active {
			s.literalRun(body, end, font, color, lh, true).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0))
		} else {
			if len(part) == 0 {
				s.literalRun(body, body, font, color, lh).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0))
				return
			}
			// Inline math's object positions are relative to this physical row.
			objects := *p
			objects.objects = nil
			for k := sort.Search(len(p.objects), func(k int) bool { return p.objects[k].rune >= runeStart }); k < len(p.objects) && p.objects[k].rune < runeEnd; k++ {
				o := p.objects[k]
				o.rune -= runeStart
				objects.objects = append(objects.objects, o)
			}
			s.view.editText(block, offset, part, objects.objects).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.FontSize(font.Size), style.LineHeight(lh), style.MinHeight(font.Size*lh))
		}
	})
}

// Physical rows consume paragraph spans once, including paragraphs with many
// inline formatting changes. Re-scanning all prior spans per row is quadratic.
func sliceEditorSpans(spans []ui.Span, start, end int, index, at *int) []ui.Span {
	var out []ui.Span
	for *index < len(spans) {
		sp := spans[*index]
		n := len(sp.Text)
		if start < *at+n && end > *at {
			sp.Text = sp.Text[max(0, start-*at):min(n, end-*at)]
			out = append(out, sp)
		}
		if *at+n >= end {
			break
		}
		*at += n
		*index++
	}
	return out
}

func (s *EditorState) literalRun(start, end int, font ui.Font, color Color, lh float32, after ...bool) ui.Element {
	a, z := s.virtualOffset(start, false), s.virtualOffset(end, len(after) > 0 && after[0])
	text := s.virtualText()[a:z]
	spans := []ui.Span{{Text: text, Style: style.Of(style.Font(font.Family), style.FontSize(font.Size), style.FontWeight(style.Weight(font.Weight)), style.TextColor(color))}}
	el := ui.Spans(spans).Style(style.FontSize(font.Size), style.LineHeight(lh), style.MinHeight(font.Size*lh))
	boundaries := []int{a}
	for at, ch := range text {
		boundaries = append(boundaries, a+at+utf8.RuneLen(ch))
	}
	s.observe(el, spans, boundaries, boundaries, font, lh, false)
	return el
}
