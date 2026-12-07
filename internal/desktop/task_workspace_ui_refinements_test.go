package desktop

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

func TestTaskDetailsOmitMoreMenu(t *testing.T) {
	for _, test := range []struct {
		width, offset int
		dark          bool
	}{{1100, 12, false}, {1100, 12, true}, {360, 4, false}, {360, 4, true}, {1000, 750, false}} {
		t.Run(fmt.Sprintf("width-%d-offset-%d-dark-%t", test.width, test.offset, test.dark), func(t *testing.T) {
			s := &app{
				taskUnit:     taskController{state: taskState{tasks: []task{{id: "synthetic-task", title: "合成任务", path: filepath.Join(t.TempDir(), "task")}}}},
				settingsUnit: settingsController{state: settingsState{configJSON: "{}"}},
				inputs:       map[string]*string{},
			}
			tester := ui.NewTester(func() {
				p := setTheme(test.dark)
				ui.Current().SetMenuPresentation(ui.PopoverMenus)
				ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					ui.Box().Style(style.Width(float32(test.offset)), style.NoShrink(true))
					ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() { s.taskDetails(p) })
				})
			}, float32(test.width), 780)
			for _, removed := range []string{"任务更多操作", "在 Codex 中打开", "Codex 配置", "Codex 会话关联", "归档任务", "恢复任务", "恢复归档", "删除任务"} {
				if tester.HasText(removed) {
					t.Fatalf("task detail toolbar still contains %q", removed)
				}
			}
		})
	}
}

func TestTaskMoreLeavesOtherMenusAlignedRight(t *testing.T) {
	s := &app{}
	tester := ui.NewTester(func() {
		ui.Current().SetMenuPresentation(ui.PopoverMenus)
		p := setTheme(false)
		ui.Row().Style(style.Padding(40, 400)).Children(func() {
			s.overflowMenu(p, "other", "其它更多操作", false, func(m *overflowMenuBuilder) {
				m.Item("item", "普通菜单项").OnChoose(func() {})
			})
		})
	}, 1000, 600)
	trigger, _ := tester.Find("其它更多操作")
	if err := tester.Click("其它更多操作"); err != nil {
		t.Fatal(err)
	}
	entry, ok := tester.AccessByRole(ui.RoleMenuItem, "普通菜单项")
	item := entry.Bounds
	if !ok || math.Abs(float64(item.X+item.W-trigger.X-trigger.W+6)) > 1 {
		t.Fatalf("default end-aligned menu was reversed: trigger=%+v item=%+v", trigger, item)
	}
}

