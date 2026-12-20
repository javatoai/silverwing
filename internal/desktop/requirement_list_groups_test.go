package desktop

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func requirementGroupItem(kind, id string) application.Requirement {
	return application.Requirement{ID: id, Type: kind, Title: "Card " + id, ProjectKey: "project-a", URL: "https://project.feishu.cn/space/" + kind + "/detail/" + id, WorkItem: domain.ParticipatedWorkItem{ID: id, Type: kind, ProjectKey: "project-a"}}
}

func TestRequirementGroupsFixedOrderAndStableProjection(t *testing.T) {
	withStatus := func(kind, id, status string) application.Requirement {
		item := requirementGroupItem(kind, id)
		item.Status = status
		return item
	}
	items := []application.Requirement{
		withStatus("othertask", "t", "进行中"), withStatus("userstory", "s2", "技术设计中"),
		withStatus("technical", "end-i", "已验收"),
		withStatus("bug", "b2", " TESTING "), withStatus("technical", "i", "待验收"),
		withStatus("userstory", "end-s", " closed "),
		withStatus("custom", "x", "未知状态"), withStatus("userstory", "s1", "开发中"),
		withStatus("bug", "end-b", "DONE"), withStatus("othertask", "end-t", "已终止"),
		withStatus(" BUG ", "b1", "待提测"), requirementGroupItem("", "empty"),
		withStatus("custom", "end-x", "已验收"), withStatus("othertask", "end-completed", " 已完成 "),
	}
	items[0].Title = "Story title must not change status group"
	items[6].TypeLabel = "User Story"
	before := append([]application.Requirement(nil), items...)
	groups := groupRequirementList(items)
	wantNames := []string{"设计", "开发", "测试", "待验收", "已结束", "其他"}
	wantIDs := [][]string{{"s2"}, {"t", "s1"}, {"b2", "b1"}, {"i"}, {"end-i", "end-s", "end-b", "end-t", "end-x", "end-completed"}, {"x", "empty"}}
	if len(groups) != len(wantNames) {
		t.Fatal("missing groups", groups)
	}
	for i, group := range groups {
		ids := make([]string, 0, len(group.items))
		for _, item := range group.items {
			ids = append(ids, item.ID)
		}
		if group.title != wantNames[i] || !reflect.DeepEqual(ids, wantIDs[i]) {
			t.Fatalf("unstable group %d: %s %v", i, group.title, ids)
		}
	}
	if !reflect.DeepEqual(before, items) {
		t.Fatal("group projection reordered or changed source items")
	}
	if groups := groupRequirementList(nil); len(groups) != 0 {
		t.Fatal("empty list has group headers")
	}
	groups = groupRequirementList([]application.Requirement{items[0], items[1]})
	if len(groups) != 2 || groups[0].title != "设计" || groups[1].title != "开发" {
		t.Fatal("empty groups not omitted")
	}
}

func TestRequirementGroupsStablePriority(t *testing.T) {
	item := func(kind, id, prefix, status string) application.Requirement {
		req := requirementGroupItem(kind, id)
		req.Title = prefix + req.Title
		req.Status = firstNonEmpty(status, "测试中")
		return req
	}
	items := []application.Requirement{
		item("userstory", "story-no-p", "", ""),
		item("userstory", "story-p1-first", "【P1-项目】", ""),
		item("userstory", "story-p3-first", "【P3-项目】", ""),
		item("bug", "bug-no-p", "", ""),
		item("technical", "end-no-p", "", "已完成"),
		item("userstory", "story-p3-second", "[p3]", ""),
		item("userstory", "story-p2", "【P2】", ""),
		item("bug", "bug-p1", "【p1-缺陷】", ""),
		item("userstory", "story-p1-second", "[p1]", ""),
		item("userstory", "story-unknown-p", "【P10】", ""),
		item("userstory", "end-p1", "【P1】", "已完成"),
		item("technical", "end-p2", "【P2】", "已验收"),
	}
	before := append([]application.Requirement(nil), items...)
	groups := groupRequirementList(items)
	want := []struct {
		title string
		ids   []string
	}{
		{"测试", []string{"story-p1-first", "bug-p1", "story-p1-second", "story-p2", "story-p3-first", "story-p3-second", "story-no-p", "bug-no-p", "story-unknown-p"}},
		{"已结束", []string{"end-p1", "end-p2", "end-no-p"}},
	}
	if len(groups) != len(want) {
		t.Fatalf("got %d groups, want %d", len(groups), len(want))
	}
	for i, group := range groups {
		ids := make([]string, 0, len(group.items))
		for _, item := range group.items {
			ids = append(ids, item.ID)
		}
		if group.title != want[i].title || !reflect.DeepEqual(ids, want[i].ids) {
			t.Errorf("group %d = %s %v, want %s %v", i, group.title, ids, want[i].title, want[i].ids)
		}
	}
	if !reflect.DeepEqual(items, before) {
		t.Fatal("priority sorting changed the source items")
	}
}

