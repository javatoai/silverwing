package desktop

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type settingsSection struct {
	key   string
	name  string
	group int
	pages []settingsPage
}

type settingsPage struct{ key, label string }

const (
	appearanceSettingsSection  = "外观与导航"
	skillSettingsSection       = "Skill 管理"
	ideSettingsSection         = "编辑器与 IDE"
	cliSettingsSection         = "命令行与账号"
	platformSettingsSection    = "Genbu设置"
	proxySettingsSection       = "网络代理"
	diagnosticsSettingsSection = "日志与诊断"
	aboutSettingsSection       = "关于"
)

var settingsSections = []settingsSection{
	{"basic", appearanceSettingsSection, 0, []settingsPage{{"basic", "外观"}, {"tool-visibility", "导航与快捷工具"}}},
	{"tasks", "任务与工作区", 0, []settingsPage{{"task-paths", "任务目录"}, {"task-creation", "创建与命名"}, {"supervision", "独立监督"}}},
	{"task-interface", "任务界面", 0, []settingsPage{{"task-area", "任务工具栏"}, {"task-tabs", "任务页签"}}},
	{"storage", "资料与说明", 0, []settingsPage{{"paths", "任务资料"}, {"project-instructions", "项目资料"}, {"agents", "全局说明"}}},
	{"git", "Git 与发布", 1, []settingsPage{{"git", "Git 环境与写保护"}, {"tag", "Tag 与构建"}}},
	{"codex", skillSettingsSection, 1, []settingsPage{{"skill-local", "本机 Skill"}, {"skill-sources", "Skill 来源与安装"}}},
	{"commands", ideSettingsSection, 1, []settingsPage{{"dev-tools", ideSettingsSection}}},
	{"cli-tools", cliSettingsSection, 1, []settingsPage{{"cli-tools", cliSettingsSection}}},
	{"sw-install", "Silverwing CLI", 1, []settingsPage{{"sw-install", "Silverwing CLI"}}},
	{"connections", platformSettingsSection, 1, []settingsPage{{platformConnectionsPage, platformSettingsSection}}},
	{"proxy", proxySettingsSection, 1, []settingsPage{{"proxy", proxySettingsSection}}},
	{"system", "数据与备份", 2, []settingsPage{{"config-backup", "配置与备份"}, {"app-data", "数据目录"}}},
	{"diagnostics", diagnosticsSettingsSection, 2, []settingsPage{{"logs", diagnosticsSettingsSection}}},
	{"about", aboutSettingsSection, 2, []settingsPage{{"about", aboutSettingsSection}}},
}

func settingsCanonicalPage(key string) string {
	switch key {
	case "codex-plugins", "codex-mcp":
		return "skill-local"
	case "cli-meegle", "cli-lark", "cli-codex", "cli-git", "cli-deepseek":
		return "cli-tools"
	case "cli-genbu", "cli-dragon":
		return platformConnectionsPage
	case "branch-naming":
		return "task-creation"
	case "materials-sync":
		return "paths"
	case "diagnostics":
		return "logs"
	case "updates":
		return "about"
	}
	return key
}

func settingsSectionForPage(key string) (settingsSection, bool) {
	key = settingsCanonicalPage(key)
	for _, section := range settingsSections {
		for _, page := range section.pages {
			if page.key == key {
				return section, true
			}
		}
	}
	return settingsSection{}, false
}

func (s *app) currentSettingsSection() settingsSection {
	state := &s.settingsUnit.state
	if section, ok := settingsSectionForPage(state.settingsPage); ok {
		old := state.settingsPage
		state.settingsTab, state.settingsPage = section.name, settingsCanonicalPage(old)
		if old != state.settingsPage {
			state.settingsLoaded = ""
			if tool := settingsCLIToolFromPage(old); tool != "" {
				state.settingsCLITool = tool
				state.settingsSearchTarget, state.settingsSearchPending = settingsCLITitle(tool)+" 状态", true
			} else if target := legacyPlatformSettingsTarget(old); target != "" {
				state.settingsSearchTarget, state.settingsSearchPending = target, true
			}
		}
		return section
	}
	for _, section := range settingsSections {
		if section.name == state.settingsTab {
			state.settingsPage = section.pages[0].key
			return section
		}
	}
	state.settingsTab, state.settingsPage = settingsSections[0].name, settingsSections[0].pages[0].key
	return settingsSections[0]
}

