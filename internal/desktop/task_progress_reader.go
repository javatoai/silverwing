package desktop

import (
	"fmt"
	"slices"
	"strings"

	"silverwing-go/internal/taskprogress"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type progressDay struct {
	date string
	rows []taskprogress.TimelineRow
}

type progressFilter struct {
	all         bool
	kind, query string
}

func (f progressFilter) match(row taskprogress.TimelineRow) bool {
	if f.query != "" {
		// A search always spans the full task, even with an active type filter.
		for _, value := range []string{row.Title, row.Body, row.ID, row.RequestID, row.Day, row.Clock, row.Label, row.TimeNote()} {
			if strings.Contains(strings.ToLower(value), f.query) {
				return true
			}
		}
		return false
	}
	if !f.all {
		return row.Key
	}
	return f.kind == "" || row.Kind == f.kind || row.DisplayKind == f.kind
}

func progressDays(rows []taskprogress.TimelineRow, f progressFilter) ([]progressDay, int) {
	var days []progressDay
	n := 0
	f.query = strings.ToLower(strings.TrimSpace(f.query))
	for _, row := range rows {
		if !f.match(row) {
			continue
		}
		if n == 0 || days[len(days)-1].date != row.Day {
			days = append(days, progressDay{date: row.Day})
		}
		d := &days[len(days)-1]
		d.rows = append(d.rows, row)
		n++
	}
	return days, n
}

func progressKinds() ([]string, map[string]string) {
	labels := []string{"全部类型"}
	kinds := make(map[string]string)
	for _, kind := range []string{taskprogress.Decision, taskprogress.Conclusion, taskprogress.Delivery, taskprogress.Log, taskprogress.Update, taskprogress.Plan, taskprogress.Done, taskprogress.Blocker, taskprogress.Resolve, taskprogress.Discussion, taskprogress.Verify} {
		name := (taskprogress.Entry{Change: taskprogress.Change{Kind: kind}}).Label()
		labels = append(labels, name)
		kinds[name] = kind
	}
	return labels, kinds
}

// Search gets its own scroll, disclosure and pagination state. Never reset
// the previous reader when a query changes or the live journal refreshes.
type progressPosition struct {
	scroll          *ui.ScrollState
	folds, expanded map[string]bool
	dayLimit        int
	rowLimits       map[string]int
}

func newProgressPosition() *progressPosition {
	return &progressPosition{scroll: ui.NewScrollState(), folds: map[string]bool{}, expanded: map[string]bool{}, dayLimit: 30, rowLimits: map[string]int{}}
}

func (v *taskProgressPage) progressTimeline(p palette, actions func()) {
	labels, kinds := progressKinds()
	selected := ui.NewSignal(labels[0])
	query := ui.NewSignal("")
	rows := ui.NewMemoFunc(func() []taskprogress.TimelineRow {
		if view := v.view.Get(); view != nil {
			return view.ReaderRows()
		}
		return nil
	}, slices.Equal[[]taskprogress.TimelineRow])
	initialAll := false
	if v.revealID != "" {
		for _, row := range rows.Get() {
			if row.ID == v.revealID {
				initialAll = !row.Key
				break
			}
		}
	}
	all := ui.NewSignal(initialAll)
	searching := func() bool { return strings.TrimSpace(query.Get()) != "" }
	type result struct {
		days               []progressDay
		shown, total, keys int
		progressFilter
	}
	filtered := ui.NewMemo(func() *result {
		list := rows.Get()
		r := &result{total: len(list), progressFilter: progressFilter{all: all.Get(), query: strings.TrimSpace(query.Get())}}
		if r.all && r.query == "" {
			r.kind = kinds[selected.Get()]
		}
		for _, row := range list {
			if row.Key {
				r.keys++
			}
		}
		r.days, r.shown = progressDays(list, r.progressFilter)
		return r
	})
	toolbar := ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center))
	size := toolbar.Size()
	stack := func() bool { return size.Get().Width < 850 }
	toolbar.Style(style.When(stack, style.Direction(style.Vertical), style.Align(style.Stretch)))
	toolbar.Children(func() {
		ui.Row().Style(style.Grow(1), style.Height(34), style.MinWidth(0), style.Align(style.Center), style.Gap(4),
			style.When(stack, style.Grow(0), style.Width(style.Fill))).Children(func() {
			for _, tab := range []struct {
				key, name string
				all       bool
			}{{"key", "关键进展", false}, {"all", "全部记录", true}} {
				active := func() bool { return tab.all == (searching() || all.Get()) }
				tone := func() style.Color {
					if active() {
						return p.blue
					}
					return p.muted
				}
				ui.ButtonBase().Key("progress-view-"+tab.key).Label(tab.name).AccessSelected(active).
					Style(style.Direction(style.Horizontal), style.Align(style.Center), style.Height(32), style.Radius(8), style.Padding(0, 9), style.Gap(6),
						style.Hover(style.Background(p.soft)), style.When(active, style.Background(p.selected)), style.FocusVisible(style.BorderWidth(1), style.BorderColor(p.blue))).
					OnClick(func() { all.Set(tab.all); query.Set("") }).Children(func() {
					label(tab.name, 14, p.text).Style(style.TextColor(tone), style.FontWeight(600), style.SingleLine(true))
					ui.Show(func() bool { return size.Get().Width >= 368 }, func() {
						ui.Text(func() string {
							r := filtered.Get()
							if tab.all {
								return fmt.Sprint(r.total)
							}
							return fmt.Sprint(r.keys)
						}).Style(style.TextColor(tone), style.FontSize(12), style.SingleLine(true))
					})
				})
			}
			actions()
			v.progressCopyMenu(p, func() []progressDay { return filtered.Get().days })
		})
		ui.Row().Style(style.Height(32), style.Gap(8), style.Align(style.Center), style.MinWidth(0),
			style.When(stack, style.Width(style.Fill))).Children(func() {
			search := ui.TextInput(query).Placeholder("搜索全部记录和详情")
			search.Element.Key("task-progress-search").Label("搜索进展").Style(style.Grow(1), style.MinWidth(0), style.Height(32),
				style.When(func() bool { return !stack() }, style.Grow(0), style.Width(236)))
			ui.Shortcut(ui.Cmd, ui.KeyF, func() { search.Element.Focus(); search.SetTextSelection(0, len(query.Peek())) })
			search.OnShortcut(0, ui.KeyEscape, func() { query.Set("") })
			ui.Show(func() bool { return query.Get() != "" }, func() {
				miniButton(p, "task-progress-clear", "close", "清空搜索", false).OnClick(func() { query.Set(""); search.Element.Focus() })
			})
			ui.Show(searching, func() {
				ui.Text(func() string { r := filtered.Get(); return fmt.Sprintf("匹配 %d / %d", r.shown, r.total) }).Style(style.FontSize(12), style.TextColor(p.muted), style.NoShrink(true))
			}, func() {
				ui.Show(all.Get, func() {
					ui.Select(selected, labels).Label("进展类型").Key("task-progress-type").Style(style.Width(114), style.Height(32))
				})
			})
		})
	})
	positions := map[progressFilter]*progressPosition{}
	var lastQuery string
	var hits *progressPosition
	ui.DynamicOn(filtered.Get, func(r *result) {
		state := positions[r.progressFilter]
		if r.query != "" {
			if lastQuery != r.query || hits == nil {
				hits = newProgressPosition()
			}
			state = hits
		} else if state == nil {
			state = newProgressPosition()
			positions[r.progressFilter] = state
		}
		lastQuery = r.query
		ui.ScrollView().Key("task-progress-timeline").Label("进展记录").TrackScroll(state.scroll).
			Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Gap(6), style.Padding(0, 4, 12, 0)).Children(func() {
			anchor := v.revealID
			v.revealID = ""
			focus := locateProgressRecord(r.days, anchor)
			if focus.id != "" {
				state.folds[focus.day] = false
				state.expanded[focus.id] = true
				state.dayLimit = max(state.dayLimit, focus.dayIndex+1)
				state.rowLimits[focus.day] = max(state.rowLimits[focus.day], focus.rowIndex+1)
			} else if anchor != "" {
				label("该条动态已变更，请重新选择", 12, p.muted)
			}
			if r.shown == 0 {
				if !r.all && r.query == "" {
					ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Padding(12, 2)).Children(func() {
						label("暂无关键进展", 13, p.muted)
						actionButton("progress-show-all", "chevron-right", "查看全部记录", p, false).OnClick(func() { all.Set(true); selected.Set(labels[0]) })
					})
				} else {
					label("没有匹配的进展记录", 13, p.muted).Style(style.Padding(12, 0))
				}
				return
			}
			progressPage(p, r.days, 0, !r.all || r.kind != "" || r.query != "", state, func(row taskprogress.TimelineRow) {
				card := progressRecordCard(p, row, r.query, state.expanded)
				if focus.id != "" && row.ID == focus.id {
					card.Style(style.BorderColor(p.blue))
					card.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Start})
					focus.id = ""
				}
			})
		})
	})
}

