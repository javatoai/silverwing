package desktop

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func TestRequirementProgressOrdersByEventAndRefreshesTopics(t *testing.T) {
	link := "https://project.feishu.cn/space/userstory/detail/101"
	key := requirementRefreshKey(link)
	at := time.Date(2026, 12, 16, 16, 55, 0, 0, time.Local)
	entries := []application.TaskProgressWork{
		{ID: "late", Title: "设备标识待确认", Text: "设备标识详情", Recorded: at, Occurred: at.Add(-time.Hour)},
		{ID: "fallback", Text: "等待样本。核对请求参数。", Recorded: at.Add(-time.Minute)},
	}
	card := &dashboardCard{TaskProgressOverviewItem: application.TaskProgressOverviewItem{
		Target: application.TaskProgressTarget{Requirement: link}, Blockers: entries,
	}}
	data := &dashboardSnapshot{cards: []*dashboardCard{card}}
	index := requirementWorkIndex(nil).update(data)
	first := index[key].blockers[0]
	if first.ID != "fallback" || first.Title != "等待样本。" || !first.EventTime().Equal(entries[1].Recorded) ||
		index[key].blockers[1].Body != entries[0].Text || index.update(data)[key] != index[key] {
		t.Fatal("event order, legacy summary or cache identity lost", index[key])
	}
	entries[0].Title = "确认鸿蒙设备标识规则"
	next := index.update(data)
	if next[key] == index[key] || next[key].blockers[1].Title != entries[0].Title {
		t.Fatal("topic-only edit was ignored")
	}
	entries[0].Occurred = at
	if next.update(data)[key].blockers[0].ID != "late" {
		t.Fatal("time-only edit did not reorder work")
	}
}

