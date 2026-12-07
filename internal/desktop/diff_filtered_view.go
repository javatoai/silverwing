package desktop

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/tools"
	"strconv"
)

func (s *app) renderDiffRows(p palette, state *toolPageState) {
	rows := state.diffResult.Rows
	hunkByRow := make(map[int]int)
	for index, hunk := range state.diffResult.Hunks {
		for row := hunk.StartRow; row < hunk.EndRowExclusive; row++ {
			if _, exists := hunkByRow[row]; !exists {
				hunkByRow[row] = index
			}
		}
	}
	for index := 0; index < len(rows); {
		row := rows[index]
		if state.diffCollapseEqual && row.Kind == "EQUAL" {
			end := index + 1
			for end < len(rows) && rows[end].Kind == "EQUAL" {
				end++
			}
			if state.diffExpandedEqual[index] {
				for visible := index; visible < end; visible++ {
					hunk, exists := hunkByRow[visible]
					if !exists {
						hunk = -1
					}
					s.renderDiffRow(p, rows[visible], visible, state, hunk)
				}
				index = end
				continue
			}
			context := min(max(0, state.diffOptions.ContextLines), len(rows))
			if end-index > context*2+1 && !state.diffExpandedEqual[index] {
				for visible := index; visible < index+context; visible++ {
					s.renderDiffRow(p, rows[visible], visible, state, -1)
				}
				folded := end - index - context*2
				b := ui.ButtonBase().Key(fmt.Sprintf("diff-fold-%d", index)).Style(style.Width(style.Fill), style.Height(27), style.Padding(0, 10), style.Radius(3)).Label(fmt.Sprintf("… %d 行相同内容已折叠，点击展开", folded))
				b.Style(style.Hover(style.Background(p.soft)))
				b.Children(func() {
					label(fmt.Sprintf("… %d 行相同内容已折叠，点击展开", folded), 10, p.muted).Style(style.Font("Consolas"))
				})
				b.OnClick(func() {
					state.diffExpandedEqual[index] = true
					s.publishDeveloperToolChange()
				})
				for visible := end - context; visible < end; visible++ {
					s.renderDiffRow(p, rows[visible], visible, state, -1)
				}
				index = end
				continue
			}
		}
		hunk, exists := hunkByRow[index]
		if !exists {
			hunk = -1
		}
		s.renderDiffRow(p, row, index, state, hunk)
		index++
	}
}

func (s *app) renderDiffRow(p palette, row tools.DiffRow, index int, state *toolPageState, hunk int) {
	b := ui.Row().Key(fmt.Sprintf("diff-row-%d", index)).Style(style.Width(style.Fill), style.MinHeight(25), style.Align(style.Stretch))
	if hunk >= 0 && hunk == state.diffActiveHunk {
		b.Style(style.BorderWidth(0, 0, 0, 2), style.BorderColor(p.blue))
	}
	if state.diffScrollPending && index == state.diffScrollRow {
		b.ScrollIntoView(ui.ScrollIntoViewOptions{})
		state.diffScrollPending = false
	}
	b.Children(func() {
		leftKind, rightKind := "EQUAL", "EQUAL"
		if row.Kind == "REMOVED" || row.Kind == "CHANGED" {
			leftKind = "REMOVED"
		}
		if row.Kind == "ADDED" || row.Kind == "CHANGED" {
			rightKind = "ADDED"
		}
		renderFilteredDiffCell(p, row.Left, leftKind, state.diffWrap)
		ui.Box().Style(style.Width(1), style.NoShrink(true), style.Background(p.line))
		renderFilteredDiffCell(p, row.Right, rightKind, state.diffWrap)
	})
}

func renderFilteredDiffCell(p palette, line *tools.DiffLine, kind string, wrap bool) {
	bg, marker := p.surface, " "
	if kind == "REMOVED" {
		bg, marker = p.danger.Alpha(.09), "−"
	}
	if kind == "ADDED" {
		bg, marker = p.greenBg, "+"
	}
	ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Padding(3, 6), style.Gap(5), style.Background(bg), style.Align(style.Start)).Children(func() {
		number, text := "", ""
		var spans []tools.TextSpan
		if line != nil {
			number, text, spans = strconv.Itoa(line.Number), line.Text, line.ChangedSpans
		}
		label(number, 10, p.muted).Style(style.Width(40), style.NoShrink(true), style.Font("Consolas"), style.TextAlign(style.End))
		label(marker, 11, diffMarkerColor(kind, p)).Style(style.Width(12), style.NoShrink(true))
		renderDiffText(text, spans, kind, p, wrap)
	})
}

func renderDiffText(text string, spans []tools.TextSpan, kind string, p palette, wrap bool) {
	parts := make([]ui.Span, 0, len(spans)*2+1)
	cursor := 0
	for _, span := range spans {
		start := utf16OffsetToByte(text, span.Start)
		end := utf16OffsetToByte(text, span.EndExclusive)
		start = bounded(start, cursor, len(text))
		end = bounded(end, start, len(text))
		if start > cursor {
			parts = append(parts, ui.Span{Text: text[cursor:start], Style: style.TextColor(p.text)})
		}
		if end > start {
			bg := p.selected
			fg := p.blue
			if kind == "ADDED" {
				bg, fg = p.green.Alpha(.22), p.text
			} else if kind == "REMOVED" {
				bg, fg = p.danger.Alpha(.22), p.text
			}
			parts = append(parts, ui.Span{Text: text[start:end], Style: style.Of(style.TextColor(fg), style.Background(bg))})
		}
		cursor = end
	}
	if cursor < len(text) {
		parts = append(parts, ui.Span{Text: text[cursor:], Style: style.TextColor(p.text)})
	}
	if len(parts) == 0 {
		parts = append(parts, ui.Span{Text: " ", Style: style.TextColor(p.text)})
	}
	e := ui.Spans(parts).Style(style.Grow(1), style.MinWidth(0), style.Font("Consolas, monospace"), style.FontSize(12)).Selectable()
	if wrap {
		e.Style(style.Wrap(true))
	} else {
		e.Style(style.NoWrap(true))
	}
}

func diffMarkerColor(kind string, p palette) style.Color {
	switch kind {
	case "ADDED":
		return p.green
	case "REMOVED":
		return p.danger
	case "CHANGED":
		return p.blue
	default:
		return p.muted
	}
}
