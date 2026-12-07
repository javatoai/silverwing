package desktop

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const settingsAppearanceStackBreakpoint = 960
const settingsAppearanceSelectBreakpoint = 760

func settingsAppearanceRow(p palette, title, description string, control func(stacked bool)) {
	renderSettingsAppearanceRow(func() { settingsHelpLabel(p, title, description, 12, 600) }, control)
}

func renderSettingsAppearanceRow(heading func(), control func(stacked bool)) {
	size := ui.Current().Size()
	ui.DynamicOn(func() bool { return size.Get().Width < settingsAppearanceStackBreakpoint }, func(stacked bool) {
		if stacked {
			ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(7), style.Padding(10, 0)).Children(func() {
				heading()
				ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Justify(style.End)).Children(func() {
					control(true)
				})
			})
			return
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(22), style.Padding(10, 0), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Width(230), style.NoShrink(true), style.Gap(3)).Children(heading)
			ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Justify(style.End)).Children(func() {
				control(false)
			})
		})
	})
}

func settingsAppearanceDivider() {
	ui.Divider()
}

// settingsAppearancePathRow lays out the title and help separately from the
// shared path control, preserving the browse and save callbacks.
func (s *app) settingsAppearancePathRow(p palette, title, description, placeholder string, value *string, directory bool, onChoose func(string)) {
	settingsAppearanceRow(p, title, description, func(stacked bool) {
		s.settingsPathInputBody(p, title, placeholder, value, directory, onChoose, stacked)
	})
}

func (s *app) settingsAppearanceTextRow(p palette, key, title, description, placeholder string, save func(string)) {
	settingsAppearanceRow(p, title, description, func(stacked bool) {
		s.settingsTextInputBody(p, key, placeholder, false, save, stacked)
	})
}

func (s *app) settingsAppearanceLocalSwitchRow(p palette, key, title, description string, value *bool) {
	settingsAppearanceRow(p, title, description, func(bool) {
		s.settingsLocalSwitchControl(key, title, value, true)
	})
}

func (s *app) settingsAppearanceNestedSwitchRow(p palette, objectKey, fieldKey, key, title, description string, fallback bool) {
	settingsAppearanceRow(p, title, description, func(bool) {
		s.settingsBoundSwitchControl(key, title, true, func() bool { return s.configNestedBool(objectKey, fieldKey, fallback) }, func(value bool) {
			s.updateConfigObjectField(objectKey, fieldKey, value)
		})
	})
}

func (s *app) settingsAppearanceThemeRow(p palette) {
	size := ui.Current().Size()
	settingsAppearanceRow(p, "界面主题", "选择随系统变化，或固定使用浅色和深色主题。", func(bool) {
		ui.Show(func() bool { return size.Get().Width < settingsAppearanceSelectBreakpoint }, s.settingsAppearanceThemeSelect, func() {
			ui.Row().Style(style.Gap(8)).Children(func() {
				for _, option := range []struct{ value, label string }{{"SYSTEM", "跟随系统"}, {"LIGHT", "浅色"}, {"DARK", "深色"}} {
					active := func() bool {
						s.observeSettingsView()
						return strings.EqualFold(s.configString("theme"), option.value)
					}
					ui.ButtonBase().Key("choice-theme-"+option.value).Style(style.Height(32), style.Padding(0, 16), style.Radius(8),
						style.BorderWidth(1), style.BorderColor(p.line), style.Hover(style.Background(p.soft)),
						style.When(active, style.Background(style.LightDark(style.Hex("#E8EDF5"), style.Hex("#273449"))), style.BorderColor(style.Transparent))).
						Label(option.label).OnClick(func() {
						if !active() {
							s.saveConfigField("theme", option.value)
						}
					}).Children(func() { label(option.label, 14, p.text).Style(style.NoWrap(true)) })
				}
			})
		})
	})
}

func (s *app) settingsAppearanceThemeSelect() {
	options := []string{"跟随系统", "浅色", "深色"}
	labelForTheme := func() string {
		switch strings.ToUpper(s.configString("theme")) {
		case "LIGHT":
			return "浅色"
		case "DARK":
			return "深色"
		default:
			return "跟随系统"
		}
	}
	selected := ui.NewSignal(labelForTheme())
	if view := s.settingsUnit.state.view; view != nil {
		ui.Watch(view.published.Get, func(_, _ uint64) { selected.Set(labelForTheme()) })
	}
	ui.Select(selected, options).Key("settings-theme-select").Style(style.Width(style.Fill)).OnChange(func() {
		value := map[string]string{"跟随系统": "SYSTEM", "浅色": "LIGHT", "深色": "DARK"}[selected.Peek()]
		if value != "" && !strings.EqualFold(s.configString("theme"), value) {
			s.saveConfigField("theme", value)
		}
	})
}
