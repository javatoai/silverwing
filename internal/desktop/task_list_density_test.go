package desktop

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTaskListActionsShareSearchAndArchiveRows(t *testing.T) {
	for _, width := range []int{108, 160, 210, 220, 240, 250, 280, 410} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			s := taskNavigationFixture()
			s.listWidth = float32(width)
			s.backend = requirementBatchTestBackend{}
			s.taskUnit.state.tasks[0].status = "已验收"
			view := taskNavigationTester(s, width, 520)
			find := func(label string) ui.Rect {
				t.Helper()
				r, ok := view.Find(label)
				if !ok || r.W <= 0 || r.X < 0 || r.X+r.W > float32(width) {
					t.Fatalf("%s missing or clipped at width %d: %+v", label, width, r)
				}
				return r
			}
			assertLayout := func() {
				t.Helper()
				search, refresh, create := find("搜索任务"), find("刷新全部需求状态"), find("新建任务")
				if search.W < 40 || search.X+search.W > refresh.X || refresh.X+refresh.W > create.X ||
					search.Center().Y != refresh.Center().Y || search.Center().Y != create.Center().Y {
					t.Fatalf("search and actions must share a single row: %+v %+v %+v", search, refresh, create)
				}
				archiveLabel := "查看归档"
				if s.taskIndexCompactBinding() {
					archiveLabel = "查看归档 (1)"
				}
				link, batch := find(archiveLabel), find("批量归档已结束任务")
				if link.X+link.W > batch.X || link.Center().Y != batch.Center().Y || batch.Center().Y < 480 {
					t.Fatalf("archive actions should share the footer: %+v %+v", link, batch)
				}
			}
			assertLayout()
			captureDesktopTestFrame(t, view, fmt.Sprintf("task-actions-%d", width))
			navigationClick(t, view, "搜索任务")
			view.Type("界面")
			assertLayout()
			s.taskUnit.state.tasks[0].status = "开发中"
			s.refreshDesktop()
			view.Frame()
			if _, ok := view.Find("批量归档已结束任务"); ok {
				t.Fatal("batch action remained after the last completed task reopened")
			}
		})
	}
}

func TestTaskListDensityKeepsRowsCompactAcrossLayouts(test *testing.T) {
	for _, width := range []int{108, 160, 280, 360} {
		for _, dark := range []bool{false, true} {
			for _, archived := range []bool{false, true} {
				test.Run(fmt.Sprintf("width-%d-dark-%t-archived-%t", width, dark, archived), func(test *testing.T) {
					state := taskNavigationFixture()
					state.listWidth = float32(width)
					state.dark = dark
					state.page = "tasks"
					if archived {
						state.page = "archive"
					}
					state.taskUnit.state.tasks = []task{
						{id: "density-active-short", title: "支付对账任务", createdAt: "2026-10-01", status: "待测试"},
						{id: "density-active-long", title: "跨区域支付链路异常定位与清算数据一致性验证", createdAt: "2026-10-02", status: "技术设计中"},
						{id: "density-active-finished", title: "月末结算核对", createdAt: "2026-10-03", status: "已验收"},
						{id: "density-archive-short", title: "旧客户端回归", createdAt: "2026-09-01", status: "已验收", archived: true},
						{id: "density-archive-long", title: "历史订单状态兼容性复核", createdAt: "2026-09-02", status: "技术设计中", archived: true},
						{id: "density-active-certificate", title: "证书加载", createdAt: "2026-10-04", status: "待开发"},
						{id: "density-active-rules", title: "黑名单规则", createdAt: "2026-10-05", status: "进行中"},
						{id: "density-archive-ledger", title: "历史流水核对", createdAt: "2026-09-03", status: "待测试", archived: true},
						{id: "density-archive-tools", title: "旧工具迁移", createdAt: "2026-09-04", status: "待开发", archived: true},
						{id: "density-archive-cleanup", title: "历史环境清理", createdAt: "2026-09-05", status: "进行中", archived: true},
					}
					selectedIndex := 1
					if archived {
						selectedIndex = 3
						state.setTaskPinned(state.taskUnit.state.tasks[selectedIndex], true)
					}
					state.taskUnit.state.selected = selectedIndex
					state.setTaskPinned(state.taskUnit.state.tasks[0], true)

					tester := taskNavigationTester(state, width, 520)
					rowIndexes := state.taskIndexRows(archived)
					if len(rowIndexes) != 5 {
						test.Fatalf("fixture should show five rows in archived=%t list, got %v", archived, rowIndexes)
					}
					var rowBounds []ui.Rect
					for _, taskIndex := range rowIndexes {
						item := state.taskUnit.state.tasks[taskIndex]
						row, found := tester.Find(item.title)
						if !found {
							test.Fatalf("task row %q missing at width %d", item.title, width)
						}
						rowBounds = append(rowBounds, row)
						if row.H != 40 {
							test.Errorf("task row %q height=%v, want 40 DIP", item.title, row.H)
						}
						if row.X < 0 || row.X+row.W > float32(width) {
							test.Errorf("task row %q overflows the list width: row=%+v viewport=%d", item.title, row, width)
						}
						status, hasStatus := tester.Find(item.status)
						if !hasStatus {
							test.Errorf("task status %q missing", item.status)
							continue
						}
						if status.X < row.X || status.X+status.W > row.X+row.W || status.X+status.W > float32(width) {
							test.Errorf("task status %q overflows its row: status=%+v row=%+v viewport=%d", item.status, status, row, width)
						}
						rowCenter := row.Y + row.H/2
						statusCenter := status.Y + status.H/2
						if statusCenter < rowCenter-3 || statusCenter > rowCenter+3 {
							test.Errorf("task status %q is not aligned on the title row: status=%+v row=%+v", item.status, status, row)
						}
					}
					for rowIndex := 1; rowIndex < len(rowBounds); rowIndex++ {
						pitch := rowBounds[rowIndex].Y - rowBounds[rowIndex-1].Y
						want := float32(44) // 40 DIP row and the 4 DIP gap
						if heading := state.taskIndexBrowsingFor(archived).projection.headings[rowIndexes[rowIndex]]; heading.count > 0 {
							if archived || !tester.HasText(fmt.Sprintf("%s · %d", taskIndexGroupTitles[heading.group], heading.count)) {
								test.Fatalf("unexpected or missing group heading: %+v", heading)
							}
							want += listGroupHeadingHeight
						}
						if pitch < want-1 || pitch > want+1 {
							test.Errorf("task row pitch=%v, want %v DIP including any group heading", pitch, want)
						}
					}
					if archived {
						if rowBounds[0].H != rowBounds[1].H {
							test.Errorf("selected and unselected archived rows should have equal height: first=%+v second=%+v", rowBounds[0], rowBounds[1])
						}
					} else {
						selectedRow, selectedFound := tester.Find(state.taskUnit.state.tasks[state.taskUnit.state.selected].title)
						unselectedRow, unselectedFound := tester.Find(state.taskUnit.state.tasks[2].title)
						if !selectedFound || !unselectedFound || selectedRow.H != unselectedRow.H {
							test.Errorf("selected and unselected rows should have equal height: selected=%+v unselected=%+v", selectedRow, unselectedRow)
						}
						if !tester.HasText(state.taskUnit.state.tasks[1].title) {
							test.Errorf("long task title %q is missing from the compact row", state.taskUnit.state.tasks[1].title)
						}
						saveFrameworkReadingFixture(test, tester, fmt.Sprintf("task-density-%d-dark-%t", width, dark))
					}
				})
			}
		}
	}
}
