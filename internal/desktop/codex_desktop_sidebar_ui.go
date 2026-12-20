package desktop

import (
	_ "embed"
	"runtime"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/domain"
)

const (
	codexDesktopMenuKey      = "overflow-codex-desktop"
	codexDesktopStartLabel   = "启动 Codex"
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
	if state.waking {
		if state.action == "restart" {
			return "正在以即时唤醒模式重启 Codex…"
		}
		return "正在启动可即时唤醒的 Codex…"
	}
	switch state.action {
	case "start":
		return "正在启动 Codex…"
	case "restart":
		return "正在重启 Codex…"
	case "close":
		return "正在关闭 Codex…"
	}
	if state.read != nil && state.read.intent == codexDesktopReadWake {
		return "正在检查连接…"
	}
	if state.read != nil && (state.read.intent != codexDesktopReadPeriodic || state.status.State == "") {
		return "正在检测 Codex…"
	}
	return ""
}

type codexDesktopViewState struct {
	state                                  *codexDesktopSidebar
	status, title, tooltip, progress, note string
	running, disabled, menuRequested       bool
}

func (s *app) currentCodexDesktopView() codexDesktopViewState {
	state := s.codexDesktop
	if state == nil || state.status.State == "unsupported" || state.watch.Err() != nil {
		return codexDesktopViewState{}
	}
	v := codexDesktopViewState{
		state: state, status: state.status.State, progress: state.progress(),
		title: "检测 Codex", tooltip: "检测 Codex 桌面端",
		note:    firstNonEmpty(state.status.Message, "无法确认 Codex 桌面端状态"),
		running: state.status.State == "running" && state.status.Identity != "",
		disabled: state.action != "" || state.read != nil && state.read.intent != codexDesktopReadPeriodic ||
			s.settingsUnit.state.settingsPickerBusy,
		menuRequested: state.menuRequested,
	}
	switch v.status {
	case "stopped":
		v.title, v.tooltip = "Codex 未运行", ""
	case "running":
		v.title, v.tooltip = "Codex 正在运行", ""
	case "not-installed":
		v.title, v.tooltip = "未安装 Codex", firstNonEmpty(state.status.Message, "未安装 Codex 桌面端")
	case "unknown":
		v.title, v.tooltip = "无法检测 Codex", firstNonEmpty(state.status.Message, "无法检测 Codex 桌面端")
	}
	if v.progress != "" {
		v.title, v.tooltip = v.progress, v.progress
	}
	return v
}

func (s *app) publishCodexDesktopSidebar() {
	if s.codexDesktop != nil && !s.configNestedBool("sidebarVisibility", "codexDesktop", true) {
		s.codexDesktop.menuRequested = false
	}
	if s.codexDesktopView != nil {
		s.codexDesktopView.Set(s.currentCodexDesktopView())
	}
}

func (s *app) renderCodexDesktopSidebar(p palette, compact bool) {
	if s.codexDesktopView == nil {
		s.codexDesktopView = ui.NewSignal(s.currentCodexDesktopView())
	}
	view := s.codexDesktopView
	ui.DynamicOn(func() *codexDesktopSidebar { return view.Get().state }, func(state *codexDesktopSidebar) {
		if state != nil {
			s.mountCodexDesktopSidebar(p, compact, state, view)
		}
	})
}

type codexDesktopPopup struct {
	app                               *app
	context                           *ui.Context
	view                              *ui.Signal[codexDesktopViewState]
	open                              *ui.Signal[bool]
	trigger, panel, first             ui.Element
	overTrigger, overPanel, dismissed bool
	openedByPointer                   bool
}

func (m *codexDesktopPopup) refresh() {
	if !m.trigger.Valid() {
		return
	}
	view := m.view.Peek()
	hovered := m.overTrigger || m.overPanel
	if !hovered {
		m.dismissed = false
	}
	keepHover := (view.running || view.status == "stopped") && !m.dismissed && (hovered || m.panel.FocusWithin())
	if other := m.app.overflowMenus; other != nil && other.openKey != "" && other.openKey != codexDesktopMenuKey {
		keepHover = false
	}
	show := !view.disabled && (view.menuRequested || keepHover)
	if show != m.open.Peek() {
		m.app.setOverflowMenuOpen(codexDesktopMenuKey, show)
	}
}

func (m *codexDesktopPopup) close() {
	m.dismissed = m.overTrigger || m.overPanel
	m.app.setCodexDesktopMenu(false)
	m.app.setOverflowMenuOpen(codexDesktopMenuKey, false)
}

