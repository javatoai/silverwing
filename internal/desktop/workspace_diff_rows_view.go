package desktop

import (
	"context"
	"math"
	"strconv"
	"strings"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/tools"
	"silverwing-go/internal/workspace"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

const workspaceDiffRowHeight = 24

type workspaceDiffRowCell struct {
	line  *workspace.WorkspaceFileComparisonLine
	spans []ui.Span
}

type workspaceDiffDisplayRow struct {
	sourceIndex int
	old, new    workspaceDiffRowCell
	changed     bool
	gapStart    int
	gapEnd      int
}

// A row view projects the service's rows; it never runs another line diff.
// Its immutable text, syntax, inline spans and width are built once per input.
type workspaceDiffRowsView struct {
	identity             workspaceDiffIdentity
	changedOnly          bool
	contextOnly          bool
	singlePane           bool
	palette              palette
	sourceRows           []workspaceDiffDisplayRow
	rows                 []workspaceDiffDisplayRow
	sourceToDisplay      []int
	expanded             []workspaceDiffSourceRange
	hunks                []workspaceDiffRowsHunk
	added, removed       int
	oldLineSources       map[int]int
	newLineSources       map[int]int
	controls             workspaceDiffRowsControls
	contentWidth         float32
	oldScroll, newScroll *ui.ScrollState
	oldPane, newPane     ui.Element
	changes              *ui.Signal[uint64]
	splitPercent         *ui.Signal[float32]
	lastSharedY          float32
	lastSharedX          float32
	viewportHeight       float32
	oldViewportWidth     float32
	newViewportWidth     float32
}

func (state *workspaceHistoryState) workspaceDiffRows(p palette, comparison *workspace.WorkspaceFileComparison, changedOnly bool) *workspaceDiffRowsView {
	c := ui.Current()
	if state == nil || comparison == nil || state.NativeDiffIdentity == nil {
		return nil
	}
	identity := *state.NativeDiffIdentity // workspaceNativeDiffView binds it first.
	key := workspaceDiffRendererKey(state)
	saved := state.activateWorkspaceDiffRenderer(key)
	singlePane := state.SelectedKind == domain.WorkspaceGitAdded && state.Mode != workspaceReviewDiffWindowMode
	contextOnly := state.ContextLinesOnly && !singlePane && !changedOnly
	view := state.DiffRows
	if view != nil && view.identity.matches(identity) && view.singlePane == singlePane && view.palette == p {
		view.setProjection(changedOnly, contextOnly)
		if saved != nil && saved.HasNativeScroll && !saved.RowsActive && saved.HunkSelected && !singlePane {
			view.goToHunk(saved.HunkIndex)
		}
		return view
	}
	view = &workspaceDiffRowsView{
		identity: identity, changedOnly: changedOnly, contextOnly: contextOnly, singlePane: singlePane,
		palette: p, contentWidth: 80, oldLineSources: make(map[int]int), newLineSources: make(map[int]int),
		controls:  workspaceDiffRowsControls{match: -1},
		oldScroll: ui.NewScrollState(), newScroll: ui.NewScrollState(),
		splitPercent: ui.NewSignal(100 * firstNonZeroSplitRatio(state.SplitRatio, .5)),
	}
	if saved != nil && saved.HasRowsScroll {
		view.setScroll(saved.RowsNewX, saved.RowsScrollY)
	}
	language := workspaceFilePreviewLanguage(identity.path, identity.language)
	theme := textEditorTheme(p)
	oldSyntax := workspaceDiffSourceSyntax(comparison.OldContent, comparison.Rows, true, language, theme, p)
	newSyntax := workspaceDiffSourceSyntax(comparison.NewContent, comparison.Rows, false, language, theme, p)
	for index, row := range comparison.Rows {
		var oldChanged, newChanged []tools.TextSpan
		if row.OldLine != nil && row.NewLine != nil && row.OldLine.Kind == workspace.PreviewDeleted && row.NewLine.Kind == workspace.PreviewAdded {
			oldChanged, newChanged, _ = tools.RowChangedSpans(context.Background(), row.OldLine.Text, row.NewLine.Text)
		} else {
			if row.OldLine != nil && row.OldLine.Kind == workspace.PreviewDeleted {
				oldChanged = []tools.TextSpan{{Start: 0, EndExclusive: tools.UTF16Length(row.OldLine.Text)}}
			}
			if row.NewLine != nil && row.NewLine.Kind == workspace.PreviewAdded {
				newChanged = []tools.TextSpan{{Start: 0, EndExclusive: tools.UTF16Length(row.NewLine.Text)}}
			}
		}
		display := workspaceDiffDisplayRow{sourceIndex: index, changed: workspaceComparisonRowChanged(row)}
		display.old = workspaceDiffMakeCell(row.OldLine, oldSyntax, oldChanged, p)
		display.new = workspaceDiffMakeCell(row.NewLine, newSyntax, newChanged, p)
		view.sourceRows = append(view.sourceRows, display)
		if row.OldLine != nil {
			view.oldLineSources[row.OldLine.LineNumber] = index
			if row.OldLine.Kind == workspace.PreviewDeleted {
				view.removed++
			}
		}
		if row.NewLine != nil {
			view.newLineSources[row.NewLine.LineNumber] = index
			if row.NewLine.Kind == workspace.PreviewAdded {
				view.added++
			}
		}
		if display.changed {
			if len(view.hunks) == 0 || view.hunks[len(view.hunks)-1].end != index {
				view.hunks = append(view.hunks, workspaceDiffRowsHunk{start: index, end: index + 1})
			} else {
				view.hunks[len(view.hunks)-1].end = index + 1
			}
		}
		for _, cell := range []workspaceDiffRowCell{display.old, display.new} {
			width := ui.ShapeRichText(cell.spans, workspaceDiffRowsTextStyle(), 0).Width
			view.contentWidth = max(view.contentWidth, width+76)
		}
	}
	if saved != nil {
		for _, expanded := range saved.RowsExpanded {
			start, end := bounded(expanded.start, 0, len(view.sourceRows)), bounded(expanded.end, 0, len(view.sourceRows))
			if start < end {
				view.expanded = append(view.expanded, workspaceDiffSourceRange{start, end})
			}
		}
	}
	view.projectRows()
	if saved != nil && saved.HasRowsScroll && saved.RowsAnchorValid {
		view.restoreSourceAnchor(saved.RowsAnchorSource, saved.RowsAnchorFraction)
	}
	if saved != nil && saved.HasNativeScroll && !saved.RowsActive && saved.HunkSelected && !singlePane {
		view.viewportHeight = c.Size().Get().Height
		view.goToHunk(min(saved.HunkIndex, len(view.hunks)-1))
	}
	if !singlePane && (saved == nil || !saved.HasRowsScroll) {
		if len(view.hunks) > 0 {
			view.viewportHeight = c.Size().Get().Height
			index := 0
			if state.DiffHunkSelected {
				index = min(state.DiffHunkIndex, len(view.hunks)-1)
			}
			view.goToHunk(index)
			state.DiffHunkIndex, state.DiffHunkSelected = index, true
		}
	}
	state.DiffRows = view
	return view
}

type workspaceDiffSyntaxLine struct {
	text  string
	spans []ui.Span
}

// Tokenize before filtering, in original source order. The tokenizer's state
// must cross context lines that CHANGED_LINES will later hide.
func workspaceDiffSourceSyntax(content *workspace.WorkspaceFilePreviewContent, rows []workspace.WorkspaceFileComparisonRow, old bool, language *codeeditor.Language, theme *codeeditor.Theme, p palette) map[int]workspaceDiffSyntaxLine {
	result := make(map[int]workspaceDiffSyntaxLine)
	var lexicalState uint64
	appendLine := func(number int, text string) {
		var tokens []codeeditor.Token
		if language != nil && language.Tokenizer != nil {
			tokens, lexicalState = language.Tokenizer.Tokenize(text, lexicalState, nil)
		}
		spans := make([]ui.Span, 0, len(tokens)+1)
		start := 0
		for _, token := range tokens {
			end := bounded(token.End, start, len(text))
			if end > start {
				color := theme.Tokens[token.Kind].Color
				if color == (s.Color{}) {
					color = theme.Text
				}
				spans = append(spans, workspaceDiffTextSpan(text[start:end], color))
			}
			start = end
		}
		if start < len(text) || len(spans) == 0 {
			spans = append(spans, workspaceDiffTextSpan(text[start:], theme.Text))
		}
		result[number] = workspaceDiffSyntaxLine{text: text, spans: spans}
	}
	if content != nil {
		for index, line := range strings.Split(content.Text, "\n") {
			appendLine(index+1, strings.TrimSuffix(line, "\r"))
		}
	} else {
		for _, row := range rows {
			line := row.NewLine
			if old {
				line = row.OldLine
			}
			if line != nil {
				appendLine(line.LineNumber, line.Text)
			}
		}
	}
	return result
}

func workspaceDiffTextSpan(text string, color s.Color) ui.Span {
	return ui.Span{Text: text, Style: s.Of(s.TextColor(color), s.Font("monospace"), s.FontSize(textEditorFontSize))}
}

func workspaceDiffRowsTextStyle() s.Attr {
	return s.Of(s.Font("monospace"), s.FontSize(textEditorFontSize), s.LineHeight(textEditorLineHeight), s.NoWrap(true))
}

func workspaceDiffMakeCell(line *workspace.WorkspaceFileComparisonLine, syntax map[int]workspaceDiffSyntaxLine, changed []tools.TextSpan, p palette) workspaceDiffRowCell {
	cell := workspaceDiffRowCell{line: line}
	if line == nil {
		return cell
	}
	base := syntax[line.LineNumber]
	if base.text != line.Text || len(base.spans) == 0 {
		base.spans = []ui.Span{workspaceDiffTextSpan(line.Text, p.text)}
	}
	bg := s.Color{}
	lightHighlightAlpha := float32(.13)
	if p.classicWhite {
		lightHighlightAlpha = .24
	}
	if line.Kind == workspace.PreviewDeleted {
		bg = s.LightDark(p.danger.Alpha(lightHighlightAlpha), p.danger.Alpha(.24))
	} else if line.Kind == workspace.PreviewAdded {
		bg = s.LightDark(p.green.Alpha(lightHighlightAlpha), p.green.Alpha(.24))
	}
	byteSpans := make([]tools.TextSpan, 0, len(changed))
	for _, span := range changed {
		byteSpans = append(byteSpans, tools.TextSpan{Start: utf16OffsetToByte(line.Text, span.Start), EndExclusive: utf16OffsetToByte(line.Text, span.EndExclusive)})
	}
	// Split each lexical span at inline boundaries while retaining its color.
	offset := 0
	for _, part := range base.spans {
		end := offset + len(part.Text)
		cursor := offset
		for _, span := range byteSpans {
			start := max(cursor, span.Start)
			stop := min(end, span.EndExclusive)
			if stop <= start {
				continue
			}
			if start > cursor {
				plain := part
				plain.Text = line.Text[cursor:start]
				cell.spans = append(cell.spans, plain)
			}
			highlight := part
			highlight.Text = line.Text[start:stop]
			highlight.Style = s.Of(part.Style, s.Background(bg))
			cell.spans = append(cell.spans, highlight)
			cursor = stop
		}
		if cursor < end || len(part.Text) == 0 {
			plain := part
			plain.Text = line.Text[cursor:end]
			cell.spans = append(cell.spans, plain)
		}
		offset = end
	}
	return cell
}

func (view *workspaceDiffRowsView) rowsChanges() *ui.Signal[uint64] {
	if view.changes == nil {
		view.changes = ui.NewSignal(uint64(0))
	}
	return view.changes
}

func (view *workspaceDiffRowsView) publishRowsView() {
	if view.changes != nil {
		view.changes.Set(view.changes.Peek() + 1)
	}
}

func (view *workspaceDiffRowsView) setScroll(x, y float32) {
	view.lastSharedX, view.lastSharedY = x, y
	view.oldScroll.ScrollTo(x, y)
	view.newScroll.ScrollTo(x, y)
	view.publishRowsView()
}

func (view *workspaceDiffRowsView) adoptScroll(old bool, position ui.Point) {
	if position.X == view.lastSharedX && position.Y == view.lastSharedY {
		return
	}
	view.lastSharedX, view.lastSharedY = position.X, position.Y
	if !view.singlePane {
		other := view.oldScroll
		if old {
			other = view.newScroll
		}
		other.ScrollTo(position.X, position.Y)
	}
	view.publishRowsView()
}

func (view *workspaceDiffRowsView) focusReadingPane() {
	pane := view.newPane
	if view.controls.old && !view.singlePane {
		pane = view.oldPane
	}
	if pane.Valid() {
		pane.Focus()
	}
}

func renderWorkspaceDiffRows(p palette, state *workspaceHistoryState, comparison *workspace.WorkspaceFileComparison, changedOnly bool) {
	view := state.workspaceDiffRows(p, comparison, changedOnly)
	if view == nil {
		label("差异行暂不可用。", 11, p.muted)
		return
	}
	changes := view.rowsChanges()
	history := state.historyChanges()
	if state.Mode == workspaceReviewDiffWindowMode {
		// The popup's navigation row is bound before the rows viewer exists.
		state.publishHistoryView()
	}
	ui.Watch(func() [2]bool {
		history.Get()
		return [2]bool{state.ChangedLinesOnly && !view.singlePane, state.ContextLinesOnly}
	}, func(projection, _ [2]bool) {
		if state.DiffRows == view {
			view.setProjection(projection[0], projection[1])
			view.controls.refresh(view)
		}
	})
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Background(p.surface), s.Radius(7)).Children(func() {
		renderWorkspaceDiffRowsNavigation(p, state, view, comparison)
		renderWorkspaceDiffRowsControls(p, view)
		ui.Show(func() bool { changes.Get(); return len(view.rows) != 0 }, func() {
			if view.singlePane {
				renderWorkspaceDiffRowsPane(p, state, view, false)
				return
			}
			ui.SplitPercent(view.splitPercent, func() {
				renderWorkspaceDiffRowsPane(p, state, view, true)
			}, func() {
				renderWorkspaceDiffRowsPane(p, state, view, false)
			}).Reset(50).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
		}, func() {
			label("没有可显示的差异行。", 11, p.muted).Style(s.Padding(8))
		})
	})
	ui.Watch(view.splitPercent.Get, func(percent, _ float32) {
		state.SplitRatio = firstNonZeroSplitRatio(percent/100, state.SplitRatio)
	})
}

