package desktop

import (
	"encoding/json"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"

	"strings"
	"time"
)

func (s *app) settingsCLI(p palette) {
	tool, title, pathKey := s.cliSettingsTarget()
	if tool == "" {
		return
	}
	s.renderSettingsCLI(p, tool, title, pathKey)
}

func (s *app) renderSettingsCLI(p palette, tool, title, pathKey string) {
	if tool == "deepseek" {
		s.settingsDeepSeek(p)
		return
	}
	optional := desktopHasOptionalCLI(tool)
	enabled := func() bool {
		s.observeSettingsView()
		return !optional || s.optionalCLIScope(tool).enabled
	}
	group := ui.Column().Key("settings-cli-group-"+tool).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(14)).Children(func() {
		if optional {
			s.settingsOptionalCLISwitch(p, tool, title)
		}
		ui.Show(enabled, func() {
			settingsHelpCardWithActions(p, title+" 状态", "", func() {
				if optional {
					ui.Show(func() bool {
						s.observeSettingsView()
						return s.optionalCLIStatus(tool).Phase == application.OptionalCLIUnavailable
					}, func() {
						settingsCardAction(p, "optional-cli-retry-"+tool, "refresh", "重新检测").OnClick(func() {
							s.requestSettingsCLIStatus(tool, true)
						})
					})
				}
				ui.Show(func() bool {
					s.observeSettingsView()
					return !optional || s.optionalCLIReady(tool)
				}, func() { s.settingsCLIToolsMenu(p, tool, title) })
			}, func() {
				ui.DynamicOn(func() settingsCLIStatusViewKey { return s.settingsCLIStatusViewKey(tool) }, func(settingsCLIStatusViewKey) {
					s.settingsCLIStatusDetails(p, tool)
				})
				if tool == "meegle" {
					type authView struct {
						status           settingsCLIStatusViewKey
						session, request string
					}
					ui.DynamicOn(func() authView {
						var request string
						if s.toolsUnit.state.cliJobs != nil {
							if job := s.toolsUnit.state.cliJobs.requests["auth:"+tool]; job != nil {
								request = job.action.Kind
							}
						}
						session, _ := json.Marshal(s.settingsUnit.state.settingsCLISessions[tool])
						return authView{s.settingsCLIStatusViewKey(tool), string(session), request}
					}, func(authView) { s.settingsCLIAuth(p, tool) })
				}
			})
			settingsHelpCard(p, title+" 命令路径", "留空时自动探测，也可以手动选择；更改后自动保存。", func() {
				s.settingsConfigPathRow(p, pathKey, title+" 可执行文件", "留空时自动探测", false)
				type discovery struct {
					status settingsCLIStatusViewKey
					path   string
				}
				ui.DynamicOn(func() discovery { return discovery{s.settingsCLIStatusViewKey(tool), s.cliConfiguredPath(tool)} }, func(v discovery) {
					if optional {
						s.settingsCLICommandActions(p, tool, v.status.optional.Command)
						return
					}
					if !v.status.checking {
						s.settingsCLIPathDiscoveryHint(p, tool)
					}
					status := s.settingsUnit.state.settingsCLIStatus[tool]
					command := firstNonEmpty(mapString(status, "command"), mapString(status, "commandPath"))
					s.settingsCLICommandActions(p, tool, command)
				})
			})
		})
	})
	settingsReveal(group, p, title+" 状态")
	ui.Watch(enabled, func(active, _ bool) {
		if !active {
			if view := settingsViews[ui.Current()]; view != nil {
				target := view.reveal.Peek()
				if target.title == title+" 可执行文件" && target.pending && target.ready && !view.revealHandled(target) {
					group.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Start})
					view.markRevealHandled(target)
				}
			}
		}
	})
	if tool == "meegle" {
		s.settingsMeegleProjects(p)
	}
}

type settingsCLIStatusViewKey struct {
	status, err string
	optional    application.OptionalCLIStatus
	checking    bool
}

func (s *app) settingsCLIStatusViewKey(tool string) settingsCLIStatusViewKey {
	s.observeSettingsView()
	data, _ := json.Marshal(s.settingsUnit.state.settingsCLIStatus[tool])
	key := settingsCLIStatusViewKey{status: string(data), err: s.settingsUnit.state.settingsCLIErrors[tool]}
	if desktopHasOptionalCLI(tool) {
		key.optional = s.optionalCLIStatus(tool)
	}
	if jobs := s.toolsUnit.state.cliJobs; jobs != nil {
		key.checking = jobs.requests["status:"+tool] != nil
	}
	return key
}

