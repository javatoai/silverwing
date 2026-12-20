package desktop

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"silverwing-go/internal/editor"

	"github.com/egoist/mygo/ui"
)

type markdownStructuredRichFieldState struct {
	key       string
	partID    uint64
	partKind  editor.PartKind
	row       int
	column    int
	taskIndex int
	start     int
	end       int
	source    string
	stale     bool
	rich      *markdownRichFieldState
}

func markdownStructuredTableFieldKey(partID uint64, row, column int) string {
	return fmt.Sprintf("cell-%d-%d-%d", partID, row, column)
}

func markdownStructuredTaskFieldKey(partID uint64, index int) string {
	return fmt.Sprintf("task-%d-%d", partID, index)
}

func allMarkdownStructuredRichFields(state *markdownEditorState) []*markdownRichFieldState {
	if state == nil || len(state.structuredRichFields) == 0 {
		return nil
	}
	keys := make([]string, 0, len(state.structuredRichFields))
	for key := range state.structuredRichFields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	fields := make([]*markdownRichFieldState, 0, len(keys))
	for _, key := range keys {
		if field := state.structuredRichFields[key]; field != nil && field.rich != nil && field.rich.input != nil {
			fields = append(fields, field.rich)
		}
	}
	return fields
}

func (s *app) markdownStructuredRichFieldKey(state *markdownEditorState, rich *markdownRichFieldState) (string, bool) {
	if state == nil || rich == nil {
		return "", false
	}
	for key, field := range state.structuredRichFields {
		if field != nil && field.rich == rich {
			return key, true
		}
	}
	return "", false
}

func (s *app) selectedMarkdownStructuredRich(state *markdownEditorState) *markdownRichFieldState {
	if state == nil || state.selectedStructuredRich == nil || state.selectedStructuredRich.rich == nil {
		return nil
	}
	selected := state.selectedStructuredRich
	rich := selected.rich
	if !s.markdownStructuredRichFieldCurrent(state, rich) {
		state.selectedStructuredRich = nil
		return nil
	}
	return rich
}

func (s *app) markdownStructuredRichFieldCurrent(state *markdownEditorState, rich *markdownRichFieldState) bool {
	if state == nil || rich == nil || state.closed || state.readOnly || state.detached || state.doc == nil || !s.markdownEditorIsCurrent(state) {
		return false
	}
	key, ok := s.markdownStructuredRichFieldKey(state, rich)
	if !ok {
		return false
	}
	field := state.structuredRichFields[key]
	if field == nil || field.rich != rich || field.stale || rich.input == nil || rich.model == nil || rich.source != field.source {
		return false
	}
	part, ok := markdownEditorPart(state, field.partID)
	if !ok || part.Kind != field.partKind {
		return false
	}
	rangeOfText, ok := markdownStructuredRichRange(part, field)
	if !ok || rangeOfText.Start != field.start || rangeOfText.End != field.end ||
		rangeOfText.Start < 0 || rangeOfText.End < rangeOfText.Start || rangeOfText.End > len(part.Source) {
		return false
	}
	return part.Source[rangeOfText.Start:rangeOfText.End] == field.source
}

func (s *app) pruneMarkdownStructuredRichFields(state *markdownEditorState) {
	if state == nil {
		return
	}
	if state.doc == nil {
		state.selectedStructuredRich = nil
		return
	}
	if len(state.structuredRichFields) == 0 {
		state.selectedStructuredRich = nil
		return
	}
	parts := state.doc.Parts()
	for key, field := range state.structuredRichFields {
		if field == nil {
			delete(state.structuredRichFields, key)
			continue
		}
		part, exists := markdownPartByID(parts, field.partID)
		_, rangeExists := markdownStructuredRichRange(part, field)
		if !exists || part.Kind != field.partKind || !rangeExists {
			if field.rich != nil && field.rich.input != nil {
				field.rich.input.cancelComposition()
			}
			s.observeMarkdownComposition(state, key, false)
			delete(state.structuredRichFields, key)
			if state.selectedStructuredRich == field {
				state.selectedStructuredRich = nil
			}
		}
	}
	if selected := state.selectedStructuredRich; selected != nil && (selected.rich == nil || !s.markdownStructuredRichFieldCurrent(state, selected.rich)) {
		state.selectedStructuredRich = nil
	}
}