func TestRequirementGroupsUISelectionHeadersAndMenus(t *testing.T) {
	for _, width := range []int{180, 340} {
		for _, dark := range []bool{false, true} {
			for _, focused := range []bool{false, true} {
				t.Run(fmt.Sprintf("%d/%t/%t", width, dark, focused), func(t *testing.T) {
					s, _, _ := refreshTestFixture(t)
					s.requirementUnit.state.requirements = []application.Requirement{
						requirementGroupItem("othertask", "t"), requirementGroupItem("userstory", "s2"),
						requirementGroupItem("bug", "b"), requirementGroupItem("technical", "i"),
						requirementGroupItem("userstory", "s1"), requirementGroupItem("custom", "x"),
						requirementGroupItem("technical", "e"),
					}
					s.requirementUnit.state.selectedRequirement = 0
					s.requirementUnit.state.selectedRequirementKey = requirementKey(s.requirementUnit.state.requirements[0])
					const titlePrefix = "【项目-新增-M】"
					s.requirementUnit.state.requirements[4].Title = titlePrefix + "Card s1"
					for i, status := range []string{"进行中", "测试中", "待提测", "待验收", "技术设计中", "", "已验收"} {
						s.requirementUnit.state.requirements[i].Status = status
					}
					s.requirementUnit.state.requirements[4].WorkItem.MySprintEstimateDays = refreshTestString("2.5")
					v := ui.NewTester(func() {
						ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.requirementList(setTheme(dark), focused) })
					}, float32(width), 850)
					last := float32(-1)
					for _, title := range []string{"设计 · 1", "开发 · 1", "测试 · 2", "待验收 · 1", "已结束 · 1", "Card e", "其他 · 1"} {
						r, ok := v.Find(title)
						if !ok || r.Y <= last || r.X+r.W > float32(width) {
							t.Fatal("header order/bounds", title, r)
						}
						last = r.Y
					}
					if err := v.Click("测试 · 2"); err != nil {
						t.Fatal(err)
					}
					if s.requirementUnit.state.selectedRequirement != 0 || !v.HasText("Card s1") || !v.HasText("Card s2") {
						t.Fatal("header collapsed content or changed selection")
					}
					card, cardFound := v.Find("Card s1")
					estimate, estimateFound := v.Find("估时 2.5 天")
					status, statusFound := v.Find("技术设计中")
					if !cardFound || !estimateFound || !statusFound || !v.HasText("2.5") || v.HasText("User Story") || v.HasText(titlePrefix) {
						t.Fatal("card layout lost content or displayed an extra label", v.Texts())
					}
					cardCenter := card.Y + card.H/2
					statusGap := status.X - (estimate.X + estimate.W)
					if statusGap < 0 || statusGap > 16 || cardCenter < estimate.Y || cardCenter > estimate.Y+estimate.H || cardCenter < status.Y || cardCenter > status.Y+status.H {
						t.Fatalf("estimate and status should be adjacent on the card row: card=%+v estimate=%+v status=%+v", card, estimate, status)
					}
					if err := v.Click("Card s1"); err != nil {
						t.Fatal(err)
					}
					if s.requirementUnit.state.selectedRequirement != 4 || s.requirementUnit.state.selectedRequirementKey != requirementKey(s.requirementUnit.state.requirements[4]) || s.requirementUnit.state.requirementsFocusedDetail != focused {
						t.Fatal("grouped click selected display index instead of original item")
					}
					if s.requirementUnit.state.requirements[4].Title != titlePrefix+"Card s1" {
						t.Fatal("card display changed the source title")
					}
					if err := v.RightClick("Card t"); err != nil {
						t.Fatal(err)
					}
					if !v.HasText("刷新") {
						t.Fatal("card refresh menu missing")
					}
					v.Key(0, ui.KeyEscape)
					if s.requirementUnit.state.selectedRequirement != 4 || s.materialsUnit.state.documentContent != "unsaved draft" {
						t.Fatal("context menu changed selection or existing draft")
					}
				})
			}
		}
	}
}

