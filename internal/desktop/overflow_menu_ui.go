package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type overflowMenuState struct {
	openKey string
	menus   map[string]*ui.Signal[bool]
}

func (s *app) mountOverflowMenu(key string) *ui.Signal[bool] {
	if s.overflowMenus == nil {
		s.overflowMenus = &overflowMenuState{menus: make(map[string]*ui.Signal[bool])}
	}
	state := s.overflowMenus
	open := ui.NewSignal(false)
	state.menus[key] = open
	ui.Watch(open.Get, func(value, _ bool) {
		if !value && state.openKey == key && state.menus[key] == open {
			state.openKey = ""
		}
	})
	ui.OnCleanup(func() {
		if state.menus[key] != open {
			return
		}
		delete(state.menus, key)
		if state.openKey == key {
			state.openKey = ""
		}
	})
	return open
}

func (s *app) setOverflowMenuOpen(key string, value bool) {
	state := s.overflowMenus
	if state == nil {
		return
	}
	open := state.menus[key]
	if open == nil {
		return
	}
	if !value {
		open.Set(false)
		return
	}
	if state.openKey != key {
		previous := state.menus[state.openKey]
		state.openKey = key
		if previous != nil {
			previous.Set(false)
		}
	}
	open.Set(true)
}

func (s *app) overflowMenu(p palette, key, title string, disabled bool, build func(*overflowMenuBuilder)) {
	s.overflowMenuOwned(p, key, key, title, disabled, build)
}

// overflowMenuOwned separates the control's element key from the identity of
// the service, file, or other item whose actions the menu opens.
func (s *app) overflowMenuOwned(p palette, triggerKey, ownerKey, title string, disabled bool, build func(*overflowMenuBuilder)) {
	trigger := ui.ButtonBase().Key(triggerKey).Style(
		style.Width(34), style.Height(34), style.Radius(20), style.Align(style.Center), style.Justify(style.Center),
	)
	s.renderOverflowMenu(p, trigger, ownerKey, title, disabled, ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 4}, build)
}

func (s *app) renderOverflowMenu(p palette, trigger ui.Element, ownerKey, title string, disabled bool, placement ui.Placement, build func(*overflowMenuBuilder)) {
	window := ui.Current()
	key := "overflow-" + ownerKey
	open := s.mountOverflowMenu(key)
	openedByPointer := false
	trigger.Role(ui.RoleMenuButton).Label(title).Tooltip(title).Disabled(disabled).Style(
		style.Hover(style.Background(p.soft)),
		style.FocusVisible(style.Background(p.selected), style.BorderWidth(1), style.BorderColor(p.blue)),
		style.When(open, style.Background(p.selected)),
	)
	color := p.text
	if disabled {
		color = p.muted
	}
	trigger.Children(func() { icon("more", 18, color) })
	trigger.OnShortcut(0, ui.KeyDown, func() {
		if !disabled && !open.Peek() {
			openedByPointer = false
			s.setOverflowMenuOpen(key, true)
		}
	})
	trigger.OnClick(func() {
		openedByPointer = window.PointerInteraction()
		s.setOverflowMenuOpen(key, !open.Peek())
	})
	if disabled {
		return
	}
	size := window.Size()
	maxWidth := func() float32 { return max(1, size.Get().Width-20) }
	maxHeight := func() float32 { return max(1, min(480, size.Get().Height-24)) }
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Style(
			style.Width(func() style.Length { return style.Px(min(280, maxWidth())) }),
			style.MaxHeight(func() style.Length { return style.Px(maxHeight() + 12) }),
			style.Padding(5), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12),
			style.Shadow(style.BoxShadow{Y: 6, Blur: 20, Color: style.RGBA(0, 0, 0, 0.18)}),
		)
		menu := &overflowMenuBuilder{
			p: p, key: key, close: func() { open.Set(false) }, firstFocusable: true,
			initialFocus: ui.FocusOptions{WithoutIndicator: openedByPointer},
		}
		ui.ScrollView().Style(style.Width(style.Fill),
			style.MaxHeight(func() style.Length { return style.Px(maxHeight()) }),
		).Children(func() {
			ui.Column().Style(style.Gap(2)).FocusGroup(ui.Vertical).Role(ui.RoleMenu).Label(title).Children(func() {
				if build != nil {
					build(menu)
				}
			})
		})
	}, placement)
}

