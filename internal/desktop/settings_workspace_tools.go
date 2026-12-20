package desktop

import (
	"encoding/json"
	"errors"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type taskCreationWorkspaceToolOption struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
	Available   bool   `json:"available"`
	Reason      string `json:"reason"`
}

func normalizeTaskCreationWorkspaceTools(items []taskCreationWorkspaceToolOption, configuredIDs []string) []taskCreationWorkspaceToolOption {
	result := make([]taskCreationWorkspaceToolOption, 0, len(items)+len(configuredIDs))
	seen := make(map[string]bool, len(items)+len(configuredIDs))
	for _, option := range items {
		option.ID = strings.TrimSpace(option.ID)
		if option.ID == "" || seen[option.ID] || domain.IsLegacyCursorToolID(option.ID) {
			continue
		}
		if option.DisplayName == "" {
			option.DisplayName = option.ID
		}
		seen[option.ID] = true
		result = append(result, option)
	}
	for _, id := range configuredIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || domain.IsLegacyCursorToolID(id) {
			continue
		}
		seen[id] = true
		result = append(result, taskCreationWorkspaceToolOption{ID: id, DisplayName: workspaceToolDisplayName(id), Reason: "当前版本未返回此工具的注册和可用状态"})
	}
	return result
}

func workspaceToolDisplayName(id string) string {
	switch id {
	case "codex":
		return "Codex"
	default:
		return id
	}
}

func (s *app) requestSettingsWorkspaceTools() {
	s.act("workspace.tools-options", "", "", "", "", "", map[string]any{"taskCreateToken": "settings-workspace-tools"})
}

func (s *app) applySettingsWorkspaceTools(action application.Action, result application.ActionResult) {
	if !s.settingsExtensionActionRelevant(action) {
		return
	}
	state := s.ensureSettingsExtensionRequests()
	data, err := json.Marshal(result.Data)
	var options []taskCreationWorkspaceToolOption
	if err == nil {
		err = json.Unmarshal(data, &options)
	}
	if err == nil && options == nil {
		err = errors.New("工作区工具选项未返回有效列表，请重新读取。")
	}
	state.workspaceToolsLoading = false
	if err != nil {
		state.workspaceToolsError = err.Error()
		return
	}
	state.workspaceTools, state.workspaceToolsLoaded, state.workspaceToolsError = options, true, ""
}

func (s *app) settingsWorkspaceTools(p palette) {
	state := s.ensureSettingsExtensionRequests()
	scope := s.settingsExtensionCurrentScope()
	if state.workspaceToolsScope != scope {
		state.workspaceToolsScope = scope
		s.requestSettingsWorkspaceTools()
	}
	isConfigured := func(id string) bool {
		s.observeSettingsView()
		return containsString(domain.WithoutLegacyCursorTool(stringArray(s.configArray("defaultWorkspaceToolIds"))), id)
	}
	settingsHelpCardWithActions(p, "任务打开工具", "启用的工具会在任务创建完成后自动打开，也可从任务右键菜单打开。", func() {
		settingsCardAction(p, "settings-workspace-tools-refresh", "refresh", "重新检查工具").OnClick(s.requestSettingsWorkspaceTools)
	}, func() {
		message := func() string {
			s.observeSettingsView()
			switch {
			case state.workspaceToolsLoading:
				return "正在检查可用工具…"
			case state.workspaceToolsError != "":
				return state.workspaceToolsError
			case state.workspaceToolsLoaded && len(state.workspaceTools) == 0:
				return "当前没有已注册的工作区工具。"
			default:
				return ""
			}
		}
		ui.Show(func() bool { return message() != "" }, func() {
			ui.Text(message).Style(style.FontSize(11), style.Wrap(true), style.TextColor(func() style.Color {
				s.observeSettingsView()
				if state.workspaceToolsError != "" {
					return p.amber
				}
				return p.muted
			}))
		})
		options := func() []taskCreationWorkspaceToolOption {
			s.observeSettingsView()
			configured := domain.WithoutLegacyCursorTool(stringArray(s.configArray("defaultWorkspaceToolIds")))
			return normalizeTaskCreationWorkspaceTools(state.workspaceTools, configured)
		}
		ui.For(options, func(tool taskCreationWorkspaceToolOption) string { return tool.ID }, func(tool taskCreationWorkspaceToolOption) {
			selected := ui.NewSignal(isConfigured(tool.ID))
			if view := s.settingsUnit.state.view; view != nil {
				ui.Watch(view.published.Get, func(_, _ uint64) {
					if !s.busy {
						selected.Set(isConfigured(tool.ID))
					}
				})
			}
			title := tool.DisplayName
			if tool.ID == "codex" {
				title = "创建后打开 Codex"
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
				ui.Checkbox(selected, "").Key("settings-workspace-tool-" + tool.ID).Style(style.NoShrink(true)).
					Label("启用 " + tool.DisplayName).Disabled(func() bool { s.observeSettingsView(); return s.busy }).OnChange(func() {
					configured := domain.WithoutLegacyCursorTool(stringArray(s.configArray("defaultWorkspaceToolIds")))
					ids := removeString(configured, tool.ID)
					if selected.Peek() {
						ids = append(ids, tool.ID)
					}
					s.saveConfigField("defaultWorkspaceToolIds", ids)
				})
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
					settingsHelpLabel(p, title, tool.Description, 12, 500)
					if !tool.Available {
						label("当前不可用："+firstNonEmpty(tool.Reason, "未检测到可执行入口"), 10, p.amber).Style(style.Wrap(true))
					}
				})
			})
			if tool.ID == "codex" {
				s.settingsTaskCreationCodex(p, selected.Get)
			}
		})
	})
}

