package desktop

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) sidebar(p palette, compact bool) {
	s.renderSidebar(p, func() bool { return compact })
}

func (s *app) renderSidebar(p palette, compact func() bool) {
	shell := s.desktopState()
	ui.Column().Style(
		style.Width(128), style.NoShrink(true), style.Padding(16, 6), style.Gap(4),
		style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(0, 16, 16, 0),
		style.When(compact, style.Width(52), style.Padding(16, 3)),
	).Children(func() {
		ui.Show(func() bool { return !compact() }, func() {
			label("工作空间", 11, p.muted).Style(style.Padding(5, 6))
		})
		ui.For(func() []sidebarNavigationItem {
			items := shell.navItems.Get()
			for i, n := range items {
				if !primaryNavigationItem(n) {
					return items[:i]
				}
			}
			return items
		}, navigationItemKey, func(n sidebarNavigationItem) { s.sidebarButton(p, compact, n) })
		ui.Spacer()
		ui.For(func() []sidebarNavigationItem {
			items := shell.navItems.Get()
			for i, n := range items {
				if !primaryNavigationItem(n) {
					return items[i:]
				}
			}
			return nil
		}, navigationItemKey, func(n sidebarNavigationItem) {
			if n.page == "settings" {
				ui.Show(func() bool { return shell.navigation.Get().codex }, func() {
					ui.DynamicOn(compact, func(compact bool) { s.renderCodexDesktopSidebar(p, compact) })
				})
			}
			s.sidebarButton(p, compact, n)
		})
	})
}

func primaryNavigationItem(n sidebarNavigationItem) bool {
	return n.page == "tasks" || n.page == "progress" || n.page == "requirements"
}

func navigationItemKey(n sidebarNavigationItem) string {
	return n.page
}

func (s *app) sidebarButton(p palette, compact func() bool, n sidebarNavigationItem) {
	shell := s.desktopState()
	active := func() bool {
		page := shell.route.Get().page
		return page == n.page || n.page == "tasks" && (page == "archive" || page == "materials")
	}
	expanded := func() bool { return !compact() }
	compactSelected := func() bool { return compact() && active() }
	hovered := ui.NewSignal(false)
	fg := func() style.Color {
		if active() {
			return p.blue
		}
		return p.text
	}
	bg := func() style.Color {
		if active() {
			return p.selected
		}
		if hovered.Get() {
			return p.soft
		}
		return style.Transparent
	}
	button := ui.ButtonBase().Key("nav-"+n.page).Label(n.name).Style(
		style.Direction(style.Horizontal), style.Width(style.Fill), style.Height(44),
		style.Padding(0, 5), style.Gap(6), style.Radius(13), style.Justify(style.Start), style.Background(bg),
		style.When(func() bool { return n.page == "progress" && expanded() }, style.Gap(3), style.Padding(0, 4)),
		style.When(compact, style.Width(44), style.Height(48), style.AlignSelf(style.Center),
			style.Align(style.Center), style.Justify(style.Center)),
	).OnHover(hovered.Set).OnClick(func() { s.navigateFromSidebar(n.page) }).Tooltip(func() string {
		if compact() {
			return n.name
		}
		return ""
	})
	button.Children(func() {
		ui.Show(expanded, func() {
			ui.Box().Style(style.Width(1), style.Height(24), style.Radius(3), style.When(active, style.Background(p.blue)))
		})
		ui.Icon(icons[n.image]).Style(style.Width(20), style.Height(20), style.NoShrink(true), style.TextColor(fg))
		ui.Show(expanded, func() {
			ui.Text(n.name).Style(style.FontSize(14), style.TextColor(fg), style.MinWidth(0), style.SingleLine(true),
				style.Grow(1), style.When(active, style.FontWeight(600)))
		})
		if n.page == "progress" {
			s.withProgressDashboard(func(v *progressDashboard) {
				v.sidebarBadge(p, compact, compactSelected)
			})
			return
		}
		badge := func() string {
			text, _ := shell.navigation.Get().badge(n.page, compact())
			return text
		}
		ui.Show(func() bool {
			_, shown := shell.navigation.Get().badge(n.page, compact())
			return shown
		}, func() {
			sidebarCountBadge(p, compact, compactSelected, badge).Tooltip(func() string {
				if compact() {
					return ""
				}
				return sidebarBadgeDescription(n.page, badge())
			})
		})
	})
}

func sidebarCountBadge(p palette, compact, compactSelected func() bool, text func() string) ui.Element {
	return ui.Box().Style(style.Padding(2, 4), style.Radius(20), style.Background(p.soft),
		style.When(compact, style.Position(style.Absolute), style.Top(1), style.Right(1)),
		style.When(compactSelected, style.Background(p.blue))).
		Disabled(compact).Children(func() {
		ui.Text(text).Style(style.FontSize(11), style.TextColor(p.muted), style.NoWrap(true),
			style.When(compact, style.FontSize(10)), style.When(compactSelected, style.TextColor(p.surface)))
	})
}

func (v *progressDashboard) sidebarBadge(p palette, compact, compactSelected func() bool) {
	count := ui.NewMemo(func() int {
		if data := v.rows.Get(); data != nil {
			return data.activePlans
		}
		return 0
	})
	ui.Show(func() bool { return count.Get() > 0 }, func() {
		sidebarCountBadge(p, compact, compactSelected, func() string { return fmt.Sprint(count.Get()) }).
			Key("nav-progress-plans").IgnoreInput(true).
			Label(func() string { return fmt.Sprintf("未归档任务待办 %d 条", count.Get()) })
	})
}

func (n desktopNavigationState) badge(page string, compact bool) (string, bool) {
	switch page {
	case "tasks":
		return n.tasks, !compact || n.hasTasks
	case "requirements":
		return n.requirements, true
	case "services":
		return n.services, !compact || n.hasServices
	default:
		return "", false
	}
}

func (s *app) navigateFromSidebar(page string) {
	defer s.refreshDesktop()
	if page == "progress" && (s.page == "tasks" || s.page == "archive") && s.tab == 1 && !s.prepareTaskContentTab(taskProgressTab) {
		return
	}
	if s.tab == taskProjectInstructionsTab && page != s.page && !s.captureProjectInstructionsInput() {
		return
	}
	if s.page == "settings" && !s.leaveSettingsInstructionEditor() {
		return
	}
	s.initialGenbuRoute = false
	s.markReadingInteraction()
	if s.page != "welcome" && page != s.page {
		s.firstRunStep = ""
	}
	if page == "tasks" && (s.page == "archive" || s.taskUnit.currentTask().archived) {
		s.switchTaskIndexCategory(false)
		return
	}
	s.page = page
	switch page {
	case "production":
		s.enterProductionPage()
	case "requirements":
		s.lastResult = ""
	}
}

func sidebarBadgeDescription(page, badge string) string {
	if page == "requirements" {
		if badge == "—" {
			return "所选 Sprint 我的估时总计：暂不可用"
		}
		return "所选 Sprint 我的估时总计：" + badge + " 天"
	}
	return badge + " 项"
}

func (s *app) sidebarBadge(page string, compact bool) (string, bool) {
	switch page {
	case "tasks":
		count := len(s.taskUnit.activeTasks(false))
		return fmt.Sprint(count), !compact || count > 0
	case "requirements":
		return s.requirementsEstimateBadge(), true
	case "services":
		count := len(s.snapshot.Services)
		return fmt.Sprint(count), !compact || count > 0
	default:
		return "", false
	}
}
