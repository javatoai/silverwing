package desktop

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func settingsSidebarTester(state *app, height int) *ui.Tester {
	return ui.NewTester(func() {
		p := setTheme(state.dark)
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() { state.renderSettingsSidebar(p) })
	}, 220, float32(height))
}

func TestSettingsSidebarSectionsAndVisualGroups(t *testing.T) {
	want := []struct {
		key, name string
		group     int
		pages     []string
	}{
		{"basic", "外观与导航", 0, []string{"basic", "tool-visibility"}},
		{"tasks", "任务与工作区", 0, []string{"task-paths", "task-creation", "supervision"}},
		{"task-interface", "任务界面", 0, []string{"task-area", "task-tabs"}},
		{"storage", "资料与说明", 0, []string{"paths", "project-instructions", "agents"}},
		{"git", "Git 与发布", 1, []string{"git", "tag"}},
		{"codex", "Skill 管理", 1, []string{"skill-local", "skill-sources"}},
		{"commands", "编辑器与 IDE", 1, []string{"dev-tools"}},
		{"cli-tools", "命令行与账号", 1, []string{"cli-tools"}},
		{"sw-install", "Silverwing CLI", 1, []string{"sw-install"}},
		{"connections", "Genbu设置", 1, []string{platformConnectionsPage}},
		{"proxy", "网络代理", 1, []string{"proxy"}},
		{"system", "数据与备份", 2, []string{"config-backup", "app-data"}},
		{"diagnostics", "日志与诊断", 2, []string{"logs"}},
		{"about", "关于", 2, []string{"about"}},
	}
	if len(settingsSections) != len(want) {
		t.Fatalf("categories=%d, want %d", len(settingsSections), len(want))
	}
	seen := map[string]bool{}
	for i, section := range settingsSections {
		expected := want[i]
		if section.key != expected.key || section.name != expected.name || section.group != expected.group {
			t.Fatalf("category %d = %s/%s (group %d), want %s/%s (group %d)",
				i, section.key, section.name, section.group, expected.key, expected.name, expected.group)
		}
		pages := make([]string, 0, len(section.pages))
		for _, page := range section.pages {
			if seen[page.key] {
				t.Fatalf("duplicate editable route %s", page.key)
			}
			seen[page.key] = true
			pages = append(pages, page.key)
		}
		if !slices.Equal(pages, expected.pages) {
			t.Fatalf("%s pages = %v, want %v", section.name, pages, expected.pages)
		}
	}
	if len(seen) != 23 {
		t.Fatalf("pages=%d", len(seen))
	}
	section, ok := settingsSectionForPage("skill-local")
	if !ok || section.name != "Skill 管理" || len(section.pages) != 2 ||
		section.pages[0] != (settingsPage{"skill-local", "本机 Skill"}) ||
		section.pages[1] != (settingsPage{"skill-sources", "Skill 来源与安装"}) {
		t.Fatalf("unexpected Skill settings pages: %v", section.pages)
	}
	for _, old := range []string{"basic", "tool-visibility", "paths", "materials-sync", "project-instructions", "config-backup", "dev-tools", "task-creation", "task-area", "git", "branch-naming", "tag", "agents", "skill-local", "skill-sources", "cli-meegle", "cli-genbu", "cli-dragon", platformConnectionsPage, "proxy", "diagnostics", "logs", "about", "updates", "app-data"} {
		if _, ok := settingsSectionForPage(old); !ok {
			t.Fatalf("lost existing route %s", old)
		}
	}
	if _, ok := settingsSectionForPage("instruction-templates"); ok {
		t.Fatal("retired task instruction templates still have a route")
	}

	s := &app{settingsUnit: settingsController{state: settingsState{settingsTab: "外观与导航", settingsPage: "basic"}}}
	view := settingsSidebarTester(s, 820)
	first, _ := view.Find(want[0].name)
	second, _ := view.Find(want[1].name)
	rowGap := second.Y - (first.Y + first.H)
	for i, section := range want[1:] {
		previous, _ := view.Find(want[i].name)
		current, _ := view.Find(section.name)
		gap := current.Y - (previous.Y + previous.H)
		wantDivider := section.group != want[i].group
		if gap < rowGap || (gap > rowGap) != wantDivider {
			t.Errorf("gap before %s = %v, normal gap = %v, divider = %t", section.name, gap, rowGap, wantDivider)
		}
	}
}

