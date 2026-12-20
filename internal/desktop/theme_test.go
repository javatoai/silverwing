package desktop

import (
	"testing"

	"silverwing-go/internal/domain"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestDesktopThemeSwitchesBetweenLightClassicWhiteAndDark(t *testing.T) {
	shell := &desktopShell{appearance: ui.NewSignal(string(domain.ThemeLight))}
	state := &app{}
	var current *ui.Theme
	var rendered palette
	tester := ui.NewTester(func() {
		c := ui.Current()
		state.bindDesktopTheme(c, shell, func() *mygo.Window { return nil })
		ui.Watch(c.Theme, func(theme, _ *ui.Theme) { current = theme })
		ui.DynamicOn(shell.usesClassicWhite, func(classicWhite bool) {
			rendered = desktopPaletteFor(classicWhite)
		})
	}, 400, 300)

	for _, step := range []struct {
		mode       domain.ThemePreference
		background string
		panel      string
		primary    string
	}{
		{domain.ThemeLight, "#E1E4E9", "#EBEDF0", "#31579C"},
		{domain.ThemeClassicWhite, "#F4F7FB", "#FCFDFF", "#356AE6"},
		{domain.ThemeDark, "#0C111B", "#121925", "#356AE6"},
		{domain.ThemeLight, "#E1E4E9", "#EBEDF0", "#31579C"},
	} {
		shell.appearance.Set(string(step.mode))
		tester.Frame()
		if current.Background != style.Hex(step.background) ||
			current.Resolve(rendered.surface) != style.Hex(step.panel) ||
			current.Resolve(desktopPrimaryButton) != style.Hex(step.primary) {
			t.Errorf("%s: background %v, surface %v, primary %v", step.mode, current.Background,
				current.Resolve(rendered.surface), current.Resolve(desktopPrimaryButton))
		}
	}
}

func TestDesktopLightThemeKeepsReadableContrast(t *testing.T) {
	p := colors(false)
	theme := nativeDesktopTheme(false)

	for _, surface := range []struct {
		name  string
		color style.Color
	}{
		{"canvas", p.bg}, {"panel", p.surface}, {"sidebar", p.side}, {"hover", p.soft},
	} {
		if lightness := srgbRelativeLuminance(surface.color); lightness > .86 {
			t.Errorf("%s has relative luminance %.2f; want at most .86", surface.name, lightness)
		}
	}
	for _, pair := range []struct {
		name                   string
		foreground, background style.Color
		minimum                float64
	}{
		{"body text", p.text, p.surface, 4.5},
		{"muted text", p.muted, p.soft, 4.5},
		{"selected navigation", p.blue, p.selected, 4.5},
		{"success badge", p.green, p.greenBg, 4.5},
		{"warning badge", p.amber, p.amberBg, 4.5},
		{"error text", p.danger, p.bg, 4.5},
		{"secondary badge", p.purple, p.purpleBg, 4.5},
		{"primary action", theme.AccentText, theme.Resolve(desktopPrimaryButton), 4.5},
		{"focus indicator", theme.Focus, p.selected, 3},
		{"scrollbar", theme.Scrollbar, p.bg, 3},
	} {
		a, b := srgbRelativeLuminance(pair.foreground), srgbRelativeLuminance(pair.background)
		if contrast := (max(a, b) + .05) / (min(a, b) + .05); contrast < pair.minimum {
			t.Errorf("%s contrast = %.2f; want at least %.1f", pair.name, contrast, pair.minimum)
		}
	}
}
