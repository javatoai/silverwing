package desktop

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/taskprogress"
)

func TestProgressDashboardActivityRevealsExactDatedRecord(t *testing.T) {
	s, b, view, rows := dashboardFixture(t, 1040, classicWhitePalette, false)
	old := time.Now().AddDate(0, 0, -32)
	const detail = "目标日期内第 46 条记录。"
	text := detail + strings.Repeat("补充说明，", 55) + "仅展开后可见"
	history := []taskprogress.Entry{{ID: "chosen", Recorded: old, Change: taskprogress.Change{Kind: taskprogress.Blocker, Text: text}}}
	for i := 1; i <= 45; i++ {
		history = append(history, taskprogress.Entry{ID: fmt.Sprintf("later%d", i), Recorded: old, Change: taskprogress.Change{Kind: taskprogress.Log, Text: "同时间另一条"}})
	}
	for i := 1; i <= 32; i++ {
		history = append(history, taskprogress.Entry{ID: fmt.Sprintf("day%d", i), Recorded: old.AddDate(0, 0, i), Change: taskprogress.Change{Kind: taskprogress.Log, Text: "其它日期"}})
	}
	// The tab can have grown by multiple pages since the overview was read.
	item := application.TaskProgressResult{View: &taskprogress.View{History: history[:1], Updated: &old}}
	rows[1] = item.OverviewItem(rows[1].Target)
	b.request(t).reply <- rows
	waitProgressTab(t, view, s.captureReady)
	navigationClick(t, view, progressRecent)
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("目标日期")
	navigationClick(t, view, "查看进展动态 免验签约升级")
	view.Frame()
	req := b.next(t)
	now := time.Now()
	req.reply <- application.TaskProgressResult{View: &taskprogress.View{History: history, Updated: &now}}
	waitProgressTab(t, view, s.captureReady)
	view.Frame()
	r, ok := view.Find("复制记录 ID chosen")
	if !ok || r.Y < 0 || r.Y > 740 || !view.HasText("仅展开后可见") {
		t.Fatalf("activity should reveal and expand the exact record: %+v %v", r, ok)
	}
	navigationClick(t, view, "复制记录 ID chosen")
	if view.Clipboard() != "chosen" {
		t.Fatal(view.Clipboard())
	}
}

func TestTaskProgressCopyMenuDistinguishesTodayAndFilter(t *testing.T) {
	s, b, view := progressTabFixture(t, "tasks", 640, classicWhitePalette, false)
	now := time.Now()
	timeline := &taskprogress.View{Updated: &now, History: []taskprogress.Entry{
		{ID: "a", Recorded: now.AddDate(0, 0, -1), Change: taskprogress.Change{Kind: taskprogress.Log, Text: "昨日记录"}},
		{ID: "b", Recorded: now, Change: taskprogress.Change{Kind: taskprogress.Log, Text: "今天完成"}},
	}}
	b.next(t).reply <- application.TaskProgressResult{View: timeline}
	waitProgressTab(t, view, s.captureReady)
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("昨日")
	copyItem := func(label string) {
		t.Helper()
		navigationClick(t, view, "复制进展汇总")
		if err := view.ChooseMenuItem(label); err != nil {
			t.Fatal(err)
		}
		view.Frame()
	}
	copyItem("复制今日进展")
	if got := view.Clipboard(); !strings.Contains(got, "今天完成") || strings.Contains(got, "昨日记录") {
		t.Fatal(got)
	}
	copyItem("复制当前筛选结果")
	if got := view.Clipboard(); !strings.Contains(got, "昨日记录") || strings.Contains(got, "今天完成") {
		t.Fatal(got)
	}
}

func TestProgressDashboardCopyUsesVisibleGroupAndActivity(t *testing.T) {
	tasks, rows := dashboardSamples()
	data := newDashboardSnapshot(tasks, rows, time.Now())
	f := progressDashboardFilters{category: progressActive, filter: progressBlocked, query: "账单时区"}
	result := dashboardResultText(data.project(f), f.filter)
	if !strings.Contains(result, "等待确认账单时区。") || strings.Contains(result, "新渠道还未提供跨日账单。") || strings.Contains(result, "回归存量") {
		t.Fatal(result)
	}
	f.filter, f.query = progressRecent, "已校验历史记录 wallet"
	if result = dashboardResultText(data.project(f), f.filter); !strings.Contains(result, "历史记录 wallet") || strings.Contains(result, "历史记录 agreement") {
		t.Fatal(result)
	}
}
