package desktop

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/platform"
)

const cliBundleComponents = "sw 命令行和 silverwing-tag Skill"

func (s *app) settingsCLIBundle(p palette) {
	description := "在终端维护任务进展、检查和申请工作区、构建并推送测试 Tag。"
	if runtime.GOOS == "windows" {
		description += " 安装时按需加入用户 PATH。"
	}
	status := func() *platform.CLIBundleStatus {
		s.observeSettingsView()
		return s.settingsUnit.state.settingsCLIBundleStatus
	}
	ui.DynamicOn(status, func(current *platform.CLIBundleStatus) {
		settingsCardWithActions(p, "sw 命令行", description, func() {
			if current != nil {
				settingsCLIBundleBadge(p, current.CLIPath != "")
			}
		}, func() {
			if current != nil {
				settingsCLIBundlePath(p, "安装路径", current.DefaultCLIPath)
				settingsCLIBundlePath(p, "PATH 中的其他 sw", current.ExternalCLIPath)
			}
		})
		settingsCardWithActions(p, "silverwing-tag Skill", "", func() {
			if current != nil {
				settingsCLIBundleBadge(p, current.SkillPath != "")
			}
		}, func() {
			path := "~/.agents/skills/silverwing-tag/SKILL.md"
			if current != nil {
				path = firstNonEmpty(current.DefaultSkillPath, path)
			}
			settingsCLIBundlePath(p, "安装路径", path)
		})
	})
	s.settingsCLIBundleFooter(p, status)
	message := func() string { s.observeSettingsView(); return s.settingsUnit.state.settingsOutput }
	ui.Show(func() bool { return message() != "" }, func() {
		ui.Text(message).Style(style.FontSize(12), style.TextColor(p.muted), style.Wrap(true)).Selectable()
	})
}

func settingsCLIBundleBadge(p palette, installed bool) {
	if installed {
		pill("已安装", p)
		return
	}
	pill("未安装", p)
}

func (s *app) settingsCLIBundleFooter(p palette, status func() *platform.CLIBundleStatus) {
	type footerState struct {
		detected, checking, installed bool
	}
	ui.DynamicOn(func() footerState {
		current := status()
		if current == nil {
			return footerState{checking: s.operationKind == "cli.bundle.status" || s.settingsUnit.state.settingsLoaded == ""}
		}
		return footerState{detected: true, installed: current.CLIPath != "" || current.SkillPath != "" || len(current.UninstallTargets) != 0}
	}, func(current footerState) {
		busy := func() bool { s.observeSettingsView(); return s.busy }
		ui.Row().Key("sw-bundle-actions").Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true),
			style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Align(style.Center)).Children(func() {
			if !current.detected {
				if current.checking {
					settingsMuted(p, "正在检测安装状态…")
					return
				}
				actionButton("refresh-sw-cli-status", "refresh", "重新检测", p, false).FocusRing(true).Disabled(busy).OnClick(func() {
					s.settingsUnit.state.settingsOutput = ""
					s.requestCLIBundleStatus()
				})
				return
			}
			installLabel, installIcon := "安装", "plus"
			if current.installed {
				installLabel, installIcon = "重新安装", "refresh"
			}
			actionButton("uninstall-sw-bundle", "delete", "卸载", p, false).
				Label("卸载 " + cliBundleComponents).FocusRing(true).
				Disabled(func() bool {
					active := status()
					return s.busy || active == nil || active.BundleUninstallToken == "" || len(active.UninstallTargets) == 0
				}).
				OnClick(s.confirmCLIBundleUninstall)
			actionButton("install-sw-bundle", installIcon, installLabel, p, true).
				Label(installLabel + " " + cliBundleComponents).FocusRing(true).
				Disabled(busy).OnClick(s.requestCLIBundleInstall)
		})
	})
}

func settingsCLIBundlePath(p palette, caption, path string) {
	if path == "" {
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(3)).Children(func() {
		settingsMuted(p, caption)
		label(path, 12, p.text).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
	})
}

func (s *app) showingCLIBundleSettings() bool {
	return s.page == "settings" && s.settingsUnit.state.settingsPage == "sw-install"
}

func (s *app) requestCLIBundleStatus() {
	if s.showingCLIBundleSettings() && !s.busy {
		s.act("cli.bundle.status", "", "", "", "", "", map[string]any{"settingsCLIBundleHome": s.snapshot.Home})
	}
}

