package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) settingsDeepSeek(p palette) {
	const tool = "deepseek"
	const title = "DeepSeek 状态"
	group := ui.Column().Key("settings-cli-group-"+tool).Style(style.Width(style.Fill), style.MinWidth(0)).Children(func() {
		status := func() settingsCLIStatusViewKey { return s.settingsCLIStatusViewKey(tool) }
		settingsHelpCardWithActions(p, title, "只检查本机配置，不发送审查请求。优先使用 DeepSeek Harness 账号，未配置时读取 DEEPSEEK_API_KEY。", func() {
			settingsCardAction(p, "deepseek-status-check", "refresh", "重新检测").Disabled(func() bool { return status().checking }).OnClick(func() {
				s.requestSettingsCLIStatus(tool, true)
			})
		}, func() {
			ui.DynamicOn(status, func(v settingsCLIStatusViewKey) {
				fields := s.settingsUnit.state.settingsCLIStatus[tool]
				switch {
				case v.checking:
					settingsToolStatusRow(p, "本机配置", "检测中…", p.muted)
					return
				case v.err != "":
					settingsToolStatusRow(p, "本机配置", "检测失败，请重新检测", p.amber)
					return
				case fields == nil:
					settingsToolStatusRow(p, "本机配置", "未检测", p.muted)
					return
				}
				installed := dataBool(fields, "installed")
				harness, key := dataBool(fields, "harnessReady"), dataBool(fields, "apiKeyConfigured")
				switch {
				case harness:
					settingsToolStatusRow(p, "登录方式", "DeepSeek Harness · 已检测到登录", p.green)
				case key:
					settingsToolStatusRow(p, "登录方式", "API Key · 已配置环境变量", p.green)
				case installed:
					settingsToolStatusRow(p, "登录方式", "未检测到登录，请在 DeepSeek Harness 登录后重新检测", p.amber)
				default:
					settingsToolStatusRow(p, "登录方式", "未配置，请登录 DeepSeek Harness 或设置 DEEPSEEK_API_KEY", p.amber)
				}
				if version := mapString(fields, "version"); version != "" {
					settingsToolStatusRow(p, "Harness 版本", version, p.text)
				}
				if path := mapString(fields, "command"); path != "" {
					settingsToolStatusRow(p, "可执行文件", path, p.text)
				}
				settingsToolStatusRow(p, "模型", mapString(fields, "model"), p.text)
			})
		})
	})
	settingsReveal(group, p, title)
}
