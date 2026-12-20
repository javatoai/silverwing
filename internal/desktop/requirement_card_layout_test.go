package desktop

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func TestRequirementCardSelectionColors(t *testing.T) {
	for _, theme := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		t.Run(theme.name, func(t *testing.T) {
			s, _, _ := refreshTestFixture(t)
			items := s.requirementUnit.state.requirements
			p := colors(theme.dark)
			v := ui.NewTester(func() {
				p := setTheme(theme.dark)
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12), style.Gap(6), style.Background(p.bg)).Children(func() {
					for _, item := range items {
						s.requirementListItem(p, item, false)
					}
				})
			}, 300, 112)

			assertCard := func(title string, selected bool) {
				t.Helper()
				card, found := v.Find(title)
				if !found {
					t.Fatalf("requirement card %q missing", title)
				}
				background, border := p.surface, p.line
				if selected {
					background, border = p.selected, p.blue
				}
				frame := v.Image()
				for _, sample := range []struct {
					name string
					x, y int
					want style.Color
				}{
					{"background", int(card.X + card.W/2), int(card.Y) + 4, background},
					// The whole card, including both edges, is now one button.
					{"left border", int(card.X), int(card.Y + card.H/2), border},
					{"right border", int(card.X+card.W) - 1, int(card.Y + card.H/2), border},
				} {
					want := color.RGBA{R: sample.want.R, G: sample.want.G, B: sample.want.B, A: sample.want.A}
					if got := frame.RGBAAt(sample.x, sample.y); got != want {
						t.Errorf("card %q %s = %v, want %v", title, sample.name, got, want)
					}
				}
				node, found := v.AccessByRole(ui.RoleButton, title)
				if !found || !node.Selectable || node.Selected != selected {
					t.Errorf("card %q accessibility found=%t selectable=%t selected=%t, want selected=%t", title, found, node.Selectable, node.Selected, selected)
				}
			}

			captureDesktopTestFrame(t, v, "requirement-card-selection-"+theme.name+"-before")
			assertCard(items[0].Title, true)
			assertCard(items[1].Title, false)
			if err := v.Click(items[1].Title); err != nil {
				t.Fatal(err)
			}
			v.MoveTo(ui.Point{X: 3, Y: 90})
			v.Frame()
			captureDesktopTestFrame(t, v, "requirement-card-selection-"+theme.name+"-after")
			assertCard(items[0].Title, false)
			assertCard(items[1].Title, true)
		})
	}
}

func TestRequirementCardEstimateOnlyAndUniformHeight(t *testing.T) {
	for _, kind := range []string{"userstory", "technical", "bug", "othertask", "custom"} {
		t.Run(kind, func(t *testing.T) {
			s, _, _ := refreshTestFixture(t)
			item := requirementGroupItem(kind, "101")
			s.requirementUnit.state.requirements = []application.Requirement{item}
			v := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.requirementListItem(setTheme(false), s.requirementUnit.state.requirements[0], false) })
			}, 280, 200)
			short, ok := v.Find(item.Title)
			if !ok {
				t.Fatal("card missing")
			}
			for _, value := range []*string{nil, refreshTestString(""), refreshTestString("  ")} {
				s.requirementUnit.state.requirements[0].WorkItem.MySprintEstimateDays = value
				s.refreshRequirementDesktop()
				v.Frame()
				if v.HasText("估时") || v.HasText("User Story") || v.HasText("Tech Improvement") || v.HasText("Task") || v.HasText("Bug") {
					t.Fatal("card displays a badge for a missing estimate or retains a type label", v.Texts())
				}
				r, _ := v.Find(item.Title)
				if r.H != short.H {
					t.Fatal("unknown estimate changed card height")
				}
			}
			for _, value := range []string{"0", "2", " 2.5 ", "12.75"} {
				s.requirementUnit.state.requirements[0].WorkItem.MySprintEstimateDays = refreshTestString(value)
				s.refreshRequirementDesktop()
				v.Frame()
				days := strings.TrimSpace(value)
				estimate := "估时 " + days + " 天"
				card, _ := v.Find(item.Title)
				badge, found := v.Find(estimate)
				_, numberFound := v.Find(days)
				if !found || !numberFound || card.H != short.H || badge.X < card.X || badge.X+badge.W > card.X+card.W {
					t.Fatal("estimate badge is missing, out of bounds, or changed card height", estimate, card, badge)
				}
				if len(days) == 1 && badge.W != badge.H || days == "12.75" && badge.W <= badge.H {
					t.Fatalf("badge width does not fit the estimate %q: %+v", days, badge)
				}
				if *s.requirementUnit.state.requirements[0].WorkItem.MySprintEstimateDays != value {
					t.Fatal("layout rewrote estimate data")
				}
			}
			s.requirementUnit.state.requirements[0].WorkItem.MySprintEstimateDays = nil
			s.refreshRequirementDesktop()
			v.Frame()
			back, _ := v.Find(item.Title)
			if back.H != short.H || v.HasText("估时") {
				t.Fatal("estimate removal retained a badge or changed height")
			}
		})
	}
}

