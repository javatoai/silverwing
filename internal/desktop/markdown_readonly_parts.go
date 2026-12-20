package desktop

import (
	"fmt"
	"strings"

	"silverwing-go/internal/editor"
)

func (s *app) renderReadonlyMarkdownOriginal(p palette, state *markdownEditorState, part editor.Part) {
	source := markdownReadonlyOriginalSource(state.doc.Source(), part)
	key := markdownOriginalFindKey(part.ID)
	find := s.markdownFindStateFor(state)
	renderReadonlyTextEditor(p,
		markdownEditorHostID(state)+"-"+key, "", source, "源码只读预览", state.zoom, find, key)
}

func markdownReadonlyOriginalSource(source string, part editor.Part) string {
	// Goldmark's indented-code position starts after the first indent. Those
	// bytes belong to an empty RICH gap; display them with their original line.
	if part.Range.Start > 0 && part.Range.Start <= part.Range.End && part.Range.End <= len(source) {
		start := strings.LastIndexAny(source[:part.Range.Start], "\r\n") + 1
		if start < part.Range.Start && strings.Trim(source[start:part.Range.Start], " \t") == "" {
			return source[start:part.Range.End]
		}
	}
	return part.Source
}

func markdownOriginalFindKey(partID uint64) string {
	return fmt.Sprintf("markdown-original:%d", partID)
}