func (s *app) settingsWorktreeApproval(p palette) {
	const key = "worktreeAutoApprove"
	automatic := func() bool {
		s.observeSettingsView()
		return s.configBool(key, false)
	}
	settingsHelpCard(p, "AI 申请 Worktree", "仅用于 sw worktree request 提交的新申请。切换模式不会批准已有的待确认申请。", func() {
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).
			Disabled(func() bool { s.observeSettingsView(); return s.busy }).Children(func() {
			s.settingsBoundChoice(p, "worktree-manual", "每次确认", func() bool { return !automatic() }, func() { s.saveConfigField(key, false) })
			s.settingsBoundChoice(p, "worktree-auto", "自动批准", automatic, func() { s.saveConfigField(key, true) })
		})
		ui.Show(automatic, func() {
			label("Silverwing 关闭后，sw 也能按任务配置创建工作区。", 12, p.muted).Style(style.Wrap(true))
			ui.Divider()
			s.settingsSwitch(p, "worktreeAutoReuse", "自动复用同名分支", "开启后可复用未被占用的本地或远端同名分支。关闭时，同名分支需要你在 Silverwing 中确认。", false)
		}, func() {
			label("每次申请都需要你在 Silverwing 中确认服务、模块和分支后才会创建。", 12, p.muted).Style(style.Wrap(true))
		})
	})
}

func (s *app) settingsTaskCreationCodex(p palette, openCodex func() bool) {
	const messageKey = "codexFirstMessage"
	value := s.input("setting:"+messageKey, firstNonEmpty(s.configString(messageKey), domain.DefaultCodexFirstMessage))
	save := func() {
		s.autosaveSettingsInput(settingsAutosaveFieldKey(messageKey), value, func(message string) {
			s.saveConfigField(messageKey, message)
		})
	}
	save()
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(7), style.Padding(0, 0, 0, 24)).Disabled(func() bool {
		s.observeSettingsView()
		return !openCodex() || s.busy
	}).Children(func() {
		ui.Show(openCodex, func() {
			s.settingsSwitch(p, "codexAutoTrustNewTaskFolder", "自动信任新任务文件夹", "只为本次新建的任务根目录设置 Codex 信任，继续使用 Codex 当前的权限设置。若仍提示确认，请在 Codex 中手动信任。", true)
		})
		s.settingsSwitch(p, "codexAutoSendFirstMessage", "自动发送首条消息", "任务创建后，Codex 会在对应项目的聊天中发送首条消息。若 Codex 提示确认文件夹，请先点击信任。", true)
		label("首条消息（留空使用默认内容）", 11, p.text).Style(style.Wrap(true))
		s.settingsTextArea(value).Key("settings-text-"+messageKey).Style(style.Width(style.Fill), style.MinWidth(0), style.Height(100), style.Padding(10),
			style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).
			Label("首条消息").OnChange(save)
	})
}
