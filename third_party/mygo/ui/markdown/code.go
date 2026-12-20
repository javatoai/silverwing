package markdown

import (
	"slices"
	"time"

	"github.com/egoist/mygo/internal/l10n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/syntax"
)

// CodeBlockView is a code block as Options.CodeBlock and Options.Code
// make it.
type CodeBlockView struct {
	// Language is the language its fence names, as "go", and Info the
	// whole info string after the fence.
	Language, Info string
	// Index is the block index in the current view document.
	Index int

	st   *viewState
	r    *blockRow
	cs   *codeState
	body ui.Element
}

// Code returns the block's code, its lines ending with newlines: read in
// a binding, it follows the block as it is written.
func (b *CodeBlockView) Code() string { return b.cs.text.Get() }

// Open reports whether the block is still being written, its closing
// fence not come: heavy renderers, as of diagrams, wait for it to close.
// Read in a binding, it follows the block.
func (b *CodeBlockView) Open() bool { return b.cs.open.Get() }

// SourceLine returns the line of the view's source the block starts on,
// from 1: its opening fence, or indented code's first line. Line k of a
// fenced block's Code, from 1, is line SourceLine()+k of the source, and
// of indented code line SourceLine()+k-1: an app that makes the block a
// view of its own, as of the Markdown in it, maps that view's lines
// (Options.OnTask's) back to the source so.
func (b *CodeBlockView) SourceLine() int {
	return lineAt(b.st.doc.Source(), b.r.key.start)
}

// codeState is what a view keeps of a code block: the tokens of its lines
// and the spans of its chunks of lines, to highlight only what changed.
type codeState struct {
	lang   string
	tok    syntax.Tokenizer
	lines  []string
	ends   []uint64
	toks   [][]syntax.Token
	chunks []*codeChunk
	// list is the chunks shown, text the code and open whether it is
	// still being written; copied says the code was copied a moment ago.
	list    *ui.Signal[[]*codeChunk]
	text    *ui.Signal[string]
	open    *ui.Signal[bool]
	copied  *ui.Signal[bool]
	wrapped *ui.Signal[bool]
	view    *CodeBlockView
}

// codeChunk is chunkLines lines of a code block, laid out as one text, so
// that a block growing as it streams lays out only its last chunk anew.
type codeChunk struct {
	spans  *ui.Signal[[]ui.Span]
	offset *ui.Signal[int]
	ok     bool
}

const chunkLines = 32

// syncCode makes the code block j's state follow it.
func (st *viewState) syncCode(r *blockRow, j int) {
	d := st.doc
	b := d.Block(j)
	cs := r.code
	if cs == nil {
		cs = newCodeState()
		r.code = cs
	}
	if cs.wrapped == nil && st.o.CodeWrapToggleLabel != "" && b.Kind == parser.CodeBlock {
		if st.editor != nil {
			cs.wrapped = st.editor.codeWraps[codeWrapAnchorAt(d, j)]
		}
		if cs.wrapped == nil {
			cs.wrapped = ui.NewSignal(st.o.WrapCode)
		}
	}
	if cs.lang != b.Language() {
		cs.setLanguage(b.Language())
	}
	if cs.view != nil {
		cs.view.Index = j
	}
	cs.text.Set(d.Lines(j))
	cs.open.Set(b.Open)
	st.highlight(cs, j)
}

func newCodeState() *codeState {
	return &codeState{
		list:   ui.NewSignalFunc[[]*codeChunk](nil, slices.Equal).OwnedWrite(),
		text:   ui.NewSignal("").OwnedWrite(),
		open:   ui.NewSignal(false).OwnedWrite(),
		copied: ui.NewSignal(false),
	}
}

func (cs *codeState) setLanguage(lang string) {
	cs.lang, cs.tok = lang, nil
	cs.lines, cs.ends, cs.toks = cs.lines[:0], cs.ends[:0], cs.toks[:0]
	for _, ch := range cs.chunks {
		ch.ok = false
	}
	if l := syntax.LanguageNamed(lang); l != nil && lang != "" {
		cs.tok = l.Tokenizer
	}
}

// highlight tokenizes the lines of code block i that changed, and makes
// the spans of the chunks they are in anew.
func (st *viewState) highlight(cs *codeState, i int) {
	d := st.doc
	st.highlightCodeLines(cs, d.LineCount(i), func(k int) string {
		line, _ := d.Line(i, k)
		return line
	})
}

