package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func TestServiceOptionalCreationValidationAndLayout(t *testing.T) {
	for _, width := range []int{960, 1440} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark-%t", width, dark), func(t *testing.T) {
				s, tester := taskCreationCompactFixture(t, width, dark, 1)
				form := s.taskUnit.state.taskCreation
				s.setTaskCreationServiceSelected("service", false)
				form.draft.TaskName = "只处理资料"
				form.draft.Branch = ""
				form.draft.MetadataHint = nil
				form.config.Services = nil
				tester.Publish()
				tester.Frame()
				if message, _ := s.taskCreationValidationFailure(); message != "" {
					t.Fatal(message)
				}
				if !tester.HasText("创建任务") || tester.HasText("检查并创建任务") || !tester.HasText("服务与模块") {
					t.Fatal("no-service flow still requires workspaces")
				}
				if !tester.HasText("任务分支") || tester.HasText("任务分支（可选预设）") {
					t.Fatal("task branch label still contains the optional-preset suffix")
				}
				for _, preset := range []string{"", "feature/preset", "feature/{num}"} {
					form.draft.Branch = preset
					if message, _ := s.taskCreationValidationFailure(); message != "" {
						t.Fatal(message)
					}
					payload, err := s.taskCreationPayload()
					if err != nil {
						t.Fatal(err)
					}
					want := preset
					if domain.ContainsUnresolvedBranchPlaceholder(preset) {
						want = ""
					}
					if payload["featureBranch"] != want {
						t.Fatalf("task payload did not preserve a usable branch preset: %+v", payload)
					}
				}
				form.services["removed"] = true
				if message, _ := s.taskCreationValidationFailure(); message == "" {
					t.Fatal("stale selected service silently ignored")
				}
				form.services = map[string]bool{}
				form.draft.Branch = ""
				tester.Publish()
				tester.Frame()
				captureTaskCreationLeft(t, tester, fmt.Sprintf("no-services-%d-dark-%t", width, dark))
			})
		}
	}
}

func configureTaskOpenTools(t *testing.T, s *app, ids []string) {
	t.Helper()
	config := domain.DefaultAppConfig()
	config.DefaultWorkspaceToolIDs = ids
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	s.settingsUnit.state.configJSON = string(raw)
}

func TestTaskOpenToolsMenuFollowsSettings(t *testing.T) {
	for _, ids := range [][]string{{"codex", "cursor"}, {"cursor"}, {"codex"}, {}} {
		s, b := taskMenuFixture(t)
		configureTaskOpenTools(t, s, ids)
		tester := taskNavigationTester(s, 340, 620)
		if err := tester.RightClick(s.taskUnit.state.tasks[1].title); err != nil {
			t.Fatal(err)
		}
		menu := tester.Menu()
		codexEnabled := containsString(ids, "codex")
		if slices.Contains(menu, "在 Codex 中打开") != codexEnabled || slices.Contains(menu, "在 Cursor 中打开") {
			t.Fatalf("menu ignored settings: %v %v", ids, menu)
		}
		if !codexEnabled && len(menu) > 0 && menu[0] == "-" {
			t.Fatal("empty tool group left a separator")
		}
		select {
		case got := <-b.calls:
			t.Fatalf("opening a menu dispatched %+v", got)
		default:
		}
	}
}

func TestTaskOpenCodexUsesContextTaskWithoutServices(t *testing.T) {
	for _, archived := range []bool{false, true} {
		s, b := taskMenuFixture(t)
		configureTaskOpenTools(t, s, []string{"codex", "cursor"})
		s.taskUnit.state.tasks[1].workspaces = nil
		if archived {
			s.taskUnit.state.tasks[1].archived = true
			s.page = "archive"
		}
		target := s.taskUnit.state.tasks[1]
		selected := s.taskUnit.state.selected
		tester := taskNavigationTester(s, 340, 620)
		navigationChooseTaskMenu(t, tester, target.title, "在 Codex 中打开")
		select {
		case got := <-b.calls:
			if got.Kind != "codex.run" || got.TaskID != target.id || got.Path != target.path || got.Payload[applicationTaskContextPayloadKey] == nil {
				t.Fatalf("wrong launch: %+v", got)
			}
		case <-time.After(time.Second):
			t.Fatal("Codex was not dispatched")
		}
		if s.taskUnit.state.selected != selected || !s.materialsUnit.state.documentDirty || s.materialsUnit.state.documentContent != "保留草稿" {
			t.Fatal("opening another task discarded the visible draft")
		}
	}
}

