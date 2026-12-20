package desktop

import (
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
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
				tester := ui.NewTester(func() {
					ui.Current().SetMenuPresentation(ui.PopoverMenus)
					p := setTheme(dark)
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(8), style.Gap(5), style.Background(p.bg)).Children(func() {
						for _, item := range s.requirementUnit.state.requirements {
							s.requirementListItem(p, item, false)
						}
					})
				}, float32(width), 260)
				for _, item := range s.requirementUnit.state.requirements {
					r, ok := tester.Find(item.Title)
					if !ok || r.X < 0 || r.X+r.W > float32(width)+1 || r.H < 35 {
						t.Fatalf("card overflow at %d: %+v", width, r)
					}
				}
				tester.Key(0, ui.KeyTab)
				tester.Key(0, ui.KeyTab)
				if tester.HasExactText("已建") || tester.HasExactText("已归档") {
					t.Fatal("linked tasks must not add a list action")
				}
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

func expectedRequirementPrimaryColor(dark bool) color.RGBA {
	if dark {
		return color.RGBA{R: 0x35, G: 0x6a, B: 0xe6, A: 0xff}
	}
	return color.RGBA{R: 0x31, G: 0x57, B: 0x9c, A: 0xff}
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
			tester := ui.NewTester(func() { s.requirementDetail(setTheme(dark), item) }, 800, 400)
			button, ok := tester.Find("创建任务")
			if !ok || button.W <= 34 || button.H != 34 {
				t.Fatalf("create hit area changed: %+v", button)
			}
			x, y := int(button.X+9), int(button.Y+9)
			normal := tester.Image().RGBAAt(x, y)
			if normal != expectedRequirementPrimaryColor(dark) {
				t.Fatalf("primary background not solid blue: %+v", normal)
			}
			tester.MoveTo(ui.Point{X: button.X + 17, Y: button.Y + 17})
			hover := tester.Image().RGBAAt(x, y)
			if hover == normal {
				t.Fatal("missing hover feedback")
			}
			tester.PressButton(ui.Point{X: button.X + 17, Y: button.Y + 17}, 0, 1)
			pressed := tester.Image().RGBAAt(x, y)
			if pressed == hover {
				t.Fatal("missing pressed feedback")
			}
			saveRequirementRefreshImage(t, tester, fmt.Sprintf("create-pressed-dark-%v.png", dark))
			tester.ReleaseButton(ui.Point{X: button.X + 17, Y: button.Y + 17}, 0)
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

func TestRequirementTaskActionsKeepLayoutAcrossAssociations(t *testing.T) {
	for _, dark := range []bool{false, true} {
		primaryBlue := expectedRequirementPrimaryColor(dark)
		for _, width := range []int{800, 250, 220} {
			t.Run(fmt.Sprintf("dark-%t-width-%d", dark, width), func(t *testing.T) {
				s, _, _ := refreshTestFixture(t)
				s.dark = dark
				s.backend = requirementBatchTestBackend{Backend: s.backend}
				item := s.requirementUnit.state.requirements[0]
				item.Title = "需求标题：支付渠道及多节点扩容适配"
				s.requirementUnit.state.requirements[0] = item
				s.taskUnit.state.tasks = nil
				s.desktopState()
				tester := requirementTaskActionsTester(s, item, width)
				title, found := tester.Find(item.Title)
				if !found {
					t.Fatal("requirement title is missing")
				}
				linkedTasks := []task{
					{id: "linked-1", requirementURL: item.URL},
					{id: "linked-2", requirementURL: item.URL},
					{id: "archived", requirementURL: item.URL, archived: true},
				}
				states := []struct {
					name, primary, absent string
					tasks                 []task
				}{
					{name: "unlinked", primary: "创建任务", absent: "打开任务"},
					{name: "one active", primary: "打开任务", absent: "创建任务", tasks: linkedTasks[:1]},
					{name: "multiple active", primary: "打开任务", absent: "创建任务", tasks: linkedTasks[:2]},
					{name: "archive only", primary: "打开任务", absent: "创建任务", tasks: linkedTasks[2:]},
					{name: "unlinked again", primary: "创建任务", absent: "打开任务"},
				}
				var initialRects [1]ui.Rect
				var initialBackgrounds [1]color.RGBA
				for step, state := range states {
					if step > 0 {
						s.taskUnit.state.tasks = state.tasks
						s.refreshRequirementDesktop()
						tester.Frame()
					}
					wantLabels := [...]string{state.primary}
					if _, found := tester.Find("批量创建"); found {
						t.Fatal("the Sprint batch action must live on the list toolbar")
					}
					var labels []string
					for _, action := range tester.AccessAll() {
						if (action.Role == ui.RoleButton || action.Role == ui.RoleMenuButton) &&
							(slices.Contains(wantLabels[:], action.Name) || action.Name == state.absent) {
							labels = append(labels, action.Name)
						}
					}
					if !slices.Equal(labels, wantLabels[:]) || tester.HasExactText(state.absent) {
						t.Fatalf("%s: task actions = %q, want %q", state.name, labels, wantLabels)
					}
					var rects [len(wantLabels)]ui.Rect
					var backgrounds [len(wantLabels)]color.RGBA
					frame := tester.Image()
					for i, name := range wantLabels {
						role := ui.RoleButton
						if i == 0 && len(state.tasks) > 1 {
							role = ui.RoleMenuButton
						}
						action, found := tester.AccessByRole(role, name)
						if !found || action.Disabled || !action.Focusable || action.Offscreen || !tester.HasExactText(name) {
							t.Fatalf("%s: %q accessibility state = %+v, found=%t", state.name, name, action, found)
						}
						rect := action.Bounds
						if rect.H != 34 || rect.W <= 34 || rect.X < 0 || rect.X+rect.W > float32(width) {
							t.Fatalf("%s: %q has an invalid hit area %+v", state.name, name, rect)
						}
						rects[i] = rect
						backgrounds[i] = frame.RGBAAt(int(rect.X+9), int(rect.Y+9))
					}
					if backgrounds[0] != primaryBlue {
						t.Fatalf("%s: expected only the primary action to have a blue background, got %v", state.name, backgrounds)
					}
					if step == 0 {
						initialRects, initialBackgrounds = rects, backgrounds
					} else if rects != initialRects || backgrounds != initialBackgrounds {
						t.Fatalf("%s: action layout = %v %v, want %v %v", state.name, rects, backgrounds, initialRects, initialBackgrounds)
					}
				}
				primary := initialRects[0]
				if width == 800 {
					for _, rect := range initialRects {
						if rect.Y >= title.Y+title.H || rect.Y+rect.H <= title.Y {
							t.Fatalf("wide action does not share the title row, title=%+v action=%+v", title, rect)
						}
					}
				} else if primary.Y < title.Y+title.H {
					t.Fatalf("narrow actions did not move below the title, title=%+v actions=%+v", title, initialRects)
				}
			})
		}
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
	t.Run("no associated task opens creation by keyboard", func(t *testing.T) {
		s, _, _ := refreshTestFixture(t)
		item := s.requirementUnit.state.requirements[0]
		s.taskUnit.state.tasks = s.taskUnit.state.tasks[1:]
		tester := requirementTaskActionsTester(s, item, 800)
		if err := tester.Focus("创建任务"); err != nil {
			t.Fatal(err)
		}
		tester.Key(0, ui.KeyEnter)
		if creation := s.taskUnit.state.taskCreation; !s.dialogOpen || creation == nil || creation.draft.RequirementLink != item.URL {
			t.Fatal("creation did not retain the requirement link")
		}
	})
	t.Run("single archived task opens directly by keyboard", func(t *testing.T) {
		s, _, _ := refreshTestFixture(t)
		item := s.requirementUnit.state.requirements[0]
		s.taskUnit.state.tasks[0].archived = true
		s.taskUnit.state.selected = 1
		s.taskIndexBrowsingFor(true).search = "unrelated search"
		tester := requirementTaskActionsTester(s, item, 800)
		if err := tester.Focus("打开任务"); err != nil {
			t.Fatal(err)
		}
		tester.Key(0, ui.KeyEnter)
		if s.dialogOpen || s.page != "archive" || s.taskUnit.currentTask().id != "task-a" || s.taskIndexBrowsingFor(true).search != "" {
			t.Fatalf("unexpected destination %q, task %q, form %v", s.page, s.taskUnit.currentTask().id, s.dialogOpen)
		}
	})
	t.Run("menu links work item identity and keeps target through reorder", func(t *testing.T) {
		s, _, _ := refreshTestFixture(t)
		s.backend = requirementBatchTestBackend{Backend: s.backend}
		item := s.requirementUnit.state.requirements[1]
		// Same numerical ID in another work-item type must stay separate.
		s.taskUnit.state.tasks = append(s.taskUnit.state.tasks, task{id: "other-kind", requirementURL: "https://project.feishu.cn/space/bug/detail/102"})
		s.taskUnit.state.tasks[1].title = "分支任务"
		s.taskUnit.state.tasks[2].title, s.taskUnit.state.tasks[2].archived = "归档任务", true
		tester := requirementTaskActionsTester(s, item, 250)
		if err := tester.Focus("打开任务"); err != nil {
			t.Fatal(err)
		}
		tester.Key(0, ui.KeyEnter)
		var menuItems []string
		for _, entry := range tester.AccessAll() {
			if entry.Role == ui.RoleMenuItem {
				menuItems = append(menuItems, entry.Name)
			}
		}
		if want := []string{"分支任务", "归档任务 · 已归档"}; !slices.Equal(menuItems, want) {
			t.Fatalf("associated tasks menu shows %q, want %q", menuItems, want)
		}
		saveRequirementRefreshImage(t, tester, "linked-task-menu-narrow.png")
		s.taskUnit.state.tasks[1], s.taskUnit.state.tasks[2] = s.taskUnit.state.tasks[2], s.taskUnit.state.tasks[1]
		tester.Key(0, ui.KeyDown)
		if !tester.Focused("归档任务 · 已归档") {
			t.Fatal("keyboard cannot select the archived task")
		}
		tester.Key(0, ui.KeyEnter)
		if s.page != "archive" || s.taskUnit.currentTask().id != "task-b2" {
			t.Fatalf("unexpected destination %q, task %q", s.page, s.taskUnit.currentTask().id)
		}
	})
	t.Run("menu does not open a task after its association changes", func(t *testing.T) {
		s, _, _ := refreshTestFixture(t)
		item := s.requirementUnit.state.requirements[1]
		s.taskUnit.state.tasks[1].title = "分支任务"
		tester := requirementTaskActionsTester(s, item, 800)
		if err := tester.Focus("打开任务"); err != nil {
			t.Fatal(err)
		}
		tester.Key(0, ui.KeyEnter)
		if !tester.Focused("分支任务") {
			t.Fatal("keyboard did not open the associated task list")
		}
		s.taskUnit.state.tasks[1].requirementURL = s.requirementUnit.state.requirements[0].URL
		tester.Key(0, ui.KeyEnter)
		if s.page != "requirements" || s.taskUnit.currentTask().id != "task-a" {
			t.Fatalf("stale task association changed destination to %q, task %q", s.page, s.taskUnit.currentTask().id)
		}
	})
	t.Run("first creation retains task directory setup", func(t *testing.T) {
		s, _, _ := refreshTestFixture(t)
		s.snapshot.ProfileID = "selected-profile"
		s.taskUnit.state.tasks = nil
		tester := requirementTaskActionsTester(s, s.requirementUnit.state.requirements[0], 380)
		if create, found := tester.AccessNamed("创建任务"); !found || create.Disabled || create.Description != "选择任务目录" {
			t.Fatalf("unexpected first creation action: %+v, found=%t", create, found)
		}
		if err := tester.Click("创建任务"); err != nil {
			t.Fatal(err)
		}
		// A headless tester has no native window for the directory picker.
		if s.dialogOpen || s.taskUnit.state.taskCreation != nil {
			t.Fatal("creation opened before the profile task directory was configured")
		}
	})
}

func TestRequirementRecreateTaskFromReaderMenu(t *testing.T) {
	const menuItem = "再次创建任务"
	for _, tc := range []struct {
		name            string
		linked          bool
		archived        bool
		changeSelection bool
	}{
		{name: "unlinked"},
		{name: "active", linked: true},
		{name: "archive only", linked: true, archived: true},
		{name: "selection changed", linked: true, changeSelection: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := refreshTestFixture(t)
			item := s.requirementUnit.state.requirements[0]
			item.Title = "需求甲"
			s.requirementUnit.state.requirements[0] = item
			if !tc.linked {
				s.taskUnit.state.tasks = s.taskUnit.state.tasks[1:]
			} else {
				s.taskUnit.state.tasks[0].archived = tc.archived
			}
			tester := requirementTaskActionsTester(s, item, 800)
			if err := tester.RightClick("正文"); err != nil {
				t.Fatal(err)
			}
			if _, found := tester.AccessByRole(ui.RoleMenuItem, "刷新"); !found {
				t.Fatal("right-click did not open the requirement reader menu")
			}
			if entry, found := tester.AccessByRole(ui.RoleMenuItem, menuItem); found != tc.linked || found && entry.Disabled {
				t.Fatalf("unexpected recreate menu item: %+v, found=%t", entry, found)
			}
			if s.dialogOpen {
				t.Fatal("opening the menu already opened the creation form")
			}
			if !tc.linked {
				return
			}
			if tc.changeSelection {
				s.requirementUnit.state.selectedRequirement = 1
				s.requirementUnit.state.selectedRequirementKey = requirementKey(s.requirementUnit.state.requirements[1])
			}
			if err := tester.Click(menuItem); err != nil {
				t.Fatal(err)
			}
			creation := s.taskUnit.state.taskCreation
			if tc.changeSelection {
				if s.dialogOpen || creation != nil {
					t.Fatal("a menu left over from the previous requirement opened a creation form")
				}
				return
			}
			if !s.dialogOpen || creation == nil || s.form.kind != "task.create" || s.page != "requirements" {
				t.Fatal("recreate did not open the requirement task form")
			}
			if draft := creation.draft; draft.RequirementLink != item.URL || draft.RequirementTitle == nil || *draft.RequirementTitle != item.Title {
				t.Fatalf("form did not retain the selected requirement: %+v", draft)
			}
		})
	}
}

func requirementTaskActionsTester(s *app, item application.Requirement, width int) *ui.Tester {
	reader := s.requirementReader("", item.URL)
	s.updateRequirementReaderBody(reader, application.RequirementContent{Body: "正文", Generation: "cached"})
	s.updateRequirementReaderComments(reader, application.RequirementComments{})
	return ui.NewTester(func() {
		ui.Current().SetMenuPresentation(ui.PopoverMenus)
		s.requirementDetail(setTheme(s.dark), item)
	}, float32(width), 400)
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
