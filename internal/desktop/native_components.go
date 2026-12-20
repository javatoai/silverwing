package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func compactState(text string, p palette) {
	if text == "" {
		text = "未标记"
	}
	bg, fg := statusBadgeColors(text, p)
	ui.Box().Style(s.NoShrink(true), s.Padding(2, 7), s.Radius(20), s.BorderWidth(1), s.BorderColor(p.line), s.Background(bg)).Children(func() { label(text, 11, fg).Style(s.NoWrap(true)) })
}

func statusBadgeColors(text string, p palette) (s.Color, s.Color) {
	return categoryBadgeColors(statusColorCategory(text), p)
}

func categoryBadgeColors(category string, p palette) (s.Color, s.Color) {
	bg, fg := p.soft, p.muted
	switch category {
	case "planning":
		bg, fg = p.selected, p.blue
	case "development":
		bg, fg = p.purpleBg, p.purple
	case "done":
		bg, fg = p.greenBg, p.green
	case "review", "awaiting-submission", "awaiting-test", "testing", "awaiting-acceptance":
		bg, fg = p.amberBg, p.amber
	case "failed":
		fg = p.danger
	}
	return bg, fg
}

func summaryTextButton(key, text string, color s.Color, disabled bool) ui.Element {
	b := ui.ButtonBase().Key(key).Style(s.Padding(0, 2)).Label(text).Tooltip(text).Disabled(disabled)
	b.Children(func() { label(text, 11, color).Style(s.SingleLine(true)) })
	return b
}

func iconButton(key, image, name string, p palette) ui.Element {
	return iconButtonRunning(key, image, name, p, false, false)
}

func primaryActionButton(key, image, text string, p palette, disabled bool) ui.Element {
	b := ui.ButtonBase().Key(key).Label(text).Disabled(disabled).Style(
		s.Direction(s.Horizontal), s.NoShrink(true), s.Height(34), s.Padding(0, 12),
		s.Gap(6), s.Radius(20), s.Align(s.Center),
		s.Background(desktopPrimaryButton),
		s.Hover(s.Background(desktopPrimaryHover)),
		s.Pressed(s.Background(desktopPrimaryPressed)),
		s.FocusVisible(s.BorderWidth(2), s.BorderColor(p.text)),
		s.Disabled(s.Background(p.soft)),
	)
	fg := s.Hex("#FFFFFF")
	if disabled {
		fg = p.muted
	}
	b.Children(func() {
		if image != "" {
			icon(image, 16, fg)
		}
		label(text, 13, fg).Style(s.NoWrap(true))
	})
	return b
}

func iconButtonDisabled(key, image, name string, p palette, disabled bool) ui.Element {
	return iconButtonRunning(key, image, name, p, disabled, false)
}

func iconButtonRunning(key, image, name string, p palette, disabled, running bool) ui.Element {
	b := ui.ButtonBase().Key(key).Label(name).Tooltip(name).Disabled(disabled).Style(
		s.Width(34), s.Height(34), s.Radius(20), s.Align(s.Center), s.Justify(s.Center),
		s.Hover(s.Background(p.soft)), s.FocusVisible(s.BorderWidth(1), s.BorderColor(p.blue)),
		s.Disabled(s.Background(s.Transparent)),
	)
	color := p.text
	if disabled {
		color = p.muted
	}
	if image == "delete" {
		color = p.danger
	}
	b.Children(func() {
		if running {
			ui.Spinner().Style(s.Width(18), s.Height(18), s.TextColor(color)).Label("合并中")
		} else {
			icon(image, 18, color)
		}
	})
	return b
}

func iconGroup(p palette, children func()) {
	ui.Row().Style(s.Padding(2, 3), s.Background(p.surface), s.BorderWidth(1), s.BorderColor(p.line), s.Radius(12)).Children(children)
}

func sectionHeading(p palette, image, title, hint string) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			icon(image, 17, p.muted)
			label(title, 15, p.text).Style(s.FontWeight(600))
		})
		if hint != "" {
			label(hint, 11, p.muted).Style(s.Padding(0, 25))
		}
	})
}