func (s *app) settingsCLIStatusDetails(p palette, tool string) {
	status := s.settingsUnit.state.settingsCLIStatus[tool]
	if desktopHasOptionalCLI(tool) {
		s.settingsOptionalCLIStatus(p, tool)
		if tool != "lark" || !s.optionalCLIReady(tool) {
			return
		}
	} else {
		state, color := settingsToolAvailability(status, p)
		if s.settingsUnit.state.settingsCLIErrors[tool] != "" {
			state, color = "检测失败", p.amber
		}
		if jobs := s.toolsUnit.state.cliJobs; jobs != nil && jobs.requests["status:"+tool] != nil {
			state, color = "检测中…", p.muted
		}
		settingsToolStatusRow(p, "命令状态", state, color)
		if version := strings.TrimSpace(mapString(status, "version")); version != "" && tool != "git" {
			settingsToolStatusRow(p, "版本", version, p.text)
		}
	}
	if tool == "lark" && dataBool(status, "installed") {
		name := firstNonEmpty(mapString(status, "userName"), "未取得本地身份")
		settingsToolStatusRow(p, "当前用户", name, p.text)
		userState := map[string]string{"expired": "已过期（本地身份可用）", "valid": "有效", "ready": "有效"}[mapString(status, "userState")]
		if userState == "" {
			userState = "未确认"
		}
		settingsToolStatusRow(p, "个人登录", userState, p.muted)
		bot, color := "不可用", p.amber
		if dataBool(status, "botReady") {
			bot, color = "可用", p.green
		}
		settingsToolStatusRow(p, "通知机器人", bot, color)
		if message := mapString(status, "authenticationError"); message != "" {
			settingsToolStatusRow(p, "身份检查", message, p.amber)
		}
	}
	if source := mapString(status, "source"); source != "" {
		if tool != "lark" {
			settingsToolStatusRow(p, "来源", cliStatusSourceLabel(source), p.text)
		}
	}
	if message := mapString(status, "error"); message != "" {
		settingsToolStatusRow(p, "检测错误", message, p.amber)
	} else if message := s.settingsUnit.state.settingsCLIErrors[tool]; message != "" {
		settingsToolStatusRow(p, "检测错误", message, p.amber)
	}
}

func cliAuthLinkRemaining(session map[string]any) string {
	expiry := dataInt64(session, "expiresAtEpochMillis")
	if expiry <= 0 {
		return ""
	}
	remaining := time.Until(time.UnixMilli(expiry)).Round(time.Second)
	if remaining < 0 {
		remaining = 0
	}
	return fmt.Sprintf("%d分%02d秒", int(remaining.Minutes()), int(remaining.Seconds())%60)
}

// settingsCLICommandActions only explains a resolved command that differs from
// the configured executable. Command actions live in the card's menu.
func (s *app) settingsCLICommandActions(p palette, tool, command string) {
	if !desktopCLIJobSupported(tool) {
		return
	}
	if strings.TrimSpace(command) == "" || sameTaskRepositoryPath(s.cliConfiguredPath(tool), command) {
		return
	}
	label("实际命令："+command, 10, p.muted).Style(style.Wrap(true)).Selectable()
}

func cliStatusSourceLabel(source string) string {
	if label := map[string]string{"CONFIGURED": "手动配置", "DESKTOP_APP": "Codex 桌面应用", "PROBED": "自动检测", "PATH_FALLBACK": "系统 PATH"}[source]; label != "" {
		return label
	}
	return "未确认"
}