func workspaceDiffRowsStats(view *workspaceDiffRowsView) (added, removed int) {
	if view == nil {
		return 0, 0
	}
	return view.added, view.removed
}

func renderWorkspaceDiffRowsPane(p palette, state *workspaceHistoryState, view *workspaceDiffRowsView, old bool) {
	c := ui.Current()
	side, title, scroll := "new", "当前差异", view.newScroll
	if old {
		side, title, scroll = "old", "修改前差异", view.oldScroll
	}
	pane := ui.ScrollView().Style(s.Overflow(s.ScrollBoth), s.Grow(1), s.Basis(0), s.MinWidth(0), s.MinHeight(0)).
		Key("workspace-diff-rows-" + side).TrackScroll(scroll).Label(title).Focusable()
	if old {
		pane.Ref(&view.oldPane)
	} else {
		pane.Ref(&view.newPane)
	}

	view.bindPaneShortcuts(pane, state, func() bool { return old })
	pane.OnPointer(func(event ui.PointerEvent) {
		if event.Kind == ui.PointerPress {
			view.useDiffSide(old)
		}
	})
	size := pane.Size()
	if overscroll := state.OnReviewDiffOverscroll; overscroll != nil {
		pane.OnScroll(func(event ui.ScrollEvent) bool {
			return size.Get().Height > 0 && workspaceReviewDiffWheelAtEdge(event.DY, float64(scroll.Y()), float64(scroll.MaxY())) && overscroll(event)
		})
	}
	changes := view.rowsChanges()
	ui.Watch(size.Get, func(box, previous ui.Size) {
		if box == previous || box.Height <= 0 {
			return
		}
		view.viewportHeight = box.Height
		if old {
			view.oldViewportWidth = box.Width
		} else {
			view.newViewportWidth = box.Width
		}
		view.revealMatchX()
		view.publishRowsView()
	})
	ui.Watch(func() ui.Point { return ui.Point{X: scroll.X(), Y: scroll.Y()} }, func(position, previous ui.Point) {
		if position != previous {
			view.adoptScroll(old, position)
		}
	})

	type rowWindow struct{ first, last, count int }
	visible := ui.NewMemo(func() rowWindow {
		changes.Get()
		height := size.Get().Height
		if height <= 0 {
			height = c.Size().Get().Height
		}
		count := len(view.rows)
		y := max(0, min(view.lastSharedY, float32(count*workspaceDiffRowHeight)))
		first := max(0, int(y/workspaceDiffRowHeight)-2)
		last := min(count, int(math.Ceil(float64((y+height)/workspaceDiffRowHeight)))+2)
		return rowWindow{first, last, count}
	})
	contentWidth := func() float32 {
		changes.Get()
		width := view.contentWidth
		if view.contextOnly {
			width = max(width, 320)
		}
		if !view.singlePane && view.oldViewportWidth > 0 && view.newViewportWidth > 0 {
			// Keep equal horizontal ranges even when the panes have unequal widths.
			width += max(0, size.Get().Width-min(view.oldViewportWidth, view.newViewportWidth))
		}
		return width
	}
	pane.Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MinWidth(contentWidth), s.NoShrink(true)).Children(func() {
			ui.Box().Style(s.Height(func() float32 { return float32(visible.Get().first * workspaceDiffRowHeight) }), s.NoShrink(true))
			ui.For(func() []workspaceDiffDisplayRow {
				changes.Get()
				window := visible.Get()
				return view.rows[window.first:window.last]
			}, func(row workspaceDiffDisplayRow) [3]int {
				return [3]int{row.sourceIndex, row.gapStart, row.gapEnd}
			}, func(row workspaceDiffDisplayRow) {
				if row.sourceIndex < 0 {
					renderWorkspaceDiffRowsGap(p, view, row, side)
				} else {
					renderWorkspaceDiffRowsCell(p, view, row, side, old)
				}
			})
			ui.Box().Style(s.Height(func() float32 {
				window := visible.Get()
				return float32((window.count - window.last) * workspaceDiffRowHeight)
			}), s.NoShrink(true))
		})
	})
}