func (s *app) requestCLIBundleInstall() {
	if !s.showingCLIBundleSettings() || s.busy {
		return
	}
	s.settingsUnit.state.settingsOutput = ""
	s.act("cli.bundle.install", "", "", "", "", "", map[string]any{
		"artifact": "all", "confirmed": true, "settingsCLIBundleHome": s.snapshot.Home,
	})
}

func (s *app) confirmCLIBundleUninstall() {
	status := s.settingsUnit.state.settingsCLIBundleStatus
	if s.busy || !s.showingCLIBundleSettings() || status == nil || status.BundleUninstallToken == "" || len(status.UninstallTargets) == 0 {
		return
	}
	home, token := s.snapshot.Home, status.BundleUninstallToken
	current := func() bool {
		next := s.settingsUnit.state.settingsCLIBundleStatus
		return s.showingCLIBundleSettings() && s.snapshot.Home == home && next != nil && next.BundleUninstallToken == token
	}
	if s.showConfirmationDialog("卸载 Silverwing 工具", "只删除以下安装文件。", strings.Join(status.UninstallTargets, "\n"),
		[]confirmationDialogButton{{label: "确认卸载", primary: true}, {label: "取消"}}, 1, 1, func(button int) {
			if button != 0 || !current() {
				return
			}
			s.settingsUnit.state.settingsOutput = ""
			s.act("cli.bundle.uninstall", "", "", "", "", "", map[string]any{
				"artifact": "all", "confirmed": true, "expectedUninstall": token, "settingsCLIBundleHome": home,
			})
		}) {
		s.confirmationDialog.Current = current
	}
}

func (s *app) cliBundleActionRelevant(action application.Action) bool {
	return s.showingCLIBundleSettings() && payloadString(action.Payload, "settingsCLIBundleHome") == s.snapshot.Home
}

func (s *app) applyCLIBundleStatus(action application.Action, result application.ActionResult) {
	if status, ok := result.Data.(platform.CLIBundleStatus); ok && s.cliBundleActionRelevant(action) {
		s.settingsUnit.state.settingsCLIBundleStatus = &status
	}
}

func (s *app) applyCLIBundleInstall(action application.Action, result application.ActionResult) {
	installed, ok := result.Data.(platform.CLIBundleInstallResult)
	if !ok {
		return
	}
	if installed.Replacement == "" {
		s.invalidateLocalSkillsCatalog()
	}
	if !s.cliBundleActionRelevant(action) {
		return
	}
	if installed.Replacement == "" {
		if installed.Status != nil {
			s.settingsUnit.state.settingsCLIBundleStatus = installed.Status
		}
		s.settingsUnit.state.settingsOutput = firstNonEmpty(installed.PATHMessage, result.Message)
		return
	}
	detail := installed.Path
	if installed.Status != nil {
		detail = strings.Join([]string{installed.Status.DefaultCLIPath, installed.Status.DefaultSkillPath}, "\n")
	}
	s.confirmNative("替换已有安装文件", "将重新安装 "+cliBundleComponents+"，并替换有差异的安装文件。", detail, func() {
		if !s.cliBundleActionRelevant(action) {
			return
		}
		action.Payload = map[string]any{
			"artifact": "all", "confirmed": true, "expectedReplacement": installed.Replacement, "settingsCLIBundleHome": s.snapshot.Home,
		}
		s.dispatch(action)
	})
}

func (s *app) applyCLIBundleUninstall(action application.Action, result application.ActionResult) {
	if uninstalled, ok := result.Data.(platform.CLIBundleUninstallResult); ok {
		s.invalidateLocalSkillsCatalog()
		if s.cliBundleActionRelevant(action) {
			s.settingsUnit.state.settingsCLIBundleStatus = &uninstalled.Status
			s.settingsUnit.state.settingsOutput = result.Message
		}
	}
}

func (s *app) applyCLIBundleFailure(action application.Action, err error) bool {
	switch action.Kind {
	case "cli.bundle.install", "cli.bundle.uninstall":
		s.invalidateLocalSkillsCatalog()
	case "cli.bundle.status":
	default:
		return false
	}
	if !s.cliBundleActionRelevant(action) {
		return true
	}
	s.settingsUnit.state.settingsOutput = err.Error()
	if action.Kind != "cli.bundle.status" {
		s.requestCLIBundleStatus()
	}
	s.lastError = err.Error()
	return true
}