func (s *app) settingsCLIAuth(p palette, tool string) {
	c := ui.Current()
	if s.toolsUnit.state.cliJobs != nil {
		if request := s.toolsUnit.state.cliJobs.requests["auth:"+tool]; request != nil && (request.action.Kind == "cli.auth.start" || request.action.Kind == "cli.auth.logout") {
			message := "正在生成授权链接…"
			if request.action.Kind == "cli.auth.logout" {
				message = "正在退出登录…"
			}
			label(message, 11, p.muted)
			actionButton("cli-auth-cancel-init-"+tool, "close", "取消", p, false).OnClick(func() {
				request.userCancelled = true
				request.cancel()
				s.settingsUnit.state.settingsOutput = "已请求取消登录操作，正在等待进程清理。"
			})
			return
		}
	}
	status := s.settingsUnit.state.settingsCLIStatus[tool]
	authState := mapString(status, "authenticationState")
	if authState == "" || authState == "NOT_CHECKED" {
		if dataBool(status, "authenticated") {
			authState = "AUTHENTICATED"
		} else if authState == "" {
			if _, checked := status["authenticated"].(bool); checked {
				if mapString(status, "authenticationError") != "" {
					authState = "CHECK_FAILED"
				} else {
					authState = "LOGIN_REQUIRED"
				}
			}
		}
	}
	statusLabel, statusColor := "未检查", p.muted
	switch authState {
	case "AUTHENTICATED":
		statusLabel, statusColor = "已登录"+cliIdentitySuffix(status), p.green
	case "LOGIN_REQUIRED":
		statusLabel, statusColor = "尚未登录", p.muted
	case "CHECK_FAILED":
		statusLabel, statusColor = "登录状态读取失败", p.amber
	case "NOT_INSTALLED":
		statusLabel, statusColor = "CLI 未安装", p.amber
	case "NOT_CHECKED":
		statusLabel, statusColor = "未检查", p.muted
	}
	settingsToolStatusRow(p, "登录状态", statusLabel, statusColor)
	if errorText := mapString(status, "authenticationError"); errorText != "" {
		settingsToolStatusRow(p, "登录检查", errorText, p.amber)
	}
	if authState != "AUTHENTICATED" && authState != "NOT_INSTALLED" {
		actionButton("cli-auth-start-"+tool, "launch", "登录 Meegle CLI", p, true).OnClick(func() {
			s.act("cli.auth.start", "", "", "", "", "", map[string]any{"tool": "meegle", "host": "project.feishu.cn"})
		})
	}
	if session := s.settingsUnit.state.settingsCLISessions[tool]; len(session) > 0 {
		state := mapString(session, "state")
		if tool == "meegle" {
			label("设备码状态："+cliAuthStateLabel(state), 10, cliAuthStateColor(state, p))
		}
		if userCode := mapString(session, "userCode"); userCode != "" {
			label("验证码："+userCode, 15, p.text).Style(style.FontWeight(600)).Selectable()
		}
		if url := mapString(session, "authorizationUrl"); url != "" {
			ui.Row().Style(style.Gap(7)).Children(func() {
				actionButton("cli-auth-open-"+tool, "launch", "打开授权页", p, false).OnClick(func() {
					mygo.Shell.OpenExternal(url)
				})
				actionButton("cli-auth-copy-"+tool, "copy", "复制授权链接", p, false).OnClick(func() {
					s.copyTextToClipboard(c, url, "授权链接已复制")
				})
				{
					userCode := mapString(session, "userCode")
					if userCode != "" {
						actionButton("cli-auth-copy-code-"+tool, "copy", "复制验证码", p, false).OnClick(func() {
							s.copyTextToClipboard(c, userCode, "验证码已复制")
						})
					}
				}
			})
		}
		if tool == "meegle" && dataInt64(session, "expiresAtEpochMillis") > 0 {
			renderSettingsCLIAuthRemaining(p, c, session)
		}
		if errorText := mapString(session, "error"); errorText != "" {
			label(errorText, 10, p.amber).Style(style.LineHeight(1.4)).Selectable()
		}
		if state == "AUTHORIZATION_PENDING" || state == "CONFIRMING" {
			ui.Row().Style(style.Gap(7)).Children(func() {
				actionButton("cli-auth-check-"+tool, "refresh", "检查授权状态", p, false).OnClick(func() {
					s.act("cli.auth.session", "", "", "", "", "", map[string]any{"tool": tool, "sessionId": mapString(session, "sessionId")})
				})
				actionButton("cli-auth-cancel-"+tool, "close", "取消登录", p, false).OnClick(func() {
					s.settingsUnit.stopCLIAuthPoll(tool)
					s.act("cli.auth.cancel", "", "", "", "", "", map[string]any{"tool": tool, "sessionId": mapString(session, "sessionId")})
				})
			})
		}
	}
}

