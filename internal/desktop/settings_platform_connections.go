package desktop

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func legacyPlatformSettingsTarget(page string) string {
	switch page {
	case "cli-genbu":
		return "Genbu 连接"
	case "cli-dragon":
		return "Dragon 连接"
	}
	return ""
}

func (s *app) settingsPlatformConnections(p palette) {
	state := s.ensurePlatformConnections()
	s.requestPlatformConnections(false)
	if view := s.settingsUnit.state.view; view != nil {
		ui.Watch(view.published.Get, func(_, _ uint64) { s.observePlatformLoginTests(state) })
	} else {
		s.observePlatformLoginTests(state)
	}
	settingsReveal(ui.Column().Key("platform-account").Style(style.Width(style.Fill)), p, "共用平台账号").Children(func() {
		settingsCard(p, "共用平台账号", "保存会更新 Genbu 和 Dragon 原工具的账号。各配置目录共用账号，分别保存连接开关。", func() {
			readError := func() string { s.observeSettingsView(); return state.readError }
			ui.Show(func() bool { return readError() != "" }, func() {
				ui.Text(readError).Style(style.FontSize(11), style.TextColor(p.danger), style.Wrap(true))
				settingsCardAction(p, "platform-reload", "refresh", "重新读取").OnClick(func() {
					s.requestPlatformConnections(true)
					s.refreshDesktop()
				})
			})
			ui.Show(func() bool { s.observeSettingsView(); return state.loaded }, func() {
				s.settingsPlatformAccount(p, state)
			}, func() {
				ui.Show(func() bool { return readError() == "" }, func() { label("正在读取连接设置…", 12, p.muted) })
			})
		})
	})
	settingsCard(p, "", "", func() {
		s.settingsPlatformConnection(p, state, "genbu", "Genbu", "构建、发布与服务运行状态")
		ui.Divider()
		s.settingsPlatformConnection(p, state, "dragon", "Dragon", "青龙提测审批")
	})
}

func (s *app) settingsPlatformAccount(p palette, state *desktopPlatformConnections) {
	s.requestPlatformPassword(state)
	saving := func() bool { s.observeSettingsView(); return state.save != nil }
	values := func() (username, password string) {
		username = strings.TrimSpace(state.username)
		if state.passwordEdited {
			password = state.password
		}
		return
	}
	sameStoredUser := func() bool {
		s.observeSettingsView()
		return state.value.Configured && strings.TrimSpace(state.username) == state.value.Username
	}
	accountError := func() string { s.observeSettingsView(); return state.value.AccountError }
	ui.Show(func() bool { return accountError() != "" }, func() {
		ui.Text(accountError).Style(style.FontSize(11), style.TextColor(p.danger), style.Wrap(true))
	})
	ui.Column().Style(style.Width(style.Fill), style.Gap(9)).Disabled(saving).Children(func() {
		label("账号", 12, p.text).Style(style.FontWeight(500))
		s.settingsTextInput(&state.username).Key("platform-username").Style(style.Width(style.Fill), style.Height(36)).Label("平台账号").OnChange(func() {
			if !state.passwordEdited && strings.TrimSpace(state.username) != state.value.Username {
				state.resetPlatformPassword()
				s.publishSettingsView()
			}
		})
		label("密码", 12, p.text).Style(style.FontWeight(500))
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			visible := s.settingsBoolSignal(&state.passwordVisible)
			s.settingsTextInput(&state.password).Password(func() bool { return !visible.Get() }).Placeholder(func() string {
				if sameStoredUser() {
					return "留空保留已保存的密码"
				}
				return ""
			}).Key("platform-password").Style(style.Grow(1), style.MinWidth(0), style.Height(36)).Label("平台密码").OnChange(func() {
				state.passwordEdited, state.passwordReadError = true, ""
				s.publishSettingsView()
			})
			ui.DynamicOn(visible.Get, func(shown bool) {
				visibilityIcon, visibilityLabel := "eye", "显示密码"
				if shown {
					visibilityIcon, visibilityLabel = "eye-off", "隐藏密码"
				}
				miniButton(p, "platform-password-visibility", visibilityIcon, visibilityLabel, false).FocusRing(true).OnClick(func() {
					state.passwordVisible = !shown
					visible.Set(!shown)
				})
			})
		})
		readError := func() string { s.observeSettingsView(); return state.passwordReadError }
		ui.Show(func() bool { return readError() != "" }, func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Text(readError).Style(style.FontSize(11), style.TextColor(p.danger))
				settingsCardAction(p, "platform-reload-password", "refresh", "重新读取").OnClick(func() {
					state.passwordRequested, state.passwordReadError = false, ""
					s.requestPlatformConnections(true)
					s.refreshDesktop()
				})
			})
		})
	})
	ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.Wrap(true)).Children(func() {
		canSave := func() bool {
			s.observeSettingsView()
			username, password := values()
			return state.save == nil && username != "" && (password != "" || sameStoredUser())
		}
		actionButton("platform-save-account", "", "保存账号", p, true).Disabled(func() bool { return !canSave() }).OnClick(func() {
			username, password := values()
			s.savePlatformConnection(state, application.Action{Kind: "platform.credentials.save", Payload: map[string]any{
				"username": username, "password": password,
			}})
			s.refreshDesktop()
		})
		message := func() string {
			if saving() {
				return "正在保存…"
			}
			return state.saveMessage
		}
		ui.Show(func() bool { return message() != "" }, func() {
			ui.Text(message).Style(style.FontSize(11), style.Wrap(true), style.TextColor(func() style.Color {
				s.observeSettingsView()
				if state.saveFailed {
					return p.danger
				}
				return p.muted
			}))
		})
	})
}

