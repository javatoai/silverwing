package desktop

import (
	"strings"

	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const settingsAppearanceStackBreakpoint = 960
const settingsAppearanceSelectBreakpoint = 760

var settingsThemeOptions = []struct {
	value domain.ThemePreference
	label string
}{
	{domain.ThemeSystem, "跟随系统"},
	{domain.ThemeLight, "浅色"},
	{domain.ThemeClassicWhite, "经典白色"},
	{domain.ThemeDark, "深色"},
}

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
	selection := p.selected
	if p.classicWhite {
		selection = style.Hex("#E8EDF5")
	}
	selection = style.LightDark(selection, style.Hex("#273449"))
	settingsAppearanceRow(p, "界面主题", "可跟随系统，或固定为浅色、经典白色、深色。", func(bool) {
		ui.Show(func() bool { return size.Get().Width < settingsAppearanceSelectBreakpoint }, s.settingsAppearanceThemeSelect, func() {
			ui.Row().Style(style.Gap(8)).Children(func() {
				for _, option := range settingsThemeOptions {
					value := string(option.value)
					active := func() bool {
						s.observeSettingsView()
						return strings.EqualFold(s.configString("theme"), value)
					}
					ui.ButtonBase().Key("choice-theme-"+value).Style(style.Height(32), style.Padding(0, 16), style.Radius(8),
						style.BorderWidth(1), style.BorderColor(p.line), style.Hover(style.Background(p.soft)),
						style.When(active, style.Background(selection), style.BorderColor(style.Transparent))).
						Label(option.label).OnClick(func() {
						if !active() {
							s.saveConfigField("theme", value)
						}
					}).Children(func() { label(option.label, 14, p.text).Style(style.NoWrap(true)) })
				}
			})
		})
	})
}

func (s *app) settingsAppearanceThemeSelect() {
	options := make([]string, 0, len(settingsThemeOptions))
	for _, option := range settingsThemeOptions {
		options = append(options, option.label)
	}
	labelForTheme := func() string {
		current := s.configString("theme")
		for _, option := range settingsThemeOptions {
			if strings.EqualFold(current, string(option.value)) {
				return option.label
			}
		}
		return options[0]
	}
	selected := ui.NewSignal(labelForTheme())
	if view := s.settingsUnit.state.view; view != nil {
		ui.Watch(view.published.Get, func(_, _ uint64) { selected.Set(labelForTheme()) })
	}
	ui.Select(selected, options).Key("settings-theme-select").Label("界面主题").Style(style.Width(style.Fill)).OnChange(func() {
		label := selected.Peek()
		for _, option := range settingsThemeOptions {
			if option.label == label {
				value := string(option.value)
				if !strings.EqualFold(s.configString("theme"), value) {
					s.saveConfigField("theme", value)
				}
				return
			}
		}
	})
}
