package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var settingsCLITabs = []struct{ tool, label string }{
	{"git", "Git"}, {"codex", "Codex"}, {"meegle", "Meegle"}, {"lark", "Lark"}, {"deepseek", "DeepSeek"},
}

func settingsCLIToolFromPage(page string) string {
	switch page {
	case "cli-git":
		return "git"
	case "cli-codex":
		return "codex"
	case "cli-meegle":
		return "meegle"
	case "cli-lark":
		return "lark"
	case "cli-deepseek":
		return "deepseek"
	}
	return ""
}

func (s *app) currentSettingsCLITool() string {
	if tool := settingsCLIToolFromPage(s.settingsUnit.state.settingsPage); tool != "" {
		return tool
	}
	if tool := s.settingsUnit.state.settingsCLITool; desktopCLIJobSupported(tool) {
		return tool
	}
	return "git"
}

// CLI tabs share the parent settings page, but never its scroll or load marker.
func (s *app) settingsContentKey() string {
	key := s.settingsUnit.state.settingsPage
	if key == "cli-tools" {
		key += "/" + s.currentSettingsCLITool()
	}
	return key
}

func (s *app) renderSettingsCLITabs(p palette) {
	active := func() int {
		for i, item := range settingsCLITabs {
			if item.tool == s.currentSettingsCLITool() {
				return i
			}
		}
		return 0
	}
	selected := ui.NewSignal(active())
	if s.settingsUnit.state.view != nil {
		ui.Watch(func() int {
			s.observeSettingsView()
			return active()
		}, func(i, _ int) { selected.Set(i) })
	}
	tabs := ui.TabsBase(selected)
	tabs.List.Key("settings-cli-tabs").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(36), style.Wrap(true), style.Gap(4)).
		Label("命令行工具").OnChange(func() {
		if index := selected.Peek(); index >= 0 && index < len(settingsCLITabs) && !s.navigateSettingsPage("cli-"+settingsCLITabs[index].tool, "") {
			selected.Set(active())
		}
	}).Children(func() {
		for i, item := range settingsCLITabs {
			s.renderSettingsNativeTab(p, tabs.Tab(), i, item.label, selected)
		}
	})
}
