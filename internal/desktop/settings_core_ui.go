package desktop

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) settingsBasic(p palette) {
	settingsAppearanceCard(p, func() {
		s.settingsAppearanceLocalSwitchRow(p, "workspace-navigation-collapsed", "折叠工作空间导航", "默认开启，仅保留最左侧导航图标，为右侧内容腾出更多空间。更改立即生效并自动记住。", &s.navigationCollapsed)
		settingsAppearanceDivider()
		s.settingsAppearanceThemeRow(p)
	})
}

func (s *app) settingsNavigation(p palette) {
	settingsHelpCard(p, "侧边栏展示", "任务和设置始终显示。隐藏入口不会关闭对应功能。", func() {
		for index, item := range []struct{ key, title string }{
			{"progress", "进展总览"}, {"requirements", "需求"}, {"tools", "研发工具"}, {"production", "生产发布"}, {"services", "服务"},
			{"codexDesktop", "Codex 代理启动"},
		} {
			if index > 0 {
				settingsAppearanceDivider()
			}
			s.settingsAppearanceNestedSwitchRow(p, "sidebarVisibility", item.key, "sidebar-visibility-"+item.key, item.title, "", true)
		}
	})
}

func (s *app) settingsToolVisibility(p palette) {
	settingsHelpCard(p, "研发工具", "选择显示在主导航中的工具。", func() {
		for index, tab := range developerToolTabs {
			if index > 0 {
				settingsAppearanceDivider()
			}
			s.settingsAppearanceNestedSwitchRow(p, "toolVisibility", tab.visibilityKey, "tool-visibility-"+tab.visibilityKey, tab.title, tab.description, tab.visibleByDefault)
		}
	})
}

func (s *app) settingsTaskPaths(p palette) {
	settingsHelpCard(p, "托管仓库", "新克隆按主机、所有者和仓库名分层保存。修改不会移动已有克隆。", func() {
		s.settingsTextRow(p, "managedRepositoryRoot", "托管仓库根目录", "绝对路径，留空使用应用数据目录下的 repositories", false, func(value string) {
			s.saveConfigField("managedRepositoryRoot", strings.TrimSpace(value))
		})
	})
	if s.snapshot.ProfileID != "" {
		settingsHelpCard(p, "", "", func() {
			taskRoot := func() string { s.observeSettingsView(); return s.snapshotTaskRoot() }
			settingsAppearanceRow(p, "任务目录", "保存研发任务及其 Git 工作区。Tag 和生产发布的临时 Worktree 会放在此目录下的独立子目录。", func(bool) {
				ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(func() string { return firstNonEmpty(taskRoot(), "尚未设置") }).
						Style(style.FontSize(12), style.TextColor(p.text), style.Grow(1), style.MinWidth(0), style.Wrap(true)).Selectable()
					type browseState struct {
						text     string
						disabled bool
					}
					ui.DynamicOn(func() browseState {
						value := browseState{text: "选择目录", disabled: s.busy || s.backend == nil || s.settingsUnit.state.settingsPickerBusy}
						if taskRoot() != "" {
							value.text = "更改目录"
						}
						return value
					}, func(value browseState) {
						settingsSystemAction("settings-browse-task-root", "folder", value.text, p, value.disabled).OnClick(s.pickProfileTaskRoot)
					})
				})
			})
		})
		return
	}
	settingsHelpCard(p, "任务路径设置", "更改目录时选择是否迁移旧任务数据。", func() {
		path := s.input("setting:taskRootTarget", s.configString("taskRoot"))
		settingsAppearanceRow(p, "任务目录", "选择迁移旧任务，或保留旧目录并直接切换。", func(stacked bool) {
			s.taskRootMigrationPathControl(p, path, stacked)
		})
	})
}

func (s *app) settingsPaths(p palette) {
	settingsHelpCard(p, "任务资料仓库", "需求资料保存在仓库的 requirements 目录。", func() {
		s.settingsMaterialsGitSync(p)
	})
	settingsHelpCard(p, "目录与浏览", "", func() {
		s.settingsAppearanceTextRow(p, "requirementMaterialsSubdirectory", "任务角色名", "此名称用作每份需求资料的可写子目录，例如研发。", "例如研发", func(value string) { s.saveConfigField("requirementMaterialsSubdirectory", nullableString(value)) })
		settingsAppearanceDivider()
		s.settingsMaterialsExpansionDepth(p)
	})
}

