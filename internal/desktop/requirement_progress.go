package desktop

import (
	"fmt"
	"slices"

	"silverwing-go/internal/application"
	"silverwing-go/internal/taskprogress"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type requirementWork struct {
	blockers, plans []taskprogress.TimelineRow
}

type requirementWorkIndex map[string]*requirementWork

// The list and reader consume the same, unfiltered snapshot as the navigation
// badge. Retain unchanged groups so a journal edit never remounts other rows.
func (previous requirementWorkIndex) update(data *dashboardSnapshot) requirementWorkIndex {
	if data == nil {
		return nil
	}
	groups := make(map[string][]*dashboardCard)
	for _, card := range data.cards {
		if card.item.archived {
			continue
		}
		if key := requirementRefreshKey(card.Target.Requirement); key != "" {
			groups[key] = append(groups[key], card)
		}
	}
	next := make(requirementWorkIndex, len(groups))
	for key, cards := range groups {
		work := &requirementWork{}
		for _, card := range cards {
			if card.Failure != "" {
				continue
			}
			appendWork := func(dst *[]taskprogress.TimelineRow, items []application.TaskProgressWork) {
				for _, item := range items {
					row := taskprogress.TimelineRow{ID: item.ID, Title: item.Title, Recorded: item.Recorded, Occurred: item.Occurred, Text: item.Text}
					if row.Title == "" {
						row.Title = progressHeadline(row.Text)
					}
					if row.Title != row.Text {
						row.Body = row.Text
					}
					if len(cards) > 1 {
						row.Title = firstNonEmpty(card.item.title, card.item.id) + " · " + row.Title
					}
					*dst = append(*dst, row)
				}
			}
			appendWork(&work.blockers, card.Blockers)
			appendWork(&work.plans, card.Plans)
		}
		if len(work.blockers)+len(work.plans) == 0 {
			continue
		}
		newest := func(a, b taskprogress.TimelineRow) int { return b.EventTime().Compare(a.EventTime()) }
		slices.SortStableFunc(work.blockers, newest)
		slices.SortStableFunc(work.plans, newest)
		if old := previous[key]; old != nil && slices.Equal(old.blockers, work.blockers) && slices.Equal(old.plans, work.plans) {
			work = old
		}
		next[key] = work
	}
	return next
}

func (s *app) bindRequirementWork(view *requirementPagePresentation) {
	if _, ok := s.backend.(taskProgressOverviewSource); !ok {
		return
	}
	s.withProgressDashboard(func(v *progressDashboard) {
		ui.Watch(v.rows.Get, func(data, _ *dashboardSnapshot) {
			view.progress.Set(view.progress.Peek().update(data))
		})
		ui.OnCleanup(func() { view.progress.Set(nil) })
	})
}

func (view *requirementPagePresentation) watchWork(link func() string, render func(*requirementWork)) {
	ui.DynamicOn(func() *requirementWork {
		return view.progress.Get()[requirementRefreshKey(link())]
	}, func(work *requirementWork) {
		if work != nil {
			render(work)
		}
	})
}

func requirementWorkCount(name string, items []taskprogress.TimelineRow, ink, fill style.Color) {
	newProgressCount(name, len(items), func(i int) string { return items[i].Title }).render(ink, fill, countFull)
}

func (view *requirementPagePresentation) workCards(p palette, link string, size ui.Reader[ui.Size]) {
	expanded := ui.NewSignal("")
	view.watchWork(func() string { return link }, func(work *requirementWork) {
		ui.ScrollView().Key("requirement-progress").Style(style.Width(style.Fill), style.Gap(6), style.MinHeight(0), style.NoShrink(true),
			style.MaxHeight(func() style.Length { return style.Px(max(86, size.Get().Height*.4)) })).Children(func() {
			render := func(card progressCard, rows []taskprogress.TimelineRow) {
				if len(rows) == 0 {
					return
				}
				card.count = len(rows)
				card.hidden = len(rows) > 2 || slices.ContainsFunc(rows, func(row taskprogress.TimelineRow) bool { return row.Body != "" })
				card.preview = func() {
					for i, row := range rows[:min(2, len(rows))] {
						more := 0
						if i == 1 {
							more = len(rows) - 2
						}
						requirementWorkHeading(p, size, row, false, more)
					}
				}
				card.details = func() {
					for i, row := range rows {
						if i > 0 {
							ui.Divider().Style(style.Margin(6, 0))
						}
						requirementWorkHeading(p, size, row, true, 0)
						if row.Body == "" {
							continue
						}
						if _, md := progressMarkdownPreview(row, ""); md {
							progressMarkdownBody(p, row)
						} else {
							label(row.Body, 14, p.text).Style(style.Width(style.Fill), style.Wrap(true), style.LineHeight(1.55), style.NoShrink(true)).Selectable()
						}
					}
				}
				progressSmallCard(p, card, size, expanded)
			}
			render(progressCard{name: "当前卡点", glyph: "clock", ink: p.amber, fill: p.amberBg}, work.blockers)
			render(progressCard{name: "待办事项", glyph: "tasks", ink: p.purple, fill: p.purpleBg}, work.plans)
		})
	})
}

func requirementWorkHeading(p palette, size ui.Reader[ui.Size], row taskprogress.TimelineRow, open bool, more int) {
	ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Align(style.Center), style.Gap(9),
		style.When(func() bool { return size.Get().Width < 460 }, style.Direction(style.Vertical), style.Align(style.Start), style.Gap(1))).Children(func() {
		if at := row.EventTime(); !at.IsZero() {
			label(at.Local().Format("01-02 15:04"), 12, p.muted).Style(style.NoShrink(true), style.NoWrap(true)).Tooltip(row.TimeNote())
		}
		title := label(row.Title, 14, p.text).Style(style.MinWidth(0), style.Grow(1), style.LineHeight(1.5)).Selectable()
		if open {
			title.Style(style.Wrap(true), style.FontWeight(600))
		} else {
			title.Style(style.SingleLine(true))
		}
		if more > 0 {
			label(fmt.Sprintf("还有 %d 条", more), 12, p.muted).Style(style.NoShrink(true), style.NoWrap(true))
		}
	})
}
