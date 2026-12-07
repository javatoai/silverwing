package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func settingsCard(p palette, title, description string, children func()) {
	settingsCardWithActions(p, title, description, nil, children)
}

func settingsCardWithActions(p palette, title, description string, headerActions, children func()) {
	settingsCardLayout(p, title, description, headerActions, children, false)
}

// Task Codex views also use settingsCard. Opt settings pages in explicitly so
// their compact help never changes task content or its original descriptions.
func settingsHelpCard(p palette, title, description string, children func()) {
	settingsHelpCardWithActions(p, title, description, nil, children)
}

func settingsHelpCardWithActions(p palette, title, description string, headerActions, children func()) {
	settingsCardLayout(p, title, description, headerActions, children, true)
}

func settingsCardLayout(p palette, title, description string, headerActions, children func(), compactHelp bool) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12), s.Background(p.surface), s.BorderWidth(1), s.BorderColor(p.line), s.Radius(12)).Children(func() {
		hasHeading := title != "" || description != ""
		heading := func() {
			if compactHelp {
				settingsHelpLabel(p, title, description, 14, 600)
				return
			}
			if title != "" {
				label(title, 14, p.text).Style(s.FontWeight(600), s.Wrap(true))
			}
			if description != "" {
				label(description, 11, p.muted).Style(s.LineHeight(1.45), s.Wrap(true))
			}
		}
		if hasHeading && headerActions == nil {
			ui.Column().Style(s.Gap(4)).Children(heading)
		} else if hasHeading || headerActions != nil {
			ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Start)).Children(func() {
				if hasHeading {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(heading)
				} else {
					ui.Spacer()
				}
				ui.Box().Style(s.NoShrink(true)).Children(headerActions)
			})
		}
		if hasHeading || headerActions != nil {
			ui.Divider()
		}
		children()
	})
}

func settingsCardAction(p palette, key, image, text string) ui.Element {
	return ui.ButtonBase().Key(key).Style(s.Direction(s.Horizontal), s.NoShrink(true), s.Height(28), s.Padding(0, 10), s.Gap(5),
		s.Align(s.Center), s.Radius(8), s.BorderWidth(1), s.BorderColor(p.line), s.Background(p.surface), s.Hover(s.Background(p.soft))).
		Label(text).FocusRing(true).Children(func() {
		if image != "" {
			icon(image, 14, p.text)
		}
		label(text, 12, p.text).Style(s.NoWrap(true))
	})
}

var settingsAppearanceIcon = func() *ui.SVG {
	icon, err := ui.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3a9 9 0 0 0 0 18h1.3a2.2 2.2 0 0 0 1.6-3.7 2.1 2.1 0 0 1 1.5-3.6H18a3 3 0 0 0 3-3c0-4.8-4-7.7-9-7.7z"/><circle cx="7.5" cy="11.5" r="1"/><circle cx="10.5" cy="7.5" r="1"/><circle cx="15.5" cy="7.5" r="1"/></svg>`))
	if err != nil {
		panic(err)
	}
	return icon
}()

func settingsAppearanceCard(p palette, children func()) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(12), s.Background(p.surface), s.BorderWidth(1), s.BorderColor(p.line), s.Radius(12)).Children(func() {
		ui.Row().Style(s.Gap(11), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(38), s.Height(38), s.Radius(10), s.Background(p.selected), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Icon(settingsAppearanceIcon).Style(s.Width(20), s.Height(20), s.NoShrink(true), s.TextColor(p.blue))
			})
			label("外观", 16, p.text).Style(s.FontWeight(600))
		})
		ui.Divider()
		children()
	})
}

func settingsMuted(p palette, text string) {
	label(text, 11, p.muted).Style(s.LineHeight(1.45))
}
