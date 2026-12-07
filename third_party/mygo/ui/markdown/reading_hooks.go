package markdown

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// ImageInfo identifies one source occurrence. Coordinates are normalized
// UTF-8 bytes and valid only for Version.
type ImageInfo struct {
	Start, End, Block       int
	Version                 uint64
	Destination, Alt, Title string
}

// TextBlock is the displayed text of a Markdown block, indexed using
// the same block numbers and syntax as View.
type TextBlock struct {
	Index int
	Text  string
}

func TextBlocks(doc *parser.Document) []TextBlock {
	th := DefaultTheme(&ui.Theme{FontSize: 15})
	st := viewState{doc: doc}
	st.numberNotes()
	sb := spanBuilder{d: doc, th: th, base: th.FontSize, notes: st.noteNumber, hostImages: true}
	var result []TextBlock
	for i := 1; i < doc.Len(); i++ {
		var text string
		switch b := doc.Block(i); b.Kind {
		case parser.Paragraph, parser.Heading, parser.TableCell:
			var p para
			sb.block = i
			sb.build(&p, spanStyle{})
			text = spansText(p.spans)
		case parser.CodeBlock:
			text = doc.Lines(i)
		case parser.HTMLBlock, parser.MathBlock:
			text = strings.TrimRight(doc.Lines(i), "\n")
		case parser.Quote:
			if b.Alert == parser.NoAlert {
				continue
			}
			text = b.Alert.String()
		default:
			continue
		}
		result = append(result, TextBlock{Index: i, Text: text})
	}
	return result
}

func (st *viewState) decorateSpans(row *blockRow, offset func() int, source func() []ui.Span) func() []ui.Span {
	if st.o.TransformText == nil {
		return source
	}
	return func() []ui.Span {
		return st.o.TransformText(row.i, offset(), source())
	}
}

func (st *viewState) observeText(el ui.Element, row *blockRow, offset func() int, spans func() []ui.Span) {
	if st.o.OnText == nil {
		return
	}
	size := el.Size()
	type drawnText struct {
		width  float32
		offset int
		spans  []ui.Span
	}
	ui.WatchFunc(func() drawnText {
		return drawnText{size.Get().Width, offset(), spans()}
	}, func(v, _ drawnText) {
		if v.width > 0 {
			st.o.OnText(el, row.i, v.offset, v.spans)
		}
	}, nil)
}

func (st *viewState) hookedText(row *blockRow, text *ui.Signal[string], attrs style.Attr) ui.Element {
	if st.o.OnText == nil && st.o.TransformText == nil {
		return ui.Text(text).Style(attrs)
	}
	offset := func() int { return 0 }
	spans := st.decorateSpans(row, offset, func() []ui.Span { return []ui.Span{{Text: text.Get()}} })
	el := ui.Spans(spans).Style(attrs)
	st.observeText(el, row, offset, spans)
	return el
}

func (st *viewState) paragraphSpans(r *blockRow, rows []*pieceRow) []ui.Span {
	var spans []ui.Span
	for _, row := range rows {
		if row.spans != nil {
			spans = append(spans, st.decorateSpans(r, row.offset.Get, row.spans.Get)()...)
		}
	}
	return spans
}

// Native RichText lays out words and inline objects, while the host's
// images and document cards can be arbitrary views. Make the ordinary
// runs between them into native paragraphs with the same source offsets.
func (st *viewState) mixedText(r *blockRow, attrs style.Attr) ui.Element {
	return ui.Row().Style(attrs, style.Wrap(true), style.Align(style.Start), style.MinWidth(0)).Children(func() {
		ui.Dynamic(func() {
			rows := r.pieces.Get()
			for i := 0; i < len(rows); {
				row := rows[i]
				switch {
				case row.kind&pieceImage != 0:
					im := row.media.Get()
					st.o.Image(r.i, im.start, im.end, im.target, im.alt)
					i++
				case row.kind&pieceBlockLink != 0:
					if st.o.Link == nil || !st.o.Link(&row.link.source, r.i, row.offset.Peek()) {
						st.textRun(r, rows[i:i+1])
					}
					i++
				default:
					j := i + 1
					for j < len(rows) && rows[j].kind&(pieceImage|pieceBlockLink) == 0 {
						j++
					}
					st.textRun(r, rows[i:j])
					i = j
				}
			}
		})
	})
}

func (st *viewState) textRun(r *blockRow, rows []*pieceRow) {
	el := ui.RichText(func() {
		for _, row := range rows {
			st.piece(r, row)
		}
	})
	first := rows[0]
	st.observeText(el, r, first.offset.Get, func() []ui.Span { return st.paragraphSpans(r, rows) })
	st.note(el, r, nil, -1)
	n := st.elems[el.ID()]
	n.first = first
	st.elems[el.ID()] = n
}
