package desktop

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type taskIndexGroupFixtureRow struct {
	title, status, updated string
}

func taskIndexGroupFixture(rows []taskIndexGroupFixtureRow) (*app, []task) {
	s := newApp(nil, Options{CapturePath: "isolated-task-index-grouping"})
	s.loading, s.page = false, "tasks"
	items := make([]task, len(rows))
	for i, row := range rows {
		item := task{id: fmt.Sprint(i), title: row.title, updated: row.updated, createdAt: "2026-11-20 12:00:00"}
		if row.status != "" {
			item.requirementURL = "https://project.feishu.cn/obt/userstory/detail/" + item.id
			status := row.status
			s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{
				URL: item.requirementURL, Status: requirementMetadataLoaded, Metadata: requirementMetadata{Status: &status},
			})
		}
		items[i] = item
	}
	s.taskUnit.replaceTasks(items, 0)
	return s, items
}

func assertTaskIndexGroupRows(t *testing.T, s *app, archived bool, want []int, headings map[int]taskIndexGroupHeading) {
	t.Helper()
	if got := s.taskIndexRows(archived); !slices.Equal(got, want) {
		t.Fatalf("task projection order %v, want %v", got, want)
	}
	if got := s.taskIndexRowsFor(s.taskUnit.state.tasks, archived); !slices.Equal(got, want) {
		t.Fatalf("next-snapshot order %v, want %v", got, want)
	}
	if got := s.taskIndexBrowsingFor(archived).projection.headings; !maps.Equal(got, headings) {
		t.Fatalf("group headings %v, want %v", got, headings)
	}
}

func TestTaskIndexGroupsSortAllRequirementStatuses(t *testing.T) {
	groups := []struct {
		group    taskIndexGroup
		statuses []string
	}{
		{taskIndexGroupDesign, []string{"需求提出", "产品设计中", "待评审", "待技术调研", "技术设计中", "设计中", "待技术评审", "待测试用例评审"}},
		{taskIndexGroupDevelopment, []string{"待排期", "待开发", "待办", "TO DO", "开发中", "进行中", "IN PROGRESS"}},
		{taskIndexGroupTesting, []string{"待提测", "待测试", "测试中", "TESTING"}},
		{taskIndexGroupAcceptance, []string{"待验收"}},
		{taskIndexGroupComplete, []string{"已验收", "DONE", "CLOSED", "已终止", "已完成"}},
		{taskIndexGroupUnknown, []string{"自定义状态"}},
	}
	var rows []taskIndexGroupFixtureRow
	var want []int
	headings := make(map[int]taskIndexGroupHeading)
	// Put later stages first in the source, with newer timestamps. Within
	// each stage, the most advanced status is also the most recently updated.
	for group := len(groups) - 1; group >= 0; group-- {
		first := len(rows)
		for minute, status := range groups[group].statuses {
			updated := fmt.Sprintf("2026-11-26T%02d:%02d:00Z", group, minute)
			rows = append(rows, taskIndexGroupFixtureRow{status, status, updated})
		}
		headings[len(rows)-1] = taskIndexGroupHeading{groups[group].group, len(groups[group].statuses)}
		for i := first; i < len(rows); i++ {
			want = append(want, i)
		}
	}
	slices.Reverse(want)
	s, _ := taskIndexGroupFixture(rows)
	assertTaskIndexGroupRows(t, s, false, want, headings)
}

