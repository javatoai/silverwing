package desktop

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// readonlyMarkdownReaderState keeps find, mode, zoom, and scroll independent
// for each read-only Markdown preview (instructions, requirements, and Skills).
type readonlyMarkdownReaderState struct {
	find             documentFindState
	findOpen         bool
	findDraft        string
	findFocusPending bool
	sourceMode       bool
	zoom             float32
	propertiesWidth  float32

	previewScroll  *ui.ScrollState
	sourceScroll   *ui.ScrollState
	externalScroll *ui.ScrollState
	view           *ui.Signal[readonlyReaderView]
}

type readonlyReaderView struct {
	findOpen, sourceMode bool
	zoom                 float32
}

func (r *readonlyMarkdownReaderState) presentation() *ui.Signal[readonlyReaderView] {
	if r.view == nil {
		r.view = ui.NewSignal(readonlyReaderView{r.findOpen, r.sourceMode, r.zoom})
	}
	return r.view
}

func (r *readonlyMarkdownReaderState) publish() {
	if r.view != nil {
		r.view.Set(readonlyReaderView{r.findOpen, r.sourceMode, r.zoom})
	}
}

func ensureReadonlyMarkdownReader(state *markdownEditorState) *readonlyMarkdownReaderState {
	if state == nil || !state.readOnly || state.doc == nil || state.closed {
		return nil
	}
	if state.readonlyReader == nil {
		state.readonlyReader = &readonlyMarkdownReaderState{zoom: 1}
	}
	if state.readonlyReader.zoom == 0 {
		state.readonlyReader.zoom = 1
	}
	return state.readonlyReader
}

// bindReadonlyMarkdownScroll connects a reader to a caller-owned
// reading position, when the caller already persists one in its own session.
// Passing nil falls back to the reader's private mode-specific scroll states.
func bindReadonlyMarkdownScroll(state *markdownEditorState, scroll *ui.ScrollState) {
	if state == nil || !state.readOnly {
		return
	}
	reader := ensureReadonlyMarkdownReader(state)
	if reader != nil {
		reader.externalScroll = scroll
	}
}

func readonlyMarkdownReaderScroll(reader *readonlyMarkdownReaderState, sourceMode bool) *ui.ScrollState {
	if reader.externalScroll != nil {
		return reader.externalScroll
	}
	scroll := &reader.previewScroll
	if sourceMode {
		scroll = &reader.sourceScroll
	}
	if *scroll == nil {
		*scroll = ui.NewScrollState()
	}
	return *scroll
}

func readonlyMarkdownReaderIdentity(state *markdownEditorState, sourceMode bool) string {
	if state == nil || state.doc == nil {
		return ""
	}
	mode := "rendered"
	if sourceMode {
		mode = "source"
	}
	return strings.Join([]string{"readonly-markdown", state.taskID, normalizedReadingPath(state.path), mode}, "\x00")
}

func prepareReadonlyMarkdownReaderFind(state *markdownEditorState, reader *readonlyMarkdownReaderState) {
	if state == nil || state.doc == nil || reader == nil {
		return
	}
	identity := readonlyMarkdownReaderIdentity(state, reader.sourceMode)
	var blocks []documentFindBlock
	if reader.sourceMode {
		blocks = readonlyMarkdownSourceFindBlocks(state.doc.Source())
	} else {
		blocks = frameworkMarkdownFindBlocks(state)
	}
	reader.find.set(identity, reader.find.query, blocks)
}

func readonlyMarkdownSourceFindBlocks(source string) []documentFindBlock {
	blocks := make([]documentFindBlock, 0, strings.Count(source, "\n")+1)
	for index, offset := 0, 0; offset <= len(source); index++ {
		end := strings.IndexByte(source[offset:], '\n')
		lineEnd := len(source)
		next := len(source) + 1
		if end >= 0 {
			lineEnd = offset + end
			next = lineEnd + 1
		}
		line := source[offset:lineEnd]
		if strings.HasSuffix(line, "\r") {
			line = strings.TrimSuffix(line, "\r")
		}
		blocks = append(blocks, documentFindBlock{key: readonlyMarkdownSourceLineKey(index), text: line, scrollY: float32(index) * 20, lineSize: 20})
		if next > len(source) {
			break
		}
		offset = next
	}
	return blocks
}

