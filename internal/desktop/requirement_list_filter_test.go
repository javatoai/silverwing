package desktop

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func TestRequirementListFiltersTitleNumberAndCanonicalTaskLinks(t *testing.T) {
	first := namingStatusItem("101", "【P1】退款接口")
	second := namingStatusItem("102", "退款报表")
	second.Status = "已验收"
	third := namingStatusItem("103", "通知")
	items := []application.Requirement{first, second, third}
	tasks := []task{
		{id: "active", requirementURL: first.URL + "?task=source"},
		{id: "archived", requirementURL: second.URL + "#details", archived: true},
		{id: "other-kind", requirementURL: "https://project.feishu.cn/fixture/bug/detail/103"},
	}
	linked := linkedRequirements(tasks)
	for _, scenario := range []struct {
		query  string
		filter requirementListFilter
		ids    []string
	}{
		{"退款 101", requirementListAll, []string{"101"}},
		{"退款", requirementListComplete, []string{"102"}},
		{"", requirementListUnlinked, []string{"103"}},
		{"", requirementListLinked, []string{"101", "102"}},
		{"", requirementListArchived, []string{"102"}},
	} {
		var got []string
		for _, item := range filterRequirementList(items, scenario.query, scenario.filter, linked) {
			got = append(got, item.ID)
		}
		if !slices.Equal(got, scenario.ids) {
			t.Fatalf("%q / %q: got %v, want %v", scenario.query, scenario.filter, got, scenario.ids)
		}
	}
}

func TestRequirementDetailCanOpenArchivedTaskByKeyboard(t *testing.T) {
	s, _, _ := refreshTestFixture(t)
	item := s.requirementUnit.state.requirements[0]
	s.taskUnit.state.tasks[0].title = "存档任务"
	s.taskUnit.state.tasks[0].archived = true
	tester := ui.NewTester(func() {
		p := setTheme(false)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			s.requirementListItem(p, item, false)
			s.renderRequirementTaskActions(p, func() application.Requirement { return item })
		})
	}, 220, 116)
	if tester.HasExactText("已归档") || tester.HasExactText("已建") || tester.HasExactText("创建任务") {
		t.Fatal("unexpected duplicate task action", tester.Texts())
	}
	if err := tester.Focus("打开任务"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyEnter)
	if s.page != "archive" || s.taskUnit.currentTask().id != "task-a" {
		t.Fatalf("unexpected navigation destination %q / %q", s.page, s.taskUnit.currentTask().id)
	}
}
