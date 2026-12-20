package desktop

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func progressCopyID(p palette, key, id string) {
	c := ui.Current()
	miniButton(p, key, "copy", "复制记录 ID "+id, false).
		Style(style.Width(24), style.Height(22), style.NoShrink(true)).
		OnClick(func() { c.WriteClipboard(id) })
}

func (v *taskProgressPage) progressCopyMenu(p palette, filtered func() []progressDay) {
	c := ui.Current()
	miniButton(p, "progress-copy-options", "more", "复制进展汇总", false).Menu(func(m *ui.Menu) {
		if !v.current() || !v.hasHistory() {
			return
		}
		today := time.Now().Format(time.DateOnly)
		all, _ := progressDays(v.view.Peek().ReaderRows(), progressFilter{all: true})
		var days []progressDay
		for i, d := range all {
			if d.date == today {
				days = all[i : i+1]
				break
			}
		}
		t := v.app.taskUnit.currentTask()
		title := firstNonEmpty(t.title, t.id)
		add := func(label string, rows []progressDay) {
			m.Item(label).Disabled(len(rows) == 0).OnClick(func() {
				if v.current() {
					v.app.copyTextToClipboard(c, progressDaysText(title, rows), "已"+label)
				}
			})
		}
		add("复制今日进展", days)
		add("复制当前筛选结果", filtered())
	})
}

func progressDaysText(title string, days []progressDay) string {
	var text strings.Builder
	text.WriteString(title)
	for _, day := range days {
		fmt.Fprintf(&text, "\n\n%s · %d 条", day.date, len(day.rows))
		for _, row := range day.rows {
			fmt.Fprintf(&text, "\n%s  %s · %s", row.Clock, row.Label, row.Body)
		}
	}
	return strings.TrimSpace(text.String())
}

func (v *progressDashboard) copyMenu(p palette, filters func() progressDashboardFilters, results func() *dashboardResult) {
	c := ui.Current()
	miniButton(p, "dashboard-copy", "copy", "复制总览汇总", false).
		Disabled(func() bool { return v.rows.Get() == nil }).Menu(func(m *ui.Menu) {
		data := v.rows.Peek()
		if data == nil || !v.current() {
			return
		}
		add := func(label, kind string, r *dashboardResult) {
			m.Item(label).Disabled(r == nil || len(r.activity)+len(r.groups)+len(r.cards) == 0).OnClick(func() {
				if v.current() && v.app.page == "progress" {
					v.app.copyTextToClipboard(c, dashboardResultText(r, kind), "已"+label)
				}
			})
		}
		f := filters()
		add("复制当前筛选结果", f.filter, results())
		// Today covers the current archive scope, independent of the search.
		now := *data
		now.at = time.Now()
		add("复制今日更新", progressToday, now.project(progressDashboardFilters{category: f.category, filter: progressToday}))
	})
}

func dashboardResultText(r *dashboardResult, kind string) string {
	var text strings.Builder
	title := func(c *dashboardCard) string {
		name := firstNonEmpty(c.item.title, c.item.id)
		if c.item.archived {
			return name + "（已归档）"
		}
		return name
	}
	for _, e := range r.activity {
		fmt.Fprintf(&text, "%s  %s · %s · %s\n", e.At.Local().Format("2006-01-02 15:04"), title(e.card), e.Label, e.Text)
	}
	for _, g := range r.groups {
		fmt.Fprintf(&text, "%s · %s %d 条\n", title(g.card), kind, len(g.items))
		for _, entry := range g.items {
			fmt.Fprintf(&text, "- %s\n", entry.Text)
		}
	}
	for _, c := range r.cards {
		fmt.Fprintf(&text, "%s", title(c))
		if !c.Updated.IsZero() {
			fmt.Fprintf(&text, " · %s", c.Updated.Local().Format("2006-01-02 15:04"))
		}
		text.WriteByte('\n')
		if c.Failure != "" {
			text.WriteString("读取失败\n")
			continue
		}
		if c.Updated.IsZero() {
			text.WriteString("暂无进展记录\n")
			continue
		}
		for _, line := range []string{c.Stage, c.Summary} {
			if line != "" {
				fmt.Fprintln(&text, line)
			}
		}
		for _, list := range c.workLists() {
			for _, item := range list.items {
				fmt.Fprintf(&text, "- %s · %s\n", list.kind, item.Text)
			}
		}
		if c.Next != "" {
			fmt.Fprintf(&text, "下一步 · %s\n", c.Next)
		}
		text.WriteByte('\n')
	}
	return strings.TrimSpace(text.String())
}
