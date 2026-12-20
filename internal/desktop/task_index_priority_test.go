package desktop

import (
	"fmt"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func TestTaskIndexPriorityFollowsRequirementTitleUpdates(t *testing.T) {
	s := taskNavigationFixture()
	requirement := requirementGroupItem("userstory", "1001")
	requirement.Title = "【项目 · p3】支付接口联调"
	item := task{id: "linked", title: "支付联调", createdAt: "2026-12-01",
		requirementURL: requirement.URL, requirementTitle: "[P2-项目]保存的需求标题"}
	standalone := task{id: "standalone", title: "【P1】本地排查", createdAt: "2026-12-02",
		requirementTitle: "[P1]旧需求标题"}
	s.taskUnit.replaceTasks([]task{item, standalone}, 0)
	s.requirementUnit.state.requirements = []application.Requirement{requirement}
	s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{URL: requirement.URL + "9", Status: requirementMetadataLoaded,
		Metadata: requirementMetadata{Title: refreshTestString("【P1】另一个需求")}})
	view := taskNavigationTester(s, 320, 360)

	assertGrade := func(want string) {
		t.Helper()
		for _, grade := range []string{"P1", "P2", "P3"} {
			if view.HasExactText(grade) != (grade == want) {
				t.Fatalf("expected only %q, task list shows %v", want, view.Texts())
			}
		}
	}
	publishTitle := func(state requirementMetadataState, title string) {
		t.Helper()
		s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{URL: item.requirementURL, Status: state,
			Metadata: requirementMetadata{Title: refreshTestString(title), Status: refreshTestString("开发中")}})
		s.refreshRequirementDesktop()
		view.Frame()
	}
	assertGrade("P3")
	s.requirementUnit.state.requirements = nil
	s.refreshRequirementDesktop()
	view.Frame()
	assertGrade("P2")

	s.requirementUnit.state.requirements = []application.Requirement{requirement}
	publishTitle(requirementMetadataLoaded, "【P1-技术】最新需求标题")
	assertGrade("P1")
	publishTitle(requirementMetadataLoading, "【P1-技术】最新需求标题")
	assertGrade("P1")
	publishTitle(requirementMetadataLoaded, "【P2-技术】修改优先级后的需求标题")
	assertGrade("P2")
	publishTitle(requirementMetadataLoaded, "【技术】已移除优先级的需求标题")
	assertGrade("")
}

func TestTaskIndexPriorityFitsBesideTitleAndStatus(t *testing.T) {
	for _, width := range []int{108, 160, 220, 320} {
		for _, dark := range []bool{false, true} {
			for _, archived := range []bool{false, true} {
				name := fmt.Sprintf("width-%d-dark-%t-archived-%t", width, dark, archived)
				t.Run(name, func(t *testing.T) {
					s := taskNavigationFixture()
					s.listWidth, s.dark = float32(width), dark
					if archived {
						s.page = "archive"
					}
					item := task{id: "priority", title: "支付异常重试、结算对账与历史订单兼容的长任务名称",
						createdAt: "2026-12-01", archived: archived,
						requirementURL: "https://project.feishu.cn/obt/userstory/detail/1001"}
					const status = "开发中"
					const tip = "第一周必须上线"
					s.taskUnit.replaceTasks([]task{item}, 0)
					s.setTaskPinned(item, true)
					s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{URL: item.requirementURL, Status: requirementMetadataLoaded,
						Metadata: requirementMetadata{Title: refreshTestString("【新增-P1】支付联调需求"), Status: refreshTestString(status)}})
					view := taskNavigationTester(s, width, 250)
					row, rowOK := view.Find(item.title)
					pin, pinOK := view.Find("已置顶：" + item.title)
					priority, priorityOK := view.Find("P1 " + tip)
					state, stateOK := view.Find(status)
					if !rowOK || !pinOK || !priorityOK || !stateOK {
						t.Fatalf("task row, pin, priority, or status missing: %v", view.Texts())
					}
					if row.H != taskIndexRowHeight || row.X > pin.X || pin.X+pin.W >= priority.X || priority.X+priority.W >= state.X || state.X+state.W > row.X+row.W {
						t.Fatalf("task row content is out of order or overflows: row=%+v pin=%+v priority=%+v status=%+v", row, pin, priority, state)
					}
					if width < 220 && (state.W != 8 || state.H != 8) || width >= 220 && (state.W < 20 || state.H <= 8) {
						t.Errorf("status has no visible dot or readable label at width %d: %+v", width, state)
					}
					for _, bounds := range []ui.Rect{pin, priority, state} {
						if center := row.Center().Y; center < bounds.Y || center > bounds.Y+bounds.H {
							t.Fatalf("control is outside the title line: row=%+v control=%+v", row, bounds)
						}
					}
					pixels, theme := view.Image(), colors(dark)
					background := theme.amberBg
					if got, want := pixels.RGBAAt(int(priority.X)+4, int(priority.Center().Y)), (color.RGBA{R: background.R, G: background.G, B: background.B, A: background.A}); got != want {
						t.Errorf("priority background=%v, want %v", got, want)
					}
					textColor := color.RGBA{R: theme.text.R, G: theme.text.G, B: theme.text.B, A: theme.text.A}
					textLeft, textRight := int(row.X+row.W), 0
					textTop, textBottom := int(row.Y+row.H), 0
					for y := int(row.Y); y < int(row.Y+row.H); y++ {
						for x := int(row.X); x < int(row.X+row.W); x++ {
							if pixels.RGBAAt(x, y) == textColor {
								textLeft, textRight = min(textLeft, x), max(textRight, x)
								textTop, textBottom = min(textTop, y), max(textBottom, y)
							}
						}
					}
					if textLeft > textRight || float32(textLeft) < pin.X+pin.W || float32(textRight) >= priority.X || textBottom-textTop > 16 {
						t.Errorf("task title is clipped, wraps, or overlaps: title=(%d,%d)-(%d,%d), priority=%+v status=%+v",
							textLeft, textTop, textRight, textBottom, priority, state)
					}
					saveFrameworkReadingFixture(t, view, "task-priority-"+name)
					view.MoveTo(priority.Center())
					view.Advance(750 * time.Millisecond)
					if !view.HasExactText(tip) {
						t.Error("hovering the task priority did not show the requirement badge tooltip")
					}
				})
			}
		}
	}
}