func (m *codexDesktopPopup) activateFirst() {
	if !m.openedByPointer && m.open.Peek() && m.view.Peek().menuRequested && m.first.Valid() {
		m.first.Focus()
	}
}

func (m *codexDesktopPopup) openMenu(byPointer bool) {
	m.openedByPointer = byPointer
	if m.view.Peek().menuRequested {
		m.context.Post(m.activateFirst)
		return
	}
	m.app.setCodexDesktopMenu(true)
}

func (s *app) mountCodexDesktopSidebar(p palette, compact bool, state *codexDesktopSidebar, view *ui.Signal[codexDesktopViewState]) {
	popup := codexDesktopPopup{
		app: s, context: ui.Current(), view: view, open: s.mountOverflowMenu(codexDesktopMenuKey),
	}
	button := ui.ButtonBase().Key("codex-desktop-sidebar").Style(
		style.Direction(style.Horizontal), style.Width(style.Fill), style.Height(44),
		style.Padding(0, 7), style.Gap(6), style.Radius(13), style.Align(style.Center), style.Justify(style.Start),
		style.Hover(style.Background(p.soft)),
		style.When(func() bool { return view.Get().disabled }, style.Opacity(0.6)),
		style.When(func() bool { return view.Get().menuRequested && popup.open.Get() }, style.Background(p.selected)),
	).Role(ui.RoleMenuButton).Label(func() string { return view.Get().title }).Tooltip(func() string { return view.Get().tooltip }).
		Description("打开 Codex 操作菜单。").
		AccessDisabled(func() bool { return view.Get().disabled }).FocusRing(true).FocusRingColor(p.blue)
	popup.trigger = button
	if compact {
		button.Style(style.Height(48), style.Width(44), style.AlignSelf(style.Center), style.Justify(style.Center), style.Padding(0))
	}
	button.Children(func() { renderCodexDesktopIndicator(p, compact, view) })
	button.OnHover(func(hovered bool) {
		popup.overTrigger = hovered
		if hovered {
			popup.refresh()
		} else {
			// Moving into the popup emits the anchor's leave before the panel's enter.
			popup.context.Post(popup.refresh)
		}
	})
	button.OnClick(func() {
		current := view.Peek()
		if current.disabled {
			return
		}
		if current.menuRequested {
			popup.close()
			return
		}
		popup.openMenu(popup.context.PointerInteraction())
	})
	button.OnShortcut(0, ui.KeyDown, func() {
		if !view.Peek().disabled {
			popup.openMenu(false)
		}
	})

	ui.PopoverBase(button, popup.open, func(panel ui.Element) {
		popup.panel = panel
		panel.Key("codex-desktop-actions").Role(ui.RoleGroup).Label("Codex 操作").FocusGroup(ui.Vertical).Style(
			style.Direction(style.Vertical), style.Padding(5), style.Gap(4), style.Align(style.Stretch), style.Background(p.surface),
			style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12),
			style.Shadow(style.BoxShadow{Y: 3, Blur: 12, Color: style.RGBA(0, 0, 0, 0.14)}),
		).OnHover(func(hovered bool) {
			popup.overPanel = hovered
			if !hovered {
				popup.context.Post(popup.refresh)
			}
		}).OnFocusLeave(func() { popup.context.Post(popup.refresh) })
		ui.DynamicOn(func() string {
			v := view.Get()
			if v.running || v.status == "stopped" {
				return v.status
			}
			return ""
		}, func(status string) {
			switch status {
			case "running":
				popup.first = actionButton("codex-desktop-restart", "refresh", codexDesktopRestartLabel, p, false).FocusRing(true).OnClick(func() {
					popup.close()
					s.confirmCodexDesktopRestart(state)
				})
				stop := p
				stop.text = p.danger
				actionButton("codex-desktop-stop", "close", codexDesktopStopLabel, stop, false).FocusRing(true).OnClick(func() {
					v := view.Peek()
					if !v.disabled && v.running {
						popup.close()
						s.runCodexDesktopOperation(state, "close", state.status.Identity)
					}
				})
			case "stopped":
				popup.first = actionButton("codex-desktop-start", "arrow", codexDesktopStartLabel, p, false).FocusRing(true).OnClick(func() {
					v := view.Peek()
					if !v.disabled && v.status == "stopped" {
						popup.close()
						s.runCodexDesktopOperation(state, "start", "")
					}
				})
			default:
				ui.Text(func() string { return view.Get().note }).Style(
					style.FontSize(12), style.TextColor(p.muted), style.MaxWidth(245), style.Padding(4, 9), style.Wrap(true),
				)
				popup.first = actionButton("codex-desktop-retry", "refresh", "重新检测", p, false).FocusRing(true).OnClick(func() {
					s.readCodexDesktopStatus(state, codexDesktopReadRetry)
				})
			}
		})
	}, ui.Placement{Side: ui.SideRight, Align: style.Center})

	ui.Watch(view.Get, func(current, previous codexDesktopViewState) {
		if previous.menuRequested && !current.menuRequested {
			popup.close()
			return
		}
		popup.refresh()
		if current.menuRequested && !previous.menuRequested {
			popup.context.Post(popup.activateFirst)
		}
	})
	ui.Watch(popup.open.Get, func(open, previous bool) {
		if !open && previous {
			popup.overPanel = false
			if !view.Peek().disabled {
				popup.dismissed = popup.overTrigger
			}
			s.setCodexDesktopMenu(false)
		}
	})
}