func readonlyMarkdownSourceLineKey(line int) string {
	return fmt.Sprintf("readonly-markdown-source-line-%d", line)
}

func openReadonlyMarkdownFind(state *markdownEditorState) bool {
	reader := ensureReadonlyMarkdownReader(state)
	if reader == nil {
		return false
	}
	prepareReadonlyMarkdownReaderFind(state, reader)
	reader.findOpen = true
	reader.find.navigate()
	reader.publish()
	reader.find.focusField()
	return true
}

func moveReadonlyMarkdownFind(state *markdownEditorState, delta int) bool {
	reader := ensureReadonlyMarkdownReader(state)
	if reader == nil || !reader.findOpen {
		return false
	}
	prepareReadonlyMarkdownReaderFind(state, reader)
	reader.find.move(delta)
	return true
}

func closeReadonlyMarkdownFind(state *markdownEditorState) {
	reader := ensureReadonlyMarkdownReader(state)
	if reader == nil {
		return
	}
	reader.findOpen = false
	reader.find.close()
	reader.publish()
}

func setReadonlyMarkdownSourceMode(state *markdownEditorState, source bool) bool {
	reader := ensureReadonlyMarkdownReader(state)
	if reader == nil || reader.sourceMode == source {
		return false
	}
	reader.sourceMode, state.sourceMode = source, source
	prepareReadonlyMarkdownReaderFind(state, reader)
	reader.publish()
	return true
}

func setReadonlyMarkdownZoom(state *markdownEditorState, delta float32) float32 {
	reader := ensureReadonlyMarkdownReader(state)
	if reader == nil {
		return 0
	}
	zoom := math.Round(float64(reader.zoom+delta)*10) / 10
	reader.zoom = float32(math.Max(.7, math.Min(1.6, zoom)))
	reader.publish()
	return reader.zoom
}

func renderReadonlyMarkdownReaderFindBar(p palette, state *markdownEditorState, reader *readonlyMarkdownReaderState) {
	if reader == nil || !reader.findOpen {
		return
	}
	f := &reader.find
	query := ui.NewSignal(f.query)
	disabled := func() bool { f.revision(); return len(f.hits) == 0 }
	ui.Row().Style(style.Height(38), style.NoShrink(true), style.Padding(0, 12), style.Gap(7), style.Background(p.soft), style.Align(style.Center)).Children(func() {
		input := ui.TextInput(query).Placeholder("查找正文")
		input.Element.Key(readonlyMarkdownInputKey(state)).Style(
			style.Grow(1), style.MinWidth(90), style.MaxWidth(250), style.Height(30), style.Padding(7),
			style.Background(p.bg), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(6),
		).Label("查找正文")
		f.bindField(input)
		input.OnChange(func() { f.set(f.identity, query.Peek(), f.blocks) }).OnSubmit(func() { f.move(1) })
		input.OnShortcut(0, ui.KeyEscape, func() { closeReadonlyMarkdownFind(state) })
		iconButton(readonlyMarkdownInputKey(state)+"-previous", "chevron-left", "上一个结果 · Shift+F3", p).Disabled(disabled).OnClick(func() { f.move(-1) })
		iconButton(readonlyMarkdownInputKey(state)+"-next", "chevron", "下一个结果 · F3", p).Disabled(disabled).OnClick(func() { f.move(1) })
		ui.Text(func() string { return documentFindStatus(f) }).Style(style.FontSize(11), style.TextColor(p.muted), style.NoWrap(true))
		ui.Show(func() bool { f.revision(); return f.truncated }, func() {
			label("仅统计前 10,000 处", 10, p.amber).Style(style.NoWrap(true))
		})
		ui.Spacer()
		iconButton(readonlyMarkdownInputKey(state)+"-close", "close", "关闭查找", p).OnClick(func() { closeReadonlyMarkdownFind(state) })
	})
}