func TestSettingsSidebarPointerAndKeyboardNavigation(t *testing.T) {
	s := &app{settingsUnit: settingsController{state: settingsState{settingsTab: "外观与导航", settingsPage: "basic"}}}
	view := settingsSidebarTester(s, 820)
	for _, section := range settingsSections {
		if err := view.Click(section.name); err != nil {
			t.Fatal(err)
		}
		if s.settingsUnit.state.settingsTab != section.name || s.settingsUnit.state.settingsPage != section.pages[0].key {
			t.Fatal("wrong category target", section.name)
		}
	}
	s = &app{settingsUnit: settingsController{state: settingsState{settingsTab: "外观与导航", settingsPage: "basic"}}}
	view = settingsSidebarTester(s, 820)
	for _, section := range settingsSections {
		view.Key(0, ui.KeyTab)
		if !view.Focused(section.name) {
			t.Fatal("keyboard category unreachable", section.name)
		}
	}
	view.Key(0, ui.KeyEnter)
	if s.settingsUnit.state.settingsPage != "about" {
		t.Fatal("keyboard did not activate the focused category")
	}
	if !s.navigateSettingsPage("agents", "") {
		t.Fatal("navigate")
	}
	s.navigateSettingsPage("git", "")
	view.Frame()
	if err := view.Click("资料与说明"); err != nil {
		t.Fatal(err)
	}
	if s.settingsUnit.state.settingsPage != "agents" {
		t.Fatal("category did not remember its last subpage")
	}
}

func TestSettingsSidebarScrollsAtShortHeight(t *testing.T) {
	s := &app{settingsUnit: settingsController{state: settingsState{settingsTab: "外观与导航", settingsPage: "basic"}}}
	v := settingsSidebarTester(s, 190)
	if err := v.Click("关于"); err == nil {
		t.Fatal("last category is reachable before scrolling")
	}
	v.Scroll(ui.Point{X: 80, Y: 150}, 0, 900)
	if err := v.Click("关于"); err != nil {
		t.Fatal(err)
	}
	if s.settingsUnit.state.settingsPage != "about" {
		t.Fatal("last category unreachable")
	}
	v.Scroll(ui.Point{X: 80, Y: 150}, 0, -900)
	if err := v.Click("外观与导航"); err != nil {
		t.Fatal(err)
	}
	if s.settingsUnit.state.settingsPage != "basic" {
		t.Fatal("first category unreachable after scrolling back")
	}
}

func TestSettingsPreferenceAliasesAndRestore(t *testing.T) {
	for _, section := range settingsSections {
		if key := settingsPreferenceKey(section.name); key != section.key {
			t.Errorf("%s saved as %q, want %q", section.name, key, section.key)
		}
		if name := settingsPreferenceName(section.key); name != section.name {
			t.Errorf("%s restored as %q, want %q", section.key, name, section.name)
		}
	}
	for _, want := range []struct{ key, category, page string }{
		{"basic", "外观与导航", "basic"},
		{"developer-tools", "外观与导航", "basic"},
		{"tools", "外观与导航", "basic"},
		{"tasks", "任务与工作区", "task-paths"},
		{"branch-naming", "任务与工作区", "task-paths"},
		{"task-interface", "任务界面", "task-area"},
		{"storage", "资料与说明", "paths"},
		{"agents", "资料与说明", "paths"},
		{"instruction-templates", "资料与说明", "paths"},
		{"git", "Git 与发布", "git"},
		{"codex", "Skill 管理", "skill-local"},
		{"codex-plugins", "Skill 管理", "skill-local"},
		{"codex-mcp", "Skill 管理", "skill-local"},
		{"skill-sources", "Skill 管理", "skill-local"},
		{"commands", "编辑器与 IDE", "dev-tools"},
		{"development", "编辑器与 IDE", "dev-tools"},
		{"cli-tools", "命令行与账号", "cli-tools"},
		{"cli", "命令行与账号", "cli-tools"},
		{"lark", "命令行与账号", "cli-tools"},
		{"feishu", "命令行与账号", "cli-tools"},
		{"sw-install", "Silverwing CLI", "sw-install"},
		{"connections", "Genbu设置", platformConnectionsPage},
		{"genbu", "Genbu设置", platformConnectionsPage},
		{"network-proxy", "网络代理", "proxy"},
		{"proxy", "网络代理", "proxy"},
		{"system", "数据与备份", "config-backup"},
		{"app-data", "数据与备份", "config-backup"},
		{"diagnostics", "日志与诊断", "logs"},
		{"logs", "日志与诊断", "logs"},
		{"about", "关于", "about"},
		{"updates", "关于", "about"},
	} {
		t.Run(want.key, func(t *testing.T) {
			home := t.TempDir()
			store := NewDesktopPreferencesStore(filepath.Join(home, desktopPreferencesFile))
			if _, err := store.Update(func(p *DesktopPreferences) { p.SettingsSection = want.key }); err != nil {
				t.Fatal(err)
			}
			s := &app{desktopPreferences: &desktopPreferencesState{enabled: true}}
			s.restoreDesktopPreferences(home)
			if s.settingsUnit.state.settingsTab != want.category || s.settingsUnit.state.settingsPage != want.page {
				t.Fatalf("restore %q landed on %q/%q, want %q/%q",
					want.key, s.settingsUnit.state.settingsTab, s.settingsUnit.state.settingsPage, want.category, want.page)
			}
		})
	}
	for _, page := range []string{"codex-plugins", "codex-mcp"} {
		if got := settingsCanonicalPage(page); got != "skill-local" {
			t.Fatalf("legacy page %q redirects to %q", page, got)
		}
	}
}

