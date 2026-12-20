package desktop

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func TestTaskIndexProgressMatchesEachTask(t *testing.T) {
	s := taskNavigationFixture()
	b := &dashboardTestBackend{overview: make(chan dashboardTestRead, 4)}
	s.backend = b
	s.listWidth = 384
	const shared = "https://project.feishu.cn/obt/userstory/detail/1234"
	tasks := []task{
		{id: "refund", title: "退卡场景对账", createdAt: "2026-12-01", status: "待验收"},
		{id: "recharge", title: "琴岛通随充", createdAt: "2026-12-02", requirementURL: shared},
		{id: "fees", title: "开卡费用查询", createdAt: "2026-12-03", requirementURL: shared},
		{id: "empty", title: "无进展任务", createdAt: "2026-12-04", status: "开发中"},
	}
	s.taskUnit.replaceTasks(tasks, 0)
	for _, item := range tasks[1:3] {
		s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{URL: shared, Status: requirementMetadataLoaded,
			Metadata: requirementMetadata{Title: refreshTestString("【P2】支付联调"), Status: refreshTestString("测试中")}})
	}
	v := ui.NewTester(func() {
		p := classicWhitePalette
		ui.Current().SetTheme(nativeClassicWhiteTheme())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			s.sidebar(p, true)
			ui.Column().Style(style.Grow(1), style.Height(style.Fill)).Children(func() { s.taskIndex(p) })
		})
	}, 436, 560)
	t.Cleanup(func() {
		s.stopDesktopFeatures()
		if err := s.drainForegroundOperations(); err != nil {
			t.Error(err)
		}
	})
	rows := []application.TaskProgressOverviewItem{
		{Target: dashboardTarget(tasks[2]), Plans: sampleWork("联调查费接口。")},
		{Target: dashboardTarget(tasks[0]), Blockers: sampleWork("确认退款余额。详细核查步骤。")},
		{Target: dashboardTarget(tasks[1]), Blockers: sampleWork("核实圈存。", "跨设备复测。")},
		{Target: dashboardTarget(tasks[3])},
	}
	b.request(t).reply <- rows
	waitProgressTab(t, v, func() bool { return s.progressOverview.settled() })
	find := func(name string) ui.Rect {
		t.Helper()
		r, ok := v.Find(name)
		if !ok {
			t.Fatalf("missing %q in task list: %v", name, v.Texts())
		}
		return r
	}
	find("未归档任务待办 1 条")
	captureDesktopTestFrame(t, v, "task-index-progress")
	for _, pair := range [][2]string{{"退卡场景对账", "卡点 1 条"}, {"琴岛通随充", "卡点 2 条"}, {"开卡费用查询", "待办 1 条"}} {
		name, badge := find(pair[0]), find(pair[1])
		if name.Center().Y != badge.Center().Y || badge.X < name.X || badge.X+badge.W > name.X+name.W {
			t.Fatalf("%s misplaced: row=%+v badge=%+v", pair[0], name, badge)
		}
	}
	if v.HasText("卡点 0 条") || v.HasText("待办 0 条") || len(b.overview) != 0 {
		t.Fatal("empty badges or duplicate reads")
	}
	v.MoveTo(find("卡点 2 条").Center())
	v.Advance(800 * time.Millisecond)
	if !v.HasText("卡点 2 条\n核实圈存。\n跨设备复测。") {
		t.Fatal("missing task blocker tooltip")
	}
	v.ClickAt(find("卡点 2 条").Center())
	if s.taskUnit.currentTask().id != "recharge" {
		t.Fatal("badge intercepted task click")
	}
	changed := rows[2]
	changed.Blockers = nil
	changed.Plans = sampleWork("执行复测", "记录结果")
	s.progressOverview.receiveTab(changed)
	v.Frame()
	if _, old := v.Find("卡点 2 条"); old || find("待办 2 条").Center().Y != find("琴岛通随充").Center().Y {
		t.Fatal("task badge did not follow update")
	}
	find("未归档任务待办 3 条")
	changed.Plans = nil
	s.progressOverview.receiveTab(changed)
	v.Frame()
	if _, old := v.Find("待办 2 条"); old || len(b.overview) != 0 {
		t.Fatal("completed task retained badge or triggered an extra read")
	}
	find("未归档任务待办 1 条")
}

type taskProgressWithChat struct{ *dashboardTestBackend }

func (*taskProgressWithChat) ReadTaskCodexSessions(context.Context, application.TaskCodexTarget) (application.TaskCodexSessions, error) {
	return application.TaskCodexSessions{}, nil
}