func (st *viewState) highlightCodeLines(cs *codeState, n int, lineAt func(int) string) {
	// The first line that differs from those tokenized.
	k0 := 0
	for k0 < n && k0 < len(cs.lines) {
		line := lineAt(k0)
		if line != cs.lines[k0] {
			break
		}
		k0++
	}
	chunks := max((n+chunkLines-1)/chunkLines, 1)
	if k0 == n && len(cs.lines) == n && len(cs.chunks) == chunks && !slices.ContainsFunc(cs.chunks, func(c *codeChunk) bool { return !c.ok }) {
		return
	}
	cs.lines, cs.ends, cs.toks = cs.lines[:k0], cs.ends[:k0], cs.toks[:k0]
	state := uint64(0)
	if k0 > 0 {
		state = cs.ends[k0-1]
	}
	for k := k0; k < n; k++ {
		line := lineAt(k)
		var toks []syntax.Token
		if cs.tok != nil {
			toks, state = cs.tok.Tokenize(line, state, nil)
		}
		cs.lines = append(cs.lines, line)
		cs.ends = append(cs.ends, state)
		cs.toks = append(cs.toks, toks)
	}
	for len(cs.chunks) < chunks {
		cs.chunks = append(cs.chunks, &codeChunk{spans: ui.NewSignalFunc[[]ui.Span](nil, nil).OwnedWrite(), offset: ui.NewSignal(0).OwnedWrite()})
	}
	cs.chunks = cs.chunks[:chunks]
	for k := k0 / chunkLines; k < chunks; k++ {
		cs.chunks[k].ok = false
	}
	cc := st.th.CodeColors
	offset := 0
	for k, ch := range cs.chunks {
		first := k * chunkLines
		last := min(first+chunkLines, n)
		ch.offset.Set(offset)
		for _, line := range cs.lines[first:last] {
			offset += len(line) + 1
		}
		if ch.ok {
			continue
		}
		// A span is large (its Style): made at its size, not grown.
		spans := make([]ui.Span, 0, chunkSpans(cs, first, last))
		for l := first; l < last; l++ {
			if l > first {
				spans = append(spans, ui.Span{Text: "\n"})
			}
			line := cs.lines[l]
			start := 0
			for _, t := range cs.toks[l] {
				end := min(t.End, len(line))
				if end > start {
					sp := ui.Span{Text: line[start:end], Style: style.TextColor(cc.color(t.Kind))}
					if s := cc.Tokens[t.Kind]; s.Bold {
						sp.Style = style.Of(sp.Style, style.FontWeight(style.Semibold))
					} else if s.Italic {
						sp.Style = style.Of(sp.Style, style.Italic(true))
					}
					spans = append(spans, sp)
				}
				start = max(start, end)
			}
			if start < len(line) {
				spans = append(spans, ui.Span{Text: line[start:], Style: style.TextColor(cc.Text)})
			}
		}
		if len(spans) == 0 {
			spans = append(spans, ui.Span{Text: " "})
		}
		ch.spans.Set(spans)
		ch.ok = true
	}
	if !slices.Equal(cs.list.Peek(), cs.chunks) {
		cs.list.Set(slices.Clone(cs.chunks))
	}
}

// chunkSpans returns at most how many spans lines first to last of cs
// make: the newlines between them, a span a token and one for each
// line's rest.
func chunkSpans(cs *codeState, first, last int) int {
	n := 1
	for l := first; l < last; l++ {
		n += 2 + len(cs.toks[l])
	}
	return n
}

// codeBlock makes a code block, through the hooks of the options.
func (st *viewState) codeBlock(r *blockRow) {
	b := st.doc.Block(r.i)
	cb := &CodeBlockView{Language: b.Language(), Info: b.Info(), Index: r.i, st: st, r: r, cs: r.code}
	r.code.view = cb
	if f := st.o.Code[cb.Language]; f != nil {
		f(cb)
		return
	}
	if st.o.CodeBlock != nil {
		st.o.CodeBlock(cb)
		return
	}
	DefaultCodeBlock(cb)
}

// DefaultCodeBlock makes a code block as views do without hooks: a box
// with the language and controls above the highlighted code.
func DefaultCodeBlock(b *CodeBlockView) ui.Element {
	th := &b.st.th
	box := ui.Column().Style(style.Background(th.CodeBlockBackground), style.BorderWidth(1), style.BorderColor(th.CodeBlockBorder),
		style.Radius(th.CodeBlockRadius), style.Overflow(style.Clip)).Role(ui.RoleGroup).Label(codeLabel(b.Language))
	return box.Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Padding(th.em(0.35), th.em(0.4), 0, th.em(th.CodeBlockPadding))).Children(func() {
			if editor := b.st.editor; editor != nil && editor.opts.InPlaceCode && !editor.SourceMode {
				ui.Spacer()
				b.LanguageSelect()
			} else {
				b.LanguageSelect()
				ui.Spacer()
			}
			if b.st.o.CodeWrapToggleLabel != "" {
				b.wrapButton()
			}
			b.CopyButton()
		})
		// Balance the header with display-only room inside the body viewport.
		b.Body().Style(style.Padding(0, 0, th.em(th.CodeSize*th.CodeLineHeight), 0))
	})
}

func (b *CodeBlockView) wrapsCode() bool {
	if b.cs.wrapped != nil && b.st.o.CodeWrapToggleLabel != "" {
		return b.cs.wrapped.Get()
	}
	return b.st.o.WrapCode
}

