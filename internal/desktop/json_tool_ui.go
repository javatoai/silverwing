package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"silverwing-go/internal/tools"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

type jsonToolPresentation struct {
	status, tooltip                                string
	chars, lines, matches                          int
	projection                                     uint64
	canAct, canFormat, canUndo, canRedo, canLocate bool
}

func (s *app) renderJSONTool(p palette, state *toolPageState) {
	c := ui.Current()
	e := &state.jsonEditor
	s.pullJSONNativeInput(state)
	state.syncJSONEditor()
	e.syncNative()
	focusEditor := e.pendingSelection && e.pendingFocus
	if e.pendingSelection {
		e.selectNative(e.selectionStart, e.selectionEnd)
		s.rememberJSONEditorSelection(state)
		e.pendingSelection, e.pendingFocus = false, false
	}
	open, query, index := ui.NewSignal(e.finding), ui.NewSignal(e.findQuery), ui.NewSignal(e.findIndex)
	var editor ui.Element
	presentation := ui.NewSignal(s.currentJSONToolPresentation(state))
	publishingFind := false
	state.mountToolProjection(func() {
		publishingFind = true
		defer func() { publishingFind = false }()
		if editor.Valid() {
			s.updateJSONToolProjection(state, editor)
		}
		presentation.Set(s.currentJSONToolPresentation(state))
		query.Set(e.findQuery)
		index.Set(e.findIndex)
		open.Set(e.finding)
	})
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		e.finding, e.findChanged = true, true
		s.publishDeveloperToolChange()
	})
	ui.Watch(func() struct {
		open  bool
		query string
		index int
	} {
		return struct {
			open  bool
			query string
			index int
		}{open.Get(), query.Get(), index.Get()}
	}, func(values, _ struct {
		open  bool
		query string
		index int
	}) {
		if publishingFind || e.finding == values.open && e.findQuery == values.query && e.findIndex == values.index {
			return
		}
		e.finding, e.findQuery, e.findIndex = values.open, values.query, values.index
		e.findChanged = true
		s.publishDeveloperToolChange()
	})
	e.native.OnInput = s.jsonNativeInput(state, c)
	e.native.OnLimitExceeded = func() {
		s.rejectJSONToolInput(state)
		s.publishDeveloperToolChange()
	}
	e.native.OnCompositionChanged = func(active bool) {
		if !active {
			c.Post(s.publishDeveloperToolChange)
		}
	}
	s.bindJSONEditorCommands(state, c)
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Height(32), style.NoShrink(true), style.Gap(6)).Children(func() {
			for _, operation := range []struct{ id, label string }{
				{"format", "格式化"}, {"compact", "压缩"}, {"escape", "转义"}, {"unescape", "反转义"},
			} {
				primary := operation.id == "format"
				reactiveToolButton("json-op-"+operation.id, operation.label, p, primary, func() bool {
					view := presentation.Get()
					if primary {
						return view.canFormat
					}
					return view.canAct
				}).OnClick(func() {
					s.pullJSONNativeInput(state)
					if primary {
						s.runDeveloperToolPrimaryAction(state, "JSON")
					} else {
						s.dispatchJSON(operation.id)
					}
					s.publishDeveloperToolChange()
				})
			}
			ui.Spacer()
		})
		ui.Column().Key("json-tool-editor").Style(
			style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Background(p.surface),
			style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12), style.Overflow(style.Clip),
		).Children(func() {
			s.renderJSONEditorToolbar(p, state, presentation, open, c.Size())
			ui.FindBar(open, query, func() int { return presentation.Get().matches }, index)
			ui.Divider()
			ui.Row().Key("json-tool-editor-body").Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
				s.renderJSONToolGutter(p, state, presentation)
				editor = TextEditor(p, &e.native).Key("json-source-editor").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
				if focusEditor {
					editor.AutoFocus()
				}
				ui.Watch(e.native.Version, func(version, _ uint64) {
					if e.nativeVersion != version {
						s.publishDeveloperToolChange()
					}
				})
				ui.Watch(e.native.Selection, func(_ codeeditor.Selection, _ codeeditor.Selection) {
					if e.native.Focused() && !e.pendingSelection && !e.native.Composing() && e.nativeVersion == e.native.Buffer.Version() {
						s.rememberJSONEditorSelection(state)
					}
				})
			})
		})
	})
}

