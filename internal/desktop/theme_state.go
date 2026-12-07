package desktop

import (
	"silverwing-go/internal/domain"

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

func (s *app) bindDesktopTheme(c *ui.Context, shell *desktopShell) {
	light, dark := nativeDesktopTheme(false), nativeDesktopTheme(true)
	startDark := s.dark
	ui.Watch(shell.appearance.Get, func(mode, _ string) {
		switch domain.ThemePreference(mode) {
		case domain.ThemeSystem:
			c.SetThemes(light, dark)
		case domain.ThemeDark:
			c.SetTheme(dark)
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
	ui.Watch(func() bool { return c.Theme().Dark }, func(dark, _ bool) {
		s.dark = dark
	})
}