func appendServiceToggleFixture(t *testing.T, width int, dark bool, backends ...application.Backend) (*app, *ui.Tester) {
	t.Helper()
	root := t.TempDir()
	config := domain.DefaultAppConfig()
	for _, id := range []string{"existing", "alpha", "beta"} {
		service := domain.GroupServiceConfig{ID: id, RepositoryID: "repo-" + id, DisplayName: map[string]string{"existing": "已有服务", "alpha": "合成服务甲", "beta": "合成服务乙"}[id], Enabled: true, DevelopmentTool: domain.DevelopmentToolIntelliJIdea, MasterBranch: "origin/main", Bootstrap: domain.BootstrapConfig{Commands: []domain.BootstrapCommand{}, CopyRules: []domain.BootstrapCopyRule{}}, Modules: []domain.ServiceModuleConfig{{ID: "api", Name: "API", Strategy: domain.WorkspaceStandardWorktree, TagMode: domain.TagBuildMergeToTargetBranch, CustomCommands: []domain.WorkspaceCommandConfig{}}}}
		if len(config.Groups) == 0 {
		}
		config.Services = append(config.Services, service)
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	s := &app{
		taskUnit:     taskController{state: taskState{tasks: []task{{id: "task", title: "合成任务", path: filepath.Join(root, "task"), branch: "feature/synthetic", updated: "fixed-version", serviceIDs: []string{"existing"}}}}},
		settingsUnit: settingsController{state: settingsState{configJSON: string(raw)}},
		inputs:       map[string]*string{},
	}
	s.snapshot.ConfigJSON, s.snapshot.Home = string(raw), filepath.Join(root, "home")
	if len(backends) > 0 {
		s.backend = backends[0]
	}
	s.openTaskAppendServices(s.taskUnit.currentTask())
	state := s.workspaceUnit.state.workspaceAppend
	if state == nil {
		t.Fatal(s.lastError)
	}
	for _, id := range []string{"alpha", "beta"} {
		s.toggleTaskAppendService(id)
		for _, draft := range state.moduleData[id] {
			picker := &draft.repositoryPicker
			prepareTaskRepositoryPickerIdentity(picker, "repo-"+id, "")
			picker.ensureMaps()
			picker.remotes, picker.remotesLoaded = []string{"origin"}, true
			picker.branches["origin"] = []string{"origin/main"}
			picker.branchesLoaded["origin"], picker.branchesLoadedAt["origin"] = true, time.Now()
		}
		s.toggleTaskAppendService(id)
	}
	t.Cleanup(func() { cancelTaskAppendRepositoryChoices(state) })
	tester := ui.NewTester(func() {
		p := setTheme(dark)
		desktopLayer(s.desktopState(), func() *taskAppendUIState {
			return s.workspaceUnit.state.workspaceAppend
		}, func() { s.renderTaskAppendDialog(p) })
	}, float32(width), 800)
	return s, tester
}

func TestTaskAppendServiceRowTogglesOnce(t *testing.T) {
	for _, width := range []int{960, 1440} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark-%t", width, dark), func(t *testing.T) {
				s, tester := appendServiceToggleFixture(t, width, dark)
				before := append([]task(nil), s.taskUnit.state.tasks...)
				state := s.workspaceUnit.state.workspaceAppend
				if _, exists := tester.Find("已有服务"); exists {
					t.Fatal("existing task service appeared in add-only candidates")
				}
				row, found := tester.AccessByRole(ui.RoleButton, "选择或取消服务：合成服务甲")
				include, includeFound := tester.AccessByRole(ui.RoleCheckBox, "选择服务：合成服务甲")
				if !found || !includeFound {
					t.Fatal("synthetic service row missing")
				}
				// The row's text, checkbox and blank space each toggle once.
				if err := tester.Click("合成服务甲"); err != nil {
					t.Fatal(err)
				}
				if !state.selectedServices["alpha"] || state.activeServiceID != "alpha" {
					t.Fatal("text click did not select exactly once")
				}
				draft := state.moduleData["alpha"]["api"]
				draft.TargetBranch, draft.LastTargetBranch, draft.TargetEdited = "feature/manual-alpha", "feature/manual-alpha", true
				include, _ = tester.AccessByRole(ui.RoleCheckBox, "选择服务：合成服务甲")
				tester.ClickAt(include.Bounds.Center())
				if state.selectedServices["alpha"] || state.activeServiceID != "" || !tester.HasText("选择要配置的服务") {
					t.Fatalf("icon click did not deselect exactly once and empty the config pane: selected=%t active=%q empty=%t bounds=%+v",
						state.selectedServices["alpha"], state.activeServiceID, tester.HasText("选择要配置的服务"), include.Bounds)
				}
				row, _ = tester.AccessByRole(ui.RoleButton, "选择或取消服务：合成服务甲")
				tester.ClickAt(ui.Point{X: row.Bounds.X + row.Bounds.W - 8, Y: row.Bounds.Y + row.Bounds.H - 6})
				if !state.selectedServices["alpha"] || state.moduleData["alpha"]["api"] != draft || draft.TargetBranch != "feature/manual-alpha" {
					t.Fatal("blank-space click did not reselect once with the retained draft")
				}
				tester.Key(0, ui.KeyEnter)
				if state.selectedServices["alpha"] {
					t.Fatal("Enter did not use the same toggle")
				}
				tester.Key(0, ui.KeySpace)
				if !state.selectedServices["alpha"] {
					t.Fatal("Space did not use the same toggle")
				}
				if err := tester.Click("合成服务乙"); err != nil {
					t.Fatal(err)
				}
				if !state.selectedServices["beta"] || state.activeServiceID != "beta" {
					t.Fatal("another row did not select and activate")
				}
				captureTaskWorkspaceEvidence(t, tester, fmt.Sprintf("append-selected-%d-dark-%t", width, dark))
				if err := tester.Click("合成服务乙"); err != nil {
					t.Fatal(err)
				}
				payload, _, err := s.taskAppendRequest()
				if err != nil {
					t.Fatal(err)
				}
				selections := payload["serviceSelections"].([]workspace.TaskServiceSelection)
				if state.selectedServices["beta"] || state.activeServiceID != "alpha" || !reflect.DeepEqual(payload["serviceIds"], []string{"alpha"}) || len(selections) != 1 || selections[0].ServiceID != "alpha" || selections[0].Modules[0].TargetBranch != "feature/manual-alpha" {
					t.Fatal("deselected service leaked into payload or remaining draft/focus was lost")
				}
				if err := tester.Click("合成服务甲"); err != nil {
					t.Fatal(err)
				}
				if len(state.selectedServices) != 0 || state.activeServiceID != "" || !tester.HasText("选择要配置的服务") {
					t.Fatal("all deselected did not leave the normal empty pane")
				}
				button, found := tester.AccessByRole(ui.RoleButton, "检查并添加")
				if !found || !button.Disabled {
					t.Fatal("empty-selection footer must be disabled")
				}
				tester.ClickAt(button.Bounds.Center())
				if state.pending || state.inlineError != "" {
					t.Fatal("empty-selection footer must be disabled, not dispatch a preview")
				}
				if _, _, err := s.taskAppendRequest(); err == nil || !reflect.DeepEqual(before, s.taskUnit.state.tasks) {
					t.Fatal("empty selection produced a payload or changed real task services")
				}
				captureTaskWorkspaceEvidence(t, tester, fmt.Sprintf("append-empty-%d-dark-%t", width, dark))
			})
		}
	}
}