func TestTaskOpenToolsDisabledBusyAndChangedConfig(t *testing.T) {
	for _, mode := range []string{"disabled", "busy", "changed-config", "changed-home", "changed-task", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			s, b := taskMenuFixture(t)
			ids := []string{"codex"}
			if mode == "disabled" {
				ids = []string{"cursor"}
			}
			configureTaskOpenTools(t, s, ids)
			if mode == "busy" {
				s.busy = true
			}
			tester := taskNavigationTester(s, 340, 620)
			if err := tester.RightClick(s.taskUnit.state.tasks[1].title); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "changed-config":
				s.settingsUnit.state.configJSON = `{"defaultWorkspaceToolIds":[]}`
			case "changed-home":
				s.snapshot.Home += "-other"
			case "changed-task":
				s.taskUnit.state.tasks[1].createdAt += "-replacement"
			case "cancel":
				tester.Key(0, ui.KeyEscape)
			}
			if mode != "cancel" {
				_ = tester.ChooseMenuItem("在 Codex 中打开")
			}
			select {
			case got := <-b.calls:
				t.Fatalf("invalid menu dispatched %+v", got)
			case <-time.After(20 * time.Millisecond):
			}
		})
	}
}

func taskOpenToolsSettingsTester(s *app) *ui.Tester {
	s.page, s.settingsUnit.state.settingsPage = "settings", "task-creation"
	state := s.ensureSettingsExtensionRequests()
	state.workspaceToolsScope = s.settingsExtensionCurrentScope()
	state.workspaceTools = []taskCreationWorkspaceToolOption{
		{ID: "codex", DisplayName: "Codex", Available: true},
		{ID: "cursor", DisplayName: "Cursor", Available: true},
	}
	state.workspaceToolsLoaded = true
	s.settingsUnit.state.settingsLoaded = s.snapshot.Home + "\x00" + s.settingsUnit.state.settingsTab + "/" + s.settingsContentKey()
	return ui.NewTester(func() {
		s.mountSettingsView()
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.settingsWorkspaceTools(setTheme(false)) })
	}, 960, 760)
}

func TestTaskOpenToolsSettingsCard(t *testing.T) {
	s, backend := taskMenuFixture(t)
	configureTaskOpenTools(t, s, []string{"codex", "cursor"})
	tester := taskOpenToolsSettingsTester(s)
	state := s.ensureSettingsExtensionRequests()
	if !tester.HasText("任务打开工具") || !tester.HasText("启用 Codex") || tester.HasText("启用 Cursor") || tester.HasText("Cursor") {
		t.Fatalf("unexpected workspace tool settings: %v", tester.Texts())
	}
	parent, hasParent := tester.Find("创建后打开 Codex")
	trust, hasTrust := tester.AccessByRole(ui.RoleSwitch, "自动信任新任务文件夹")
	control, hasControl := tester.AccessByRole(ui.RoleSwitch, "自动发送首条消息")
	editor, hasEditor := tester.AccessByRole(ui.RoleTextField, "首条消息")
	if !hasParent || !hasControl || !control.Checked || control.Disabled || !hasEditor || !editor.Multiline || editor.Disabled ||
		editor.Value != domain.DefaultCodexFirstMessage || editor.Placeholder != "" || control.Bounds.Y <= parent.Y || editor.Bounds.Y <= control.Bounds.Y {
		t.Fatalf("expected auto-send and multiline editor below Codex: parent=%+v switch=%+v editor=%+v", parent, control, editor)
	}
	if !hasTrust || !trust.Checked || trust.Disabled || trust.Bounds.Y <= parent.Y || trust.Bounds.Y >= control.Bounds.Y {
		t.Fatalf("expected default-on trust switch between Codex and auto-send: %+v", trust)
	}
	configureTaskOpenTools(t, s, []string{})
	state.workspaceToolsScope = s.settingsExtensionCurrentScope()
	s.publishSettingsView()
	tester.Frame()
	control, hasControl = tester.AccessByRole(ui.RoleSwitch, "自动发送首条消息")
	editor, hasEditor = tester.AccessByRole(ui.RoleTextField, "首条消息")
	if !hasControl || !control.Checked || !control.Disabled || !hasEditor || !editor.Disabled {
		t.Fatalf("disabling Codex should preserve the saved switch and disable its inputs: switch=%+v editor=%+v", control, editor)
	}
	if _, hasTrust = tester.AccessByRole(ui.RoleSwitch, "自动信任新任务文件夹"); hasTrust {
		t.Fatal("trust switch is visible when automatic Codex opening is disabled")
	}
	configureTaskOpenTools(t, s, []string{"codex"})
	state.workspaceToolsScope = s.settingsExtensionCurrentScope()
	s.publishSettingsView()
	tester.Frame()
	if err := tester.Click("首条消息"); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Cmd, ui.KeyA)
	const customMessage = "阅读需求。\n整理待确认事项。"
	tester.Type(customMessage)
	s.flushSettingsAutosaves(true)
	select {
	case action := <-backend.calls:
		update, ok := action.Payload["update"].(application.ConfigFieldsUpdate)
		var message string
		err := json.Unmarshal(update.Fields["codexFirstMessage"], &message)
		if action.Kind != "config.fields.save" || !ok || len(update.Fields) != 1 || err != nil || message != customMessage {
			t.Fatalf("custom message did not autosave: %+v", action)
		}
	case <-time.After(time.Second):
		t.Fatal("message autosave did not dispatch")
	}
	if !reloadsSnapshot("task.tools-launch") {
		t.Fatal("manual launch results do not refresh")
	}
}

