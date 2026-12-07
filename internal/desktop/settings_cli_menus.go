package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

func (s *app) settingsCLIToolsMenu(p palette, tool, title string) {
	s.overflowMenu(p, "cli-tools-menu-"+tool, title+"更多操作", false, func(menu *overflowMenuBuilder) {
		menu.Item("refresh", "刷新状态").Icon("refresh").OnChoose(func() {
			s.requestSettingsCLIStatus(tool, true)
		})
		status := s.settingsUnit.state.settingsCLIStatus[tool]
		command := firstNonEmpty(mapString(status, "command"), mapString(status, "commandPath"))
		if desktopHasOptionalCLI(tool) {
			command = firstNonEmpty(s.optionalCLIStatus(tool).Command, command)
		}
		s.settingsCLICommandMenuItems(menu, tool, command)
		if (tool == "meegle") && (dataBool(status, "authenticated") || mapString(status, "authenticationState") == "AUTHENTICATED") {
			pending := false
			if s.toolsUnit.state.cliJobs != nil {
				request := s.toolsUnit.state.cliJobs.requests["auth:"+tool]
				pending = request != nil && (request.action.Kind == "cli.auth.start" || request.action.Kind == "cli.auth.logout")
			}
			menu.Separator()
			menu.Separator()
			menu.Item("logout", "退出登录").Icon("user").Disabled(pending).Dangerous().OnChoose(func() {
				s.confirmNative("退出 "+strings.Title(tool)+" 登录", "将执行本机 CLI 的退出登录命令。", "已保存的项目空间配置会保留。", func() {
					s.act("cli.auth.logout", "", "", "", "", "", map[string]any{"tool": tool})
				})
			})
		}
	})
}

func (s *app) settingsCLICommandMenuItems(menu *overflowMenuBuilder, tool, command string) {
	c := ui.Current()
	disabled := s.busy || strings.TrimSpace(command) == ""
	menu.Separator()
	menu.Item("copy-path", "复制命令路径").Icon("copy").Disabled(disabled).OnChoose(func() {
		s.copyTextToClipboard(c, command, "命令路径已复制")
	})
	menu.Item("terminal", "在终端中运行").Icon("terminal").Disabled(disabled).OnChoose(func() {
		s.act("system.cli-terminal", "", "", "", command, "", map[string]any{"tool": tool})
	})
}