func TestTaskIndexGroupsKeepPinsArchiveAndTimestampFallback(t *testing.T) {
	s, items := taskIndexGroupFixture([]taskIndexGroupFixtureRow{
		{"design", "待评审", "2026-10-01T09:00:00Z"},
		{"same instant, first", "开发中", "2026-11-26 08:31:00"},
		{"same instant, second", "TO DO", "2026-11-26T00:31:00Z"},
		{"older in Shanghai", "待排期", "2026-11-26 08:30:00"},
		{"creation fallback", "进行中", ""},
		{"invalid update fallback", "待办", "invalid"},
		{"unknown state", "custom state", "2026-11-26T10:00:00Z"},
		{"unlinked", "", "2026-11-26T11:00:00Z"},
		{"unread", "", "2026-11-26T12:00:00Z"},
		{"pinned complete", "DONE", "2026-10-01T09:00:00Z"},
		{"pinned development", "开发中", "2026-11-26T08:00:00Z"},
		{"archived complete", "已验收", "2026-10-01T09:00:00Z"},
		{"archived design", "需求提出", "2026-11-26T08:00:00Z"},
		{"archived pin", "待排期", "2026-10-01T09:00:00Z"},
	})
	items[4].createdAt = "2026-11-26T00:31:00.1Z"
	items[5].createdAt = "2026-11-26T08:30:30+08:00"
	items[7].status = "进行中"
	items[8].requirementURL = "https://project.feishu.cn/obt/task/detail/8"
	for i := 11; i < len(items); i++ {
		items[i].archived = true
	}
	s.taskUnit.replaceTasks(items, 0)
	for _, i := range []int{10, 9, 13} {
		s.setTaskPinned(items[i], true)
	}
	assertTaskIndexGroupRows(t, s, false, []int{9, 10, 0, 4, 1, 2, 5, 3, 8, 7, 6}, map[int]taskIndexGroupHeading{
		9: {taskIndexGroupPinned, 2}, 0: {taskIndexGroupDesign, 1}, 4: {taskIndexGroupDevelopment, 5}, 8: {taskIndexGroupUnknown, 3},
	})
	assertTaskIndexGroupRows(t, s, true, []int{13, 11, 12}, nil)
}

func TestTaskIndexGroupsFollowFilteredRowsAndRefreshedMetadata(t *testing.T) {
	s, items := taskIndexGroupFixture([]taskIndexGroupFixtureRow{
		{"支付任务甲", "测试中", "2026-11-26T09:00:00Z"},
		{"退款任务", "待评审", "2026-11-26T10:00:00Z"},
		{"支付任务乙", "需求提出", "2026-11-26T08:00:00Z"},
		{"支付任务丙", "开发中", "2026-11-26T07:00:00Z"},
		{"支付任务丁", "TESTING", "2026-11-26T06:00:00Z"},
	})
	state := s.taskIndexBrowsingFor(false)
	assertTaskIndexGroupRows(t, s, false, []int{1, 2, 3, 0, 4}, map[int]taskIndexGroupHeading{
		1: {taskIndexGroupDesign, 2}, 3: {taskIndexGroupDevelopment, 1}, 0: {taskIndexGroupTesting, 2},
	})
	state.search = "支付"
	filtered := map[int]taskIndexGroupHeading{
		2: {taskIndexGroupDesign, 1}, 3: {taskIndexGroupDevelopment, 1}, 0: {taskIndexGroupTesting, 2},
	}
	assertTaskIndexGroupRows(t, s, false, []int{2, 3, 0, 4}, filtered)
	view := taskNavigationTester(s, 240, 480)
	assertTaskIndexHeading(t, view, "测试 · 2", items[0].title)

	// The refresh publishes a loading state carrying the previous status.
	metadata := s.taskRequirementMetadataFor(items[0])
	metadata.Status = requirementMetadataLoading
	s.setTaskRequirementMetadata(items[0].id, metadata)
	assertTaskIndexGroupRows(t, s, false, []int{2, 3, 0, 4}, filtered)
	acceptance := "待验收"
	metadata.Metadata.Status = &acceptance
	metadata.Status = requirementMetadataLoaded
	s.setTaskRequirementMetadata(items[0].id, metadata)
	assertTaskIndexGroupRows(t, s, false, []int{2, 3, 4, 0}, map[int]taskIndexGroupHeading{
		2: {taskIndexGroupDesign, 1}, 3: {taskIndexGroupDevelopment, 1}, 4: {taskIndexGroupTesting, 1}, 0: {taskIndexGroupAcceptance, 1},
	})
	s.refreshDesktop()
	view.Frame()
	assertTaskIndexHeading(t, view, "测试 · 1", items[4].title)
	assertTaskIndexHeading(t, view, "待验收 · 1", items[0].title)
	accepted := "已验收"
	metadata.Metadata.Status = &accepted
	s.setTaskRequirementMetadata(items[0].id, metadata)
	assertTaskIndexGroupRows(t, s, false, []int{2, 3, 4, 0}, map[int]taskIndexGroupHeading{
		2: {taskIndexGroupDesign, 1}, 3: {taskIndexGroupDevelopment, 1}, 4: {taskIndexGroupTesting, 1}, 0: {taskIndexGroupComplete, 1},
	})
	s.refreshDesktop()
	view.Frame()
	assertTaskIndexHeading(t, view, "已结束 · 1", items[0].title)
	if view.HasText("待验收 · 1") || state.search != "支付" {
		t.Fatal("refresh retained an empty group or changed the current search")
	}
	if selected := s.taskUnit.currentTask(); selected.id != items[0].id {
		t.Fatalf("refresh selected %q instead of %q", selected.title, items[0].title)
	}
	navigationClick(t, view, "搜索任务")
	for _, i := range []int{2, 3, 4, 0} {
		view.Key(0, ui.KeyDown)
		if !view.Focused(items[i].title) {
			t.Fatalf("keyboard navigation did not focus %q", items[i].title)
		}
	}
	if s.taskUnit.currentTask().id != items[0].id {
		t.Fatal("keyboard navigation changed selected task before activation")
	}
}

