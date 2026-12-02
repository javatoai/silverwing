package desktop

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func TestRequirementRefreshMenuKeyboardAndLayouts(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, width := range []int{160, 240, 340} {
			t.Run(fmt.Sprintf("dark-%v-width-%d", dark, width), func(t *testing.T) {
				s, _, _ := refreshTestFixture(t)
				s.dark = dark
				s.requirementUnit.state.requirements[0].Title = "较长的需求名称：支付渠道及多节点扩容适配"
				s.requirementUnit.state.requirements[1].Title = "右键目标：需求状态及角色同步"
				s.requirementUnit.state.requirements[0].Status = "技术设计中"
				s.requirementUnit.state.requirements[1].Status = "待测试"
				tester := ui.NewTester(func(c *ui.Context) {
					ui.MenuScope(c, "refresh-layout")
					p := setTheme(c, dark)
					ui.Column(c).Fill().Padding(8).Gap(5).Background(p.bg).Children(func() {
						for _, item := range s.requirementUnit.state.requirements {
							s.requirementListItem(c, p, item, false)
						}
					})
					ui.ThemedMenus(c, "refresh-layout")
				}, width, 260)
				for _, item := range s.requirementUnit.state.requirements {
					r, ok := tester.Find(item.Title)
					if !ok || r.X < 0 || r.X+r.W > float32(width)+1 || r.H < 35 {
						t.Fatalf("card overflow at %d: %+v", width, r)
					}
				}
				tester.Key(0, ui.KeyTab)
				tester.Key(0, ui.KeyTab)
				if !tester.Focused(s.requirementUnit.state.requirements[1].Title) {
					t.Fatal("requirement card cannot receive keyboard focus")
				}
				tester.Key(ui.Shift, ui.KeyF10)
				if !tester.HasText("刷新") {
					t.Fatal("keyboard context menu missing")
				}
				saveRequirementRefreshImage(t, tester, fmt.Sprintf("menu-dark-%v-%d.png", dark, width))
				tester.Key(0, ui.KeyEscape)
				if tester.HasText("Menu") || len(s.requirementUnit.state.requirementRefreshJobs.current) != 0 || s.requirementUnit.state.selectedRequirement != 0 || s.materialsUnit.state.documentContent != "unsaved draft" {
					t.Fatalf("Esc/menu state: menu=%v jobs=%d selected=%d draft=%q", tester.HasText("Menu"), len(s.requirementUnit.state.requirementRefreshJobs.current), s.requirementUnit.state.selectedRequirement, s.materialsUnit.state.documentContent)
				}
			})
		}
	}
}

func TestRequirementPrimaryCreateButtonStatesAndBehavior(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			s, _, _ := refreshTestFixture(t)
			s.dark = dark
			s.taskUnit.state.tasks = nil
			item := s.requirementUnit.state.requirements[0]
			r := s.requirementReader("", item.URL)
			s.updateRequirementReaderBody(r, application.RequirementContent{Body: "正文", Generation: "cached"})
			s.updateRequirementReaderComments(r, application.RequirementComments{})
			tester := ui.NewTester(func(c *ui.Context) { s.requirementDetail(c, setTheme(c, dark), item) }, 800, 400)
			button, ok := tester.Find("创建任务")
			if !ok || button.W <= 34 || button.H != 34 {
				t.Fatalf("create hit area changed: %+v", button)
			}
			x, y := int(button.X+9), int(button.Y+9)
			normal := tester.Image().RGBAAt(x, y)
			if normal.R != 0x35 || normal.G != 0x6a || normal.B != 0xe6 {
				t.Fatalf("primary background not solid blue: %+v", normal)
			}
			tester.Move(button.X+17, button.Y+17)
			hover := tester.Image().RGBAAt(x, y)
			if hover == normal {
				t.Fatal("missing hover feedback")
			}
			tester.Press(button.X+17, button.Y+17)
			pressed := tester.Image().RGBAAt(x, y)
			if pressed == hover {
				t.Fatal("missing pressed feedback")
			}
			saveRequirementRefreshImage(t, tester, fmt.Sprintf("create-pressed-dark-%v.png", dark))
			tester.Release(button.X+17, button.Y+17)
			if !s.dialogOpen || s.form.kind != "task.create" || s.form.title != "基于需求创建任务" {
				t.Fatal("primary create behavior changed")
			}
			if !tester.Focused("创建任务") {
				t.Fatal("primary button lost keyboard focus")
			}
			saveRequirementRefreshImage(t, tester, fmt.Sprintf("create-focused-dark-%v.png", dark))
		})
	}
}

