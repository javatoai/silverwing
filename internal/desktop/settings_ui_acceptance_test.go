package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSettingsSystemScreensIsolatedLayout(test *testing.T) {
	for _, size := range [][2]int{{960, 760}, {1440, 940}} {
		for _, dark := range []bool{false, true} {
			test.Run(fmt.Sprintf("%dx%d-dark-%t", size[0], size[1], dark), func(test *testing.T) {
				root := test.TempDir()
				state := newApp(nil, Options{Page: "settings", Dark: dark, CapturePath: "isolated-settings-ui"})
				state.loading = false
				state.snapshot.Home = filepath.Join(root, "SilverWing 应用数据")
				tester := settingsShellTester(state, size[0], size[1])
				assertSettingsHideAutosaveStatus(test, tester)
				for _, name := range []string{"外观与导航", "任务界面", "编辑器与 IDE", "命令行与账号", "Silverwing CLI", "Genbu设置", "网络代理", "数据与备份", "日志与诊断", "关于"} {
					assertSettingsVisibleBounds(test, tester, name, size[0], size[1])
				}
				if err := tester.Click("关于"); err != nil {
					test.Fatal(err)
				}
				if state.settingsUnit.state.settingsPage != "about" || !tester.HasText("SilverWing") {
					test.Fatal("about category did not open its product information")
				}
				assertSettingsVisibleBounds(test, tester, "打开仓库", size[0], size[1])
				assertSettingsVisibleBounds(test, tester, "版本发布", size[0], size[1])
				for _, retired := range []string{"关于与更新", "获取新版", "自动检查更新", "每日检查时间", "检查更新", "打开更新页面"} {
					if _, found := tester.Find(retired); found {
						test.Errorf("removed update control %q still renders", retired)
					}
				}
				if tester.HasText(state.snapshot.Home) {
					test.Fatal("application data path still appears on the about page")
				}
				if err := tester.Click("数据与备份"); err != nil {
					test.Fatal(err)
				}
				if state.settingsUnit.state.settingsPage != "config-backup" {
					test.Fatal("backup category did not open its default page")
				}
				assertSettingsHideAutosaveStatus(test, tester)
				for _, name := range []string{"配置与备份", "数据目录"} {
					assertSettingsVisibleBounds(test, tester, name, size[0], size[1])
				}
				if err := tester.Click("数据目录"); err != nil {
					test.Fatal(err)
				}
				if state.settingsUnit.state.settingsPage != "app-data" || !tester.HasText(state.snapshot.Home) {
					test.Fatal("application data tab did not show the current Home")
				}
				assertSettingsVisibleBounds(test, tester, "打开目录", size[0], size[1])
				assertSettingsVisibleBounds(test, tester, "复制路径", size[0], size[1])
				assertSettingsSystemCardAlignment(test, tester, "配置与备份", size[0])
				captureDesktopTestFrame(test, tester, fmt.Sprintf("settings-backup-app-data-%dx%d-dark-%t", size[0], size[1], dark))
				if err := tester.Click("复制路径"); err != nil {
					test.Fatal(err)
				}
				if tester.Clipboard() != state.snapshot.Home {
					test.Fatalf("data tab copied %q, want %q", tester.Clipboard(), state.snapshot.Home)
				}
				if err := tester.Click("关于"); err != nil {
					test.Fatal(err)
				}
				if state.settingsUnit.state.settingsPage != "about" || !tester.HasText("SilverWing") || tester.HasText(state.snapshot.Home) {
					test.Fatal("about category was not restored after viewing the application data page")
				}
				if err := tester.Click("数据与备份"); err != nil {
					test.Fatal(err)
				}
				if state.settingsUnit.state.settingsPage != "app-data" || !tester.HasText(state.snapshot.Home) {
					test.Fatal("application data tab was not restored after viewing the about page")
				}
				if len(tester.OpenedURLs()) != 0 {
					test.Fatal("layout verification opened an external URL")
				}
				files, err := os.ReadDir(root)
				if err != nil || len(files) != 0 {
					test.Fatalf("rendering system settings wrote to the synthetic Home: %v, %v", files, err)
				}
			})
		}
	}
}