func renderWorkspaceDiffRowsCell(p palette, view *workspaceDiffRowsView, row workspaceDiffDisplayRow, side string, old bool) {
	cell := row.new
	if old {
		cell = row.old
	}
	theme := textEditorTheme(p)
	bg, ink, marker, number := theme.Background, theme.LineNumber, " ", ""
	if cell.line != nil {
		number = strconv.Itoa(cell.line.LineNumber)
		deleted, added := p.danger.Alpha(.09), p.greenBg
		if !p.classicWhite {
			deleted = s.LightDark(s.Hex("#e6dce2"), deleted)
			added = s.LightDark(s.Hex("#dce6e0"), added)
		}
		switch cell.line.Kind {
		case workspace.PreviewDeleted:
			bg, ink, marker = deleted, p.danger, "−"
		case workspace.PreviewAdded:
			bg, ink, marker = added, p.green, "+"
		}
	}
	ui.Row().Key("workspace-diff-row-"+side+"-"+strconv.Itoa(row.sourceIndex)).Style(
		s.Width(s.Fill), s.Height(workspaceDiffRowHeight), s.NoShrink(true), s.Padding(2, 6), s.Gap(5), s.Align(s.Center), s.Background(bg),
	).Children(func() {
		label(number, 12, theme.LineNumber).Style(s.Width(42), s.NoShrink(true), s.Font("monospace"), s.TextAlign(s.End), s.NoWrap(true))
		label(marker, 11, ink).Style(s.Width(12), s.NoShrink(true), s.NoWrap(true))
		if cell.line == nil {
			return
		}
		changes := view.rowsChanges()
		ui.Spans(func() []ui.Span {
			changes.Get()
			if match, found := view.currentMatch(); found && view.controls.old == old && match.sourceIndex == row.sourceIndex {
				return workspaceDiffRowsMatchSpans(cell.spans, match, p)
			}
			return cell.spans
		}).Style(workspaceDiffRowsTextStyle(), s.NoShrink(true)).Selectable()
	})
}
func renderWorkspaceDiffRowsGap(p palette, view *workspaceDiffRowsView, gap workspaceDiffDisplayRow, side string) {
	key := "workspace-diff-gap-" + side + "-" + strconv.Itoa(gap.gapStart)
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Height(workspaceDiffRowHeight), s.NoShrink(true), s.Padding(0, 6), s.Gap(3), s.Align(s.Center), s.Background(p.soft)).Children(func() {
		label("已折叠 "+strconv.Itoa(gap.gapEnd-gap.gapStart)+" 行", 10, p.muted).Style(s.NoWrap(true))
		for _, action := range []struct {
			text      string
			direction int
		}{{"向上展开", -1}, {"向下展开", 1}, {"全部展开", 0}} {
			workspaceDiffRowsToolButton(key+"-"+strconv.Itoa(action.direction), action.text, p).OnClick(func() {
				view.expandGap(gap.gapStart, gap.gapEnd, action.direction)
			})
		}
	})
}