type overflowMenuBuilder struct {
	native         *ui.Menu
	p              palette
	key            string
	close          func()
	firstFocusable bool
	initialFocus   ui.FocusOptions
	items          int
	separator      bool
}

type overflowMenuItem struct {
	menu      *overflowMenuBuilder
	key       string
	label     string
	icon      string
	disabled  bool
	reason    string
	danger    bool
	checkable bool
	checked   bool
}

func (m *overflowMenuBuilder) Item(key, label string) *overflowMenuItem {
	return &overflowMenuItem{menu: m, key: key, label: label}
}

func (m *overflowMenuBuilder) Separator() {
	if m.items == 0 || m.separator {
		return
	}
	if m.native != nil {
		m.native.Separator()
	} else {
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Margin(4, 8), style.Background(m.p.line))
	}
	m.separator = true
}

func (item *overflowMenuItem) Icon(name string) *overflowMenuItem {
	item.icon = name
	return item
}

func (item *overflowMenuItem) Disabled(disabled bool) *overflowMenuItem {
	item.disabled = disabled
	return item
}

func (item *overflowMenuItem) DisabledReason(reason string) *overflowMenuItem {
	item.disabled = item.disabled || reason != ""
	item.reason = reason
	return item
}

func (item *overflowMenuItem) Dangerous() *overflowMenuItem {
	item.danger = true
	return item
}

func (item *overflowMenuItem) Checked(checked bool) *overflowMenuItem {
	item.checkable = true
	item.checked = checked
	return item
}

func (item *overflowMenuItem) OnChoose(choose func()) {
	m := item.menu
	m.items++
	m.separator = false
	if m.native != nil {
		native := m.native.Item(item.label).ID(item.key).Disabled(item.disabled)
		if image := menuIcon(item.icon); image != nil {
			native.Icon(image)
		}
		if item.reason != "" {
			native.Tooltip(item.reason)
		}
		if item.danger {
			native.Danger()
		}
		if item.checkable {
			native.Checked(item.checked)
		}
		native.OnClick(choose)
		return
	}

	role := ui.RoleMenuItem
	if item.checkable {
		role = ui.RoleMenuItemCheckBox
	}
	button := ui.ButtonBase().Key(m.key+"-item-"+item.key).Role(role).Label(item.label).
		Description(item.reason).Disabled(item.disabled).
		Style(
			style.Direction(style.Horizontal), style.Width(style.Fill), style.Height(34), style.Gap(9), style.Padding(0, 9),
			style.Radius(8), style.Align(style.Center), style.Background(m.p.surface),
			style.Hover(style.Background(m.p.soft)),
			style.FocusVisible(style.Background(m.p.selected), style.BorderWidth(1), style.BorderColor(m.p.blue)),
		)
	if item.checkable {
		button.Checked(item.checked)
	}
	foreground := m.p.text
	if item.disabled {
		foreground = m.p.muted
	} else if item.danger {
		foreground = m.p.danger
	}
	if !item.disabled && m.firstFocusable {
		button.AutoFocus(m.initialFocus)
		m.firstFocusable = false
	}
	button.Children(func() {
		ui.Box().Style(style.Width(16), style.Height(16), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			if icons[item.icon] != nil {
				icon(item.icon, 16, foreground)
			}
		})
		label(item.label, 12, foreground).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true)).
			Tooltip(firstNonEmpty(item.reason, item.label))
		if item.checked {
			icon("check", 15, m.p.blue)
		}
	})
	button.OnClick(func() {
		m.close()
		if choose != nil {
			choose()
		}
	})
}