func TestSettingsSearchAliasesAndTargetNavigation(t *testing.T) {
	for _, query := range []string{"Genbu设置", "平台连接", "平台链接"} {
		matches := settingsSearch(query)
		if len(matches) == 0 || matches[0].page != platformConnectionsPage {
			t.Fatalf("%s=%v", query, matches)
		}
	}
	for query, page := range map[string]string{"资料同步": "paths", "AGENTS": "agents", "Meego": "cli-meegle", "配置源码": "config-backup", "端口占用": "tool-visibility", "分支名": "task-creation", "本机 Skill": "skill-local", "Skill 来源": "skill-sources", "任务角色名": "paths", "任务资料子目录": "paths", "关于": "about", "日志与诊断": "logs", "诊断": "logs"} {
		matches := settingsSearch(query)
		if len(matches) == 0 || matches[0].page != page {
			t.Fatalf("%s=%v", query, matches)
		}
	}
	for _, query := range []string{"not-a-real-setting-58398", "任务说明模板", "Codex 插件", "MCP", "Marketplace", "关于与更新", "检查更新", "应用更新"} {
		if len(settingsSearch(query)) != 0 {
			t.Fatalf("unexpected search results for %q", query)
		}
	}
	s := newApp(nil, Options{Page: "settings", CapturePath: "settings-test"})
	s.loading = false
	s.snapshot.Home = t.TempDir()
	s.settingsUnit.state.configJSON = `{}`
	s.settingsUnit.state.settingsSearchQuery = "资料同步"
	v := ui.NewTester(func() { s.settingsScreen(setTheme(false)) }, 1080, 800)
	if _, ok := v.Find("资料与说明 · 资料 Git 自动同步"); ok {
		t.Fatal("removed settings-search results returned")
	}
	// Aliases remain available to internal links, without a visible search UI.
	s.openSettingsSearchResult(settingsSearch("资料同步")[0])
	if s.settingsUnit.state.settingsPage != "paths" || s.settingsUnit.state.settingsSearchQuery != "" {
		t.Fatal("search did not route")
	}

	v.Frame()
	if s.settingsUnit.state.settingsSearchPending {
		t.Fatal("search target not revealed")
	}
	if len(v.OpenedURLs()) != 0 {
		t.Fatal("navigation opened external URL")
	}
}

func TestSettingsCommandToolsAndExpandedProxy(t *testing.T) {
	s := newApp(nil, Options{Page: "settings", CapturePath: "settings-test"})
	s.loading = false
	s.settingsUnit.state.configJSON = `{}`
	s.navigateSettingsPage("cli-tools", "")
	s.settingsUnit.state.settingsCLIErrors = map[string]string{"codex": "synthetic-codex-error"}
	v := ui.NewTester(func() { s.settingsScreen(setTheme(false)) }, 1100, 1300)
	if !v.HasText("Git 状态") || v.HasText("Codex CLI 状态") || v.HasText("Meegle CLI 状态") || v.HasText("Genbu CLI 状态") || v.HasText("synthetic-codex-error") {
		t.Fatal("default Git tab leaked another command")
	}
	s.navigateSettingsPage("cli-codex", "")
	v.Frame()
	if !v.HasText("Codex CLI 状态") || v.HasText("Git 状态") || v.HasText("Meegle CLI 状态") || v.HasText("Genbu CLI 状态") {
		t.Fatal("selected Codex tab did not isolate its command")
	}
	errors := 0
	for _, text := range v.Texts() {
		if text == "synthetic-codex-error" {
			errors++
		}
	}
	if errors != 1 {
		t.Fatal("CLI failure leaked across tools", errors)
	}
	s.navigateSettingsPage("proxy", "")
	v.Frame()
	if _, ok := v.Find("代理密码"); !ok {
		t.Fatal("disabled auth fields hidden instead of expanded")
	}
}
