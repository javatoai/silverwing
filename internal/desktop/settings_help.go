package desktop

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var settingsHelpImage = func() *ui.SVG {
	image, err := ui.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 11v6M12 7h.01"/></svg>`))
	if err != nil {
		panic(err)
	}
	return image
}()

// Settings help is deliberately separate from settingsMuted: that renderer is
// also used for empty states, progress and content outside the settings pages.
func settingsHelpLabel(p palette, title, help string, size float32, weight int) {
	renderSettingsHelpLabel(p, title, size, weight, func() {
		if strings.TrimSpace(help) != "" {
			settingsHelp(p, title, help)
		}
	})
}

func renderSettingsHelpLabel(p palette, title string, size float32, weight int, help func()) {
	settingsReveal(ui.Row().Style(s.MinWidth(0), s.Gap(4), s.Align(s.Center)), p, title).Children(func() {
		if title != "" {
			label(title, size, p.text).Style(s.FontWeight(s.Weight(weight)), s.MinWidth(0), s.Wrap(true))
		}
		help()
	})
}

func settingsHelp[V ui.StringValue](p palette, title string, help V) {
	button := ui.ButtonBase().Key("settings-help-"+title).Style(s.Width(24), s.Height(24), s.NoShrink(true), s.Radius(6), s.Align(s.Center), s.Justify(s.Center)).
		Label(title + "说明").Description(help).FocusRing(true)
	button.Style(s.Hover(s.Background(p.soft)))
	button.Children(func() {
		ui.Icon(settingsHelpImage).Style(s.Width(16), s.Height(16), s.TextColor(p.muted))
	})
	button.Tooltip(help)
}

func settingsHelpText(parts ...string) string {
	var help []string
	seen := make(map[string]bool)
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" && !seen[part] {
			help = append(help, part)
			seen[part] = true
		}
	}
	return strings.Join(help, "\n\n")
}