func TestSettingsStandaloneCategories(t *testing.T) {
	pages := []struct{ category, page, content, firstHeading string }{
		{"编辑器与 IDE", "dev-tools", "全局默认开发工具", "开发工具说明"},
		{"命令行与账号", "cli-tools", "Git 状态", ""},
		{"Silverwing CLI", "sw-install", "sw 命令行", "sw 命令行"},
		{"Genbu设置", platformConnectionsPage, "共用平台账号", "共用平台账号"},
		{"网络代理", "proxy", "代理密码", "网络代理说明"},
		{"日志与诊断", "logs", "打开日志目录", "刷新日志"},
		{"关于", "about", "版本发布", "SilverWing 产品信息"},
	}
	for _, size := range [][2]int{{960, 760}, {1440, 940}} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dx%d-dark-%t", size[0], size[1], dark), func(t *testing.T) {
				state := newApp(nil, Options{Page: "settings", Dark: dark, CapturePath: "isolated-settings-ui"})
				state.loading = false
				state.snapshot.Home = t.TempDir()
				state.settingsUnit.state.configJSON = `{}`
				tester := settingsShellTester(state, size[0], size[1])
				assertSettingsHideAutosaveStatus(t, tester)
				firstSidebarButton, _ := tester.Find("外观与导航")
				for _, want := range pages {
					if err := tester.Click(want.category); err != nil {
						t.Fatal(err)
					}
					settings := &state.settingsUnit.state
					if settings.settingsTab != want.category || settings.settingsPage != want.page {
						t.Fatalf("clicking %q opened %q/%q, want %q/%q", want.category, settings.settingsTab, settings.settingsPage, want.category, want.page)
					}
					assertSettingsVisibleBounds(t, tester, want.content, size[0], size[1])
					assertSettingsHideAutosaveStatus(t, tester)
					if want.firstHeading != "" {
						heading, found := tester.Find(want.firstHeading)
						if !found || heading.Y > firstSidebarButton.Y+16 {
							t.Errorf("%q starts below the sidebar: heading=%+v sidebar=%+v", want.category, heading, firstSidebarButton)
						}
					}
					categoryControls := 0
					for _, node := range tester.AccessAll() {
						if node.Name == want.category && (node.Role == ui.RoleButton || node.Role == ui.RoleTab) {
							categoryControls++
						}
					}
					if categoryControls != 1 {
						t.Errorf("%q has %d navigation controls, want 1", want.category, categoryControls)
					}
					if want.page == "cli-tools" {
						for _, tool := range []string{"Git", "Codex", "Meegle", "Lark"} {
							if _, ok := tester.AccessByRole(ui.RoleTab, tool); !ok {
								t.Errorf("CLI settings is missing %q tab", tool)
							}
						}
						if err := tester.Click("Codex"); err != nil {
							t.Fatal(err)
						}
						assertSettingsVisibleBounds(t, tester, "Codex CLI 状态", size[0], size[1])
					}
					captureDesktopTestFrame(t, tester, fmt.Sprintf("settings-%s-%dx%d-dark-%t", want.page, size[0], size[1], dark))
				}
			})
		}
	}
}

func TestSettingsAutosaveFailureUsesNotification(t *testing.T) {
	state := newApp(nil, Options{Page: "settings", CapturePath: "isolated-settings-ui"})
	state.loading = false
	state.snapshot.Home = t.TempDir()
	const reason = "模拟设置写入失败"
	save := func(string) { state.lastError = reason }
	state.observeSettingsAutosave("test-setting", "original", save)
	state.observeSettingsAutosave("test-setting", "edited", save)
	tester := ui.NewTester(state.view, 1080, 800)
	assertSettingsHideAutosaveStatus(t, tester)

	state.flushSettingsAutosaves(true)
	tester.Frame()
	assertSettingsHideAutosaveStatus(t, tester)
	notification := "设置未能自动保存：" + reason + "；当前输入已保留。"
	message, found := tester.Find(notification)
	if !found || message.Y < 400 {
		t.Fatalf("autosave failure notification is missing from the bottom of the screen: %+v", message)
	}
	assertSettingsVisibleBounds(t, tester, "重试", 1080, 800)
}

func assertSettingsHideAutosaveStatus(t *testing.T, tester *ui.Tester) {
	t.Helper()
	for _, text := range []string{"更改后自动保存", "正在保存…", "等待保存…", "已保存", "保存失败，输入已保留"} {
		if _, found := tester.Find(text); found {
			t.Errorf("settings still shows the autosave header status %q", text)
		}
	}
}

func settingsShellTester(state *app, width, height int) *ui.Tester {
	return ui.NewTester(func() {
		p := setTheme(state.dark)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.Background(p.bg)).Children(func() {
			state.sidebar(p, width < 1180)
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() { state.settingsScreen(p) })
		})
	}, float32(width), float32(height))
}

func assertSettingsSystemCardAlignment(test *testing.T, tester *ui.Tester, firstTab string, width int) {
	test.Helper()
	card, cardFound := tester.Find("系统设置卡片")
	tab, tabFound := tester.Find(firstTab)
	if !cardFound || !tabFound || card.X != tab.X || card.X+card.W != float32(width)-24 {
		test.Fatalf("system card does not fill the content area: card=%+v firstTab=%+v viewport=%d", card, tab, width)
	}
}

func assertSettingsVisibleBounds(test *testing.T, tester *ui.Tester, name string, width, height int) {
	test.Helper()
	bounds, found := tester.Find(name)
	if !found || bounds.W <= 0 || bounds.H <= 0 || bounds.X < 0 || bounds.Y < 0 || bounds.X+bounds.W > float32(width) || bounds.Y+bounds.H > float32(height) {
		test.Fatalf("%q is not visible within %dx%d: %+v", name, width, height, bounds)
	}
}