func TestRequirementGroupCountsFollowSearchAcrossWorkItemTypes(t *testing.T) {
	s, _, _ := refreshTestFixture(t)
	s.backend = requirementBatchTestBackend{}
	state := &s.requirementUnit.state
	state.requirements = nil
	for i, row := range []struct{ kind, title, status, estimate string }{
		{"userstory", "【P1】退卡异步通知新增卡片前端余额", "待验收", "1.5"},
		{"userstory", "【P1】随用随充业务上线", "待验收", "1"},
		{"userstory", "【P2】新增开卡服务费查询接口及开卡费用传递适配", "待提测", "1"},
		{"userstory", "【P2】支付成功后直达加卡流程优化", "测试中", "1"},
		{"userstory", "【P3】银行卡随用随充接入", "待验收", "1"},
		{"technical", "【P3】验证开卡白名单与业务配置", "测试中", "2"},
		{"othertask", "【P2】更换推送证书并完成验证", "进行中", "0.5"},
		{"othertask", "【P3】历史数据备份与清理", "进行中", "0.5"},
		{"technical", "【P1】测试环境登录缓存续期", "已验收", "0"},
		{"userstory", "【P1】开卡与充值负数金额拦截", "已验收", "1"},
		{"userstory", "【P2】支付渠道配置", "已验收", "1"},
		{"othertask", "【P2】优化支付免验接口", "DONE", "1"},
		{"technical", "【P3】慢查询优化", "已验收", "0.5"},
	} {
		item := requirementGroupItem(row.kind, fmt.Sprint(i+301))
		item.Title, item.Status, item.WorkItem.MySprintEstimateDays = row.title, row.status, refreshTestString(row.estimate)
		state.requirements = append(state.requirements, item)
	}
	state.selectedRequirement = 2
	state.selectedRequirementKey = requirementKey(state.requirements[2])
	s.taskUnit.replaceTasks([]task{{id: "test-fee", title: "开卡费用查询", requirementURL: state.requirements[2].URL}}, 0)
	v := ui.NewTester(func() {
		p := setTheme(false)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.bg)).Children(func() { s.requirementList(p, false) })
	}, 610, 830)
	for _, header := range []string{"开发 · 2", "测试 · 3", "待验收 · 3", "已结束 · 5"} {
		if !v.HasText(header) {
			t.Fatal("missing status heading", header, v.Texts())
		}
	}
	captureDesktopTestFrame(t, v, "requirements-by-status")
	if err := v.Click("搜索需求"); err != nil {
		t.Fatal(err)
	}
	v.Type("开卡")
	v.Frame()
	if !v.HasText("测试 · 2") || !v.HasText("已结束 · 1") || v.HasText("待验收 · 3") || v.HasText("开发 · 2") {
		t.Fatal("search did not regroup the filtered items", v.Texts())
	}
	v.Key(0, ui.KeyEscape)
	if !v.HasText("测试 · 3") || state.selectedRequirementKey != requirementKey(state.requirements[2]) {
		t.Fatal("clearing search lost the active selection")
	}
}

