package desktop

import (
	"regexp"
	"runtime"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/workspace"
)

// Matches use byte ranges in an original source line, never a folded display
// row or a lowercased copy. Unicode and inline syntax keep their exact text.
type workspaceDiffRowsMatch struct{ sourceIndex, start, end int }

type workspaceDiffRowsControls struct {
	searchOpen, lineOpen          bool
	searchField, lineField        ui.Element
	revealMatch                   bool
	old                           bool
	query, matchedQuery, lineText string
	matchedOld, matchedStrict     bool
	matched                       bool
	matches                       []workspaceDiffRowsMatch
	match                         int
	message                       string
}

func (controls *workspaceDiffRowsControls) refresh(view *workspaceDiffRowsView) {
	if controls.matched && controls.matchedQuery == controls.query && controls.matchedOld == controls.old && controls.matchedStrict == view.changedOnly {
		return
	}
	controls.matched, controls.matchedQuery = true, controls.query
	controls.matchedOld, controls.matchedStrict = controls.old, view.changedOnly
	controls.matches, controls.match = nil, -1
	if controls.query == "" {
		return
	}
	pattern, err := regexp.Compile("(?i)" + regexp.QuoteMeta(controls.query))
	if err != nil {
		return
	}
	for sourceIndex, row := range view.sourceRows {
		if view.changedOnly && !row.changed {
			continue
		}
		cell := row.new
		if controls.old {
			cell = row.old
		}
		if cell.line == nil {
			continue
		}
		for _, match := range pattern.FindAllStringIndex(cell.line.Text, -1) {
			controls.matches = append(controls.matches, workspaceDiffRowsMatch{sourceIndex, match[0], match[1]})
		}
	}
}

func (view *workspaceDiffRowsView) find(query string, direction int) bool {
	defer view.publishRowsView()
	controls := &view.controls
	controls.query = query
	controls.refresh(view)
	if len(controls.matches) == 0 {
		return false
	}
	if direction < 0 {
		controls.match--
		if controls.match < 0 {
			controls.match = len(controls.matches) - 1
		}
	} else {
		controls.match = (controls.match + 1) % len(controls.matches)
	}
	match := controls.matches[controls.match]
	folded := view.sourceToDisplay[match.sourceIndex] < 0
	if !view.revealSource(match.sourceIndex) {
		return false
	}
	controls.revealMatch = true
	controls.message = ""
	if folded {
		controls.message = "已展开匹配行附近的上下文"
	}
	view.revealMatchX()
	return true
}

func (view *workspaceDiffRowsView) goToLine(old bool, number int) bool {
	defer view.publishRowsView()
	controls := &view.controls
	lineSources := view.newLineSources
	if old {
		lineSources = view.oldLineSources
	}
	source, found := lineSources[number]
	if !found || number <= 0 {
		controls.message = "该原始行号不在已加载范围内"
		return false
	}
	if view.changedOnly && !view.sourceRows[source].changed {
		controls.message = "该行不在仅看改动范围内"
		return false
	}
	folded := view.sourceToDisplay[source] < 0
	if !view.revealSource(source) {
		return false
	}
	controls.message = ""
	if folded {
		controls.message = "已展开目标行附近的上下文"
	}
	return true
}


func (view *workspaceDiffRowsView) openSearch() {
	view.controls.searchOpen, view.controls.lineOpen = true, false
	view.controls.message = ""
	view.publishRowsView()
	if view.controls.searchField.Valid() {
		view.controls.searchField.Focus()
	}
}

func (view *workspaceDiffRowsView) openLine() {
	view.controls.searchOpen, view.controls.lineOpen = false, true
	view.controls.message = ""
	view.publishRowsView()
	if view.controls.lineField.Valid() {
		view.controls.lineField.Focus()
	}
}

func (view *workspaceDiffRowsView) closeControls() {
	view.controls.searchOpen, view.controls.lineOpen = false, false
	view.controls.message = ""
	view.focusReadingPane()
	view.publishRowsView()
}