func TestTaskIndexCompleteGroupStaysCompactAndScrollable(t *testing.T) {
	s, items := taskIndexGroupFixture([]taskIndexGroupFixtureRow{
		{"置顶任务", "DONE", "2026-11-26T08:00:00Z"},
		{"开发任务", "开发中", "2026-11-26T09:00:00Z"},
		{"测试任务", "待验收", "2026-11-26T09:00:00Z"},
		{"完结任务甲", "已验收", "2026-11-26T09:00:00Z"},
		{"完结任务乙", "已终止", "2026-11-26T08:00:00Z"},
		{"未关联", "", "2026-11-26T09:00:00Z"},
	})
	s.setTaskPinned(items[0], true)
	view := taskNavigationTester(s, 280, 720)
	assertAtBottom := func(title string) {
		t.Helper()
		view.Frame()
		viewport, haveViewport := view.Find("任务列表")
		last, haveLast := view.Find(title)
		if gap := viewport.Y + viewport.H - last.Y - last.H; !haveViewport || !haveLast || gap != taskIndexListPadding {
			t.Fatalf("bottom row %q should align with the list padding: viewport=%+v row=%+v gap=%v", title, viewport, last, gap)
		}
	}
	for _, height := range []float32{720, 960} {
		view.Resize(280, height)
		view.Frame()
		assertTaskIndexHeading(t, view, "置顶 · 1", "置顶任务")
		assertTaskIndexHeading(t, view, "已结束 · 2", "完结任务甲")
		pending, havePending := view.Find("测试任务")
		complete, haveComplete := view.Find("完结任务甲")
		if gap := complete.Y - pending.Y - pending.H; !havePending || !haveComplete || gap != taskIndexListGap+listGroupHeadingHeight {
			t.Fatalf("group gap at height %.0f is %v: pending=%+v complete=%+v", height, gap, pending, complete)
		}
	}

	navigationClick(t, view, "搜索任务")
	view.Type("任务")
	if view.HasText("其他 · 1") {
		t.Fatal("search kept a heading with no matching tasks")
	}
	view.Resize(280, 236)
	view.Frame()
	viewport, _ := view.Find("任务列表")
	if complete, found := view.Find("完结任务甲"); found && complete.Y < viewport.Y+viewport.H {
		t.Fatalf("complete tasks should be below the initial view when it overflows: viewport=%+v row=%+v", viewport, complete)
	}
	view.Scroll(viewport.Center(), 0, 10000)
	assertAtBottom("完结任务乙")
	navigationClick(t, view, "完结任务甲")
	if s.taskUnit.state.selected != 3 {
		t.Fatal("clicking a complete task after scrolling did not select the same task")
	}
}

