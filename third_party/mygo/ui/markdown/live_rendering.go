package markdown

import (
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type editorParagraph struct {
	p     para
	style spanStyle
	ok    bool
}

func (st *viewState) para(block int, base spanStyle) *para {
	for len(st.editorParas) <= block {
		st.editorParas = append(st.editorParas, editorParagraph{})
	}
	cache := &st.editorParas[block]
	if !cache.ok || cache.style != base {
		st.buildParagraph(&cache.p, block, base, true)
		cache.style, cache.ok = base, true
	}
	return &cache.p
}

// editBlock shares the reader's rendering and hooks where it can. The
// editable text, code and image surfaces own their own source geometry.
func (st *viewState) editBlock(i int, tight bool, base spanStyle) {
	if st.o.Block != nil && st.o.Block(st.doc, i) {
		return
	}
	r := newRow(st.keyOf(i))
	r.i, r.pass = i, st.pass
	th := &st.th
	switch kind := r.key.kind; kind {
	case parser.SourcePrefix:
	case parser.Paragraph, parser.TableCell:
		st.editParagraph(i, base)
	case parser.Heading:
		h := th.Headings[r.key.level-1]
		base.weight, base.size, base.color = h.Weight, th.em(h.Size), h.Color
		heading := func() {
			st.editParagraph(i, base).Style(style.FontSize(base.size), style.LineHeight(th.LineHeight), style.MinHeight(base.size*th.LineHeight)).
				Role(ui.RoleHeading).Level(r.key.level)
		}
		if !h.Rule {
			heading()
		} else {
			ui.Column().Style(style.Gap(th.em(.3))).Children(func() {
				heading()
				ui.Box().Style(style.Height(1), style.Background(th.Rule))
			})
		}
	case parser.CodeBlock:
		st.syncCode(r, i)
		st.codeBlock(r)
	case parser.HTMLBlock, parser.MathBlock:
		if kind == parser.HTMLBlock && st.o.HTML != nil || kind == parser.MathBlock && st.o.Math != nil {
			r.text = ui.NewSignal(st.doc.Lines(i))
			st.content(st.c, r)
			return
		}
		spans := []ui.Span{{Text: st.doc.Lines(i), Style: style.Of(style.Font(th.CodeFont), style.FontSize(th.em(th.CodeSize)), style.TextColor(th.Muted))}}
		st.editText(i, 0, spans, nil)
	case parser.Table:
		st.editor.tableBlock(i, base)
	case parser.List, parser.Quote, parser.Item:
		st.editor.containerBlock(i, base)
	default:
		st.content(st.c, r)
	}
}

func (st *viewState) editParagraph(i int, attrs spanStyle) ui.Element {
	p := st.para(i, attrs)
	mixed := false
	for _, pc := range p.pieces {
		if st.kindOf(p, pc)&(pieceImage|pieceBlockLink) != 0 {
			mixed = true
			break
		}
	}
	if !mixed {
		if st.editor.opts.RenderedLinks && len(p.links) > 0 && len(p.objects) == 0 {
			return st.editLinkedParagraph(i, p)
		}
		return st.editText(i, 0, p.spans, p.objects)
	}
	return ui.Row().Style(style.Wrap(true), style.Align(style.Start), style.MinWidth(0)).Children(func() {
		start, cursor, offset, runes := 0, 0, 0, 0
		drawRun := func(end int) {
			if start < end {
				var objects []mathObject
				for _, object := range p.objects {
					if object.rune >= runes && object.rune < runes+utf8.RuneCountInString(spansText(p.spans[start:end])) {
						object.rune -= runes
						objects = append(objects, object)
					}
				}
				st.editText(i, offset, p.spans[start:end], objects)
				for _, span := range p.spans[start:end] {
					offset += len(span.Text)
					runes += utf8.RuneCountInString(span.Text)
				}
			}
		}
		for _, piece := range p.pieces {
			kind := st.kindOf(p, piece)
			if kind&(pieceImage|pieceBlockLink) == 0 {
				cursor = piece.end
				continue
			}
			drawRun(cursor)
			if kind == pieceImage {
				im := p.images[piece.image-1]
				if st.editor.opts.InPlaceImages {
					st.editor.imageView(i, &parser.Inline{Kind: parser.Image, Start: im.start, End: im.end, Dest: im.target, Title: im.title}, im.alt)
				} else {
					st.o.Image(i, im.start, im.end, im.target, im.alt)
				}
			} else {
				link := p.links[piece.link-1].source
				if st.o.Link == nil || !st.o.Link(&link, i, offset) {
					start = cursor
					drawRun(piece.end)
				} else {
					for _, span := range p.spans[cursor:piece.end] {
						offset += len(span.Text)
						runes += utf8.RuneCountInString(span.Text)
					}
				}
			}
			start, cursor = piece.end, piece.end
		}
		drawRun(cursor)
	})
}

func (st *viewState) editText(block, offset int, spans []ui.Span, objects []mathObject) ui.Element {
	if st.o.TransformText != nil {
		spans = st.o.TransformText(block, offset, spans)
	}
	if len(spans) == 0 {
		spans = []ui.Span{{Text: " "}}
	}
	var out ui.Element
	if len(objects) == 0 {
		out = ui.Spans(spans)
	} else {
		out = ui.RichText(func() {
			at := 0
			for _, span := range spans {
				start := 0
				for off, ch := range span.Text {
					if ch == '\uFFFC' {
						for _, object := range objects {
							if object.rune != at {
								continue
							}
							if off > start {
								ui.Spans([]ui.Span{{Text: span.Text[start:off], Style: span.Style}})
							}
							ui.Box().Style(style.Width(object.w), style.Height(object.h+object.depth), style.NoShrink(true), style.BaselineShift(-object.depth)).Draw(object.draw)
							start = off + utf8.RuneLen(ch)
							break
						}
					}
					at++
				}
				if start < len(span.Text) {
					ui.Spans([]ui.Span{{Text: span.Text[start:], Style: span.Style}})
				}
			}
		})
	}
	st.editor.observeText(out, block, offset, spans)
	if st.o.OnText != nil {
		st.observeText(out, &blockRow{i: block}, func() int { return offset }, func() []ui.Span { return spans })
	}
	return out
}

// A linked label is an ordinary text child of the retained rich
// paragraph. It has its own accessibility bounds while the root text
// client keeps drag selection and link activation.
func (st *viewState) editLinkedParagraph(block int, p *para) ui.Element {
	var spans []ui.Span
	el := ui.RichText(func() {
		start, offset := 0, 0
		for _, part := range p.pieces {
			raw := p.spans[start:part.end]
			display := raw
			if st.o.TransformText != nil {
				display = st.o.TransformText(block, offset, raw)
			}
			e := ui.Spans(display)
			if part.link != 0 {
				e.Label(spansText(raw))
			}
			spans = append(spans, display...)
			start = part.end
			for _, span := range raw {
				offset += len(span.Text)
			}
		}
	})
	before := len(st.editor.runs)
	st.editor.observeText(el, block, 0, spans)
	if len(st.editor.runs) > before {
		run := st.editor.runs[before]
		source := st.doc.Block(block)
		run.caretStart = min(run.caretStart, st.editor.virtualOffset(source.Start, false))
		run.caretEnd = max(run.caretEnd, st.editor.virtualOffset(source.End, true))
	}
	if st.o.OnText != nil {
		st.observeText(el, &blockRow{i: block}, func() int { return 0 }, func() []ui.Span { return spans })
	}
	return el
}