func (view *workspaceDiffRowsView) useDiffSide(old bool) {
	if view.controls.old == old {
		return
	}
	view.controls.old = old
	view.controls.refresh(view)
	view.publishRowsView()
}

// Only the read-only panes and their toolbar own these shortcuts.
func (view *workspaceDiffRowsView) bindPaneShortcuts(pane ui.Element, state *workspaceHistoryState, old func() bool) {
	pane.OnShortcut(ui.Cmd, ui.KeyF, func() { view.useDiffSide(old()); view.openSearch() })
	pane.OnShortcut(ui.Ctrl, ui.KeyG, func() { view.useDiffSide(old()); view.openLine() })
	moveFind := func(direction int) {
		view.useDiffSide(old())
		if view.controls.query == "" {
			view.openSearch()
			return
		}
		view.controls.searchOpen, view.controls.lineOpen = true, false
		if view.find(view.controls.query, direction) {
			view.focusReadingPane()
		}
	}
	pane.OnShortcut(0, ui.KeyF3, func() { moveFind(1) })
	pane.OnShortcut(ui.Shift, ui.KeyF3, func() { moveFind(-1) })
	if runtime.GOOS == "darwin" {
		pane.OnShortcut(ui.Super, ui.KeyG, func() { moveFind(1) })
		pane.OnShortcut(ui.Super|ui.Shift, ui.KeyG, func() { moveFind(-1) })
	}
	if !view.singlePane {
		mods, key := ui.Modifiers(ui.Alt), ui.KeyF5
		if runtime.GOOS == "darwin" {
			mods, key = ui.Super, ui.KeyF8
		}
		move := func(step int) { view.useDiffSide(old()); view.moveHunk(state, step) }
		pane.OnShortcut(mods, key, func() { move(1) })
		pane.OnShortcut(mods|ui.Shift, key, func() { move(-1) })
	}
}

func workspaceDiffRowsToolButton[T ui.StringValue](key string, text T, p palette) ui.Element {
	button := ui.ButtonBase().Key(key).Style(
		s.Height(24), s.Padding(0, 7), s.Radius(5), s.Align(s.Center), s.Justify(s.Center),
		s.Background(p.surface), s.TextColor(p.text),
		s.Hover(s.Background(p.selected)), s.Disabled(s.TextColor(p.muted)),
	).Label(text)
	button.Children(func() { ui.Text(text).Style(s.FontSize(10), s.NoWrap(true)) })
	return button
}

func renderWorkspaceDiffRowsNavigation(p palette, state *workspaceHistoryState, view *workspaceDiffRowsView, comparison *workspace.WorkspaceFileComparison) {
	if view.singlePane {
		return
	}
	count := len(view.hunks)
	if state.DiffHunkSelected && state.DiffHunkIndex >= count {
		state.DiffHunkIndex, state.DiffHunkSelected = max(0, count-1), count > 0
	}
	changes := view.rowsChanges()
	hasHunks := func() bool { return count > 0 }
	ratio := func() float32 { return firstNonZeroSplitRatio(view.splitPercent.Get()/100, .5) }
	header := workspaceDiffHeader(p, state, comparison, ratio, func(_ func() float32) {
		workspaceDiffHunkButton("workspace-diff-rows-hunk-previous", "上一处", p, hasHunks, func() { view.moveHunk(state, -1) })
		ui.Text(func() string {
			changes.Get()
			switch {
			case count == 0:
				return "无差异块"
			case state.DiffHunkSelected:
				return strconv.Itoa(state.DiffHunkIndex+1) + " / " + strconv.Itoa(count)
			default:
				return strconv.Itoa(count) + " 处差异"
			}
		}).Style(s.FontSize(10), s.TextColor(p.muted), s.NoWrap(true))
		workspaceDiffHunkButton("workspace-diff-rows-hunk-next", "下一处", p, hasHunks, func() { view.moveHunk(state, 1) })
		added, removed := workspaceDiffRowsStats(view)
		label("+"+formatWorkspaceDiffCount(added), 10, p.green).Style(s.NoWrap(true), s.NoShrink(true))
		label("−"+formatWorkspaceDiffCount(removed), 10, p.danger).Style(s.NoWrap(true), s.NoShrink(true))
	}, func() {
		workspaceDiffRowsToolButton("workspace-diff-rows-find", "查找", p).OnClick(view.openSearch)
		workspaceDiffRowsToolButton("workspace-diff-rows-line", "跳到行", p).OnClick(view.openLine)
	})
	view.bindPaneShortcuts(header, state, func() bool { return view.controls.old })
}