func TestRequirementCardPriority(t *testing.T) {
	for _, tc := range []struct{ title, want string }{
		{"【项目-P1-新增】需求标题", "P1"},
		{"  [p2 - 排期] 需求标题", "P2"},
		{"【项目 · p3】需求标题", "P3"},
		{"【P10-项目】需求标题", ""},
		{"【XP1-P2a-P3_feature】需求标题", ""},
		{"【项目】需求标题 P1", ""},
		{"【项目】[P1]需求标题", ""},
		{"【P1-项目]需求标题", ""},
		{"需求标题 [P1]", ""},
		{"需求标题", ""},
	} {
		prefix, _ := splitRequirementCardTitle(tc.title)
		if got := requirementCardPriority(prefix); got != tc.want {
			t.Errorf("priority for %q = %q, want %q", tc.title, got, tc.want)
		}
	}
}

func TestRequirementCardLongTitleAndStatusFit(t *testing.T) {
	for _, width := range []int{160, 340} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/%t", width, dark), func(t *testing.T) {
				s, _, _ := refreshTestFixture(t)
				item := requirementGroupItem("userstory", "101")
				const prefix = "【p2-研发-技改-S】"
				const priorityTip = "第二周必须上线"
				const estimate = "估时 0 天"
				title := strings.Repeat("完整的需求标题与附加说明", 8)
				item.Title = prefix + title
				item.Status = "开发完成，等待联调测试与验收确认"
				item.WorkItem.MySprintEstimateDays = refreshTestString("0")
				s.requirementUnit.state.requirements = []application.Requirement{item}
				s.requirementUnit.state.selectedRequirementKey = requirementKey(item)
				v := ui.NewTester(func() {
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.requirementListItem(setTheme(dark), s.requirementUnit.state.requirements[0], false) })
				}, float32(width), 200)
				card, found := v.Find(title)
				status, hasStatus := v.Find(item.Status)
				priority, hasPriority := v.Find("P2 " + priorityTip)
				badge, hasEstimate := v.Find(estimate)
				if !found || !hasPriority || !hasEstimate || !hasStatus || card.W > float32(width) || status.W > 74 ||
					badge.X <= card.X+24 || badge.X+badge.W >= priority.X || priority.X+priority.W >= status.X || status.X+status.W > card.X+card.W {
					t.Fatal("long card content overflows or badges are out of order", card, priority, badge, status)
				}
				center := card.Y + card.H/2
				for _, rowItem := range []ui.Rect{priority, badge, status} {
					if center < rowItem.Y || center > rowItem.Y+rowItem.H {
						t.Fatal("card content is split across rows", card, rowItem)
					}
				}
				_, hasGradeText := v.Find("P2")
				_, hasEstimateText := v.Find("0")
				if !hasGradeText || !hasEstimateText || v.HasText(prefix) {
					t.Fatal("priority or zero estimate is hidden or the title prefix remained visible")
				}
				v.MoveTo(ui.Point{X: priority.X + priority.W/2, Y: center})
				v.Advance(750 * time.Millisecond)
				if _, shown := v.Find(priorityTip); !shown {
					t.Fatal("priority badge tooltip did not show the release week")
				}

				before := taskIndexTextCount(v, title)
				v.MoveTo(ui.Point{X: card.X + 12, Y: center})
				v.Advance(750 * time.Millisecond)
				if taskIndexTextCount(v, title) <= before || v.HasText(prefix) {
					t.Fatalf("title tooltip did not show the complete shortened title: card=%+v priority=%+v estimate=%+v status=%+v", card, priority, badge, status)
				}
				before = taskIndexTextCount(v, estimate)
				v.MoveTo(ui.Point{X: badge.X + badge.W/2, Y: badge.Y + badge.H/2})
				v.Advance(750 * time.Millisecond)
				if taskIndexTextCount(v, estimate) <= before {
					t.Fatal("estimate badge tooltip did not show the day unit")
				}
				if err := v.Click(title); err != nil {
					t.Fatal(err)
				}
				if s.requirementUnit.state.selectedRequirementKey != requirementKey(item) || s.requirementUnit.state.requirements[0].Title != item.Title {
					t.Fatal("long content broke selection or the card rewrote the original title")
				}

				s.requirementUnit.state.requirements[0].Title = title
				v.MoveTo(ui.Point{X: card.X + 12, Y: card.Y + card.H + 10})
				s.refreshRequirementDesktop()
				v.Frame()
				if v.HasText("P2") {
					t.Fatal("card without priority still shows a badge")
				}
				before = taskIndexTextCount(v, title)
				v.MoveTo(ui.Point{X: card.X + 12, Y: center})
				v.Advance(750 * time.Millisecond)
				if taskIndexTextCount(v, title) <= before {
					t.Fatal("card without priority reserves space before the title")
				}
			})
		}
	}
}
