package desktop

import (
	"errors"

	"silverwing-go/internal/editor"
)

// Every action that hides or persists an editor captures the same committed
// source. IME preedit and failed drafts stay with their current field.
func (s *app) captureMarkdownEditorInput(state *markdownEditorState) error {
	if state == nil || state.doc == nil || state.closed || state.readOnly {
		return nil
	}
	if isCommentDraftMarkdownOwner(state) {
		composers := s.requirementUnit.state.commentComposers
		if composers == nil || composers.active == nil || composers.active.markdown != state {
			return errors.New("评论编辑上下文已失效，当前输入已保留")
		}
		if !s.captureCommentMarkdownInput(composers.active) {
			return errors.New(firstNonEmpty(composers.active.errorText, "评论输入尚未提交，当前输入已保留"))
		}
		return nil
	}
	if state.detached {
		return nil
	}
	if !s.markdownEditorIsCurrent(state) {
		return errors.New("Markdown 编辑上下文已失效，请重新读取文件")
	}
	if state.live != nil {
		if state.binding != nil {
			return s.captureSettingsInstructionInput(state)
		}
		return s.captureMaterialsMarkdownInput(state)
	}
	if state.doc.Composing() {
		return editor.ErrComposing
	}
	for _, rich := range allMarkdownRichFields(state) {
		if rich.input.composing {
			return editor.ErrComposing
		}
		if rich.input.dirty || rich.input.errorText != "" {
			return errors.New("富文本输入尚未提交，请处理编辑错误后再继续；当前草稿已保留")
		}
	}
	if !s.flushMarkdownNativeFields(state) {
		if state.doc.Composing() {
			return editor.ErrComposing
		}
		return errors.New("源码输入尚未提交，请处理编辑错误后再继续；当前草稿已保留")
	}
	if !state.doc.Flush() {
		message := state.doc.Snapshot().Error
		if message == "" {
			message = "Markdown 输入尚未提交，当前草稿已保留"
		}
		return errors.New(message)
	}
	if state.doc.Composing() {
		return editor.ErrComposing
	}
	s.commitMarkdownEditorSource(state, state.doc.Source())
	return nil
}

// A mode transition has the same input barrier as saving: hidden native drafts
// must not be left behind while a source editor mutates the older document.
func (s *app) toggleMarkdownEditorSourceMode(state *markdownEditorState) {
	if state == nil || state.doc == nil || state.readOnly || state.detached || !s.markdownEditorIsCurrent(state) {
		return
	}
	if err := s.captureMarkdownEditorInput(state); err != nil {
		s.lastError = err.Error()
		return
	}
	s.clearMarkdownComposition(state)
	state.doc.ClearSelection()
	state.sourceMode = !state.sourceMode
}

func (s *app) saveMarkdownEditor(state *markdownEditorState) {
	if state == nil || state.doc == nil || state.readOnly || state.detached {
		return
	}
	if state.binding != nil && !s.markdownEditorIsCurrent(state) {
		return
	}
	if err := s.captureMarkdownEditorInput(state); err != nil {
		s.lastError = err.Error()
		return
	}
	if state.binding != nil {
		if state.binding.save != nil {
			state.binding.save()
		}
		return
	}
	s.flushMarkdownAutosave(s.documentAutosaveKey(state.path))
}

func (s *app) moveMarkdownEditorHistory(state *markdownEditorState, redo bool) {
	if state == nil || state.doc == nil || state.readOnly || state.detached {
		return
	}
	if state.binding != nil && !s.markdownEditorIsCurrent(state) {
		return
	}
	if err := s.captureMarkdownEditorInput(state); err != nil {
		s.lastError = err.Error()
		return
	}
	changed := false
	if redo {
		changed = state.doc.Redo()
	} else {
		changed = state.doc.Undo()
	}
	if changed {
		s.commitMarkdownEditorSource(state, state.doc.Source())
		s.syncMarkdownNativeFieldsFromDocument(state)
	}
}

func extendMarkdownBlockSelection(doc *editor.Document, partID uint64, direction int) bool {
	parts := doc.Parts()
	selection := doc.Snapshot().Selection
	if selection == nil {
		selection = &editor.Selection{First: partID, Last: partID}
	}
	for i, part := range parts {
		if part.ID != selection.Last {
			continue
		}
		target := i + direction
		if target < 0 || target >= len(parts) {
			return false
		}
		selection.Last = parts[target].ID
		doc.SetSelection(selection)
		return true
	}
	return false
}
