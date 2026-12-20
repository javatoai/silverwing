package desktop

import (
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func effectiveThemeDark(preference string, systemDark bool) bool {
	switch domain.ThemePreference(preference) {
	case domain.ThemeSystem:
		return systemDark
	case domain.ThemeDark:
		return true
	default:
		return false
	}
}

func (s *app) bindDesktopTheme(c *ui.Context, shell *desktopShell, window func() *mygo.Window) {
	light, dark := nativeDesktopTheme(false), nativeDesktopTheme(true)
	classicWhite := nativeClassicWhiteTheme()
	startDark := s.dark
	ui.Watch(shell.appearance.Get, func(mode, _ string) {
		switch domain.ThemePreference(mode) {
		case domain.ThemeSystem:
			c.SetThemes(light, dark)
		case domain.ThemeDark:
			c.SetTheme(dark)
		case domain.ThemeClassicWhite:
			c.SetTheme(classicWhite)
		case "":
			if startDark {
				c.SetTheme(dark)
			} else {
				c.SetTheme(light)
			}
		default:
			c.SetTheme(light)
		}
	})
	ui.Watch(c.Theme, func(theme, _ *ui.Theme) {
		s.dark = theme.Dark
		// The initial view can run before NewWindow returns its handle.
		c.Post(func() { updateDesktopWindowCaption(window(), c.Theme()) })
	})
}

func (shell *desktopShell) usesClassicWhite() bool {
	return domain.ThemePreference(shell.appearance.Get()) == domain.ThemeClassicWhite
}

func desktopPaletteFor(classicWhite bool) palette {
	if classicWhite {
		return classicWhitePalette
	}
	return desktopPalette
}
