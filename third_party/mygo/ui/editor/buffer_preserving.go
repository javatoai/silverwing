package editor

import (
	"io"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/internal/rope"
)

// NewBufferPreservingLineEndings keeps the exact bytes of the initial source
// and of subsequent edits. Cursor offsets and String still use the LF text.
func NewBufferPreservingLineEndings(text string) *Buffer {
	b := NewBuffer(text)
	b.preserveLineEndings = true
	b.sourceLineEnding = ending(b.ends.at(0))
	return b
}

// SetMaxSourceBytes bounds an edit's resulting size. The budget counts exact
// bytes for a source-preserving buffer and LF bytes otherwise. A negative limit
// disables it; zero permits only an empty text.
func (b *Buffer) SetMaxSourceBytes(limit int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.maxSourceBytes = limit
	b.sourceLimitSet = limit >= 0
}

// SourceLimit returns the configured byte budget and whether it is set.
func (b *Buffer) SourceLimit() (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.maxSourceBytes, b.sourceLimitSet
}

// OriginalText returns the exact source of a source-preserving buffer, or the
// LF text of an ordinary buffer.
func (b *Buffer) OriginalText() string { return b.Snapshot().OriginalText() }

// OriginalText returns the source of this immutable snapshot.
func (s Snapshot) OriginalText() string {
	if !s.preserveLineEndings || s.ends.crlf == 0 && s.ends.cr == 0 {
		return s.String()
	}
	var text strings.Builder
	text.Grow(s.Len() + s.ends.crlf)
	_, _ = writeText(s.t, s.ends, &text)
	return text.String()
}

// OriginalSlice returns the source at the given LF byte boundaries.
func (s Snapshot) OriginalSlice(start, end int) string {
	if !s.preserveLineEndings {
		return s.Slice(start, end)
	}
	return sourceSlice(s.t, s.ends, start, end)
}

// WriteOriginalTo writes the same source as OriginalText.
func (s Snapshot) WriteOriginalTo(w io.Writer) (int64, error) {
	if !s.preserveLineEndings {
		return rope.WriteTo(s.t.Root(), w)
	}
	return writeText(s.t, s.ends, w)
}

// sourceSlice expands only the line endings within the requested range.
func sourceSlice(text rope.Text, ends lineEnds, start, end int) string {
	if ends.crlf == 0 && ends.cr == 0 {
		return text.Slice(start, end)
	}
	start = max(0, min(start, text.Len()))
	end = max(start, min(end, text.Len()))
	line := text.LineOf(start)
	last := text.LineOf(end)
	if line == last {
		return text.Slice(start, end)
	}
	codes := ends.codes.Slice(line, last)
	var source strings.Builder
	source.Grow(end - start + strings.Count(codes, string(endCRLF)))
	i := 0
	text.Chunks(start, end, func(chunk string) bool {
		for before, after, more := strings.Cut(chunk, "\n"); more; before, after, more = strings.Cut(chunk, "\n") {
			source.WriteString(before)
			source.WriteString(ending(codes[i]))
			chunk = after
			i++
		}
		source.WriteString(chunk)
		return true
	})
	return source.String()
}

// sourceOffset translates an LF byte boundary into exact source bytes.
func (s Snapshot) sourceOffset(offset int) int {
	offset = max(0, min(offset, s.Len()))
	if s.ends.crlf == 0 {
		return offset
	}
	return offset + s.ends.codes.LineOf(s.t.LineOf(offset))
}

// displayOffset translates a source byte boundary into LF coordinates.
// A source boundary between CR and LF can alias either display edge.
func (s Snapshot) displayOffset(offset int, side bias) int {
	offset = max(0, min(offset, s.Len()+s.ends.crlf))
	if s.ends.crlf == 0 {
		return offset
	}
	toSource := func(line int) int { return s.LineStart(line) + s.ends.codes.LineOf(line) }
	line := sort.Search(s.LineCount(), func(line int) bool { return toSource(line) > offset }) - 1
	at := s.LineStart(line) + offset - toSource(line)
	end := s.LineEnd(line)
	if at > end && side == biasLeft {
		return end
	}
	return at
}