func (s *app) settingsConfigBackup(p palette) {
	settingsHelpCard(p, "配置与备份", "将当前配置保存为 ZIP。恢复时可先查看变更。", func() {
		state := s.ensureSettingsConfigRecovery()
		disabled := func() bool {
			s.observeSettingsView()
			return s.busy || s.settingsUnit.state.settingsPickerBusy || state.previewLoading
		}
		ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
			settingsSystemAction("settings-config-backup", "save", "手动备份", p, disabled()).Disabled(disabled).OnClick(func() {
				s.backupConfig()
			})
			settingsSystemAction("settings-config-restore", "folder", "手动恢复", p, disabled()).Disabled(disabled).OnClick(func() {
				s.restoreConfig()
			})
		})
		ui.Show(func() bool { s.observeSettingsView(); return state.previewLoading }, func() {
			settingsMuted(p, "正在读取备份内容…")
		}, func() {
			readError := func() string { s.observeSettingsView(); return state.previewError }
			ui.Show(func() bool { return readError() != "" }, func() {
				ui.Text(readError).Style(style.FontSize(12), style.TextColor(p.amber), style.Wrap(true))
			})
		})
	})
}

func (s *app) settingsDevelopmentTools(p palette) {
	settingsHelpCardWithActions(p, "开发工具", "路径留空时由系统自动探测。选择后可直接测试打开。", func() {
		s.overflowMenu(p, "settings-dev-tools-more", "更多开发工具操作", s.busy, func(menu *overflowMenuBuilder) {
			menu.Item("detect-missing", "检测缺失工具").Icon("search").Disabled(s.busy).OnChoose(func() {
				s.act("development-tools/detect", "", "", "", "", "", nil)
			})
		})
	}, func() {
		for _, tool := range []struct{ kind, name string }{
			{"INTELLIJ_IDEA", "IntelliJ IDEA"}, {"WEBSTORM", "WebStorm"}, {"PYCHARM", "PyCharm"},
			{"VISUAL_STUDIO_CODE", "Visual Studio Code"}, {"ANDROID_STUDIO", "Android Studio"}, {"DEVECO_STUDIO", "DevEco Studio"},
		} {
			typeKey, title := tool.kind, tool.name
			toolStatus := func() map[string]any {
				s.observeSettingsView()
				return findMap(mapsFromData(dataValue(s.settingsUnit.state.settingsDevelopmentToolsSnapshot, "tools")), "type", typeKey)
			}
			initialPath := firstNonEmpty(mapString(toolStatus(), "path"), s.developmentToolPath(typeKey))
			value := s.input("setting:development-tool:"+typeKey, initialPath)
			observe := func() {
				s.autosaveSettingsInput("development-tool:"+typeKey, value, func(path string) {
					s.saveDevelopmentToolPath(typeKey, path)
				})
			}
			observe()
			settingsReveal(ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(7), style.Background(p.soft), style.Radius(9)), p, title).Children(func() {
				ui.Row().Style(style.Gap(8)).Children(func() {
					label(title, 12, p.text).Style(style.FontWeight(500), style.Grow(1))
					ui.Text(func() string {
						text, _ := developmentToolStatusLabel(toolStatus(), p)
						return text
					}).Style(style.FontSize(10), style.SingleLine(true), style.TextColor(func() style.Color {
						_, color := developmentToolStatusLabel(toolStatus(), p)
						return color
					}))
				})
				ui.Row().Style(style.Gap(7)).Children(func() {
					s.settingsTextInput(value).Placeholder("应用程序路径").Key("settings-tool-path-"+typeKey).Style(style.Grow(1), style.Width(style.Fill), style.Height(36)).OnChange(observe)
					iconButton("settings-tool-pick-"+typeKey, "folder", "手动选择", p).OnClick(func() {
						s.pickNativePath("选择"+title, *value, false, nil, func(path string) { *value = path; observe() })
					})
					s.overflowMenu(p, "settings-tool-more-"+typeKey, title+"更多操作", false, func(menu *overflowMenuBuilder) {
						menu.Item("test-open", "测试打开").Icon("file").Disabled(s.busy || strings.TrimSpace(*value) == "").OnChoose(func() {
							s.act("system.ide-test", "", "", "", s.configString("taskRoot"), "", map[string]any{"tool": typeKey, "configuredPath": *value})
						})
						menu.Item("restore-auto", "恢复自动").Icon("refresh").Disabled(strings.TrimSpace(*value) == "").OnChoose(func() {
							*value = ""
							observe()
							s.publishSettingsView()
						})
					})
				})
			})
		}
		settingsReveal(ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Gap(8)), p, "全局默认开发工具").Children(func() {
			label("全局默认开发工具", 12, p.text).Style(style.Width(140))
			for _, tool := range []struct{ value, label string }{{"INTELLIJ_IDEA", "IntelliJ IDEA"}, {"WEBSTORM", "WebStorm"}, {"PYCHARM", "PyCharm"}, {"VISUAL_STUDIO_CODE", "VS Code"}, {"ANDROID_STUDIO", "Android Studio"}, {"DEVECO_STUDIO", "DevEco Studio"}} {
				choice := tool
				s.settingsBoundChoice(p, "default-tool-"+choice.value, choice.label, func() bool { s.observeSettingsView(); return s.configString("defaultDevelopmentTool") == choice.value }, func() { s.saveConfigField("defaultDevelopmentTool", choice.value) })
			}
		})
		s.settingsSwitch(p, "allowTemporaryDevelopmentToolSelection", "允许临时选择开发工具", "在任务工作区中临时切换工具，不修改全局默认值。", false)
	})
}

