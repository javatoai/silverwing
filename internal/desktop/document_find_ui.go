package desktop

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

const documentFindMatchLimit = 10_000

type documentFindBlock struct {
	key      string
	text     string
	scrollY  float32
	lineSize float32
}

type documentFindHit struct {
	block string
	start int
	end   int
}

type documentFindState struct {
	focus    *ui.TextInputElement
	viewport ui.Rect
	changes  *ui.Signal[uint64]

	nativePreview *nativeCodePreviewState

	identity        string
	query           string
	blocks          []documentFindBlock
	hits            []documentFindHit
	active          int
	truncated       bool
	navigation      uint64
	lastReveal      uint64
	lastBlockReveal uint64

	previewPath   string
	previewKind   string
	previewSource string
	jsonText      string
	jsonValid     bool
	csvRows       [][]string
	csvErr        string

	syntaxKey     string
	syntaxText    string
	syntaxSpans   []documentSyntaxSpan
	syntaxPalette palette
}

type documentSyntaxSpan struct {
	start int
	end   int
	color style.Color
}

func (f *documentFindState) revision() uint64 {
	if f == nil {
		return 0
	}
	if f.changes == nil {
		f.changes = ui.NewSignal(f.navigation)
	}
	return f.changes.Get()
}

func (f *documentFindState) navigate() {
	f.setNavigation(f.navigation + 1)
}

func (f *documentFindState) setNavigation(revision uint64) {
	f.navigation = revision
	if f.changes != nil {
		f.changes.Set(revision)
	}
}

func (f *documentFindState) focusField() {
	if input := f.focus; input != nil && input.Element.Valid() {
		input.Element.Focus()
		input.SetTextSelection(0, math.MaxInt)
	}
}

func (f *documentFindState) bindField(input *ui.TextInputElement) {
	f.focus = input
	input.SetTextSelection(0, math.MaxInt)
	input.Element.AutoFocus()
	ui.OnCleanup(func() {
		if f.focus == input {
			f.focus = nil
		}
	})
}

func (s *app) ensureDocumentFindState() *documentFindState {
	if s.materialsUnit.state.documentFind == nil {
		s.materialsUnit.state.documentFind = &documentFindState{}
	}
	return s.materialsUnit.state.documentFind
}

func (f *documentFindState) set(identity, query string, blocks []documentFindBlock) {
	if f.identity == identity && f.query == query && sameDocumentFindBlocks(f.blocks, blocks) {
		return
	}
	changedTarget := f.identity != identity || f.query != query
	f.identity, f.query = identity, query
	f.blocks = append(f.blocks[:0], blocks...)
	if changedTarget {
		f.active = 0
	}
	f.hits, f.truncated = documentFindHits(blocks, query, documentFindMatchLimit)
	if f.active >= len(f.hits) {
		f.active = maxInt(len(f.hits)-1, 0)
	}
	f.navigate()
}

func sameDocumentFindBlocks(left, right []documentFindBlock) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func documentFindHits(blocks []documentFindBlock, query string, limit int) ([]documentFindHit, bool) {
	if query == "" || limit <= 0 {
		return nil, false
	}
	queryRunes := []rune(query)
	for i := range queryRunes {
		queryRunes[i] = unicode.ToLower(queryRunes[i])
	}
	hits := make([]documentFindHit, 0)
	for _, block := range blocks {
		textRunes, byteOffsets := foldedRunes(block.text)
		for start := 0; start+len(queryRunes) <= len(textRunes); {
			matched := true
			for i, value := range queryRunes {
				if textRunes[start+i] != value {
					matched = false
					break
				}
			}
			if !matched {
				start++
				continue
			}
			if len(hits) == limit {
				return hits, true
			}
			hits = append(hits, documentFindHit{block: block.key, start: byteOffsets[start], end: byteOffsets[start+len(queryRunes)]})
			start += len(queryRunes)
		}
	}
	return hits, false
}

func foldedRunes(text string) ([]rune, []int) {
	runes := make([]rune, 0, utf8.RuneCountInString(text))
	offsets := make([]int, 0, cap(runes)+1)
	for offset, value := range text {
		runes = append(runes, unicode.ToLower(value))
		offsets = append(offsets, offset)
	}
	offsets = append(offsets, len(text))
	return runes, offsets
}

func (f *documentFindState) current() (documentFindHit, bool) {
	if f == nil || len(f.hits) == 0 {
		return documentFindHit{}, false
	}
	index := minInt(maxInt(f.active, 0), len(f.hits)-1)
	return f.hits[index], true
}

func (f *documentFindState) move(delta int) {
	if f == nil || len(f.hits) == 0 {
		return
	}
	f.active = int((int64(f.active) + int64(delta) + int64(len(f.hits))) % int64(len(f.hits)))
	f.navigate()
}

func (f *documentFindState) close() {
	if f == nil {
		return
	}
	f.query = ""
	f.hits = nil
	f.active = 0
	f.truncated = false
	f.navigate()
}

func (f *documentFindState) block(key string) (documentFindBlock, bool) {
	for _, block := range f.blocks {
		if block.key == key {
			return block, true
		}
	}
	return documentFindBlock{}, false
}

func (f *documentFindState) activeInBlock(key string) (documentFindHit, bool) {
	hit, ok := f.current()
	return hit, ok && hit.block == key
}

func (f *documentFindState) shouldReveal(key string) bool {
	if f == nil || f.lastReveal == f.navigation {
		return false
	}
	if _, ok := f.activeInBlock(key); !ok {
		return false
	}
	f.lastReveal = f.navigation
	return true
}

