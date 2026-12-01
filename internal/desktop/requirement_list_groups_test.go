package desktop

import (
	"fmt"
	"reflect"
	"testing"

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
		requirementGroupItem("othertask", "t"), requirementGroupItem("userstory", "s2"),
		withStatus("technical", "end-i", "已验收"),
		requirementGroupItem("bug", "b2"), withStatus("technical", "i", "待验收"),
		withStatus("userstory", "end-s", " closed "),
		requirementGroupItem("custom", "x"), requirementGroupItem("userstory", "s1"),
		withStatus("bug", "end-b", "DONE"), withStatus("othertask", "end-t", "已终止"),
		requirementGroupItem(" BUG ", "b1"), requirementGroupItem("", "empty"),
		withStatus("custom", "end-x", "已验收"),
	}
	items[0].Title = "Story title must not change Task type"
	items[6].TypeLabel = "User Story"
	before := append([]application.Requirement(nil), items...)
	groups := groupRequirementList(items)
	wantNames := []string{"Story", "Technical", "Bug", "Task", "Other", "End"}
	wantIDs := [][]string{{"s2", "s1"}, {"i"}, {"b2", "b1"}, {"t"}, {"x", "empty"}, {"end-i", "end-s", "end-b", "end-t", "end-x"}}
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
	if len(groups) != 2 || groups[0].title != "Story" || groups[1].title != "Task" {
		t.Fatal("empty groups not omitted")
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
					s.requirementUnit.state.requirements[4].Status = "技术设计中"
					s.requirementUnit.state.requirements[4].WorkItem.MySprintEstimateDays = refreshTestString("2.5")
					s.requirementUnit.state.requirements[6].Status = "已验收"
					v := ui.NewTester(func(c *ui.Context) {
						ui.MenuScope(c, "group-menu")
						ui.Column(c).Fill().Children(func() { s.requirementList(c, setTheme(c, dark), focused) })
						ui.ThemedMenus(c, "group-menu")
					}, width, 850)
					last := float32(-1)
					for _, title := range []string{"Story · 2", "Technical · 1", "Bug · 1", "Task · 1", "Other · 1", "End · 1", "Card e"} {
						r, ok := v.Find(title)
						if !ok || r.Y <= last || r.X+r.W > float32(width) {
							t.Fatal("header order/bounds", title, r)
						}
						last = r.Y
					}
					if err := v.Click("Story · 2"); err != nil {
						t.Fatal(err)
					}
					if s.requirementUnit.state.selectedRequirement != 0 || !v.HasText("Card s1") || !v.HasText("Card s2") {
						t.Fatal("header collapsed content or changed selection")
					}
					if !v.HasText("估时：2.5 天") || v.HasText("User Story") || !v.HasText("技术设计中") {
						t.Fatal("card estimate or status lost")
					}
					if err := v.Click("Card s1"); err != nil {
						t.Fatal(err)
					}
					if s.requirementUnit.state.selectedRequirement != 4 || s.requirementUnit.state.selectedRequirementKey != requirementKey(s.requirementUnit.state.requirements[4]) || s.requirementUnit.state.requirementsFocusedDetail != focused {
						t.Fatal("grouped click selected display index instead of original item")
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

func TestRequirementGroupsMoveSelectedCardToEndAfterRefresh(t *testing.T) {
	s, backend, window := refreshTestFixture(t)
	state := &s.requirementUnit.state
	for i := range state.requirements {
		state.requirements[i].Type = state.requirements[i].WorkItem.Type
	}
	state.requirements[1].Status = "开发中"
	target := state.requirements[1]
	state.requirements = append(state.requirements, requirementGroupItem("bug", "103"))
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { s.requirementList(c, setTheme(c, false), true) })
	}, 340, 850)
	if !tester.HasText("Story · 2") || tester.HasText("End · 1") {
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
	tester.Frame()

	bug, haveBug := tester.Find("Bug · 1")
	end, haveEnd := tester.Find("End · 1")
	card, haveCard := tester.Find("updated B")
	if !tester.HasText("Story · 1") || !haveBug || !haveEnd || !haveCard || bug.Y >= end.Y || end.Y >= card.Y {
		t.Fatal("refreshed card did not move from Story to End")
	}
	if state.selectedRequirement != 1 || state.selectedRequirementKey != requirementKey(target) ||
		!state.requirementsFocusedDetail || s.requirementReader("", target.URL) != reader || reader.body.Body != "new body" {
		t.Fatal("moving the card changed the selected requirement or its detail")
	}
}

func TestRequirementEndGroupFitsBottomAndSharesOverflow(t *testing.T) {
	s, _, _ := refreshTestFixture(t)
	ended := requirementGroupItem("technical", "ended")
	ended.Status = "已验收"
	s.requirementUnit.state.requirements = []application.Requirement{
		ended, requirementGroupItem("userstory", "first"), requirementGroupItem("userstory", "second"),
		requirementGroupItem("othertask", "third"), requirementGroupItem("othertask", "fourth"),
	}
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { s.requirementList(c, setTheme(c, false), false) })
	}, 340, 720)
	assertAtBottom := func() {
		t.Helper()
		tester.Frame()
		viewport, haveViewport := tester.Find("Sprint 需求列表")
		card, haveCard := tester.Find("Card ended")
		if gap := viewport.Y + viewport.H - (card.Y + card.H); !haveViewport || !haveCard || gap < 0 || gap > 3 {
			t.Fatalf("End card should align with the viewport bottom: viewport=%+v card=%+v", viewport, card)
		}
	}
	assertAtBottom()

	tester.SetSize(340, 230)
	tester.Frame()
	viewport, _ := tester.Find("Sprint 需求列表")
	active, activeFound := tester.Find("Card first")
	if !activeFound || active.Y < viewport.Y || active.Y+active.H > viewport.Y+viewport.H {
		t.Fatalf("an overflowing list should open on the unfinished work: viewport=%+v card=%+v", viewport, active)
	}
	if end, found := tester.Find("End · 1"); found && end.Y < viewport.Y+viewport.H {
		t.Fatalf("End must follow all unfinished work when it cannot fit: viewport=%+v end=%+v", viewport, end)
	}
	tester.Scroll(viewport.X+viewport.W/2, viewport.Y+viewport.H/2, 0, 10000)
	assertAtBottom()
	if err := tester.Click("Card ended"); err != nil {
		t.Fatal(err)
	}
	if s.requirementUnit.state.selectedRequirementKey != requirementKey(ended) {
		t.Fatal("scrolling and clicking the End card did not select its requirement")
	}

	tester.SetSize(340, 720)
	assertAtBottom()
}