// sourceChanges tracks individual exact edits even when an adjacent CRLF
// makes the logical projection coalesce them.
func (b *Buffer) sourceChanges(snapshot Snapshot, edits []Edit) []change {
	if !slices.IsSortedFunc(edits, func(x, y Edit) int { return x.Start - y.Start }) {
		edits = slices.Clone(edits)
		slices.SortStableFunc(edits, func(x, y Edit) int { return x.Start - y.Start })
	}
	changes := make([]change, 0, len(edits))
	delta, last := 0, 0
	for _, edit := range edits {
		start := max(last, min(edit.Start, snapshot.Len()))
		end := max(start, min(edit.End, snapshot.Len()))
		last = end
		if snapshot.OriginalSlice(start, end) == edit.Text {
			continue
		}
		a, z := snapshot.sourceOffset(start), snapshot.sourceOffset(end)
		changes = append(changes, change{oldStart: a, oldEnd: z, newStart: a + delta, newEnd: a + delta + len(edit.Text)})
		delta += len(edit.Text) - (z - a)
	}
	return changes
}

func (b *Buffer) breakIs(offset int, code byte) bool {
	return offset >= 0 && offset < b.text.Len() && b.text.ByteAt(offset) == '\n' &&
		b.ends.at(b.text.LineOf(offset)) == code
}

// editsWithLineEndingCodes supplies the explicit separators for structural
// edits such as Move Lines. These edits may also replace the following break.
func (b *Buffer) editsWithLineEndingCodes(edits []Edit, codes []string) []Edit {
	edits = slices.Clone(edits)
	for i, e := range edits {
		if i >= len(codes) {
			break
		}
		var source strings.Builder
		previousCR := b.breakIs(e.Start-1, endCR)
		if i > 0 && edits[i-1].End == e.Start {
			previousCR = strings.HasSuffix(edits[i-1].Text, "\r")
		}
		remaining := lf(e.Text)
		for _, code := range []byte(codes[i]) {
			before, after, found := strings.Cut(remaining, "\n")
			separator := ending(code)
			// Keep consecutive breaks distinct when the reorder would
			// put a raw CR directly before an empty LF line.
			if before == "" && code == endLF && previousCR {
				separator = "\r\n"
			}
			if !found {
				if e.End < b.text.Len() && b.text.ByteAt(e.End) == '\n' {
					remaining += separator
					e.End++
				}
				break
			}
			source.WriteString(before)
			source.WriteString(separator)
			previousCR = code == endCR
			remaining = after
		}
		source.WriteString(remaining)
		// A following empty line can also need a wider separator, as in
		// the ordinary buffer's fixCR. Leave a following edit's range to it.
		if strings.HasSuffix(source.String(), "\r") && e.End < b.text.Len() &&
			(i+1 == len(edits) || e.End < edits[i+1].Start) &&
			b.breakIs(e.End, endLF) {
			source.WriteString("\r\n")
			e.End++
		}
		e.Text = source.String()
		edits[i] = e
	}
	return edits
}