func readonlyMarkdownInputKey(state *markdownEditorState) string {
	if state == nil {
		return "readonly-markdown-find"
	}
	return "readonly-markdown-find-" + state.taskID + "-" + normalizeIdentityPath(state.path)
}

// renderReadonlyMarkdownReader shares the native Markdown AST renderer while
// keeping reader interaction state detached from the task-material editor.
func (s *app) renderReadonlyMarkdownReader(p palette, state *markdownEditorState) {
	s.renderReadonlyMarkdownReaderWithMenu(p, state, nil)
}

// renderReadonlyMarkdownReaderActions binds document actions to the native
// selection menu. It reserves no title-row space.
func (s *app) renderReadonlyMarkdownReaderActions(p palette, state *markdownEditorState, extraMenu func(*overflowMenuBuilder)) {
	reader := ensureReadonlyMarkdownReader(state)
	if reader == nil {
		return
	}
	prepareReadonlyMarkdownReaderFind(state, reader)
	home := s.snapshot.Home
	state.contextMenu = func(_ *ui.Context, native *ui.Menu) {
		if state.closed || home != s.snapshot.Home || isSkillMarkdownPreview(state) && !s.skillMarkdownPreviewCurrent(state) {
			return
		}
		native.Separator()
		menu := &overflowMenuBuilder{native: native}
		menu.Item("find", "查找正文 · Ctrl+F").Icon("search").OnChoose(func() { openReadonlyMarkdownFind(state) })
		label := "查看 Markdown 源码"
		if reader.sourceMode {
			label = "查看 Markdown 预览"
		}
		menu.Item("toggle-markdown-mode", label).Icon("code").OnChoose(func() { setReadonlyMarkdownSourceMode(state, !reader.sourceMode) })
		if extraMenu != nil {
			menu.Separator()
			extraMenu(menu)
		}
	}
}

// A document owner may append its actions to the same native reading menu.
func (s *app) renderReadonlyMarkdownReaderWithMenu(p palette, state *markdownEditorState, extraMenu func(*overflowMenuBuilder)) {
	reader := ensureReadonlyMarkdownReader(state)
	if reader == nil {
		label("Markdown 预览暂不可用。", 13, p.muted)
		return
	}
	s.renderReadonlyMarkdownReaderActions(p, state, extraMenu)
	s.renderReadonlyMarkdownReaderContentWithInset(p, state, 0)
}

// renderReadonlyMarkdownReaderContent renders only the find bar (when open)
// and the scrollable document. Callers with a title row can render actions
// there via renderReadonlyMarkdownReaderActions and avoid a floating control.
func (s *app) renderReadonlyMarkdownReaderContent(p palette, state *markdownEditorState) {
	s.renderReadonlyMarkdownReaderContentWithInset(p, state, 0)
}