func renderSettingsCLIAuthRemaining(p palette, c *ui.Context, session map[string]any) {
	remaining := ui.NewSignal(cliAuthLinkRemaining(session))
	var cancel func()
	var update func()
	update = func() {
		text := cliAuthLinkRemaining(session)
		remaining.Set(text)
		if text != "0分00秒" {
			cancel = c.After(time.Second, update)
		}
	}
	if remaining.Peek() != "0分00秒" {
		cancel = c.After(time.Second, update)
	}
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	ui.Text(func() string { return "授权链接剩余 " + remaining.Get() }).Style(style.FontSize(10), style.TextColor(p.muted))
}

func (s *app) applyCLIAuthResult(action application.Action, result application.ActionResult) {
	data := mapData(result.Data)
	tool := strings.ToLower(firstNonEmpty(mapString(data, "tool"), payloadString(action.Payload, "tool")))
	if tool == "" {
		return
	}
	if s.settingsUnit.state.settingsCLISessions == nil {
		s.settingsUnit.state.settingsCLISessions = make(map[string]map[string]any)
	}
	s.settingsUnit.state.settingsCLISessions[tool] = data
	s.settingsUnit.state.settingsOutput = result.Message
	if action.Kind == "cli.auth.start" {
		if url := mapString(data, "authorizationUrl"); url != "" {
			mygo.Shell.OpenExternal(url)
		}
	}
	state := mapString(data, "state")
	if state == "AUTHORIZATION_PENDING" || state == "CONFIRMING" {
		s.scheduleCLIAuthPoll(tool, data)
	} else {
		s.settingsUnit.stopCLIAuthPoll(tool)
	}
	if state == "AUTHENTICATED" {
		if tool == "meegle" {
			s.clearMeegleSessionViews()
		}
		s.act("cli.status", "", "", "", "", "", map[string]any{"tool": tool})
	}
}

func (s *app) scheduleCLIAuthPoll(tool string, session map[string]any) {
	s.settingsUnit.stopCLIAuthPoll(tool)
	delay := time.Second
	if tool == "meegle" {
		seconds := dataInt64(session, "pollingIntervalSeconds")
		if seconds < 1 {
			seconds = 2
		}
		if seconds > 60 {
			seconds = 60
		}
		delay = time.Duration(seconds) * time.Second
	}
	sessionID := mapString(session, "sessionId")
	if s.settingsUnit.state.settingsAuthPollTimers == nil {
		s.settingsUnit.state.settingsAuthPollTimers = make(map[string]*time.Timer)
	}
	s.settingsUnit.state.settingsAuthPollTimers[tool] = time.AfterFunc(delay, func() {
		if s.win == nil || s.win.IsDestroyed() {
			return
		}
		s.postDesktop(s.win, func() {
			current := s.settingsUnit.state.settingsCLISessions[tool]
			if mapString(current, "sessionId") != sessionID || (mapString(current, "state") != "AUTHORIZATION_PENDING" && mapString(current, "state") != "CONFIRMING") {
				return
			}
			s.act("cli.auth.poll", "", "", "", "", "", map[string]any{"tool": tool, "sessionId": sessionID})
		})
	})
}

func (s *settingsController) stopCLIAuthPoll(tool string) {
	if timer := s.state.settingsAuthPollTimers[tool]; timer != nil {
		timer.Stop()
		delete(s.state.settingsAuthPollTimers, tool)
	}
}

func cliAuthStateLabel(state string) string {
	return map[string]string{"AUTHORIZATION_PENDING": "等待浏览器授权", "CONFIRMING": "正在确认登录", "AUTHENTICATED": "已登录", "EXPIRED": "授权已过期", "FAILED": "授权失败", "CANCELLED": "已取消"}[state]
}

func cliAuthStateColor(state string, p palette) style.Color {
	if state == "AUTHENTICATED" {
		return p.green
	}
	if state == "FAILED" || state == "EXPIRED" || state == "CANCELLED" {
		return p.amber
	}
	return p.blue
}

func cliIdentitySuffix(status map[string]any) string {
	return map[bool]string{true: " · " + firstNonEmpty(mapString(status, "brand"), mapString(status, "host")), false: ""}[firstNonEmpty(mapString(status, "brand"), mapString(status, "host")) != ""]
}

func (s *app) cliSettingsTarget() (tool, title, pathKey string) {
	if s.settingsUnit.state.settingsPage != "cli-tools" && settingsCLIToolFromPage(s.settingsUnit.state.settingsPage) == "" {
		return "", "", ""
	}
	tool = s.currentSettingsCLITool()
	return tool, settingsCLITitle(tool), tool + "ExecutablePath"
}