type progressLocation struct {
	id, day            string
	dayIndex, rowIndex int
}

func locateProgressRecord(days []progressDay, id string) progressLocation {
	if id != "" {
		for i, d := range days {
			for j, r := range d.rows {
				if r.ID == id {
					return progressLocation{id, d.date, i, j}
				}
			}
		}
	}
	return progressLocation{}
}

// Bound the initial widget count for a long-running task, including days
// with many operations. All rows remain searchable before expansion.
func progressPage(p palette, days []progressDay, start int, filtered bool, state *progressPosition, render func(taskprogress.TimelineRow)) {
	end := min(max(start+30, state.dayLimit), len(days))
	for i := start; i < end; i++ {
		d := days[i]
		folded, ok := state.folds[d.date]
		if !ok {
			folded = i != 0 && !filtered
		}
		closed := ui.NewSignal(folded)
		ui.Column().Key("progress-day-"+d.date).Style(style.Width(style.Fill), style.NoShrink(true)).Children(func() {
			ui.ButtonBase().Key("progress-toggle-"+d.date).Label(d.date).Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.Align(style.Center), style.Height(30), style.Gap(7), style.Radius(5), style.Hover(style.Background(p.soft))).OnClick(func() {
				state.folds[d.date] = !closed.Peek()
				closed.Set(state.folds[d.date])
			}).Children(func() {
				ui.DynamicOn(closed.Get, func(fold bool) {
					if fold {
						icon("chevron-right", 14, p.muted)
					} else {
						icon("chevron", 14, p.muted)
					}
				})
				label(d.date, 13, p.text).Style(style.FontWeight(600))
				label(fmt.Sprintf("·  %d", len(d.rows)), 12, p.muted)
				ui.Box().Style(style.Grow(1), style.Height(1), style.Background(p.line))
			})
			ui.Show(func() bool { return !closed.Get() }, func() {
				progressRows(p, d, 0, state, render)
			})
		})
	}
	if end < len(days) {
		more := ui.NewSignal(false)
		ui.DynamicOn(more.Get, func(open bool) {
			if open {
				state.dayLimit = end + 30
				progressPage(p, days, end, filtered, state, render)
				return
			}
			actionButton("progress-more-"+days[end].date, "chevron", "查看更早记录", p, false).OnClick(func() { more.Set(true) })
		})
	}
}

func progressRows(p palette, day progressDay, start int, state *progressPosition, render func(taskprogress.TimelineRow)) {
	end := min(len(day.rows), max(start+40, state.rowLimits[day.date]))
	for _, r := range day.rows[start:end] {
		render(r)
	}
	if end == len(day.rows) {
		return
	}
	more := ui.NewSignal(false)
	ui.DynamicOn(more.Get, func(open bool) {
		if open {
			state.rowLimits[day.date] = end + 40
			progressRows(p, day, end, state, render)
			return
		}
		actionButton("progress-more-rows-"+day.rows[end].ID, "chevron", "查看更多记录", p, false).OnClick(func() { more.Set(true) })
	})
}