func TestTaskIndexProgressWithPinnedChatAndPriority(t *testing.T) {
	for _, width := range []int{108, 140, 160, 186, 220, 254, 288, 320, 384} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			s := taskNavigationFixture()
			b := &taskProgressWithChat{&dashboardTestBackend{overview: make(chan dashboardTestRead, 4)}}
			s.backend = b
			item := task{id: "pay", title: "支付渠道开卡费用查询与联调验证", path: "work/pay", requirementURL: "https://example.invalid/req/1"}
			s.taskUnit.replaceTasks([]task{item}, 0)
			s.setTaskPinned(item, true)
			s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{URL: item.requirementURL, Status: requirementMetadataLoaded,
				Metadata: requirementMetadata{Title: refreshTestString("【P2】支付联调"), Status: refreshTestString("待提测")}})
			v := renderTaskChatSidebar(t, s, width, colors(width == 220))
			t.Cleanup(func() {
				s.stopDesktopFeatures()
				if err := s.drainForegroundOperations(); err != nil {
					t.Error(err)
				}
			})
			b.request(t).reply <- []application.TaskProgressOverviewItem{
				{Target: dashboardTarget(item), Blockers: sampleWork("退款金额", "核对设备"), Plans: sampleWork("查单", "核对文档", "测试", "下一项", "排查", "开卡", "自测", "交付", "上线", "观察", "核实", "完成")},
			}
			waitProgressTab(t, v, func() bool { return s.progressOverview.settled() })
			find := func(name string) ui.Rect {
				t.Helper()
				r, ok := v.Find(name)
				if !ok {
					t.Fatalf("missing %s at %d: %v", name, width, v.Texts())
				}
				return r
			}
			for _, hovered := range []bool{false, true} {
				if hovered {
					before := find("卡点 2 条")
					v.MoveTo(before.Center())
					v.Advance(800 * time.Millisecond)
					if find("卡点 2 条") != before || !v.HasText("卡点 2 条\n退款金额\n核对设备") {
						t.Fatalf("hover lost the blocker tooltip at %d: before=%+v after=%+v", width, before, find("卡点 2 条"))
					}
				}
				row := find(item.title)
				if row.H != taskIndexRowHeight {
					t.Fatal("row height changed", row)
				}
				labels := []string{"卡点 2 条", "待办 12 条"}
				if hovered {
					labels = append([]string{"打开 Codex 会话 · " + item.title}, labels...)
				}
				if _, ok := v.Find("P2 第二周必须上线"); ok {
					labels = append(labels, "P2 第二周必须上线")
				} else if width >= 220 {
					t.Fatal("lost priority")
				}
				labels = append(labels, "待提测")
				prev := row.X + 32
				for _, label := range labels {
					badge := find(label)
					if badge.X < prev || badge.X+badge.W > row.X+row.W || badge.W < 6 || badge.Center().Y != row.Center().Y {
						t.Fatalf("name or markers clipped at %d hover=%t: %s %+v, min X %.1f, row %+v", width, hovered, label, badge, prev, row)
					}
					prev = badge.X + badge.W
				}
				if width >= 320 && (find("待提测").W < 20 || !v.HasExactText("12")) {
					t.Fatal("room for complete badges")
				}
				if hovered {
					captureDesktopTestFrame(t, v, fmt.Sprintf("task-index-hover-%d", width))
				}
			}
		})
	}
}

func TestTaskIndexProgressFollowsSearchAndReplacement(t *testing.T) {
	s := taskNavigationFixture()
	b := &dashboardTestBackend{overview: make(chan dashboardTestRead, 4)}
	s.backend = b
	s.listWidth = 302
	tasks := []task{{id: "a", title: "退卡对账", createdAt: "2026-12-14"}, {id: "b", title: "开卡联调"}, {id: "c", title: "历史对账", archived: true}}
	s.taskUnit.replaceTasks(tasks, 0)
	v := taskNavigationTester(s, 302, 400)
	t.Cleanup(func() {
		s.stopDesktopFeatures()
		if err := s.drainForegroundOperations(); err != nil {
			t.Error(err)
		}
	})
	settled := func() bool { return s.progressOverview != nil && s.progressOverview.settled() }
	rows := []application.TaskProgressOverviewItem{
		{Target: dashboardTarget(tasks[0]), Blockers: sampleWork("等待核实。")},
		{Target: dashboardTarget(tasks[1]), Plans: sampleWork("待联调。")},
		{Target: dashboardTarget(tasks[2]), Blockers: sampleWork("旧记录。", "保留历史。")},
	}
	b.request(t).reply <- rows
	waitProgressTab(t, v, settled)
	navigationClick(t, v, "搜索任务")
	v.Type("开卡")
	if v.HasExactText("卡点 1 条") || !v.HasExactText("待办 1 条") {
		t.Fatal("filtered rows kept another task's progress", v.Texts())
	}
	v.Key(0, ui.KeyEscape)
	if !v.HasExactText("卡点 1 条") || v.HasExactText("卡点 2 条") || len(b.overview) != 0 {
		t.Fatal("search lost cached work", v.Texts())
	}
	s.progressOverview.refresh()
	stale := b.request(t)
	tasks[0].createdAt = "2026-12-15"
	s.taskUnit.replaceTasks(tasks, 0)
	s.refreshDesktop()
	v.Frame()
	if v.HasExactText("卡点 1 条") {
		t.Fatal("reused directory inherited old blocker")
	}
	stale.reply <- rows
	b.request(t).reply <- rows
	waitProgressTab(t, v, settled)
	if v.HasExactText("卡点 1 条") || !v.HasExactText("待办 1 条") {
		t.Fatal("late or mismatched journal changed replacement task")
	}
	navigationClick(t, v, "查看归档")
	v.Frame()
	if !v.HasExactText("卡点 2 条") || v.HasExactText("待办 1 条") || len(b.overview) != 0 {
		t.Fatal("archived work mixed with active tasks", v.Texts())
	}
}