func (s *app) navigateSettingsPage(key, target string) bool {
	defer func() {
		if s.shell == nil {
			s.publishSettingsView()
		} else {
			s.refreshDesktop()
		}
	}()
	cliTool := settingsCLIToolFromPage(key)
	if platformTarget := legacyPlatformSettingsTarget(key); platformTarget != "" {
		target = platformTarget
	}
	key = settingsCanonicalPage(key)
	section, ok := settingsSectionForPage(key)
	if !ok || !s.leaveSettingsInstructionEditor() {
		return false
	}
	state := &s.settingsUnit.state
	if draft := s.inputs["setting:taskRootTarget"]; s.snapshot.ProfileID == "" && state.settingsPage == "task-paths" && key != "task-paths" && draft != nil {
		target := strings.TrimSpace(*draft)
		if target != "" && workspaceHealthPathKey(target) != workspaceHealthPathKey(s.configString("taskRoot")) {
			// Keep the confirmation's owner page stable until the user chooses.
			s.requestTaskRootChange(target)
			return false
		}
	}
	if state.settingsPage == platformConnectionsPage && key != platformConnectionsPage && state.platformConnections != nil {
		state.platformConnections.leavePlatformAccountPage()
	}
	if state.settingsLastPages == nil {
		state.settingsLastPages = make(map[string]string)
	}
	if previous, valid := settingsSectionForPage(state.settingsPage); valid {
		state.settingsLastPages[previous.key] = settingsCanonicalPage(state.settingsPage)
	}
	if key != state.settingsPage || cliTool != "" && cliTool != s.currentSettingsCLITool() {
		state.settingsLoaded, state.settingsOutput = "", ""
	}
	if cliTool != "" {
		state.settingsCLITool = cliTool
	}
	state.settingsTab, state.settingsPage = section.name, key
	state.settingsLastPages[section.key] = key
	state.settingsSearchTarget, state.settingsSearchPending = target, target != ""
	state.settingsSearchEpoch++
	s.observeMeegleProjectPicker()
	return true
}

func (s *app) settingsScreen(p palette) {
	view := s.mountSettingsView()
	ui.Show(view.loading, func() {
		ui.Column().Style(style.Grow(1), style.Padding(24, 28)).Children(func() { label("正在读取配置…", 13, p.muted) })
	}, func() {
		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch), style.Padding(16, 24, 24, 8), style.Gap(16)).Children(func() {
			s.renderSettingsSidebar(p)
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Gap(12)).Children(func() {
				ui.DynamicOn(view.section.Get, func(_ string) { s.renderSettingsHeader(p, s.currentSettingsSection()) })
				ui.DynamicOn(view.content.Get, func(key string) {
					switch key {
					case "skill-local":
						ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() { s.renderSkillsBrowser(p) })
					case "agents":
						ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() { s.settingsAgents(p) })
					default:
						s.renderSettingsContent(p, view)
					}
				})
			})
		})
		s.renderSettingsDialogs(p, view)
	})
}

func (s *app) renderSettingsHeader(p palette, section settingsSection) {
	page := s.settingsUnit.state.settingsPage
	if len(section.pages) < 2 && page != "cli-tools" {
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.MinHeight(36), style.Wrap(true), style.Gap(4), style.Align(style.Center)).Children(func() {
		switch {
		case page == "cli-tools":
			s.renderSettingsCLITabs(p)
		case section.key == "storage":
			s.settingsDocumentsTabs(p, section.pages)
		default:
			for _, tab := range section.pages {
				s.settingsTabButton(p, tab.key, tab.label)
			}
		}
	})
}

func (s *app) renderSettingsSidebar(p palette) {
	ui.ScrollView().Style(style.Width(164), style.NoShrink(true), style.Padding(8), style.Gap(4), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12)).Children(func() {
		for index, item := range settingsSections {
			if index > 0 && item.group != settingsSections[index-1].group {
				ui.Box().Key("settings-divider-"+item.key).Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(5, 10)).Children(func() {
					ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(p.line))
				})
			}
			selected := func() bool {
				s.observeSettingsView()
				return s.settingsUnit.state.settingsTab == item.name
			}
			ui.ButtonBase().Key("settings-section-"+item.key).
				Style(style.Direction(style.Horizontal), style.Height(42), style.Width(style.Fill), style.Padding(0, 12), style.Gap(6), style.Align(style.Center), style.Justify(style.Start), style.Radius(8),
					style.When(selected, style.Background(p.selected))).
				Label(item.name).FocusRing(true).OnClick(func() {
				if s.settingsUnit.state.settingsTab == item.name {
					return
				}
				key := s.settingsUnit.state.settingsLastPages[item.key]
				if section, ok := settingsSectionForPage(key); !ok || section.name != item.name {
					key = item.pages[0].key
				}
				if s.navigateSettingsPage(key, "") {
					s.settingsUnit.state.settingsSearchQuery = ""
				}
			}).Children(func() {
				label(item.name, 14, p.text).Style(style.NoWrap(true), style.FontWeight(400), style.When(selected, style.FontWeight(600)))
			})
		}
	})
}

func (s *app) settingsTabButton(p palette, key, name string) {
	context := ui.Current()
	selected := func() bool {
		s.observeSettingsView()
		return s.settingsUnit.state.settingsPage == key
	}
	ui.ButtonBase().Key("settings-page-"+key).Style(style.Direction(style.Horizontal), style.Height(34), style.Padding(0, 12), style.Gap(6), style.Align(style.Center), style.Radius(8),
		style.When(selected, style.Background(p.selected))).
		Label(name).OnClick(func() {
		if !selected() {
			s.navigateSettingsPage(key, "")
		}
	}).Children(func() {
		ui.Text(name).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(func() style.Color {
			if selected() {
				return settingsSelectedTextColor(p, context.Theme().Dark)
			}
			return p.muted
		}))
	})
}

