package desktop

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) observeMeegleProjectPicker() {
	if state := s.settingsUnit.state.meegleProjectCatalog; state != nil && state.pickerOpen && (s.page != "settings" || !s.settingsCLIPageActive("meegle")) {
		s.closeMeegleProjectPicker()
	}
	if state := s.settingsUnit.state.meegleProjectCatalog; state != nil && state.pickerOpen &&
		(state.context.home != s.snapshot.Home || state.context.executable != strings.TrimSpace(s.cliConfiguredPath("meegle"))) {
		s.syncMeegleProjectCatalogContext(state)
		s.closeMeegleProjectPicker()
	}
}

func (s *app) onMeegleProjectPickerWindowFocused() {
	if state := s.settingsUnit.state.meegleProjectCatalog; state != nil && state.pickerOpen && !s.syncMeegleProjectCatalogContext(state) {
		s.closeMeegleProjectPicker()
	}
}

func (s *app) renderMeegleProjectPicker(p palette, anchor ui.Element) {
	c := ui.Current()
	state := s.ensureMeegleProjectCatalogState()
	open := s.settingsBoolSignal(&state.pickerOpen)
	ui.Watch(open.Get, func(visible, _ bool) {
		if !visible && state.pickerOpen {
			s.closeMeegleProjectPicker()
			s.publishSettingsView()
		}
	})
	size := c.Size()
	ui.PopoverBase(anchor, open, func(panel ui.Element) {
		panel.Key("meegle-project-picker").Style(
			style.Width(func() style.Length { return style.Length(min(440, max(1, size.Get().Width-24))) }),
			style.MaxHeight(func() style.Length { return style.Length(max(1, size.Get().Height-24)) }),
			style.Padding(8), style.Gap(6), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10),
			style.Shadow(style.BoxShadow{Y: 5, Blur: 18, Color: style.RGBA(0, 0, 0, .16)})).Label("选择 Meegle 项目空间")
		panel.Children(func() {
			options := func() []meegleProjectPickerOption {
				s.observeSettingsView()
				return filterMeegleProjectPickerOptions(s.meegleProjectPickerOptions(state), state.pickerQuery)
			}
			highlighted := ui.NewSignal(state.pickerHighlight)
			setHighlight := func(i int) {
				state.pickerHighlight = i
				highlighted.Set(i)
			}
			choose := func(opt meegleProjectPickerOption) {
				if state.pickerPendingSave != 0 || s.busy {
					return
				}
				state.pickerSelection = opt.value
				s.submitMeegleProjectPickerSelection(state, opt.project)
				s.refreshDesktop()
			}
			disabled := func() bool {
				s.observeSettingsView()
				return state.pickerPendingSave != 0 || s.busy
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				input := s.settingsTextInput(&state.pickerQuery)
				input.Placeholder("搜索名称、短名或 Key")
				input.Key("meegle-project-picker-search").Style(style.Grow(1), style.MinWidth(0), style.Height(34)).
					Label("搜索 Meegle 项目空间").ReadOnly(disabled)
				input.Element.AutoFocus()
				input.OnFocus(func(focused bool) {
					if focused {
						state.pickerFocusPending = false
					}
				})
				input.OnChange(func() {
					setHighlight(0)
					state.pickerSelection = ""
				})
				input.OnShortcut(0, ui.KeyDown, func() { setHighlight(max(0, min(highlighted.Peek()+1, len(options())-1))) })
				input.OnShortcut(0, ui.KeyUp, func() { setHighlight(max(highlighted.Peek()-1, 0)) })
				input.OnSubmit(func() {
					items, i := options(), highlighted.Peek()
					if i >= 0 && i < len(items) {
						choose(items[i])
					}
				})
				iconButton("meegle-project-picker-refresh", "refresh", "刷新项目目录", p).Disabled(func() bool {
					s.observeSettingsView()
					_, authenticated := s.currentMeegleProjectCatalogIdentity()
					return !authenticated || state.loading || disabled()
				}).OnClick(func() {
					s.requestMeegleProjectCatalog(true)
				})
			})
			s.renderMeegleProjectPickerStatus(p, state, options)
			ui.Show(func() bool {
				s.observeSettingsView()
				_, authenticated := s.currentMeegleProjectCatalogIdentity()
				return authenticated && dataBool(s.settingsUnit.state.settingsCLIStatus["meegle"], "installed")
			}, func() {
				ui.ScrollView().Key("meegle-project-picker-options").Style(style.Width(style.Fill),
					style.MaxHeight(func() style.Length { return style.Length(max(1, min(300, size.Get().Height-150))) })).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(2)).FocusGroup(ui.Vertical).Role(ui.RoleList).Children(func() {
						ui.For(options, func(opt meegleProjectPickerOption) string { return opt.project.ProjectKey }, func(opt meegleProjectPickerOption) {
							active := func() bool {
								list, i := options(), highlighted.Get()
								return i >= 0 && i < len(list) && list[i].project.ProjectKey == opt.project.ProjectKey
							}
							row := ui.ButtonBase().Key("meegle-project-option-"+opt.project.ProjectKey).Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(7),
								style.Hover(style.Background(p.selected)), style.Focused(style.Background(p.selected)), style.When(active, style.Background(p.selected))).
								Role(ui.RoleListItem).Label(opt.value).Disabled(disabled).OnClick(func() { choose(opt) })
							row.Children(func() {
								ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
									label(firstNonEmpty(opt.project.Name, opt.project.SimpleName), 12, p.text).Style(style.SingleLine(true))
									label(opt.project.SimpleName+" · "+opt.project.ProjectKey, 10, p.muted).Style(style.SingleLine(true)).Tooltip(opt.value)
								})
							})
							ui.Watch(active, func(selected, _ bool) {
								if selected && state.pickerShown != opt.value {
									row.ScrollIntoView(ui.ScrollIntoViewOptions{})
									state.pickerShown = opt.value
								}
							})
						})
					})
				})
			})
			ui.Show(func() bool { s.observeSettingsView(); return state.pickerPendingSave != 0 }, func() {
				label("正在添加…", 11, p.muted)
			})
			ui.Show(func() bool { s.observeSettingsView(); return state.pickerSaveError != "" }, func() {
				ui.Text(func() string { s.observeSettingsView(); return state.pickerSaveError }).Style(style.FontSize(11), style.TextColor(p.danger), style.Wrap(true))
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Offset: 4})
}

func (s *app) renderMeegleProjectPickerStatus(p palette, state *meegleProjectCatalogState, options func() []meegleProjectPickerOption) {
	message := func() string {
		s.observeSettingsView()
		_, authenticated := s.currentMeegleProjectCatalogIdentity()
		switch {
		case !dataBool(s.settingsUnit.state.settingsCLIStatus["meegle"], "installed"):
			return "请先配置可用的 Meegle CLI。"
		case !authenticated:
			return "请先登录 Meegle CLI。"
		case state.loading:
			return "正在加载项目目录…"
		case state.error != "":
			return "读取失败：" + state.error
		case state.loaded && len(options()) == 0:
			if state.pickerQuery == "" {
				return s.meegleProjectPickerEmptyMessage(state)
			}
			return "没有匹配的项目。"
		}
		return ""
	}
	ui.Show(func() bool { return message() != "" }, func() {
		ui.Text(message).Style(style.FontSize(11), style.Wrap(true), style.TextColor(func() style.Color {
			s.observeSettingsView()
			if state.error != "" {
				return p.danger
			}
			return p.muted
		}))
	})
}