func TestRequirementLinkedTaskActions(t *testing.T) {
	t.Run("single task opens from a filtered list", func(t *testing.T) {
		s, _, _ := refreshTestFixture(t)
		item := s.requirementUnit.state.requirements[0]
		s.taskUnit.state.selected = 1
		s.taskIndexBrowsingFor(false).search = "unrelated search"
		tester := requirementTaskActionsTester(s, item, 800)
		if err := tester.Click("打开任务"); err != nil {
			t.Fatal(err)
		}
		if s.dialogOpen || s.page != "tasks" || s.taskUnit.currentTask().id != "task-a" || s.taskIndexBrowsingFor(false).search != "" {
			t.Fatalf("unexpected destination %q, task %q, form %v", s.page, s.taskUnit.currentTask().id, s.dialogOpen)
		}
	})
	t.Run("single task retains create action", func(t *testing.T) {
		s, _, _ := refreshTestFixture(t)
		item := s.requirementUnit.state.requirements[0]
		tester := requirementTaskActionsTester(s, item, 800)
		if err := tester.Click("更多任务操作"); err != nil {
			t.Fatal(err)
		}
		if err := tester.Click("创建任务"); err != nil {
			t.Fatal(err)
		}
		if !s.dialogOpen || s.taskUnit.state.taskCreation.draft.RequirementLink != item.URL {
			t.Fatal("creation did not retain the requirement link")
		}
	})
	t.Run("menu links work item identity and keeps target through reorder", func(t *testing.T) {
		s, _, _ := refreshTestFixture(t)
		item := s.requirementUnit.state.requirements[1]
		// Same numerical ID in another work-item type must stay separate.
		s.taskUnit.state.tasks = append(s.taskUnit.state.tasks, task{id: "other-kind", requirementURL: "https://project.feishu.cn/space/bug/detail/102"})
		s.taskUnit.state.tasks[1].title = "分支任务"
		s.taskUnit.state.tasks[2].title, s.taskUnit.state.tasks[2].archived = "归档任务", true
		tester := requirementTaskActionsTester(s, item, 250)
		if err := tester.Click("关联任务 · 2"); err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"分支任务", "归档任务 · 已归档", "创建任务"} {
			if !tester.HasText(action) {
				t.Fatalf("associated tasks menu is missing %q", action)
			}
		}
		saveRequirementRefreshImage(t, tester, "linked-task-menu-narrow.png")
		s.taskUnit.state.tasks[1], s.taskUnit.state.tasks[2] = s.taskUnit.state.tasks[2], s.taskUnit.state.tasks[1]
		if err := tester.Click("归档任务 · 已归档"); err != nil {
			t.Fatal(err)
		}
		if s.page != "archive" || s.taskUnit.currentTask().id != "task-b2" {
			t.Fatalf("unexpected destination %q, task %q", s.page, s.taskUnit.currentTask().id)
		}
	})
	t.Run("first creation retains task directory setup", func(t *testing.T) {
		s, _, _ := refreshTestFixture(t)
		s.snapshot.ProfileID = "selected-profile"
		s.taskUnit.state.tasks = nil
		tester := requirementTaskActionsTester(s, s.requirementUnit.state.requirements[0], 380)
		if !tester.HasText("选择任务目录") || tester.HasText("创建任务") {
			t.Fatal("task directory setup action is missing")
		}
	})
}

func requirementTaskActionsTester(s *app, item application.Requirement, width int) *ui.Tester {
	reader := s.requirementReader("", item.URL)
	s.updateRequirementReaderBody(reader, application.RequirementContent{Body: "正文", Generation: "cached"})
	s.updateRequirementReaderComments(reader, application.RequirementComments{})
	return ui.NewTester(func(c *ui.Context) {
		ui.MenuScope(c, s.popupMenuScope())
		s.requirementDetail(c, setTheme(c, s.dark), item)
		ui.ThemedMenus(c, s.popupMenuScope())
	}, width, 400)
}

func saveRequirementRefreshImage(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	directory := os.Getenv("SILVERWING_REFRESH_CAPTURE")
	if directory == "" {
		return
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(directory, name))
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(file, tester.Image())
	closeErr := file.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
}