func (s *app) settingsPlatformConnection(p palette, state *desktopPlatformConnections, tool, name, description string) {
	title := name + " 连接"
	connection := state.connection(tool)
	enabled := ui.NewSignal(state.enabled(tool))
	if view := s.settingsUnit.state.view; view != nil {
		ui.Watch(view.published.Get, func(_, _ uint64) {
			if state.save == nil {
				enabled.Set(state.enabled(tool))
			}
		})
	}
	status := func() string {
		s.observeSettingsView()
		switch {
		case !state.loaded:
			return "未读取"
		case state.enabled(tool) && !state.value.Configured:
			return "需要保存账号"
		case connection.test != nil:
			return "正在测试登录…"
		case connection.testMessage != "":
			return connection.testMessage
		case state.enabled(tool):
			return "已启用"
		default:
			return "已停用"
		}
	}
	row := ui.Column().Key("platform-connection-"+tool).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6))
	settingsReveal(row, p, title).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(42), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				label(title, 14, p.text).Style(style.FontWeight(600), style.Wrap(true))
				label(description, 11, p.muted).Style(style.Wrap(true))
			})
			ui.Box().Style(style.NoShrink(true)).Role(ui.RoleStatus).Label(func() string { return name + " " + status() }).Children(func() {
				ui.DynamicOn(status, func(message string) { compactState(message, p) })
			})
			ui.Switch(enabled, "").Key("settings-switch-platform-" + tool).Style(style.NoShrink(true)).Label("启用 " + name).
				Disabled(func() bool { s.observeSettingsView(); return !state.loaded || state.save != nil }).OnChange(func() {
				connection.draftEnabled = enabled.Peek()
				s.savePlatformConnection(state, application.Action{Kind: "platform.connection.set", ServiceID: tool, Payload: map[string]any{"enabled": enabled.Peek()}})
				s.refreshDesktop()
			})
		})
		ui.Show(func() bool { s.observeSettingsView(); return state.enabled(tool) && connection.testFailed }, func() {
			label("请核对账号或网络后重新进入此页。", 11, p.muted).Style(style.Wrap(true))
		})
	})
}