func (s *app) settingsTaskCreation(p palette) {
	s.settingsWorktreeApproval(p)
	s.settingsWorkspaceTools(p)
	s.settingsBranchNaming(p)
	settingsHelpCardWithActions(p, "AI 命名", "仅将需求标题与正文片段交给配置的模型；保留本地编辑能力。", func() {
		s.settingsConfigureCLIAction(p, "codex")
	}, func() {
		s.settingsCLIDependencyStatus(p, "codex")
		s.settingsSwitch(p, "aiRequirementNamingEnabled", "开启 AI 生成分支名和文件夹名", "创建任务时自动补全尚未手动修改的名称。", false)
		s.settingsSwitch(p, "aiRequirementNamingPrewarmEnabled", "拉取需求列表后自动预热命名", "提前准备本次读取到的需求，不受搜索和筛选影响。", false)
		s.settingsTextRow(p, "aiRequirementNamingModel", "AI 命名模型", "例如 gpt-6-luna", false, func(value string) {
			if strings.ContainsAny(strings.TrimSpace(value), " \t\r\n") || strings.TrimSpace(value) == "" {
				s.lastError = "模型名称不能为空且不能包含空白字符。"
				return
			}
			s.saveConfigField("aiRequirementNamingModel", strings.TrimSpace(value))
		})
	})
}

func (s *app) settingsTaskArea(p palette) {
	settingsHelpCard(p, "任务详情工具栏", "选择任务详情中显示的操作组。", func() {
		s.settingsSwitch(p, "showTaskDetailGitActionGroup", "Git 工具组", "显示提交、提交并推送和推送操作。", false)
		s.settingsSwitch(p, "showTaskDetailPathActionGroup", "路径工具组", "显示复制任务路径、终端和打开任务目录操作。", false)
	})
	settingsHelpCard(p, "工作区卡片工具栏", "选择工作区卡片中显示的操作组。", func() {
		s.settingsSwitch(p, "showWorkspaceGitActionGroup", "Git 工具组", "显示提交、提交并推送和推送操作。", false)
		s.settingsSwitch(p, "showWorkspacePathActionGroup", "路径工具组", "显示终端、打开文件夹和复制路径操作。", false)
	})
	settingsHelpCard(p, "信息复制", "控制工作区和需求信息旁边的复制图标。\n\n工作区项目名和分支名可以直接点击复制。", func() {
		s.settingsRequirementCopyIcons(p)
	})
}