func renderCodexDesktopIndicator(p palette, compact bool, view *ui.Signal[codexDesktopViewState]) {
	ui.Show(func() bool { return view.Get().progress != "" }, func() {
		ui.Spinner().Style(style.Width(18), style.Height(18), style.TextColor(p.blue))
	}, func() {
		if bitmap := codexDesktopIconBitmap(); bitmap != nil {
			ui.Image(bitmap).Fit(ui.Contain).Style(
				style.Width(28), style.Height(28), style.NoShrink(true),
				style.When(func() bool { return view.Get().status != "running" }, style.Opacity(0.65)),
			)
		}
	})
	if !compact {
		ui.Text("Codex").Style(style.FontSize(14), style.NoWrap(true), style.Grow(1), style.TextColor(p.muted),
			style.When(func() bool { return view.Get().status == "running" }, style.TextColor(p.text)),
		)
	}
	ui.Show(func() bool {
		v := view.Get()
		return (v.running || v.status == "stopped") && v.progress == ""
	}, func() {
		dot := ui.Box().Style(style.Width(8), style.Height(8), style.NoShrink(true), style.Radius(4), style.Background(p.muted),
			style.When(func() bool { return view.Get().running }, style.Background(p.green)))
		if compact {
			dot.Style(style.Position(style.Absolute), style.Top(7), style.Right(6))
		}
	})
}

func (s *app) setCodexDesktopMenu(open bool) {
	if state := s.codexDesktop; state != nil && state.menuRequested != open {
		state.menuRequested = open
		s.publishCodexDesktopSidebar()
	}
}

func (s *app) confirmCodexDesktopRestart(state *codexDesktopSidebar) {
	identity := state.status.Identity
	profile := s.snapshot.Home
	mode := s.codexDesktopLaunchMode()
	current := func() bool {
		return identity != "" && s.codexDesktopCurrent(state) && state.action == "" &&
			state.status.State == "running" && state.status.Identity == identity && s.snapshot.Home == profile &&
			s.codexDesktopLaunchMode() == mode
	}
	if !current() {
		return
	}
	buttons := []confirmationDialogButton{{label: "取消"}, {label: codexDesktopRestartLabel}}
	detail := ""
	if runtime.GOOS == "windows" {
		detail = "如果 Codex 关闭窗口后仍在后台运行，Silverwing 会结束该后台实例。"
	}
	if mode.wake {
		network := "不指定代理"
		if mode.proxy {
			network = "使用代理 " + domain.DefaultCommandProxyURL
		}
		detail = "将以即时唤醒模式重启，" + network + "。部分桌面插件可能不可用。\n" + detail
	}
	if s.showConfirmationDialog(codexDesktopRestartLabel+"？", "这会退出当前 Codex 桌面端，可能中断正在进行的任务。", detail, buttons, 0, 0, func(index int) {
		defer s.publishCodexDesktopSidebar()
		if index == 1 && current() {
			s.runCodexDesktopOperation(state, "restart", identity)
		}
	}) {
		s.confirmationDialog.Current = current
		s.publishCodexDesktopSidebar()
		s.publishConfirmationDialog()
	}
}

func (s *app) renderCodexDesktopNotifications() {
	state := s.codexDesktop
	if state == nil {
		return
	}
	progress := ""
	if state.action != "" {
		progress = state.progress()
	}
	s.operationNotifications.progress("codex-desktop-progress", progress, state.action, "", nil)
	empty := ""
	s.operationNotifications.present("codex-desktop", &empty, &state.failure)
}