func TestRequirementCardTitle(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"【研发-技改-S】 修复联调流程", "修复联调流程"},
		{"  [P1]【平台】修复联调流程  ", "【平台】修复联调流程"},
		{"修复【平台】联调流程", "修复【平台】联调流程"},
		{"  【研发-技改-S】  ", "  【研发-技改-S】  "},
		{"[P1]", "[P1]"},
		{"【研发-技改-S] 修复联调流程", "【研发-技改-S] 修复联调流程"},
	} {
		if got := requirementCardTitle(tc.raw); got != tc.want {
			t.Errorf("requirementCardTitle(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestRequirementGroupsMoveSelectedCardToEndAfterRefresh(t *testing.T) {
	s, backend, window := refreshTestFixture(t)
	backend.metadataStatus = "已完成"
	state := &s.requirementUnit.state
	for i := range state.requirements {
		state.requirements[i].Type = state.requirements[i].WorkItem.Type
	}
	state.requirements[0].Status = "待排期"
	state.requirements[1].Status = "开发中"
	target := state.requirements[1]
	state.requirements = append(state.requirements, requirementGroupItem("bug", "103"))
	state.requirements[2].Status = "待测试"
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.requirementList(setTheme(false), true) })
	}, 340, 850)
	if !tester.HasText("开发 · 2") || tester.HasText("已结束 · 1") {
		t.Fatal("open items appeared in End before refresh")
	}
	if err := tester.Click("B"); err != nil {
		t.Fatal(err)
	}
	reader := s.requirementReader("", target.URL)
	s.startRequirementRefresh(target.URL)
	job := state.requirementRefreshJobs.current[requirementRefreshKey(target.URL)]
	if job == nil {
		t.Fatal("no refresh job")
	}
	close(backend.gate)
	finishRefreshTest(t, window, job)
	s.refreshRequirementDesktop()
	tester.Frame()

	testingHeading, haveTesting := tester.Find("测试 · 1")
	end, haveEnd := tester.Find("已结束 · 1")
	card, haveCard := tester.Find("updated B")
	if !tester.HasText("开发 · 1") || !haveTesting || !haveEnd || !haveCard || testingHeading.Y >= end.Y || end.Y >= card.Y {
		t.Fatal("refreshed card did not move from development to completed")
	}
	if state.selectedRequirement != 1 || state.selectedRequirementKey != requirementKey(target) ||
		!state.requirementsFocusedDetail || s.requirementReader("", target.URL) != reader || reader.body.Body != "new body" {
		t.Fatal("moving the card changed the selected requirement or its detail")
	}
}

func TestRequirementEndGroupFollowsPreviousGroupAndSharesOverflow(t *testing.T) {
	s, _, _ := refreshTestFixture(t)
	ended := requirementGroupItem("technical", "ended")
	ended.Status = "已验收"
	s.requirementUnit.state.requirements = []application.Requirement{
		ended, requirementGroupItem("userstory", "first"), requirementGroupItem("userstory", "second"),
		requirementGroupItem("othertask", "third"), requirementGroupItem("othertask", "fourth"),
	}
	for i := 1; i < len(s.requirementUnit.state.requirements); i++ {
		s.requirementUnit.state.requirements[i].Status = "进行中"
	}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.requirementList(setTheme(false), false) })
	}, 340, 720)
	assertCompact := func() {
		t.Helper()
		tester.Frame()
		viewport, haveViewport := tester.Find("Sprint 需求列表")
		lastActive, haveLastActive := tester.Find("Card fourth")
		header, haveHeader := tester.Find("已结束 · 1")
		card, haveCard := tester.Find("Card ended")
		gap := header.Y - (lastActive.Y + lastActive.H)
		if !haveViewport || !haveLastActive || !haveHeader || !haveCard || gap < 0 || gap > 16 ||
			viewport.Y+viewport.H-(card.Y+card.H) < 40 {
			t.Fatalf("End should closely follow the preceding group: last=%+v header=%+v card=%+v viewport=%+v",
				lastActive, header, card, viewport)
		}
	}
	assertCompact()

	tester.Resize(340, 230)
	tester.Frame()
	viewport, _ := tester.Find("Sprint 需求列表")
	active, activeFound := tester.Find("Card first")
	if !activeFound || active.Y < viewport.Y || active.Y+active.H > viewport.Y+viewport.H {
		t.Fatalf("an overflowing list should open on the unfinished work: viewport=%+v card=%+v", viewport, active)
	}
	if end, found := tester.Find("已结束 · 1"); found && end.Y < viewport.Y+viewport.H {
		t.Fatalf("End must follow all unfinished work when it cannot fit: viewport=%+v end=%+v", viewport, end)
	}
	tester.Scroll(ui.Point{X: viewport.X + viewport.W/2, Y: viewport.Y + viewport.H/2}, 0, 10000)
	tester.Frame()
	card, haveCard := tester.Find("Card ended")
	if gap := viewport.Y + viewport.H - (card.Y + card.H); !haveCard || gap < 0 || gap > 3 {
		t.Fatalf("End card was not reachable at the bottom of the overflowing list: viewport=%+v card=%+v", viewport, card)
	}
	if err := tester.Click("Card ended"); err != nil {
		t.Fatal(err)
	}
	if s.requirementUnit.state.selectedRequirementKey != requirementKey(ended) {
		t.Fatal("scrolling and clicking the End card did not select its requirement")
	}

	tester.Resize(340, 720)
	assertCompact()
}