func renderWorkspaceDiffRowsControls(p palette, view *workspaceDiffRowsView) {
	controls, changes := &view.controls, view.rowsChanges()
	ui.DynamicOn(func() string {
		changes.Get()
		switch {
		case controls.searchOpen:
			return "find"
		case controls.lineOpen:
			return "line"
		default:
			return ""
		}
	}, func(mode string) {
		if mode == "" {
			return
		}
		bar := ui.Row().Style(s.Width(s.Fill), s.Height(32), s.NoShrink(true), s.Padding(2, 6), s.Gap(4), s.Align(s.Center)).
			OnShortcut(0, ui.KeyEscape, view.closeControls)
		if mode == "find" {
			bar.OnShortcut(0, ui.KeyF3, func() { view.find(controls.query, 1) })
			bar.OnShortcut(ui.Shift, ui.KeyF3, func() { view.find(controls.query, -1) })
		}
		bar.Children(func() {
			if !view.singlePane {
				workspaceDiffRowsToolButton("workspace-diff-rows-control-side", func() string {
					changes.Get()
					if controls.old {
						return "修改前"
					}
					return "当前版本"
				}, p).OnClick(func() { view.useDiffSide(!controls.old) })
			}
			if mode == "find" {
				renderWorkspaceDiffRowsFind(p, view)
			} else {
				renderWorkspaceDiffRowsGoToLine(p, view)
			}
			workspaceDiffRowsToolButton("workspace-diff-rows-control-close", "关闭", p).OnClick(view.closeControls)
		})
		if mode == "find" {
			ui.Show(func() bool { changes.Get(); return view.changedOnly }, func() {
				label("仅在改动行中查找", 10, p.muted).Style(s.Padding(0, 8), s.NoWrap(true), s.NoShrink(true))
			})
		}
		ui.Show(func() bool { changes.Get(); return controls.message != "" }, func() {
			ui.Text(func() string { changes.Get(); return controls.message }).Style(
				s.FontSize(10), s.TextColor(p.muted), s.Padding(0, 8), s.NoWrap(true), s.NoShrink(true),
			)
		})
	})
}

func renderWorkspaceDiffRowsFind(p palette, view *workspaceDiffRowsView) {
	controls, changes := &view.controls, view.rowsChanges()
	query := ui.NewSignal(controls.query)
	move := func(direction int) { view.find(query.Peek(), direction) }
	input := ui.TextInput(query).Placeholder("查找差异文本").OnSubmit(func() { move(1) })
	el := input.Key("workspace-diff-rows-search-input").Label("查找差异文本").
		Style(s.Grow(1), s.MinWidth(0), s.FontSize(11)).Ref(&controls.searchField).AutoFocus()
	el.OnShortcut(ui.Cmd, ui.KeyF, func() { el.Focus() })
	el.OnShortcut(0, ui.KeyEscape, view.closeControls)
	el.OnShortcut(0, ui.KeyF3, func() { move(1) })
	el.OnShortcut(ui.Shift, ui.KeyF3, func() { move(-1) })
	el.OnShortcut(ui.Shift, ui.KeyEnter, func() { move(-1) })
	if runtime.GOOS == "darwin" {
		el.OnShortcut(ui.Super, ui.KeyG, func() { move(1) })
		el.OnShortcut(ui.Super|ui.Shift, ui.KeyG, func() { move(-1) })
	}
	ui.Watch(query.Get, func(value, _ string) {
		if value != controls.query {
			controls.query, controls.message = value, ""
			controls.refresh(view)
			view.publishRowsView()
		}
	})
	ui.Text(func() string {
		changes.Get()
		return strconv.Itoa(controls.match+1) + " / " + strconv.Itoa(len(controls.matches)) + " 处"
	}).Style(s.FontSize(10), s.TextColor(p.muted), s.NoWrap(true))
	disabled := func() bool { changes.Get(); return len(controls.matches) == 0 }
	workspaceDiffRowsToolButton("workspace-diff-rows-find-previous", "上一个", p).Disabled(disabled).OnClick(func() { move(-1) })
	workspaceDiffRowsToolButton("workspace-diff-rows-find-next", "下一个", p).Disabled(disabled).OnClick(func() { move(1) })
}

