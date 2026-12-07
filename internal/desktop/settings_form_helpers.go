package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"strings"
	"time"
)

func (s *app) settingsConfigPathRow(p palette, key, title, placeholder string, directory bool) {
	value := s.input("setting:"+key, s.configString(key))
	s.settingsPathInput(p, title, placeholder, value, directory, func(path string) {
		s.saveSettingsCLIPath(key, path)
	})
}

func (s *app) settingsPathInput(p palette, title, placeholder string, value *string, directory bool, onChoose func(string)) {
	ui.Column().Style(style.Gap(5)).Children(func() {
		settingsReveal(label(title, 11, p.text), p, title)
		s.settingsPathInputBody(p, title, placeholder, value, directory, onChoose, false)
	})
}

// settingsPathInputBody renders only the input and its actions so settings
// pages can place the field beside a separate title and description.
func (s *app) settingsPathInputBody(p palette, title, placeholder string, value *string, directory bool, onChoose func(string), stacked bool) {
	observe := func() {
		if onChoose != nil {
			s.autosaveSettingsInput("path:"+title, value, onChoose)
		}
	}
	observe()
	input := func() {
		s.settingsTextInput(value).Placeholder(placeholder).OnSubmit(func() { s.flushSettingsAutosaves(true) }).Key("settings-path-"+title).Style(style.Grow(1), style.MinWidth(0), style.Width(style.Fill), style.Height(36)).OnChange(observe)
	}
	browse := func() {
		iconButton("settings-browse-"+title, "folder", "浏览 · "+title, p).OnClick(func() {
			s.pickNativePath(placeholder, *value, directory, nil, func(path string) {
				*value = path
				observe()
			})
		})
	}
	if stacked {
		ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6)).Children(func() {
			input()
			ui.Row().Style(style.Width(style.Fill), style.Gap(7), style.Justify(style.End)).Children(func() {
				browse()
			})
		})
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(7)).Children(func() {
		input()
		browse()
	})
}

// Ordinary settings save after typing pauses, using the existing validation.
func (s *app) settingsTextInputBody(p palette, key, placeholder string, multiline bool, save func(string), stacked bool) {
	value := s.input("setting:"+key, s.configString(key))
	observe := func() { s.autosaveSettingsInput(settingsAutosaveFieldKey(key), value, save) }
	observe()
	input := func() {
		if multiline {
			s.settingsTextArea(value).Key("settings-text-"+key).Style(style.Grow(1), style.MinWidth(0), style.Width(style.Fill), style.Height(100), style.Padding(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).OnChange(observe)
			return
		}
		s.settingsTextInput(value).Placeholder(placeholder).OnSubmit(func() { s.flushSettingsAutosaves(true) }).Key("settings-text-"+key).Style(style.Grow(1), style.MinWidth(0), style.Width(style.Fill), style.Height(36)).OnChange(observe)
	}
	if stacked {
		ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6)).Children(func() {
			input()
		})
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(7), style.Align(style.Center)).Children(func() {
		input()
	})
}

func (s *app) settingsTextRow(p palette, key, title, placeholder string, multiline bool, save func(string)) {
	ui.Column().Style(style.Gap(5)).Children(func() {
		settingsReveal(label(title, 11, p.text), p, title)
		s.settingsTextInputBody(p, key, placeholder, multiline, save, false)
	})
}

func (s *app) settingsChoice(p palette, key, title string, selected bool, choose func()) {
	s.settingsBoundChoice(p, key, title, func() bool { return selected }, choose)
}

func (s *app) settingsBoundChoice(p palette, key, title string, selected func() bool, choose func()) {
	context := ui.Current()
	ui.ButtonBase().Key("choice-"+key).Style(style.Height(32), style.Padding(0, 12), style.Radius(17),
		style.BorderWidth(1), style.BorderColor(p.line),
		style.When(selected, style.Background(p.selected), style.BorderColor(style.Transparent)),
	).Label(title).OnClick(func() {
		if !selected() {
			choose()
			s.refreshDesktop()
		}
	}).Children(func() {
		ui.Text(title).Style(style.FontSize(11), style.NoWrap(true), style.TextColor(func() style.Color {
			if selected() {
				return settingsSelectedTextColor(p, context.Theme().Dark)
			}
			return p.muted
		}))
	})
}