func (s *app) commitMarkdownStructuredRichMutation(state *markdownEditorState, rich *markdownRichFieldState, coalesce bool, mutation func(*editor.RichBlock) error) (bool, error) {
	key, associated := s.markdownStructuredRichFieldKey(state, rich)
	if !associated {
		return false, nil
	}
	field := state.structuredRichFields[key]
	if !s.markdownStructuredRichFieldCurrent(state, rich) {
		return true, errors.New("Markdown 结构化编辑字段已失效")
	}
	if mutation == nil {
		return true, errors.New("Markdown 富文本变更为空")
	}
	part, ok := markdownEditorPart(state, field.partID)
	if !ok {
		return true, errors.New("Markdown 编辑块已移除")
	}
	currentRange, ok := markdownStructuredRichRange(part, field)
	if !ok || part.Source[currentRange.Start:currentRange.End] != field.source {
		return true, errors.New("文档内容已变化，请保留当前输入并重新确认后再编辑")
	}
	before := rich.model.Clone()
	if err := mutation(rich.model); err != nil {
		rich.model = before
		return true, err
	}
	serialized := rich.model.Source()
	if markdownStructuredIntroducedBlockSyntax(before.Source(), serialized) {
		rich.model = before
		return true, errors.New("表格单元格和任务项只支持行内格式，不能插入标题或列表结构")
	}
	serialized = markdownStructuredFieldSource(field.partKind, serialized)
	previous := state.doc.Snapshot()
	state.doc.ClearSelection()
	if err := state.doc.ReplaceRange(field.partID, currentRange.Start, currentRange.End, serialized, coalesce); err != nil {
		rich.model = before
		if previous.Selection != nil {
			state.doc.SetSelection(previous.Selection)
		} else if previous.TableSelection != nil {
			selection := previous.TableSelection
			_ = state.doc.SelectTableCells(selection.PartID, selection.FirstRow, selection.LastRow, selection.FirstColumn, selection.LastColumn)
		}
		return true, err
	}
	updated, ok := markdownEditorPart(state, field.partID)
	if !ok {
		return true, errors.New("Markdown 编辑块已移除")
	}
	field.source = serialized
	field.stale = false
	rich.source = serialized
	if !refreshMarkdownStructuredRichRanges(state, updated) {
		return true, errors.New("Markdown 结构化字段范围已变化，请重新选择后编辑")
	}
	s.commitMarkdownEditorSource(state, state.doc.Source())
	return true, nil
}

func (s *app) ensureMarkdownStructuredRichField(state *markdownEditorState, part editor.Part, key string, kind editor.PartKind, row, column, taskIndex int, textRange editor.SourceRange, p palette) (*markdownStructuredRichFieldState, error) {
	if state == nil || state.doc == nil || textRange.Start < 0 || textRange.End < textRange.Start || textRange.End > len(part.Source) {
		return nil, errors.New("Markdown 结构化字段范围无效")
	}
	if state.structuredRichFields == nil {
		state.structuredRichFields = make(map[string]*markdownStructuredRichFieldState)
	}
	source := part.Source[textRange.Start:textRange.End]
	field := state.structuredRichFields[key]
	if field == nil {
		field = &markdownStructuredRichFieldState{key: key, partID: part.ID, partKind: kind, row: row, column: column, taskIndex: taskIndex,
			start: textRange.Start, end: textRange.End, source: source}
		state.structuredRichFields[key] = field
		if err := s.initializeMarkdownStructuredRichField(state, field, part, source, p); err != nil {
			delete(state.structuredRichFields, key)
			return nil, err
		}
	} else {
		field.partID, field.partKind = part.ID, kind
		field.row, field.column, field.taskIndex = row, column, taskIndex
		field.start, field.end = textRange.Start, textRange.End
		if field.rich == nil || field.rich.input == nil || field.rich.model == nil {
			if err := s.initializeMarkdownStructuredRichField(state, field, part, source, p); err != nil {
				return nil, err
			}
		} else if field.source != source {
			if field.rich.input.composing || field.rich.input.dirty || field.rich.input.errorText != "" {
				field.stale = true
				s.lastError = "文档内容已变化，当前未提交的富文本输入已保留。"
			} else {
				if err := s.resetMarkdownStructuredRichField(field, part, source, p); err != nil {
					return nil, err
				}
			}
		} else {
			field.stale = false
		}
	}
	field.rich.palette = p
	field.rich.synchronizing = true
	field.rich.input.setContent(field.rich.model.Text(), markdownRichSpans(field.rich.model, p))
	field.rich.synchronizing = false
	return field, nil
}

