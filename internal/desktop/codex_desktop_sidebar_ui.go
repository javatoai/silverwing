package desktop

import (
	_ "embed"
	"runtime"
	"sync"

	"github.com/egoist/mygo/ui"
)

const (
	codexDesktopMenuKey      = "overflow-codex-desktop"
	codexDesktopRestartLabel = "重启 Codex"
	codexDesktopStopLabel    = "停止 Codex"
)

//go:embed assets/codex-desktop.png
var codexDesktopIcon []byte

var codexDesktopIconBitmap = sync.OnceValue(func() *ui.Bitmap {
	bitmap, _ := ui.DecodeBitmap(codexDesktopIcon)
	return bitmap
})

func (state *codexDesktopSidebar) progress() string {
	switch state.action {
	case "start":
		return "正在启动 Codex…"
	case "restart":
		return "正在重启 Codex…"
	case "close":
		return "正在关闭 Codex…"
	}
	if state.read != nil && (state.read.intent != codexDesktopReadPeriodic || state.status.State == "") {
		return "正在检测 Codex…"
	}
	return ""
}

func (s *app) renderCodexDesktopSidebar(c *ui.Context, p palette, compact bool) {
	state := s.codexDesktop
	if state == nil || state.status.State == "unsupported" {
		return
	}
	title, tooltip := "检测 Codex", "检测 Codex 桌面端"
	switch state.status.State {
	case "stopped":
		title, tooltip = "启动 Codex", "启动 Codex"
	case "running":
		title, tooltip = "Codex 正在运行", ""
	case "not-installed":
		title, tooltip = "未安装 Codex", firstNonEmpty(state.status.Message, "未安装 Codex 桌面端")
	case "unknown":
		title, tooltip = "无法检测 Codex", firstNonEmpty(state.status.Message, "无法检测 Codex 桌面端")
	}
	progress := state.progress()
	if progress != "" {
		title, tooltip = progress, progress
	}
	busy := state.action != "" || state.read != nil && state.read.intent != codexDesktopReadPeriodic
	open := s.overflowMenus != nil && s.overflowMenus.openKey == codexDesktopMenuKey
	disabled := busy || s.settingsUnit.state.settingsPickerBusy
	button := ui.ButtonBase(c.Key("codex-desktop-sidebar")).Row().FillWidth().
		Height(44).Padding(0, 7).Gap(6).Radius(13).AlignItems(ui.Center).Justify(ui.Start).
		Label(title).Tooltip(tooltip).Disabled(disabled).FocusRing(true).FocusRingColor(p.blue)
	if state.status.State != "stopped" {
		button.Role(ui.RoleMenuButton).Expanded(false)
	}
	if compact {
		button.Height(48).Width(44).AlignSelf(ui.Center).Center().Padding(0)
	}
	fg, running := p.muted, state.status.State == "running"
	if running {
		fg = p.text
	}
	if open {
		button.Background(p.selected)
	} else if button.Hovered() {
		button.Background(p.soft)
	}
	button.Children(func() {
		if progress != "" {
			ui.Spinner(c).Size(18, 18).TextColor(p.blue)
		} else if bitmap := codexDesktopIconBitmap(); bitmap != nil {
			logo := ui.Image(c, bitmap).Size(28, 28).Shrink(0).Fit(ui.Contain)
			if !running {
				logo.Opacity(0.65)
			}
		}
		if !compact {
			label(c, "Codex", 14, fg).NoWrap().Grow(1)
		}
		if running && progress == "" {
			dot := ui.Box(c).Size(8, 8).Shrink(0).Radius(4).Background(p.green)
			if compact {
				dot.Absolute().Top(7).Right(6)
			}
		}
	})
	if button.Clicked() && !disabled {
		intent := codexDesktopReadActivate
		if open {
			intent = codexDesktopReadDismiss
			state.hoverDismissed = button.Hovered()
			s.setCodexDesktopMenu(false)
		}
		s.readCodexDesktopStatus(state, intent)
	}
	if !disabled && state.status.State != "stopped" {
		button.OnShortcut(0, ui.KeyDown, func() {
			s.readCodexDesktopStatus(state, codexDesktopReadRetry)
		})
	}
	if disabled {
		s.setCodexDesktopMenu(false)
		return
	}
	s.renderCodexDesktopActionPanel(c, p, state, button)
}

