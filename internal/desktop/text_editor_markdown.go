package desktop

import (
	"unicode/utf8"

	codeeditor "github.com/egoist/mygo/ui/editor"
	"silverwing-go/internal/editor"
)

type markdownNativeFieldState struct {
	view      codeeditor.State
	source    string
	version   uint64
	key       string
	partID    uint64
	code      bool
	errorText string
}

func markdownNativeTextSelection(view *codeeditor.State) (int, int) {
	selection := view.Selection()
	source := view.Buffer.OriginalText()
	return textEditorSourceRuneOffset(source, selection.Anchor), textEditorSourceRuneOffset(source, selection.Head)
}

func markdownNativeSetSelection(view *codeeditor.State, source string, start, end int) {
	view.Select(textEditorProjectedByteOffset(source, start), textEditorProjectedByteOffset(source, end))
}

func markdownNativePartValue(state *markdownEditorState, field *markdownNativeFieldState) (string, int, bool) {
	if field.key == "source" {
		return state.doc.Source(), 0, true
	}
	for _, part := range state.doc.Parts() {
		if part.ID != field.partID {
			continue
		}
		if field.code {
			if fence := editor.FindFence(part.Source); fence != nil {
				return fence.Code(part.Source), fence.BodyStart, true
			}
		}
		return part.Source, 0, true
	}
	return "", 0, false
}

func (s *app) flushMarkdownNativeFields(state *markdownEditorState) bool {
	if state == nil || state.doc == nil {
		return true
	}
	for _, field := range state.nativeFields {
		if !s.flushMarkdownNativeField(state, field) {
			return false
		}
	}
	return true
}

func (s *app) flushMarkdownNativeField(state *markdownEditorState, field *markdownNativeFieldState) bool {
	if field == nil || field.view.Buffer == nil || (field.key == "source") != state.sourceMode {
		return true
	}
	if field.view.Composing() {
		return false
	}
	if field.version == field.view.Buffer.Version() {
		return field.errorText == ""
	}
	if state.readOnly || state.detached || !s.markdownEditorIsCurrent(state) {
		return false
	}
	current, bodyStart, exists := markdownNativePartValue(state, field)
	if !exists || current != field.source {
		field.errorText = "文档内容已变化，当前未提交的源码输入已保留。"
		s.lastError = field.errorText
		return false
	}
	next := field.view.Buffer.OriginalText()
	if next == field.source {
		field.version, field.errorText = field.view.Buffer.Version(), ""
		return true
	}
	from, to := markdownNativeTextSelection(&field.view)
	state.doc.ClearSelection()
	var editError error
	s.applyMarkdownEdit(state, func(doc *editor.Document) error {
		if field.key == "source" {
			editError = doc.ReplaceSource(next, true)
		} else {
			prefix, oldEnd, newEnd := textEditorChangedRange(field.source, next)
			editError = doc.ReplaceRange(field.partID, bodyStart+prefix, bodyStart+oldEnd, next[prefix:newEnd], true)
		}
		return editError
	})
	if editError != nil {
		field.errorText = editError.Error()
		return false
	}
	field.source, field.version, field.errorText = next, field.view.Buffer.Version(), ""
	state.doc.SetCursor(&editor.Cursor{Part: field.partID, Field: field.key, Start: editor.RuneToByteOffset(next, from), End: editor.RuneToByteOffset(next, to)})
	return true
}

func (s *app) syncMarkdownNativeFieldsFromDocument(state *markdownEditorState) {
	if state == nil || state.doc == nil {
		return
	}
	cursor := state.doc.Snapshot().Cursor
	for _, field := range state.nativeFields {
		if field.view.Composing() || field.version != field.view.Buffer.Version() {
			continue
		}
		value, _, exists := markdownNativePartValue(state, field)
		if !exists {
			continue
		}
		if field.source != value {
			field.view.Buffer.Set(value)
			field.source, field.version, field.errorText = value, field.view.Buffer.Version(), ""
		}
		if cursor != nil && cursor.Part == field.partID && (cursor.Field == field.key || cursor.Field == "") {
			markdownNativeSetSelection(&field.view, value, editor.ByteToRuneOffset(value, cursor.Start), editor.ByteToRuneOffset(value, cursor.End))
		}
	}
}

func textEditorChangedRange(before, after string) (prefix, oldEnd, newEnd int) {
	for prefix < len(before) && prefix < len(after) && before[prefix] == after[prefix] {
		prefix++
	}
	for prefix > 0 && (prefix < len(before) && !utf8.RuneStart(before[prefix]) || prefix < len(after) && !utf8.RuneStart(after[prefix])) {
		prefix--
	}
	oldEnd, newEnd = len(before), len(after)
	for oldEnd > prefix && newEnd > prefix && before[oldEnd-1] == after[newEnd-1] {
		oldEnd--
		newEnd--
	}
	for oldEnd < len(before) && !utf8.RuneStart(before[oldEnd]) {
		oldEnd++
		newEnd++
	}
	return
}