func (s *app) initializeMarkdownStructuredRichField(state *markdownEditorState, field *markdownStructuredRichFieldState, part editor.Part, source string, p palette) error {
	model, err := editor.NewRichBlock(editor.Part{ID: part.ID, Kind: editor.PartRich,
		Range: editor.SourceRange{Start: field.start, End: field.end}, Source: source})
	if err != nil {
		return err
	}
	rich := &markdownRichFieldState{partID: part.ID, source: source, model: model, palette: p}
	rich.input = newNativeMarkdownRichTextField(model.Text(), markdownRichSpans(model, p))
	rich.selection = rich.input.getSelection()
	field.source, field.stale, field.rich = source, false, rich
	rich.input.onReplace = func(start, end int, value string) (string, []ui.Span, error) {
		handled, err := s.commitMarkdownStructuredRichMutation(state, rich, true, func(model *editor.RichBlock) error {
			return model.ReplaceUTF16(start, end, value)
		})
		if err != nil {
			return "", nil, err
		}
		if !handled {
			return "", nil, errors.New("Markdown 结构化编辑字段已失效")
		}
		return rich.model.Text(), markdownRichSpans(rich.model, rich.palette), nil
	}
	rich.input.onReplacementCaret = func() int { return rich.model.ReplacementCaretUTF16() }
	rich.input.onPointerDown = func() {
		if s.markdownStructuredRichFieldCurrent(state, rich) && !state.doc.Composing() {
			state.doc.ClearSelection()
		}
	}
	rich.input.onSelection = func(start, end int) {
		if rich.synchronizing || !s.markdownStructuredRichFieldCurrent(state, rich) || rich.input.composing || rich.input.dirty {
			return
		}
		rich.selection = rich.input.getSelection()
		currentField := state.structuredRichFields[field.key]
		if currentField == nil || currentField.rich != rich {
			return
		}
		state.selectedStructuredRich = currentField
		state.selectionPart = rich.partID
		localStart := ui.UTF16ByteOffset(rich.model.Text(), start)
		localEnd := ui.UTF16ByteOffset(rich.model.Text(), end)
		state.selectionFrom, state.selectionTo = currentField.start+localStart, currentField.start+localEnd
		state.doc.SetCursor(&editor.Cursor{Part: rich.partID, Start: currentField.start + localStart, End: currentField.start + localEnd, Field: currentField.key})
	}
	rich.input.onComposition = func(active bool) {
		if s.markdownEditorIsCurrent(state) && state.structuredRichFields[field.key] == field {
			s.observeMarkdownComposition(state, field.key, active)
		}
	}
	rich.input.onError = func(err error) {
		if s.markdownStructuredRichFieldCurrent(state, rich) {
			s.lastError = err.Error()
		}
	}
	return nil
}

func (s *app) resetMarkdownStructuredRichField(field *markdownStructuredRichFieldState, part editor.Part, source string, p palette) error {
	model, err := editor.NewRichBlock(editor.Part{ID: part.ID, Kind: editor.PartRich,
		Range: editor.SourceRange{Start: field.start, End: field.end}, Source: source})
	if err != nil {
		return err
	}
	field.source, field.stale = source, false
	field.rich.source, field.rich.model, field.rich.palette = source, model, p
	field.rich.synchronizing = true
	field.rich.input.setContent(model.Text(), markdownRichSpans(model, p))
	field.rich.synchronizing = false
	return nil
}

func (s *app) setMarkdownStructuredTaskChecked(state *markdownEditorState, renderedPart editor.Part, renderedTask editor.TaskItem, checked bool) error {
	if state == nil || state.doc == nil || state.readOnly || state.detached || !s.markdownEditorIsCurrent(state) {
		return errors.New("Markdown 任务列表已失效")
	}
	if state.doc.Composing() {
		return editor.ErrComposing
	}
	part, ok := markdownEditorPart(state, renderedPart.ID)
	if !ok || part.Kind != editor.PartTasks || part.Source != renderedPart.Source {
		return errors.New("文档内容已变化，请重新确认任务状态")
	}
	tasks := editor.TaskItems(part.Source)
	if renderedTask.Index < 0 || renderedTask.Index >= len(tasks) {
		return errors.New("任务复选框不存在")
	}
	task := tasks[renderedTask.Index]
	if task.CheckRange != renderedTask.CheckRange || task.Checked != renderedTask.Checked {
		return errors.New("文档内容已变化，请重新确认任务状态")
	}
	value := " "
	if checked {
		value = "x"
	}
	if err := state.doc.ReplaceRange(part.ID, task.CheckRange.Start, task.CheckRange.End, value, false); err != nil {
		return err
	}
	updated, ok := markdownEditorPart(state, part.ID)
	if ok {
		refreshMarkdownStructuredRichRanges(state, updated)
	}
	s.commitMarkdownEditorSource(state, state.doc.Source())
	return nil
}