// replacePreserving applies exact source edits and projects only the affected
// spans. Include a preceding bare CR or following bare LF in a span so a CR/LF
// pair formed across an edit boundary projects to one logical line break.
func (b *Buffer) replacePreserving(edits []Edit) preparedEdit {
	if !slices.IsSortedFunc(edits, func(x, y Edit) int { return x.Start - y.Start }) {
		edits = slices.Clone(edits)
		slices.SortStableFunc(edits, func(x, y Edit) int { return x.Start - y.Start })
	}
	type sourceSpan struct {
		start, end          int
		firstEdit, lastEdit int
	}
	exactEdits := make([]Edit, 0, len(edits))
	spans := make([]sourceSpan, 0, len(edits))
	next := preparedEdit{text: b.text, ends: b.ends}
	last := 0
	for _, e := range edits {
		start := max(last, min(e.Start, b.text.Len()))
		end := max(start, min(e.End, b.text.Len()))
		last = end
		if sourceSlice(b.text, b.ends, start, end) == e.Text {
			continue
		}
		editIndex := len(exactEdits)
		exactEdits = append(exactEdits, Edit{Start: start, End: end, Text: e.Text})
		if b.breakIs(start-1, endCR) {
			start--
		}
		if b.breakIs(end, endLF) {
			end++
		}
		if n := len(spans); n > 0 && start <= spans[n-1].end {
			spans[n-1].end = max(spans[n-1].end, end)
			spans[n-1].lastEdit = editIndex + 1
		} else {
			spans = append(spans, sourceSpan{start, end, editIndex, editIndex + 1})
		}
	}

	delta, lineDelta := 0, 0
	for _, span := range spans {
		oldRaw := sourceSlice(b.text, b.ends, span.start, span.end)
		var source strings.Builder
		cursor := span.start
		for _, edit := range exactEdits[span.firstEdit:span.lastEdit] {
			source.WriteString(sourceSlice(b.text, b.ends, cursor, edit.Start))
			source.WriteString(edit.Text)
			cursor = edit.End
		}
		source.WriteString(sourceSlice(b.text, b.ends, cursor, span.end))
		newRaw := source.String()
		if oldRaw == newRaw {
			continue
		}

		// Trim the source range at logical boundaries for exact undo and
		// remote conflict detection, even when only line endings changed.
		prefix, suffix := unchangedEdges(oldRaw, newRaw)
		if splitsCRLF(oldRaw, prefix) || splitsCRLF(newRaw, prefix) {
			prefix--
		}
		if splitsCRLF(oldRaw, len(oldRaw)-suffix) || splitsCRLF(newRaw, len(newRaw)-suffix) {
			suffix--
		}
		oldLF := b.text.Slice(span.start, span.end)
		newLF := lf(newRaw)
		start := span.start + len(lf(oldRaw[:prefix]))
		end := span.end - len(lf(oldRaw[len(oldRaw)-suffix:]))
		newPart, codes := readEnds(newRaw[prefix : len(newRaw)-suffix])
		history := projectedChange(b.text, start, end, newPart, delta, lineDelta)
		m, k := history.oldEndLine-history.oldLine, history.newEndLine-history.newLine
		if codes == "" {
			codes = strings.Repeat(string(endLF), k)
		}
		if m > 0 || k > 0 {
			next.ends = next.ends.replace(history.newLine, history.newLine+m, codes)
		}
		next.history = append(next.history, history)
		next.rawOnly = append(next.rawOnly, oldLF == newLF)

		// Keep source-only differences out of caret remapping and the
		// incremental parser. Display changes use logical text edges.
		if oldLF != newLF {
			prefix, suffix := unchangedEdges(oldLF, newLF)
			replacement := newLF[prefix : len(newLF)-suffix]
			c := projectedChange(b.text, span.start+prefix, span.end-suffix, replacement, delta, lineDelta)
			next.text = next.text.Replace(c.newStart, c.oldEnd+delta, replacement)
			next.changes = append(next.changes, c)
			delta += c.newEnd - c.newStart - (c.oldEnd - c.oldStart)
			lineDelta += c.newEndLine - c.newLine - (c.oldEndLine - c.oldLine)
		}
	}
	return next
}

// projectedChange describes one normalized edit in the current version.
func projectedChange(before rope.Text, start, end int, text string, delta, lineDelta int) change {
	line := before.LineOf(start)
	newStart, newLine := start+delta, line+lineDelta
	return change{oldStart: start, oldEnd: end, newStart: newStart, newEnd: newStart + len(text),
		oldLine: line, oldEndLine: before.LineOf(end), newLine: newLine, newEndLine: newLine + strings.Count(text, "\n")}
}

func splitsCRLF(text string, offset int) bool {
	return offset > 0 && offset < len(text) && text[offset-1] == '\r' && text[offset] == '\n'
}

// unchangedEdges returns the common prefix and suffix lengths, with both
// boundaries between UTF-8 runes.
func unchangedEdges(old, next string) (prefix, suffix int) {
	for prefix < len(old) && prefix < len(next) && old[prefix] == next[prefix] {
		prefix++
	}
	for prefix > 0 && (prefix < len(old) && !utf8.RuneStart(old[prefix]) || prefix < len(next) && !utf8.RuneStart(next[prefix])) {
		prefix--
	}
	for suffix < len(old)-prefix && suffix < len(next)-prefix && old[len(old)-suffix-1] == next[len(next)-suffix-1] {
		suffix++
	}
	for suffix > 0 && (!utf8.RuneStart(old[len(old)-suffix]) || !utf8.RuneStart(next[len(next)-suffix])) {
		suffix--
	}
	return prefix, suffix
}

// writeProjectedText writes t to w with the line ending of crlf.
func writeProjectedText(t rope.Text, crlf bool, w io.Writer) (int64, error) {
	if !crlf {
		return rope.WriteTo(t.Root(), w)
	}
	var n int64
	var err error
	t.Chunks(0, t.Len(), func(s string) bool {
		var k int
		k, err = io.WriteString(w, strings.ReplaceAll(s, "\n", "\r\n"))
		n += int64(k)
		return err == nil
	})
	return n, err
}