func (f *documentFindState) shouldRevealRange(key string, start, end int) bool {
	if f == nil || f.lastReveal == f.navigation {
		return false
	}
	hit, ok := f.activeInBlock(key)
	if !ok || hit.start < start || hit.start >= end {
		return false
	}
	f.lastReveal = f.navigation
	return true
}

func (f *documentFindState) targetScroll() (float32, bool) {
	hit, ok := f.current()
	if !ok {
		return 0, false
	}
	block, ok := f.block(hit.block)
	if !ok {
		return 0, false
	}
	if hit.start > len(block.text) {
		return block.scrollY, true
	}
	line := strings.Count(block.text[:hit.start], "\n")
	return block.scrollY + float32(line)*block.lineSize, true
}

func (f *documentFindState) spans(key, text string, baseOffset int, baseColor style.Color, syntax []documentSyntaxSpan) []ui.Span {
	f.revision()
	if text == "" {
		return nil
	}
	type paintRange struct {
		start, end int
		color      style.Color
		background style.Color
	}
	var paints []paintRange
	for _, token := range syntax {
		start, end := maxInt(token.start, baseOffset), minInt(token.end, baseOffset+len(text))
		if end > start {
			paints = append(paints, paintRange{start: start - baseOffset, end: end - baseOffset, color: token.color})
		}
	}
	active, hasActive := f.activeInBlock(key)
	for _, hit := range f.hits {
		if hit.block != key {
			continue
		}
		start, end := maxInt(hit.start, baseOffset), minInt(hit.end, baseOffset+len(text))
		if end <= start {
			continue
		}
		background := style.LightDark(style.Hex("#C9D7FF"), style.Hex("#344A67"))
		if hasActive && hit == active {
			background = style.LightDark(style.Hex("#92AFFF"), style.Hex("#526F9C"))
		}
		paints = append(paints, paintRange{start: start - baseOffset, end: end - baseOffset, background: background})
	}
	if len(paints) == 0 {
		return []ui.Span{{Text: text, Style: style.TextColor(baseColor)}}
	}
	boundaries := []int{0, len(text)}
	for _, paint := range paints {
		boundaries = append(boundaries, paint.start, paint.end)
	}
	// UTF-8 match offsets always come from rune boundaries. Syntax tokens are
	// generated by the same scanner and therefore share those boundaries.
	sort.Ints(boundaries)
	spans := make([]ui.Span, 0, len(boundaries))
	for index := 0; index+1 < len(boundaries); index++ {
		start, end := boundaries[index], boundaries[index+1]
		if start < 0 || end > len(text) || end <= start || !utf8.RuneStart(text[start]) || end < len(text) && !utf8.RuneStart(text[end]) {
			continue
		}
		foreground, background := baseColor, style.Color{}
		for _, paint := range paints {
			if paint.start <= start && end <= paint.end {
				if paint.color.IsSet() {
					foreground = paint.color
				}
				if paint.background.IsSet() {
					background = paint.background
				}
			}
		}
		attrs := style.TextColor(foreground)
		if background.IsSet() {
			attrs = style.Of(attrs, style.Background(background))
		}
		spans = append(spans, ui.Span{Text: text[start:end], Style: attrs})
	}
	if len(spans) == 0 {
		return []ui.Span{{Text: text, Style: style.TextColor(baseColor)}}
	}
	return spans
}

func (s *app) openDocumentFind() {
	if s.materialsUnit.state.documentPath == "" {
		return
	}
	if view := s.currentMaterialsTextPreview(); view != nil {
		view.Run(codeeditor.Find)
		return
	}
	if s.materialsTextPreviewVisible() || s.materialsTextEditingVisible() {
		return
	}
	f := s.ensureDocumentFindState()
	s.materialsUnit.state.documentFindOpen = true
	f.navigate()
	f.focusField()
	s.refreshDesktop()
}

func (s *app) closeDocumentFind() {
	if pdf := s.currentPDFDocumentFind(); pdf != nil {
		s.changePDFDocumentFindQuery(pdf, "")
	}
	s.materialsUnit.state.documentFindOpen = false
	s.materialsUnit.state.documentSearch = ""
	if f := s.materialsUnit.state.documentFind; f != nil {
		f.close()
	}
	s.refreshDesktop()
}

func (s *app) moveDocumentFind(delta int) {
	if view := s.currentMaterialsTextPreview(); view != nil {
		command := codeeditor.FindNext
		if delta < 0 {
			command = codeeditor.FindPrevious
		}
		view.Run(command)
		return
	}
	if !s.materialsUnit.state.documentFindOpen {
		return
	}
	if pdf := s.currentPDFDocumentFind(); pdf != nil {
		s.movePDFDocumentFind(pdf, delta)
		s.refreshDesktop()
		return
	}
	f := s.ensureDocumentFindState()
	f.move(delta)
}

func (s *app) applyDocumentFindNavigation(scrollID string) {
	f := s.materialsUnit.state.documentFind
	if !s.materialsUnit.state.documentFindOpen || f == nil || f.lastReveal == f.navigation {
		return
	}
	if offset, ok := f.targetScroll(); ok {
		if scroll := s.readingScrollState(scrollID); scroll != nil {
			scroll.ScrollTo(scroll.X(), maxFloat32(offset, 0))
		}
	}
}

func documentFindStatus(f *documentFindState) string {
	f.revision()
	if f == nil {
		return "0 / 0"
	}
	if len(f.hits) == 0 {
		return "0 / 0"
	}
	count := fmt.Sprintf("%d / %d", f.active+1, len(f.hits))
	if f.truncated {
		count += "+"
	}
	return count
}