func (s *app) renderReadonlyMarkdownReaderContentWithInset(p palette, state *markdownEditorState, rightInset float32) {
	reader := ensureReadonlyMarkdownReader(state)
	if reader == nil {
		label("Markdown 预览暂不可用。", 13, p.muted)
		return
	}
	state.sourceMode = reader.sourceMode
	prepareReadonlyMarkdownReaderFind(state, reader)
	view := reader.presentation()
	ui.Shortcut(ui.Cmd, ui.KeyF, func() { openReadonlyMarkdownFind(state) })
	ui.Shortcut(0, ui.KeyF3, func() { moveReadonlyMarkdownFind(state, 1) })
	ui.Shortcut(ui.Shift, ui.KeyF3, func() { moveReadonlyMarkdownFind(state, -1) })
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		ui.Show(func() bool { return view.Get().findOpen }, func() { renderReadonlyMarkdownReaderFindBar(p, state, reader) })
		ui.DynamicOn(func() bool { return view.Get().sourceMode }, func(sourceMode bool) {
			const leftPadding float32 = 26
			rightPadding := leftPadding
			if rightInset > 0 {
				rightPadding = rightInset
			}
			scroll := readonlyMarkdownReaderScroll(reader, sourceMode)
			preview := ui.ScrollView().Style(style.Width(style.Fill), style.MinWidth(0), style.Grow(1), style.MinHeight(0)).
				TrackScroll(scroll)
			if sourceMode {
				preview.Style(style.Overflow(style.ScrollBoth))
			}
			if reader.externalScroll != nil {
				s.watchReadingScroll(reader.externalScroll)
			}
			ui.Watch(preview.Size().Get, func(size, _ ui.Size) {
				if size.Width > 0 {
					reader.find.viewport = preview.Bounds()
					reader.propertiesWidth = max(1, size.Width-leftPadding-rightPadding)
				}
			})
			preview.ContextMenu(func(menu *ui.Menu) {
				menu.EditItems()
				if state.contextMenu != nil {
					state.contextMenu(ui.Current(), menu)
				}
			}).OnScroll(func(event ui.ScrollEvent) bool {
				if event.Mods&ui.Ctrl == 0 || event.DY == 0 {
					return false
				}
				step := float32(-.1)
				if event.DY < 0 {
					step = .1
				}
				return setReadonlyMarkdownZoom(state, step) > 0
			})
			type displayedSource struct {
				source string
				zoom   float32
			}
			if sourceMode {
				preview.Selectable().Style(style.Padding(15, max(float32(15), rightInset), 15, 15))
			} else {
				padding := []float32{18, leftPadding}
				if rightInset > 0 {
					padding = []float32{18, rightPadding, 26, leftPadding}
				}
				preview.Style(style.Padding(padding[0], padding[1:]...))
			}
			preview.Children(func() {
				ui.DynamicOn(func() displayedSource {
					s.desktopState().changes.Get()
					return displayedSource{state.doc.Source(), view.Get().zoom}
				}, func(content displayedSource) {
					prepareReadonlyMarkdownReaderFind(state, reader)
					if sourceMode {
						// Only the source rows are replaced, never the tracked pane.
						renderReadonlyMarkdownSourceRows(p, state, reader)
						return
					}
					s.renderMarkdownPreview(p, state)
				})
			})
		})
	})
}

func renderReadonlyMarkdownSource(preview ui.Element, p palette, state *markdownEditorState, reader *readonlyMarkdownReaderState, rightInset float32) {
	preview.ContextMenu(func(menu *ui.Menu) {
		menu.EditItems()
		if state.contextMenu != nil {
			state.contextMenu(ui.Current(), menu)
		}
	}).Selectable().Style(style.Padding(15, max(float32(15), rightInset), 15, 15)).Children(func() {
		renderReadonlyMarkdownSourceRows(p, state, reader)
	})
}

func renderReadonlyMarkdownSourceRows(p palette, state *markdownEditorState, reader *readonlyMarkdownReaderState) {
	source := state.doc.Source()
	if strings.TrimSpace(source) == "" {
		label("（空）", scaleMarkdownSize(13, clampMarkdownZoom(reader.zoom)), p.muted)
		return
	}
	f := &reader.find
	view := reader.presentation()
	for _, block := range readonlyMarkdownSourceFindBlocks(source) {
		text := ui.Spans(func() []ui.Span {
			spans := f.spans(block.key, block.text, 0, p.text, nil)
			if len(spans) == 0 {
				spans = []ui.Span{{Text: " "}}
			}
			return spans
		}).Style(style.Font("Consolas, monospace"), style.FontSize(func() float32 {
			return scaleMarkdownSize(13, clampMarkdownZoom(view.Get().zoom))
		}), style.LineHeight(1.5), style.NoWrap(true))
		ui.Watch(f.revision, func(_, _ uint64) {
			if f.shouldRevealRange(block.key, 0, maxInt(len(block.text), 1)) {
				text.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
		})
	}
}