func (s *app) currentJSONToolPresentation(state *toolPageState) jsonToolPresentation {
	e := &state.jsonEditor
	view := jsonToolPresentation{
		tooltip: state.jsonError, chars: e.sourceIndex.utf16Length(), lines: e.sourceIndex.lineCount(),
		matches: len(e.sourceMatches.get(state.jsonSource, e.findQuery)), projection: e.projectionRevision,
		canAct: s.toolOperationEnabled(state, "tool.json"), canFormat: s.toolPrimaryActionEnabled(state, "JSON"),
		canUndo: e.historyIndex > 0, canRedo: e.historyIndex+1 < len(e.history),
		canLocate: state.jsonError != "" && state.jsonErrorLine > 0 && !state.jsonPending,
	}
	switch {
	case state.jsonPending && strings.TrimSpace(state.jsonSource) != "":
		view.status = "校验中…"
	case state.jsonError != "":
		view.status = "输入有误"
		if state.jsonErrorLine > 0 {
			view.status = fmt.Sprintf("第 %d 行有误", state.jsonErrorLine)
		}
	case state.jsonValid:
		view.status = "格式正确"
	}
	return view
}

func (s *app) renderJSONEditorToolbar(p palette, state *toolPageState, view *ui.Signal[jsonToolPresentation], open *ui.Signal[bool], windowSize ui.Reader[ui.Size]) {
	ui.Row().Style(style.Height(32), style.NoShrink(true), style.Padding(0, 8), style.Gap(0), style.Background(p.soft)).Children(func() {
		label("JSON", 12, p.text).Style(style.FontWeight(500), style.Padding(0, 12, 0, 4))
		ui.Show(func() bool { return windowSize.Get().Width >= 560 }, func() {
			ui.Text(func() string {
				data := view.Get()
				return fmt.Sprintf("%d 字符 · %d 行", data.chars, data.lines)
			}).Style(style.FontSize(11), style.TextColor(p.muted), style.FontWeight(500), style.Margin(0, 12, 0, 0))
		})
		ui.Text(func() string { return view.Get().status }).Style(
			style.FontSize(11), style.Grow(1), style.MinWidth(0), style.SingleLine(true),
			style.TextColor(func() style.Color {
				if view.Get().tooltip != "" {
					return p.amber
				}
				return p.muted
			}),
		).Tooltip(func() string { return view.Get().tooltip })
		ui.Row().Key("json-error-locate-slot").Style(style.Width(28), style.Height(28), style.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return view.Get().canLocate }, func() {
				jsonEditorIconButton("json-locate-error", "定位错误", "search", p, true, false).OnClick(func() {
					state.jsonErrorLocatePending = true
					s.publishDeveloperToolChange()
				})
			})
		})
		reactiveJSONEditorIconButton("json-editor-undo", "撤销", "undo", p, func() bool { return view.Get().canUndo }, func() bool { return false }).OnClick(func() {
			s.moveJSONEditorHistory(state, false)
			s.publishDeveloperToolChange()
		})
		reactiveJSONEditorIconButton("json-editor-redo", "重做", "redo", p, func() bool { return view.Get().canRedo }, func() bool { return false }).OnClick(func() {
			s.moveJSONEditorHistory(state, true)
			s.publishDeveloperToolChange()
		})
		reactiveJSONEditorIconButton("json-editor-find", "查找", "search", p, func() bool { return true }, open.Get).OnClick(func() {
			open.Set(!open.Peek())
		})
	})
}

