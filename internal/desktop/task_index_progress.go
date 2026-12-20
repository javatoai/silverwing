package desktop

import (
	"fmt"
	"strings"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Keep the presentation comparable: only change the badges whose count or
// tooltip actually changed, even when another journal was refreshed.
type progressCount struct {
	number, caption, tip string
}

func newProgressCount(name string, count int, text func(int) string) progressCount {
	if count == 0 {
		return progressCount{}
	}
	caption := fmt.Sprintf("%s %d 条", name, count)
	lines := []string{caption}
	for i := range min(count, 2) {
		lines = append(lines, progressHeadline(text(i)))
	}
	if count > 2 {
		lines = append(lines, fmt.Sprintf("还有 %d 条", count-2))
	}
	return progressCount{number: fmt.Sprint(count), caption: caption, tip: strings.Join(lines, "\n")}
}

type progressCountMode uint8

const (
	countFull progressCountMode = iota
	countNumber
	countDot
)

func (b progressCount) render(ink, fill style.Color, mode progressCountMode) {
	if b.number == "" {
		return
	}
	if mode == countDot {
		ui.Box().Label(b.caption).Tooltip(b.tip).Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(ink), style.NoShrink(true))
		return
	}
	badge := ui.Row().Label(b.caption).Tooltip(b.tip).Style(style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center), style.Gap(4), style.Radius(10), style.Background(fill))
	if mode == countNumber {
		badge.Style(style.Height(17), style.MinWidth(17), style.Padding(0, 4))
	} else {
		badge.Style(style.Height(20), style.Padding(0, 6))
	}
	badge.Children(func() {
		if mode == countFull {
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(ink))
		}
		label(b.number, 11, ink).Style(style.FontWeight(600), style.NoWrap(true))
	})
}

type taskWorkCounts struct {
	blockers, plans progressCount
}

type taskWorkDisplay struct {
	taskWorkCounts
	mode     progressCountMode
	reserved float32
}

// Reserve the marker widths before applying the row's existing breakpoints.
// Use the same marker size on hover, so the tooltip target stays put.
func (c taskWorkCounts) fit(width float32) taskWorkDisplay {
	display := taskWorkDisplay{taskWorkCounts: c}
	var badges, extraDigits float32
	for _, badge := range []progressCount{c.blockers, c.plans} {
		if badge.number != "" {
			badges++
			extraDigits += float32(len(badge.number) - 1)
		}
	}
	if badges == 0 || width <= 0 {
		return display
	}
	// Each pill includes its inter-item gap. Allow 7 DIP per extra digit.
	display.reserved = 37*badges + 7*extraDigits
	if width-display.reserved < taskPriorityCompactWidth {
		display.mode = countNumber
		display.reserved = 20*badges + 7*extraDigits
		if width-display.reserved < taskListPaneMinWidth {
			display.mode = countDot
			display.reserved = 9 * badges
		}
	}
	return display
}

type taskIndexWork map[application.TaskProgressTarget]taskWorkCounts

// Task rows are keyed by the entire task identity. Requirement rows instead
// aggregate all active tasks with the same work item link.
func (s *app) bindTaskIndexWork(view *taskIndexView) {
	if _, ok := s.backend.(taskProgressOverviewSource); !ok {
		return
	}
	s.withProgressDashboard(func(v *progressDashboard) {
		ui.Watch(v.rows.Get, func(data, _ *dashboardSnapshot) {
			view.work.Set(taskIndexWorkFor(data, view.archived))
		})
		ui.OnCleanup(func() { view.work.Set(nil) })
	})
}

func taskIndexWorkFor(data *dashboardSnapshot, archived bool) taskIndexWork {
	if data == nil {
		return nil
	}
	count := func(name string, items []application.TaskProgressWork) progressCount {
		return newProgressCount(name, len(items), func(i int) string { return items[i].Text })
	}
	next := make(taskIndexWork)
	for _, card := range data.cards {
		if card.item.archived != archived || card.Failure != "" || len(card.Blockers)+len(card.Plans) == 0 {
			continue
		}
		next[card.Target] = taskWorkCounts{blockers: count("卡点", card.Blockers), plans: count("待办", card.Plans)}
	}
	return next
}