func (b *CodeBlockView) wrapButton() {
	th, label := &b.st.th, b.st.o.CodeWrapToggleLabel
	ui.Row().Style(style.Align(style.Center), style.Padding(th.em(0.2), th.em(0.45)), style.Radius(5),
		style.Cursor(style.CursorPointer), style.TextColor(th.Muted), style.FontSize(th.em(0.8)),
		style.Hover(style.Background(th.Text.Alpha(0.08))),
		style.Checked(style.Background(th.Text.Alpha(0.12)), style.TextColor(th.Text))).
		Role(ui.RoleToggleButton).Label(label).Checked(b.wrapsCode).Focusable().KeepFocus().
		OnClick(func() {
			if editor := b.st.editor; editor != nil {
				if !editor.projectionCurrent() {
					return
				}
				editor.rememberCodeWrap(b.Index, b.cs.wrapped)
			}
			wrap := !b.cs.wrapped.Peek()
			if wrap {
				b.body.ScrollTo(0, 0)
			}
			b.cs.wrapped.Set(wrap)
		}).Children(func() {
		ui.Text(label).Style(style.NoWrap(true))
	})
}

func codeLabel(lang string) string {
	if lang == "" {
		return "Code"
	}
	return "Code, " + lang
}

var (
	copyIcon  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3"><rect x="5.5" y="5.5" width="8" height="8" rx="1.6"/><path d="M10.5 3.6V3.2A1.7 1.7 0 0 0 8.8 1.5H4.2A1.7 1.7 0 0 0 2.5 3.2v4.6a1.7 1.7 0 0 0 1.7 1.7h.4"/></svg>`))
	checkIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 8.5l3 3 6-7"/></svg>`))
)

// CopyButton makes a button copying the block's code, which shows that it
// did for two seconds, and waits for a block being written to close.
func (b *CodeBlockView) CopyButton() ui.Element {
	c := ui.Current()
	th := &b.st.th
	cs := b.cs
	tx := l10n.In(c.Locale())
	copyLabel, copiedLabel := tx.Copy(), tx.Copied()
	btn := ui.Row().Style(style.Align(style.Center), style.Padding(th.em(0.2), th.em(0.45)), style.Radius(5), style.Gap(th.em(0.3)),
		style.Cursor(style.CursorPointer), style.TextColor(th.Muted), style.FontSize(th.em(0.8)),
		style.Hover(style.Background(th.Text.Alpha(0.08))),
		style.Disabled(style.Opacity(0.5), style.Background(style.Transparent))).
		Role(ui.RoleButton).Label(tx.CopyCode()).Focusable().Disabled(cs.open).KeepFocus()
	var cancel func()
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	btn.OnClick(func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		copied := true
		if b.st.o.CopyCode == nil {
			c.WriteClipboard(cs.text.Peek())
		} else {
			copied = b.st.o.CopyCode(b)
		}
		cs.copied.Set(copied)
		if copied {
			cancel = c.After(2*time.Second, func() { cs.copied.Set(false) })
		}
	})
	return btn.Children(func() {
		size := th.em(0.95)
		ui.Show(cs.copied, func() {
			ui.Icon(checkIcon).Style(style.Width(size), style.Height(size))
		}, func() {
			ui.Icon(copyIcon).Style(style.Width(size), style.Height(size))
		})
		ui.Text(func() string {
			if cs.copied.Get() {
				return copiedLabel
			}
			return copyLabel
		})
	})
}

// Body displays the highlighted code using the block's current wrap mode.
// Selection and copy refer to the block's original lines.
func (b *CodeBlockView) Body() ui.Element {
	st := b.st
	if st.editor != nil && st.editor.codeKeepsCard(b.Index) {
		b.body = st.editor.codeBody(b.Index, b.wrapsCode)
		return b.body
	}
	th := &st.th
	pad := th.em(th.CodeBlockPadding)
	noWrap := func() bool { return !b.wrapsCode() }
	outer := style.Of(style.Font(th.CodeFont), style.FontSize(th.em(th.CodeSize)), style.LineHeight(th.CodeLineHeight), style.TabSize(4),
		style.When(noWrap, style.Overflow(style.ScrollX)))
	b.body = ui.Column().Direction(ui.LeftToRight).Style(outer).Children(func() {
		ui.Column().Style(style.Padding(th.em(0.25), pad, pad, pad),
			style.When(noWrap, style.NoShrink(true), style.Align(style.Start))).Children(func() {
			ui.For(b.cs.list, func(ch *codeChunk) *codeChunk { return ch }, func(ch *codeChunk) {
				spans := st.decorateSpans(b.r, ch.offset.Get, ch.spans.Get)
				el := ui.Spans(spans).Style(style.NoWrap(noWrap))
				st.observeText(el, b.r, ch.offset.Get, spans)
				st.note(el, b.r, ch, 0)
			})
		})
	})
	return b.body
}