func TestRequirementProgressLiveCards(t *testing.T) {
	for _, tc := range []struct {
		name  string
		p     palette
		width float32
		dark  bool
	}{{"light", colors(false), 1430, false}, {"classic", classicWhitePalette, 960, false}, {"dark", colors(true), 1130, true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := refreshTestFixture(t)
			b := &dashboardTestBackend{overview: make(chan dashboardTestRead, 8)}
			s.backend = b
			state := &s.requirementUnit.state
			state.requirementsRequested, state.requirementsLoaded = true, true
			a, billing := &state.requirements[0], &state.requirements[1]
			a.Title, a.Status = "【P1】支持琴岛通随用随充", "测试中"
			a.WorkItem.MySprintEstimateDays = refreshTestString("1")
			billing.Title, billing.Status = "开卡费用查询", "待测试"
			for _, item := range state.requirements {
				s.updateRequirementReaderBody(s.requirementReader("", item.URL), application.RequirementContent{Body: "## 需求正文\n\n保留正文阅读位置。\n\n" + strings.Repeat("联调验证说明\n\n", 45), Complete: true})
			}
			tasks := []task{
				{id: "a", title: "琴岛通随充", requirementURL: a.URL + "?from=task"},
				{id: "aa", title: "退卡场景对账", requirementURL: a.URL + "#test"},
				{id: "arch", title: "过期工作", archived: true, requirementURL: a.URL},
				{id: "bill", title: "开卡费用查询", requirementURL: billing.URL},
				{id: "other", title: "另一个空间", requirementURL: strings.Replace(a.URL, "/space/", "/other/", 1)},
			}
			s.taskUnit.replaceTasks(tasks, 0)
			rows := []application.TaskProgressOverviewItem{
				{Blockers: sampleWork("vivo 圈存原因待核实。查单细节只在展开后出现。", "跨设备签约仍需复测。"), Plans: sampleWork("确认迁卡样本")},
				{Blockers: sampleWork("核对退款余额。"), Plans: sampleWork("核对返回码。请联系业务方。")},
				{Blockers: sampleWork("不能显示归档")},
				{Plans: sampleWork("确认费用查询参数。")},
				{Blockers: sampleWork("错误的空间")},
			}
			for i := range rows {
				rows[i].Target = dashboardTarget(tasks[i])
			}
			rows[0].Plans[0].Title = "补充迁卡样本"
			rows[0].Plans[0].Occurred = time.Date(2026, 12, 16, 16, 47, 0, 0, time.Local)
			v := ui.NewTester(func() {
				ui.Current().SetTheme(newDesktopTheme(tc.p, tc.dark))
				ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
					s.renderSidebar(tc.p, func() bool { return true })
					s.replicaRequirements(tc.p)
				})
			}, tc.width, 715)
			t.Cleanup(func() {
				s.stopDesktopFeatures()
				if err := s.drainForegroundOperations(); err != nil {
					t.Error(err)
				}
			})
			b.request(t).reply <- rows
			waitProgressTab(t, v, func() bool { return s.progressOverview.settled() })
			find := func(name string) ui.Rect {
				t.Helper()
				r, ok := v.Find(name)
				if !ok {
					t.Fatalf("missing %q", name)
				}
				return r
			}
			captureDesktopTestFrame(t, v, "requirement-progress-"+tc.name)
			blocked, plans, estimate := find("卡点 3 条"), find("待办 2 条"), find("估时 1 天")
			if blocked.X+blocked.W >= plans.X || plans.X+plans.W >= estimate.X || blocked.Center().Y != estimate.Center().Y || find("当前卡点").Y >= find("待办事项").Y || find("当前卡点").Y <= find("复制需求链接").Y {
				t.Fatal("misplaced progress badges or cards", blocked, plans, estimate)
			}
			find("还有 1 条")
			find("琴岛通随充 · vivo 圈存原因待核实。")
			find("退卡场景对账 · 核对返回码。")
			find("12-15 15:22")
			find("12-16 16:47")
			find("琴岛通随充 · 补充迁卡样本")
			if v.HasText("确认迁卡样本") || v.HasText("查单细节只在展开后出现") || v.HasText("错误的空间") || v.HasText("不能显示归档") {
				t.Fatal("unexpected work in preview")
			}
			v.MoveTo(blocked.Center())
			v.Advance(800 * time.Millisecond)
			if !v.HasText("卡点 3 条\n琴岛通随充 · vivo 圈存原因待核实。") {
				t.Fatal("missing preview tooltip")
			}
			v.ClickAt(find("展开当前卡点").Center())
			if !v.HasText("查单细节只在展开后出现") || !v.HasText("核对退款余额") {
				t.Fatal("missing original blockers")
			}
			v.ClickAt(find("展开待办事项").Center())
			find("展开当前卡点")
			find("收起待办事项")
			find("12-16 16:47")
			find("琴岛通随充 · 补充迁卡样本")
			find("确认迁卡样本")
			captureDesktopTestFrame(t, v, "requirement-expanded-"+tc.name)
			// Narrow windows switch between the existing list and reader.
			v.Resize(465, 600)
			v.Frame()
			row := find("支持琴岛通随用随充")
			if r := find("卡点 3 条"); r.Center().Y != row.Center().Y || r.X < row.X || r.X+r.W > row.X+row.W {
				t.Fatal("narrow badge outside its task", row, r)
			}
			v.ClickAt(row.Center())
			v.Frame()
			find("待办事项")
			find("12-16 16:47")
			if arrow := find("展开当前卡点"); arrow.X+arrow.W > 465 {
				t.Fatal("narrow card overflow", arrow)
			}
			captureDesktopTestFrame(t, v, "requirement-narrow-"+tc.name)
			v.ClickAt(find("返回需求列表").Center())
			v.Resize(tc.width, 715)
			v.Frame()
			body := s.requirementReader("", a.URL)
			s.progressOverview.refresh()
			req := b.request(t)
			v.ClickAt(find(billing.Title).Center())
			find("确认费用查询参数。")
			if v.HasText("当前卡点") {
				t.Fatal("previous work on newly selected row")
			}
			v.ClickAt(find("支持琴岛通随用随充").Center())
			rows[0].Blockers = nil
			rows[0].Plans = sampleWork("新的待办")
			rows[1].Blockers = nil
			rows[1].Plans = nil
			req.reply <- rows
			waitProgressTab(t, v, func() bool { return s.progressOverview.settled() })
			find("琴岛通随充 · 新的待办")
			if v.HasText("当前卡点") || len(b.overview) > 0 || s.requirementReader("", a.URL) != body || !s.materialsUnit.state.documentDirty {
				t.Fatal("local updates reloaded readers, lost text, or retained old cards")
			}
		})
	}
}