func (s *app) settingsSwitch(p palette, key, title, description string, fallback bool, changed ...func(bool)) {
	s.settingsBoundSwitch(p, key, title, description, func() bool { return s.configBool(key, fallback) }, func(value bool) {
		if len(changed) > 0 {
			changed[0](value)
		} else {
			s.saveConfigField(key, value)
		}
	})
}

func (s *app) settingsNestedSwitch(p palette, objectKey, fieldKey, key, title, description string, fallback bool) {
	s.settingsBoundSwitch(p, key, title, description, func() bool { return s.configNestedBool(objectKey, fieldKey, fallback) }, func(value bool) {
		s.updateConfigObjectField(objectKey, fieldKey, value)
	})
}

func (s *app) settingsBoundSwitch(p palette, key, title, description string, read func() bool, save func(bool)) {
	settingsSwitchRowWithControl(p, title, description, func() {
		s.settingsBoundSwitchControl(key, title, false, read, save)
	})
}

func (s *app) settingsBoundSwitchControl(key, title string, large bool, read func() bool, save func(bool)) ui.Element {
	value := ui.NewSignal(read())
	pending := func() bool {
		s.observeSettingsView()
		return s.busy && s.operationKind == "config.fields.save"
	}
	if view := s.settingsUnit.state.view; view != nil {
		ui.Watch(view.published.Get, func(_, _ uint64) {
			if !pending() {
				value.Set(read())
			}
		})
	}
	return settingsToggle(value, large).Key("settings-switch-" + key).Label(title).Disabled(pending).OnChange(func() {
		save(value.Peek())
		s.refreshDesktop()
	})
}

func (s *app) settingsLocalSwitch(p palette, key, title, description string, value *bool) {
	settingsSwitchRowWithControl(p, title, description, func() {
		s.settingsLocalSwitchControl(key, title, value, false)
	})
}

func (s *app) settingsLocalSwitchPlain(p palette, key, title, description string, value *bool) {
	ui.Row().Style(style.Width(style.Fill), style.MinHeight(48), style.Gap(16), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() { settingsHelpLabel(p, title, description, 14, 600) })
		s.settingsLocalSwitchControl(key, title, value, true)
	})
}

func (s *app) settingsLocalSwitchControl(key, title string, value *bool, large bool) ui.Element {
	v := s.settingsBoolSignal(value)
	return settingsToggle(v, large).Key("settings-switch-" + key).Label(title).OnChange(func() {
		old := *value
		*value = v.Peek()
		s.persistLocalSwitchChange(key, old, value)
		v.Set(*value)
	})
}

// The native Switch's track is fixed at 36×20 in MyGo 1.0. Use its
// SwitchBase for the settings rows with Silverwing's larger track.
func settingsToggle(value *ui.Signal[bool], large bool) ui.Element {
	if !large {
		return ui.Switch(value, "")
	}
	context := ui.Current()
	position := ui.AnimateTo(func() float32 {
		if value.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut})
	toggle := ui.SwitchBase(value).Style(style.Width(52), style.Height(32), style.Radius(16), style.NoShrink(true))
	toggle.Draw(func(p *ui.Painter, rect ui.Rect) {
		theme := p.Theme()
		at := position.Peek()
		off := theme.Resolve(theme.Border).Mix(theme.Resolve(theme.Text), 0.15)
		p.Fill(rect, off.Mix(theme.Resolve(theme.Accent), at), rect.H/2)
		if context.Direction() == ui.RightToLeft {
			at = 1 - at
		}
		const inset float32 = 2
		width := rect.H - 2*inset
		knob := ui.Rect{X: rect.X + inset + at*(rect.W-rect.H), Y: rect.Y + inset, W: width, H: width}
		p.Shadow(knob, width/2, 0, 1, 3, 0, style.RGBA(0, 0, 0, 0.25))
		p.Fill(knob, style.RGB(255, 255, 255), width/2)
	})
	ui.Effect(func() {
		position.Get()
		context.Direction()
		toggle.Repaint()
	})
	return toggle
}