func (s *app) settingsAgents(p palette) {
	state := s.ensureTaskNotesUI()
	requestDeferred := func() {
		if state.settingsReadDeferred && !s.busy {
			s.requestSettingsInstructionRead(state.settingsReadAcceptDisk)
		}
	}
	if view := s.settingsUnit.state.view; view != nil {
		ui.Watch(view.published.Get, func(_, _ uint64) { requestDeferred() })
	} else {
		requestDeferred()
	}
	type document struct {
		loaded              bool
		path, home, context string
	}
	current := func() document {
		s.observeSettingsView()
		settings := &s.settingsUnit.state
		return document{settings.settingsAgentLoaded, settings.settingsAgentPath, s.snapshot.Home, settings.settingsAgentContext}
	}
	readError := func() string {
		s.observeSettingsView()
		return state.settingsReadError
	}
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Padding(16), style.Gap(8),
		style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12)).Children(func() {
		ui.DynamicOn(current, func(doc document) {
			var markdown *markdownEditorState
			key := s.instructionAutosaveKey("global", "", "", doc.path)
			if doc.loaded {
				markdown = s.ensureInstructionMarkdownEditor(key, "settings", 0, s.settingsUnit.state.settingsAgentContent)
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true), style.NoShrink(true)).Children(func() {
				ui.Spacer()
				ui.Show(func() bool {
					s.observeSettingsView()
					return markdown != nil && markdown.readOnly
				}, func() {
					s.renderReadonlyMarkdownReaderActions(p, markdown, s.renderSettingsInstructionMenuItems)
				}, func() {
					if markdown != nil {
						s.renderInstructionSaveStatus(p, markdown.binding.id)
					}
					s.overflowMenu(p, "settings-agents-more-"+doc.home+":"+doc.context, "更多文档操作", false, s.renderSettingsInstructionMenuItems)
				})
			})
			ui.Show(func() bool { return readError() != "" }, func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Padding(8), style.Background(p.amberBg), style.Radius(8)).Children(func() {
					ui.Text(readError).Style(style.FontSize(11), style.TextColor(p.amber), style.Grow(1), style.Wrap(true))
					if doc.loaded {
						actionButton("settings-agents-read-retry", "refresh", "重试读取", p, false).OnClick(func() {
							s.requestSettingsInstructionRead(false)
							s.refreshDesktop()
						})
					}
				})
			})
			if doc.loaded {
				s.renderInstructionTextArea(p, key, "settings", 0, &s.settingsUnit.state.settingsAgentContent, 0)
			} else {
				ui.Show(func() bool {
					s.observeSettingsView()
					return state.settingsReadError == "" && (state.settingsRequestPending || state.settingsReadDeferred)
				}, func() {
					ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Padding(26), style.Gap(10)).Children(func() {
						for _, width := range []float32{220, 380, 310} {
							ui.Box().Style(style.Width(style.Fill), style.MaxWidth(width), style.Height(14), style.Background(p.soft), style.Radius(4))
						}
					})
				})
			}
		})
	})
}

func (s *app) renderSettingsInstructionMenuItems(menu *overflowMenuBuilder) {
	c := ui.Current()
	state := s.ensureTaskNotesUI()
	menu.Item("reload", "重新读取").Icon("refresh").Disabled(s.busy || state.settingsRequestPending || state.settingsReadDeferred).OnChoose(func() {
		s.requestSettingsInstructionRead(false)
	})
	menu.Item("reveal", "显示文件位置").Icon("folder").Disabled(s.settingsUnit.state.settingsAgentPath == "" || s.systemRevealBusy()).OnChoose(func() {
		s.act("system.reveal", "", "", "", s.settingsUnit.state.settingsAgentPath, "", nil)
	})
	menu.Item("copy", "复制说明").Icon("copy").Disabled(!s.settingsUnit.state.settingsAgentLoaded).OnChoose(func() {
		s.copyTextToClipboard(c, s.settingsUnit.state.settingsAgentContent, "已复制说明")
	})
	if state.settingsReadError != "" {
		menu.Separator()
		menu.Item("read-error", "读取失败："+state.settingsReadError).Disabled(true)
	}
}

func (s *app) loadSettingsAgentInstructions() {
	if !s.leaveSettingsInstructionEditor() {
		return
	}

	s.settingsUnit.state.settingsAgentContext = "global:"
	s.settingsUnit.state.settingsAgentLoaded = false
	s.requestSettingsInstructionRead(false)
}