func (s *app) updateJSONToolProjection(state *toolPageState, editor ui.Element) {
	e := &state.jsonEditor
	if e.native.Composing() {
		return
	}
	s.pullJSONNativeInput(state)
	state.syncJSONEditor()
	if e.findQuery != e.lastFindQuery {
		e.lastFindQuery, e.findIndex, e.findChanged = e.findQuery, 0, true
	}
	matches := e.sourceMatches.get(state.jsonSource, e.findQuery)
	e.findIndex = bounded(e.findIndex, 0, max(0, len(matches)-1))
	if e.findChanged && e.finding && len(matches) != 0 {
		match := matches[e.findIndex]
		revealJSONProjectionRange(state, match.start, match.end)
		e.setPendingSelectionWithoutFocus(projectedOffset(e.projection, match.start), projectedOffset(e.projection, match.end))
	}
	e.findChanged = false
	if state.jsonErrorLocatePending && !state.jsonValid {
		start := e.sourceIndex.errorRuneOffset(state.jsonErrorLine, state.jsonErrorColumn)
		revealJSONProjectionRange(state, start, start+1)
		e.setPendingSourceSelection(start, min(start+1, e.sourceIndex.runeCount()))
		state.jsonErrorLocatePending = false
	}
	e.syncNative()
	e.syncNativeFindHighlights(state, matches)
	e.native.Refresh()
	if e.pendingSelection {
		if e.pendingFocus {
			editor.Focus()
		}
		e.selectNative(e.selectionStart, e.selectionEnd)
		s.rememberJSONEditorSelection(state)
		e.pendingSelection, e.pendingFocus = false, false
	}
}

func (s *app) rememberJSONEditorSelection(state *toolPageState) {
	e := &state.jsonEditor
	start, end := e.nativeSelection()
	e.lastSelection = jsonEditorSnapshot{
		text: state.jsonSource, selectionStart: originalOffset(e.projection, start), selectionEnd: originalOffset(e.projection, end),
	}
}

type jsonGutterLine struct {
	n            int
	y            float32
	active       bool
	fold, folded bool
	pointer      string
}

func (s *app) renderJSONToolGutter(p palette, state *toolPageState, view *ui.Signal[jsonToolPresentation]) {
	e := &state.jsonEditor
	gutter := ui.Box().Key("tool-json-gutter").Style(
		style.Width(func() style.Length {
			return style.Px(float32(max(72, len(strconv.Itoa(max(1, view.Get().lines)))*9+34)))
		}),
		style.Height(style.Fill), style.Background(p.soft.Mix(p.surface, .55)), style.Overflow(style.Clip),
	)
	rows := ui.NewSignalFunc([]jsonGutterLine(nil), slices.Equal)
	viewportSize := gutter.Size()
	ui.Watch(func() struct {
		viewport   codeeditor.Viewport
		size       ui.Size
		active     codeeditor.Selection
		projection uint64
	} {
		return struct {
			viewport   codeeditor.Viewport
			size       ui.Size
			active     codeeditor.Selection
			projection uint64
		}{e.native.Viewport(), viewportSize.Get(), e.native.Selection(), view.Get().projection}
	}, func(snapshot, _ struct {
		viewport   codeeditor.Viewport
		size       ui.Size
		active     codeeditor.Selection
		projection uint64
	}) {
		position := snapshot.viewport.Position
		e.scroll.X, e.scroll.Y = position.X, float32(position.Y)
		rows.Set(jsonVisibleGutterLines(state, snapshot.size.Height))
		gutter.Repaint()
	})
	gutter.Draw(func(painter *ui.Painter, bounds ui.Rect) {
		painter.Clip(bounds, 0, func() {
			for _, row := range rows.Peek() {
				color := p.muted
				if e.native.Theme != nil {
					color = e.native.Theme.LineNumber
					if row.active {
						color = e.native.Theme.ActiveLineNumber
					}
				}
				layout := painter.ShapeText(strconv.Itoa(row.n), style.Of(style.Font("monospace"), style.FontSize(textEditorFontSize)), 0)
				painter.Text(layout, bounds.X+bounds.W-8-layout.Width, bounds.Y+row.y, color)
			}
		})
	})
	gutter.Children(func() {
		ui.For(func() []jsonGutterLine {
			var folds []jsonGutterLine
			for _, row := range rows.Get() {
				if row.fold {
					folds = append(folds, row)
				}
			}
			return folds
		}, func(row jsonGutterLine) string { return row.pointer }, func(row jsonGutterLine) {
			mark := "⌄"
			if row.folded {
				mark = "›"
			}
			button := ui.ButtonBase().Key("json-gutter-fold-"+row.pointer).Label(mark).Style(
				style.Position(style.Absolute), style.Top(row.y), style.Left(4), style.Width(18), style.Height(18),
				style.Align(style.Center), style.Justify(style.Center), style.Background(p.soft),
			)
			button.Children(func() { label(mark, 11, p.muted) })
			button.OnClick(func() {
				s.toggleJSONFold(state, row.pointer)
				s.publishDeveloperToolChange()
			})
		})
	})
}