func (s *app) persistLocalSwitchChange(key string, old bool, value *bool) {
	if old == *value {
		return
	}
	if key == "workspace-navigation-collapsed" {
		if err := s.saveNavigationPreference(); err != nil {
			*value = old
			s.lastError = err.Error()
		}
	}
	s.refreshDesktop()
}

func (s *app) settingsSwitchRow(p palette, key, title, description string, value *bool, onChange func()) {
	settingsSwitchRowWithControl(p, title, description, func() {
		s.settingsDraftSwitch(value).Key("settings-switch-" + key).Label(title).OnChange(onChange)
	})
}

func settingsSwitchRowWithControl(p palette, title, description string, control func()) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(11, 13), style.Gap(14), style.Align(style.Center), style.Background(p.soft), style.Radius(9)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Gap(3)).Children(func() {
			settingsHelpLabel(p, title, description, 12, 500)
		})
		control()
	})
}

// Settings controllers retain and validate drafts independently of mounted
// controls. OnChange is the user edit path. Publication only reflects external
// draft changes back into the native widget, without scheduling a second save.
func settingsDraftSignal[T comparable](s *app, draft *T) *ui.Signal[T] {
	signal := ui.NewSignal(*draft)
	if view := s.settingsUnit.state.view; view != nil {
		ui.Watch(view.published.Get, func(_, _ uint64) { signal.Set(*draft) })
	}
	return signal
}

func (s *app) settingsBoolSignal(value *bool) *ui.Signal[bool] {
	return settingsDraftSignal(s, value)
}

func (s *app) settingsTextInput(draft *string) *ui.TextInputElement {
	signal := settingsDraftSignal(s, draft)
	return ui.TextInput(signal).OnChange(func() {
		*draft = signal.Peek()
		s.publishSettingsView()
	})
}

func (s *app) settingsTextArea(draft *string) *ui.TextAreaElement {
	signal := settingsDraftSignal(s, draft)
	return ui.TextArea(signal).OnChange(func() {
		*draft = signal.Peek()
		s.publishSettingsView()
	})
}

func (s *app) settingsDraftSwitch(draft *bool) ui.Element {
	signal := s.settingsBoolSignal(draft)
	return ui.Switch(signal, "").OnChange(func() {
		*draft = signal.Peek()
		s.publishSettingsView()
	})
}

func (s *app) settingsDraftSelect(draft *string, options []string) ui.Element {
	signal := settingsDraftSignal(s, draft)
	return ui.Select(signal, options).OnChange(func() {
		*draft = signal.Peek()
		s.publishSettingsView()
	})
}

func (s *app) settingsBoolInput(key string, initial bool) *bool {
	if s.settingsUnit.state.settingsBoolInputs == nil {
		s.settingsUnit.state.settingsBoolInputs = make(map[string]*bool)
	}
	if value, ok := s.settingsUnit.state.settingsBoolInputs[key]; ok {
		return value
	}
	value := initial
	s.settingsUnit.state.settingsBoolInputs[key] = &value
	return &value
}

func (s *app) localSettingBool(key string, initial bool) *bool {
	return s.settingsBoolInput("local:"+key, initial)
}

func (s *app) developmentToolPath(kind string) string {
	for _, item := range mapsFromArray(s.configArray("developmentTools")) {
		if strings.EqualFold(mapString(item, "type"), kind) {
			return mapString(item, "path")
		}
	}
	return ""
}

func (s *app) saveDevelopmentToolPath(kind, value string) {
	items := mapsFromArray(s.configArray("developmentTools"))
	found := false
	for _, item := range items {
		if strings.EqualFold(mapString(item, "type"), kind) {
			found = true
			if strings.TrimSpace(value) == "" {
				items = removeMapValue(items, item)
			} else {
				item["path"] = strings.TrimSpace(value)
			}
			break
		}
	}
	if !found && strings.TrimSpace(value) != "" {
		items = append(items, map[string]any{"type": kind, "path": strings.TrimSpace(value)})
	}
	s.saveConfigField("developmentTools", items)
}