func TestTaskOpenToolsTrustTurnsOffWithAutoSendOff(t *testing.T) {
	s, backend := taskMenuFixture(t)
	s.settingsUnit.state.configJSON = `{"defaultWorkspaceToolIds":["codex"],"codexAutoSendFirstMessage":false}`
	tester := taskOpenToolsSettingsTester(s)
	trust, found := tester.AccessByRole(ui.RoleSwitch, "自动信任新任务文件夹")
	if !found || !trust.Checked || trust.Disabled {
		t.Fatalf("trust switch should default to on and remain available with auto-send off: %+v", trust)
	}
	tester.ClickAt(ui.Point{X: trust.Bounds.X + trust.Bounds.W/2, Y: trust.Bounds.Y + trust.Bounds.H/2})
	select {
	case action := <-backend.calls:
		update, ok := action.Payload["update"].(application.ConfigFieldsUpdate)
		if action.Kind != "config.fields.save" || !ok || len(update.Fields) != 1 || len(update.ObjectFields) != 0 || string(update.Fields["codexAutoTrustNewTaskFolder"]) != "false" {
			t.Fatalf("trust switch did not save only its own field: %+v", action)
		}
	case <-time.After(time.Second):
		t.Fatal("trust setting did not save")
	}
}

func TestWorktreeApprovalSettings(t *testing.T) {
	for _, term := range []string{"Worktree", "免授权", "每次确认"} {
		if !slices.ContainsFunc(settingsSearch(term), func(e settingsSearchEntry) bool {
			return e.page == "task-creation" && e.title == "AI 申请 Worktree"
		}) {
			t.Fatalf("cannot find worktree settings by %q", term)
		}
	}
	for _, tc := range []struct{ saved, choose, key, want string }{
		{`{"defaultWorkspaceToolIds":[]}`, "自动批准", "worktreeAutoApprove", "true"},
		{`{"worktreeAutoApprove":true}`, "每次确认", "worktreeAutoApprove", "false"},
		{`{"worktreeAutoApprove":true}`, "自动复用同名分支", "worktreeAutoReuse", "true"},
		{`{"worktreeAutoApprove":true,"worktreeAutoReuse":true}`, "自动复用同名分支", "worktreeAutoReuse", "false"},
	} {
		t.Run(tc.choose, func(t *testing.T) {
			s, backend := taskMenuFixture(t)
			s.page, s.settingsUnit.state.settingsPage = "settings", "task-creation"
			s.settingsUnit.state.configJSON = tc.saved
			tester := ui.NewTester(func() {
				s.mountSettingsView()
				ui.Column().Style(style.Width(style.Fill), style.Padding(12)).Children(func() {
					s.settingsTaskCreation(setTheme(false))
				})
			}, 520, 650)
			if !tester.HasText("AI 申请 Worktree") || !tester.HasText("每次确认") || !tester.HasText("自动批准") {
				t.Fatal("missing approval choices when Codex auto-open is disabled")
			}
			reuse, found := tester.AccessByRole(ui.RoleSwitch, "自动复用同名分支")
			if found != (tc.choose != "自动批准") || found && reuse.Checked != (tc.key == "worktreeAutoReuse" && tc.want == "false") {
				t.Fatalf("wrong availability or value of branch reuse: %+v", reuse)
			}
			captureDesktopTestFrame(t, tester, "approval-before-"+tc.key+"-"+tc.want)
			if tc.key == "worktreeAutoReuse" {
				tester.ClickAt(ui.Point{X: reuse.Bounds.X + reuse.Bounds.W/2, Y: reuse.Bounds.Y + reuse.Bounds.H/2})
			} else if err := tester.Click(tc.choose); err != nil {
				t.Fatal(err)
			}
			select {
			case action := <-backend.calls:
				update, ok := action.Payload["update"].(application.ConfigFieldsUpdate)
				if action.Kind != "config.fields.save" || !ok || len(update.Fields) != 1 || string(update.Fields[tc.key]) != tc.want {
					t.Fatalf("expected only worktree approval to change: %+v", action)
				}
			case <-time.After(time.Second):
				t.Fatal("approval setting did not save")
			}
		})
	}
}