func settingsSelectedTextColor(p palette, dark bool) style.Color {
	if dark {
		return p.text
	}
	return p.blue
}

func (s *app) settingsDocumentsTabs(p palette, pages []settingsPage) {
	active := func() int {
		for i, page := range pages {
			if page.key == s.settingsUnit.state.settingsPage {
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
	tabs.List.Key("settings-documents-tabs").Style(style.Grow(1), style.MinWidth(0), style.Wrap(true), style.Gap(4)).
		Label("资料与说明").OnChange(func() {
		if index := selected.Peek(); index >= 0 && index < len(pages) && !s.navigateSettingsPage(pages[index].key, "") {
			selected.Set(active())
		}
	}).Children(func() {
		for i, page := range pages {
			s.renderSettingsNativeTab(p, tabs.Tab(), i, page.label, selected)
		}
	})
}

func (s *app) renderSettingsNativeTab(p palette, tab ui.Element, index int, text string, selected *ui.Signal[int]) {
	context := ui.Current()
	active := func() bool { return selected.Get() == index }
	tab.Style(style.Height(34), style.Padding(0, 12), style.Radius(8), style.Hover(style.Background(p.soft)), style.When(active, style.Background(p.selected))).
		Label(text).FocusRing(true).Children(func() {
		ui.Text(text).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(func() style.Color {
			if active() {
				return settingsSelectedTextColor(p, context.Theme().Dark)
			}
			return p.muted
		}))
	})
}

func (s *app) settingsPageContent(p palette) {
	switch s.settingsUnit.state.settingsPage {
	case "basic":
		s.settingsBasic(p)
	case "tool-visibility":
		s.settingsNavigation(p)
		s.settingsToolVisibility(p)
	case "task-paths":
		s.settingsTaskPaths(p)
	case "paths":
		s.settingsPaths(p)
	case "project-instructions":
		s.settingsProjectInstructions(p)
	case "config-backup":
		s.settingsConfigBackup(p)
	case "dev-tools":
		s.settingsDevelopmentTools(p)
	case "task-creation":
		s.settingsTaskCreation(p)
	case "supervision":
		s.settingsSupervision(p)
	case "task-area":
		s.settingsTaskArea(p)
	case "task-tabs":
		s.settingsTaskTabs(p)
	case "agents":
		s.settingsAgents(p)
	case "cli-tools":
		s.settingsCommandTools(p)
	case platformConnectionsPage:
		s.settingsPlatformConnections(p)
	case "sw-install":
		s.settingsCLIBundle(p)
	case "skill-sources":
		s.settingsSkills(p)
	case "proxy":
		s.settingsProxy(p)
	case "git":
		s.settingsGit(p)
	case "tag":
		s.settingsTag(p)
	case "logs":
		s.settingsLogs(p)
	case "about":
		s.settingsAbout(p)
	case "app-data":
		s.settingsAppData(p)
	}
}

func settingsCLITitle(tool string) string {
	return map[string]string{"git": "Git", "codex": "Codex CLI", "meegle": "Meegle CLI", "lark": "Lark CLI", "deepseek": "DeepSeek"}[tool]
}

func (s *app) settingsCommandTools(p palette) {
	tool := s.currentSettingsCLITool()
	s.renderSettingsCLI(p, tool, settingsCLITitle(tool), tool+"ExecutablePath")
}

func (s *app) settingsCLIPageActive(tool string) bool {
	return s.settingsUnit.state.settingsPage == "cli-tools" && s.currentSettingsCLITool() == tool || s.settingsUnit.state.settingsPage == "cli-"+tool
}

func (s *app) settingsCLIDependency(p palette, tool, title string) {
	settingsHelpCardWithActions(p, title, "命令路径可在「设置 → 命令行与账号」中配置。", func() {
		s.settingsConfigureCLIAction(p, tool)
	}, func() {
		s.settingsCLIDependencyStatus(p, tool)
	})
}

func (s *app) settingsConfigureCLIAction(p palette, tool string) {
	title := settingsCLITitle(tool)
	settingsCardAction(p, "settings-configure-"+tool, "", "配置 "+title).OnClick(func() {
		s.navigateSettingsPage("cli-"+tool, title+" 状态")
	})
}

func (s *app) settingsCLIDependencyStatus(p palette, tool string) {
	ui.DynamicOn(func() settingsCLIStatusViewKey { return s.settingsCLIStatusViewKey(tool) }, func(settingsCLIStatusViewKey) {
		state, color := settingsToolAvailability(s.settingsUnit.state.settingsCLIStatus[tool], p)
		settingsToolStatusRow(p, settingsCLITitle(tool), state, color)
	})
}