func TestTaskIndexGroupHeadingsAndTaskNameHover(t *testing.T) {
	for _, width := range []int{130, 280} {
		for _, theme := range []struct {
			name    string
			palette palette
			dark    bool
		}{
			{"light", colors(false), false}, {"classic-white", classicWhitePalette, false}, {"dark", colors(true), true},
		} {
			t.Run(fmt.Sprintf("width-%d-%s", width, theme.name), func(t *testing.T) {
				s, items := taskIndexGroupFixture([]taskIndexGroupFixtureRow{
					{"已置顶同组任务", "产品设计中", "2026-11-26T09:00:00Z"},
					{"设计跨多端业务联动与异常场景兼容的长任务名称", "待评审", "2026-11-26T08:00:00Z"},
					{"短任务", "需求提出", "2026-11-26T07:00:00Z"},
					{"开发任务", "开发中", "2026-11-26T06:00:00Z"},
					{"测试任务", "TESTING", "2026-11-26T05:00:00Z"},
					{"验收任务", "待验收", "2026-11-26T04:00:00Z"},
					{"结束任务", "已验收", "2026-11-26T03:00:00Z"},
					{"未关联任务", "", "2026-11-26T05:00:00Z"},
				})
				s.dark, s.listWidth = theme.dark, float32(width)
				s.setTaskPinned(items[0], true)
				view := taskNavigationTesterWithPalette(s, width, 680, theme.palette)
				assertTaskIndexHeading(t, view, "置顶 · 1", items[0].title)
				assertTaskIndexHeading(t, view, "设计 · 2", items[1].title)
				assertTaskIndexHeading(t, view, "开发 · 1", items[3].title)
				assertTaskIndexHeading(t, view, "测试 · 1", items[4].title)
				assertTaskIndexHeading(t, view, "待验收 · 1", items[5].title)
				assertTaskIndexHeading(t, view, "已结束 · 1", items[6].title)
				assertTaskIndexHeading(t, view, "其他 · 1", items[7].title)
				captureDesktopTestFrame(t, view, fmt.Sprintf("task-index-groups-%d-%s", width, theme.name))

				for _, i := range []int{1, 2} {
					title := items[i].title
					row, _ := view.Find(title)
					before := taskIndexTextCount(view, title)
					x, y := int(row.X+row.W-4), int(row.Y+row.H-8)
					idlePixel := view.Image().RGBAAt(x, y)
					view.MoveTo(ui.Point{X: row.X + 24, Y: row.Center().Y})
					view.Advance(750 * time.Millisecond)
					if after := taskIndexTextCount(view, title); after != before {
						t.Fatalf("hover added a duplicate task name %q: count %d -> %d", title, before, after)
					}
					if view.Image().RGBAAt(x, y) == idlePixel {
						t.Fatalf("task %q no longer highlights on hover", title)
					}
				}
				status, ok := view.Find("开发中")
				if !ok {
					t.Fatal("status label or dot is missing")
				}
				before := taskIndexTextCount(view, "开发中")
				view.MoveTo(status.Center())
				view.Advance(750 * time.Millisecond)
				if taskIndexTextCount(view, "开发中") <= before {
					t.Fatal("hovering the status no longer shows its tooltip")
				}

				navigationClick(t, view, "搜索任务")
				view.Type("短任务")
				assertTaskIndexHeading(t, view, "设计 · 1", items[2].title)
				if view.HasText("设计 · 2") || view.HasText("置顶 · 1") {
					t.Fatal("search kept an old heading or count")
				}
			})
		}
	}
}

func assertTaskIndexHeading(t *testing.T, view *ui.Tester, title, task string) {
	t.Helper()
	heading, haveHeading := view.Find(title)
	row, haveRow := view.Find(task)
	if gap := row.Y - heading.Y; !haveHeading || !haveRow || row.H != taskIndexRowHeight ||
		gap < heading.H || gap > listGroupHeadingHeight || heading.X < row.X || heading.X+heading.W > row.X+row.W {
		t.Fatalf("heading %q is missing or misplaced above %q: heading=%+v row=%+v", title, task, heading, row)
	}
}

func taskIndexTextCount(view *ui.Tester, value string) int {
	count := 0
	for _, text := range view.Texts() {
		if text == value {
			count++
		}
	}
	return count
}