func renderWorkspaceDiffRowsGoToLine(p palette, view *workspaceDiffRowsView) {
	controls := &view.controls
	value := ui.NewSignal(controls.lineText)
	submit := func() { controls.lineText = value.Peek(); view.submitLine() }
	ui.TextInput(value).Placeholder("原始行号").OnSubmit(submit).
		Key("workspace-diff-rows-line-input").Label("跳到原始行").
		Style(s.Width(140), s.MinWidth(0), s.FontSize(11)).Ref(&controls.lineField).AutoFocus().
		OnShortcut(0, ui.KeyEscape, view.closeControls)
	ui.Watch(value.Get, func(text, _ string) { controls.lineText = text })
	workspaceDiffRowsToolButton("workspace-diff-rows-line-go", "跳转", p).OnClick(submit)
	ui.Spacer()
}

func (view *workspaceDiffRowsView) submitLine() {
	number, err := strconv.Atoi(strings.TrimSpace(view.controls.lineText))
	if err != nil || number <= 0 {
		view.controls.message = "请输入有效的原始行号"
		view.publishRowsView()
		return
	}
	if view.goToLine(view.controls.old, number) {
		view.focusReadingPane()
	}
}
func (view *workspaceDiffRowsView) currentMatch() (workspaceDiffRowsMatch, bool) {
	controls := &view.controls
	if !controls.searchOpen || controls.match < 0 || controls.match >= len(controls.matches) {
		return workspaceDiffRowsMatch{}, false
	}
	return controls.matches[controls.match], true
}

func (view *workspaceDiffRowsView) revealMatchX() {
	if !view.controls.revealMatch {
		return
	}
	match, found := view.currentMatch()
	if !found {
		view.controls.revealMatch = false
		return
	}
	cell, width := view.sourceRows[match.sourceIndex].new, view.newViewportWidth
	if view.controls.old {
		cell, width = view.sourceRows[match.sourceIndex].old, view.oldViewportWidth
	}
	if cell.line == nil || width <= 0 {
		return
	}
	view.controls.revealMatch = false
	left := ui.ShapeText(cell.line.Text[:match.start], workspaceDiffRowsTextStyle(), 0).Width
	right := ui.ShapeText(cell.line.Text[:match.end], workspaceDiffRowsTextStyle(), 0).Width
	left, right = left+76, right+76
	x := view.lastSharedX
	if left < x {
		view.setScroll(max(0, left-20), view.lastSharedY)
	} else if right > x+width {
		view.setScroll(max(0, right-width+20), view.lastSharedY)
	}
}

func workspaceDiffRowsMatchSpans(spans []ui.Span, match workspaceDiffRowsMatch, p palette) []ui.Span {
	result := make([]ui.Span, 0, len(spans)+2)
	offset := 0
	for _, span := range spans {
		end := offset + len(span.Text)
		start, stop := max(offset, match.start), min(end, match.end)
		if start >= stop {
			result = append(result, span)
		} else {
			if start > offset {
				plain := span
				plain.Text = span.Text[:start-offset]
				result = append(result, plain)
			}
			hit := span
			hit.Text = span.Text[start-offset:stop-offset]
			hit.Style = s.Of(span.Style, s.TextColor(p.text), s.Background(p.amberBg))
			result = append(result, hit)
			if stop < end {
				plain := span
				plain.Text = span.Text[stop-offset:]
				result = append(result, plain)
			}
		}
		offset = end
	}
	return result
}