func TestTaskAppendServiceRowSearchAndBusy(t *testing.T) {
	s, tester := appendServiceToggleFixture(t, 960, false)
	state := s.workspaceUnit.state.workspaceAppend
	if err := tester.Click("合成服务甲"); err != nil {
		t.Fatal(err)
	}
	var search ui.AccessInfo
	found := false
	for _, field := range tester.AccessAll() {
		if field.Role == ui.RoleTextField && field.Placeholder == "搜索名称、仓库路径或 ID" {
			search, found = field, true
			break
		}
	}
	if !found {
		t.Fatal("missing service search field")
	}
	tester.ClickAt(search.Bounds.Center())
	tester.Type("合成服务乙")
	_, alphaVisible := tester.AccessByRole(ui.RoleButton, "选择或取消服务：合成服务甲")
	if !state.selectedServices["alpha"] || alphaVisible {
		t.Fatalf("filtering did not hide the selected row while keeping its selection: query=%q selected=%t visible=%t",
			state.serviceQuery, state.selectedServices["alpha"], alphaVisible)
	}
	if err := tester.Click("合成服务乙"); err != nil {
		t.Fatal(err)
	}
	s.busy = true
	s.refreshDesktop()
	tester.Frame()
	row, found := tester.AccessByRole(ui.RoleButton, "选择或取消服务：合成服务乙")
	if !found || !row.Disabled {
		t.Fatal("busy service row is not disabled")
	}
	tester.ClickAt(row.Bounds.Center())
	if !state.selectedServices["alpha"] || !state.selectedServices["beta"] {
		t.Fatal("busy row accepted mouse input")
	}
	s.busy = false
	state.pending = true
	s.refreshDesktop()
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	if !state.selectedServices["beta"] {
		t.Fatal("pending row accepted keyboard input")
	}
	state.pending = false
	s.refreshDesktop()
	tester.Frame()
	tester.ClickAt(search.Bounds.Center())
	tester.Key(ui.Ctrl, ui.KeyA)
	tester.Key(0, ui.KeyBackspace)
	if err := tester.Click("合成服务乙"); err != nil {
		t.Fatal(err)
	}
	if state.activeServiceID != "alpha" || !state.selectedServices["alpha"] {
		t.Fatal("clearing search/deselecting did not restore the other selected draft")
	}
}