func markdownEditorPart(state *markdownEditorState, partID uint64) (editor.Part, bool) {
	if state == nil || state.doc == nil {
		return editor.Part{}, false
	}
	return markdownPartByID(state.doc.Parts(), partID)
}

func markdownPartByID(parts []editor.Part, partID uint64) (editor.Part, bool) {
	for _, part := range parts {
		if part.ID == partID {
			return part, true
		}
	}
	return editor.Part{}, false
}

func markdownStructuredRichRange(part editor.Part, field *markdownStructuredRichFieldState) (editor.SourceRange, bool) {
	if field == nil || part.ID != field.partID || part.Kind != field.partKind {
		return editor.SourceRange{}, false
	}
	switch field.partKind {
	case editor.PartTable:
		rows := editor.TableCells(part.Source)
		if field.row < 0 || field.row >= len(rows) || field.column < 0 || field.column >= len(rows[field.row]) {
			return editor.SourceRange{}, false
		}
		return rows[field.row][field.column].Range, true
	case editor.PartTasks:
		tasks := editor.TaskItems(part.Source)
		if field.taskIndex < 0 || field.taskIndex >= len(tasks) {
			return editor.SourceRange{}, false
		}
		return tasks[field.taskIndex].TextRange, true
	default:
		return editor.SourceRange{}, false
	}
}

func refreshMarkdownStructuredRichRanges(state *markdownEditorState, part editor.Part) bool {
	valid := true
	for _, field := range state.structuredRichFields {
		if field == nil || field.partID != part.ID {
			continue
		}
		rangeOfText, ok := markdownStructuredRichRange(part, field)
		if !ok || rangeOfText.Start < 0 || rangeOfText.End < rangeOfText.Start || rangeOfText.End > len(part.Source) {
			field.stale = true
			valid = false
			continue
		}
		field.start, field.end = rangeOfText.Start, rangeOfText.End
		if field.rich != nil && field.source == part.Source[rangeOfText.Start:rangeOfText.End] {
			field.stale = false
		} else if field.rich != nil {
			field.stale = true
		}
	}
	return valid
}

func markdownStructuredFieldSource(kind editor.PartKind, source string) string {
	switch kind {
	case editor.PartTable:
		return escapeMarkdownStructuredTableCell(source)
	case editor.PartTasks:
		source = strings.TrimRight(source, "\r\n")
		source = strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
		return strings.ReplaceAll(source, "\n", " ")
	default:
		return source
	}
}

func escapeMarkdownStructuredTableCell(source string) string {
	source = strings.TrimRight(source, "\r\n")
	source = strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
	var out strings.Builder
	codeTicks, backslashes := 0, 0
	for index := 0; index < len(source); {
		char := source[index]
		if char == '|' {
			if codeTicks == 0 && backslashes%2 == 0 {
				out.WriteByte('\\')
			}
			out.WriteByte(char)
			backslashes = 0
			index++
			continue
		}
		if char == '`' && backslashes%2 == 0 {
			end := index + 1
			for end < len(source) && source[end] == '`' {
				end++
			}
			tickCount := end - index
			if codeTicks == 0 {
				codeTicks = tickCount
			} else if codeTicks == tickCount {
				codeTicks = 0
			}
			out.WriteString(source[index:end])
			backslashes = 0
			index = end
			continue
		}
		if char == '\n' {
			out.WriteString("<br>")
			backslashes = 0
		} else {
			out.WriteByte(char)
			if char == '\\' {
				backslashes++
			} else {
				backslashes = 0
			}
		}
		index++
	}
	return out.String()
}

var markdownStructuredHeadingRE = regexp.MustCompile(`^ {0,3}#{1,6}[ \t]+`)
var markdownStructuredListRE = regexp.MustCompile(`^[ \t]*(?:[-+*]|[0-9]+[.)])[ \t]+`)

func markdownStructuredIntroducedBlockSyntax(before, after string) bool {
	lines := func(source string) []string {
		return strings.Split(strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n"), "\n")
	}
	prior := make(map[string]int)
	for _, line := range lines(before) {
		if markdownStructuredHeadingRE.MatchString(line) || markdownStructuredListRE.MatchString(line) {
			prior[line]++
		}
	}
	for _, line := range lines(after) {
		if !markdownStructuredHeadingRE.MatchString(line) && !markdownStructuredListRE.MatchString(line) {
			continue
		}
		if prior[line] == 0 {
			return true
		}
		prior[line]--
	}
	return false
}

func markdownNonblankLineCount(source string) int {
	count := 0
	for _, line := range strings.Split(strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}