func (s *app) renderCodexDesktopActionPanel(c *ui.Context, p palette, state *codexDesktopSidebar, trigger ui.Element) {
	menu := s.overflowMenus
	explicit := menu != nil && menu.openKey == codexDesktopMenuKey
	running := state.status.State == "running" && state.status.Identity != ""
	if !explicit && (!running || menu != nil && menu.openKey != "") {
		return
	}
	if explicit {
		menu.seen = true
	}
	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("codex-desktop-actions")).AttachTo(trigger, ui.AnchorRight, ui.AnchorLeft).
			Padding(5).Gap(4).AlignItems(ui.Stretch).Background(p.surface).
			Border(1, p.line).Radius(12).Shadow(0, 3, 12, 0, ui.RGBA(0, 0, 0, 0.14)).
			Role(ui.RoleGroup).Label("Codex 操作").FocusGroup(ui.Vertical)
		hovered := trigger.Hovered() || panel.Hovered()
		if !hovered {
			state.hoverDismissed = false
		}
		focusInPanel := panel.FocusWithin()
		if !explicit && (state.hoverDismissed || !hovered && !focusInPanel) {
			panel.Hidden(true)
			return
		}
		escape := (explicit || focusInPanel) && panel.OverlayShortcut(0, ui.KeyEscape)
		if escape || explicit && panel.PressedOutside() {
			if escape && focusInPanel {
				trigger.Focus()
			}
			state.hoverDismissed = hovered
			s.setCodexDesktopMenu(false)
			panel.Hidden(true)
			return
		}
		trigger.Expanded(true).Controls(panel)

		var firstAction ui.Element
		panel.Children(func() {
			if !running {
				label(c, firstNonEmpty(state.status.Message, "无法确认 Codex 桌面端状态"), 12, p.muted).MaxWidth(245).Padding(4, 9).Wrap()
				firstAction = actionButton(c, "codex-desktop-retry", "refresh", "重新检测", p, false).FocusRing(true)
				if firstAction.Clicked() {
					s.readCodexDesktopStatus(state, codexDesktopReadRetry)
				}
				return
			}
			firstAction = actionButton(c, "codex-desktop-restart", "refresh", codexDesktopRestartLabel, p, false).FocusRing(true)
			if firstAction.Clicked() {
				s.confirmCodexDesktopOperation(state, "restart", codexDesktopRestartLabel)
			}
			stop := p
			stop.text = p.danger
			if actionButton(c, "codex-desktop-stop", "close", codexDesktopStopLabel, stop, false).FocusRing(true).Clicked() {
				s.confirmCodexDesktopOperation(state, "close", codexDesktopStopLabel)
			}
		})
		if explicit && menu.pendingFocusKey == codexDesktopMenuKey {
			focused := firstAction.Focused()
			firstAction.Focus()
			if focused {
				menu.pendingFocusKey = ""
			}
		}
	})
}

func (s *app) setCodexDesktopMenu(open bool) {
	if open {
		state := s.ensureOverflowMenuState()
		if state.openKey == "" || state.openKey == codexDesktopMenuKey {
			state.openKey, state.pendingFocusKey = codexDesktopMenuKey, codexDesktopMenuKey
		}
	} else if state := s.overflowMenus; state != nil && state.openKey == codexDesktopMenuKey {
		state.openKey, state.pendingFocusKey = "", ""
	}
}

func (s *app) confirmCodexDesktopOperation(state *codexDesktopSidebar, operation, title string) {
	identity := state.status.Identity
	profile := s.snapshot.Home
	current := func() bool {
		return identity != "" && s.codexDesktopCurrent(state) && state.action == "" &&
			state.status.State == "running" && state.status.Identity == identity && s.snapshot.Home == profile
	}
	if !current() {
		return
	}
	buttons := []confirmationDialogButton{{label: "取消"}, {label: title}}
	detail := ""
	if runtime.GOOS == "windows" {
		detail = "如果 Codex 关闭窗口后仍在后台运行，Silverwing 会结束该后台实例。"
	}
	if s.showConfirmationDialog(title+"？", "这会退出当前 Codex 桌面端，可能中断正在进行的任务。", detail, buttons, 0, 0, func(index int) {
		if index == 1 && current() {
			s.runCodexDesktopOperation(state, operation, identity)
		}
	}) {
		s.confirmationDialog.Current = current
	}
}

func (s *app) renderCodexDesktopNotifications(c *ui.Context) {
	state := s.codexDesktop
	if state == nil {
		return
	}
	progress := ""
	if state.action != "" {
		progress = state.progress()
	}
	s.operationNotifications.progress(c, "codex-desktop-progress", progress, state.action, "", nil)
	empty := ""
	s.operationNotifications.present(c, "codex-desktop", &empty, &state.failure)
}