func jsonVisibleGutterLines(state *toolPageState, height float32) []jsonGutterLine {
	e := &state.jsonEditor
	count := e.lines.Count()
	if height <= 0 || count == 0 {
		return nil
	}
	numbers := jsonEditorGutterLines(state)
	folds := jsonFoldNodesByVisibleLine(state)
	first := e.lines.At(e.scroll.Y)
	active := e.native.CursorPos().Line
	result := make([]jsonGutterLine, 0, 32)
	for line := first; line < count; line++ {
		y := e.lines.Top(line) - e.scroll.Y
		if y >= height {
			break
		}
		number := line + 1
		if line < len(numbers) {
			number = numbers[line]
		}
		node, fold := folds[line]
		result = append(result, jsonGutterLine{
			n: number, y: y, active: line == active, fold: fold, folded: fold && e.folded[node.Pointer], pointer: node.Pointer,
		})
	}
	return result
}

func jsonNodeByPointer(nodes []tools.JSONSourceNode, pointer string) (tools.JSONSourceNode, bool) {
	for _, node := range nodes {
		if node.Pointer == pointer {
			return node, true
		}
	}
	return tools.JSONSourceNode{}, false
}

func (s *app) dispatchJSON(operation string) {
	state := s.ensureToolState()
	if operation == "validate" {
		state.validateJSON(state.jsonSource)
		return
	}
	if state.jsonValidationCancel != nil {
		state.jsonValidationCancel()
		state.jsonValidationCancel = nil
	}
	state.jsonPending = false
	s.act("tool.json", "", "", "", "", state.jsonSource, map[string]any{"operation": operation, "revision": state.jsonRevision})
}

func utf8RuneCount(source string) int { return utf8.RuneCountInString(source) }

func jsonErrorRuneOffset(source string, line, column int) int {
	if line < 1 {
		return 0
	}
	runes := []rune(source)
	currentLine, offset := 1, 0
	for offset < len(runes) && currentLine < line {
		if runes[offset] == '\r' {
			offset++
			if offset < len(runes) && runes[offset] == '\n' {
				offset++
			}
			currentLine++
		} else if runes[offset] == '\n' {
			offset++
			currentLine++
		} else {
			offset++
		}
	}
	units := max(0, column-1)
	for offset < len(runes) && units > 0 {
		width := utf16.RuneLen(runes[offset])
		if width < 0 {
			width = 1
		}
		if units < width {
			break
		}
		units -= width
		offset++
	}
	return bounded(offset, 0, len(runes))
}

func utf16OffsetToByte(source string, offset int) int {
	if offset <= 0 {
		return 0
	}
	units := 0
	for index, value := range source {
		if units >= offset {
			return index
		}
		width := utf16.RuneLen(value)
		if width < 0 {
			width = 1
		}
		if units+width > offset {
			return index
		}
		units += width
	}
	return len(source)
}

func utf16OffsetToRune(source string, offset int) int {
	if offset <= 0 {
		return 0
	}
	units, runes := 0, 0
	for _, value := range source {
		if units >= offset {
			return runes
		}
		width := utf16.RuneLen(value)
		if width < 0 {
			width = 1
		}
		if units+width > offset {
			return runes
		}
		units += width
		runes++
	}
	return runes
}

func jsonOperationLabel(operation string) string {
	switch operation {
	case "compact":
		return "压缩"
	case "escape":
		return "转义"
	case "unescape":
		return "反转义"
	case "validate":
		return "校验"
	default:
		return "格式化"
	}
}
