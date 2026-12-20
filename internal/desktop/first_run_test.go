package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func TestFirstRunApplicationNavigation(t *testing.T) {
	s := newApp(nil, Options{Page: "welcome", CapturePath: "isolated-first-run"})
	s.loading = false
	s.snapshot = application.Snapshot{Home: t.TempDir(), ProfileID: "setup-test", ConfigJSON: "{}"}
	s.settingsUnit.state.configJSON = s.snapshot.ConfigJSON
	view := ui.NewTester(s.view, 960, 760)
	defer s.stopDesktopFeatures()
	click := func(action string) {
		t.Helper()
		navigationClick(t, view, action)
		view.Frame()
	}
	click("跳过引导")
	if s.page != "tasks" || s.snapshotTaskRoot() != "" {
		t.Fatal("skip must leave an empty profile unchanged")
	}
	s.showFirstRun()
	s.settingsUnit.state.firstRunCLI = &firstRunCLIState{home: s.snapshot.Home, path: "C:/test/.local/bin/sw.exe"}
	s.refreshDesktop()
	view.Frame()
	for _, step := range []struct{ action, page, section string }{
		{"选择任务根目录", "settings", "task-paths"},
		{"打开 Git 设置", "settings", "cli-tools"},
		{"前往服务页添加本地仓库", "services", ""},
		{"管理 CLI", "settings", "sw-install"},
	} {
		click(step.action)
		if s.page != step.page || !view.HasText("返回安装引导") || view.HasText("欢迎使用 Silverwing") ||
			step.section != "" && s.settingsUnit.state.settingsPage != step.section {
			t.Fatalf("step %s routed to %s/%s: %v", step.action, s.page, s.settingsUnit.state.settingsPage, view.Texts())
		}
		switch step.section {
		case "task-paths":
			s.snapshot.ConfigJSON = `{"taskRoot":"D:/test/tasks"}`
			s.settingsUnit.state.configJSON = s.snapshot.ConfigJSON
		case "cli-tools":
			if s.currentSettingsCLITool() != "git" {
				t.Fatal("opened the wrong CLI tab")
			}
			s.settingsUnit.state.settingsCLIStatus = map[string]map[string]any{"git": {"installed": true, "version": "git version 2.47.0"}}
		case "sw-install":
			if !view.HasText("管理 sw 命令行和 silverwing-tag Skill") {
				t.Fatal("CLI settings have no return guidance", view.Texts())
			}
		default:
			s.snapshot.Repositories = []application.Repository{{ID: "repo", Name: "repo"}}
		}
		click("返回安装引导")
		if s.page != firstRunPage || s.firstRunStep != "" || !view.HasText("欢迎使用 Silverwing") || view.HasText("返回安装引导") {
			t.Fatalf("return from %s failed: %v", step.action, view.Texts())
		}
	}
	for _, value := range []string{"D:/test/tasks", "git version 2.47.0", "已连接 1 个本地仓库"} {
		if !view.HasText(value) {
			t.Fatalf("stale status %s after return: %v", value, view.Texts())
		}
	}
	click("开始使用")
	if s.page != "tasks" || view.HasText("返回安装引导") || view.HasText("欢迎使用 Silverwing") {
		t.Fatalf("finish left the guide open: %v", view.Texts())
	}
	s.navigateFromSidebar("settings")
	if !s.navigateSettingsPage("about", "") {
		t.Fatal("about navigation failed")
	}
	view.Frame()
	click("安装引导")
	click("更改任务根目录")
	if !s.navigateSettingsPage("cli-git", "") {
		t.Fatal("cannot switch settings while the guide is open")
	}
	view.Frame()
	if !view.HasText("确认 Git 命令可用") || view.HasText("选择存放任务和工作区的目录") {
		t.Fatal("guide did not follow the current settings page", view.Texts())
	}
	click("结束引导")
	if s.page != "settings" || view.HasText("返回安装引导") {
		t.Fatal("ending setup must leave the current form open")
	}
	s.showFirstRun()
	view.Frame()
	if view.HasText("跳过引导") {
		t.Fatal("skip should be replaced by start once the task directory is set")
	}
	click("开始使用")
	if s.page != "tasks" || s.snapshotTaskRoot() != "D:/test/tasks" {
		t.Fatal("start changed configuration")
	}
}