func TestServiceOptionalDetailAndToolSettingsLayout(t *testing.T) {
	for _, width := range []int{960, 1440} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark-%t", width, dark), func(t *testing.T) {
				s, _ := taskMenuFixture(t)
				configureTaskOpenTools(t, s, []string{"codex", "cursor"})
				s.taskUnit.state.tasks[0].workspaces = nil
				detail := ui.NewTester(func() {
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.taskDetails(setTheme(dark)) })
				}, float32(width), 800)
				if !detail.HasText("暂未关联服务") || detail.HasText("查看分支信息") {
					t.Fatal("no-service details expose Git controls")
				}
				captureDesktopTestFrame(t, detail, fmt.Sprintf("no-service-detail-%d-dark-%t", width, dark))
				s.page, s.settingsUnit.state.settingsPage = "settings", "task-creation"
				state := s.ensureSettingsExtensionRequests()
				state.workspaceToolsScope = s.settingsExtensionCurrentScope()
				state.workspaceTools = []taskCreationWorkspaceToolOption{{ID: "codex", DisplayName: "Codex", Available: true}}
				state.workspaceToolsLoaded = true
				settings := ui.NewTester(func() {
					ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(20), style.Gap(16)).Children(func() { s.settingsTaskCreation(setTheme(dark)) })
				}, float32(width), 800)
				for _, name := range []string{"任务打开工具", "创建后打开 Codex", "自动信任新任务文件夹", "自动发送首条消息", "首条消息"} {
					bounds, found := settings.Find(name)
					if !found || bounds.X < 0 || bounds.X+bounds.W > float32(width) {
						t.Fatalf("settings control clipped: %s %+v", name, bounds)
					}
				}
				captureDesktopTestFrame(t, settings, fmt.Sprintf("task-tool-settings-%d-dark-%t", width, dark))
				s.page = "tasks"
				menu := ui.NewTester(func() {
					p := setTheme(dark)
					ui.Current().SetMenuPresentation(ui.PopoverMenus)
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.taskIndex(p) })
				}, float32(width), 800)
				if err := menu.RightClick(s.taskUnit.state.tasks[1].title); err != nil {
					t.Fatal(err)
				}
				menu.Frame()
				for _, name := range []string{"在 Codex 中打开", "删除任务"} {
					bounds, found := menu.Find(name)
					if !found || bounds.X < 0 || bounds.Y < 0 || bounds.X+bounds.W > float32(width) || bounds.Y+bounds.H > 800 {
						t.Fatalf("menu control clipped: %s %+v", name, bounds)
					}
				}
				captureDesktopTestFrame(t, menu, fmt.Sprintf("task-tools-menu-%d-dark-%t", width, dark))
				menu.Key(0, ui.KeyEscape)
			})
		}
	}
}

func TestTaskDetailHidesRetiredWorkspaceToolLaunch(t *testing.T) {
	s, _ := taskMenuFixture(t)
	s.tab = 0
	current := &s.taskUnit.state.tasks[s.taskUnit.state.selected]
	current.workspaceToolLaunches = []domain.WorkspaceToolLaunch{
		{ToolID: "cursor", Status: domain.WorkspaceToolFailed},
		{ToolID: "codex", Status: domain.WorkspaceToolFailed},
	}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.taskWorkspaceDetail(setTheme(false)) })
	}, 960, 760)
	if tester.HasText("工作区工具 · cursor") || !tester.HasText("工作区工具 · codex") {
		t.Fatalf("unexpected launch history: %v", tester.Texts())
	}
}

var _ application.Backend = (*taskMenuBackend)(nil)
