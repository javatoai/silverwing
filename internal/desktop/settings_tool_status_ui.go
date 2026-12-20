package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// settingsToolStatusRow keeps status details compact and readable without
	// making each value look like another card.
)

func settingsToolStatusRow(p palette, name, value string, color s.Color) {
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(10), s.Align(s.Start)).Children(func() {
		label(name, 10, p.muted).Style(s.Width(112), s.NoShrink(true), s.Wrap(true))
		label(value, 11, color).Style(s.Grow(1), s.MinWidth(0), s.Wrap(true)).Selectable()
	})
}

func settingsToolAvailability(status map[string]any, p palette) (string, s.Color) {
	installed, checked := status["installed"].(bool)
	if !checked {
		return "未检查", p.muted
	}
	if installed {
		return "可用", p.green
	}
	return "不可用", p.amber
}

func developmentToolStatusLabel(status map[string]any, p palette) (string, s.Color) {
	exists, checked := status["exists"].(bool)
	if !checked {
		return "未检查", p.muted
	}
	configured, _ := status["configured"].(bool)
	if configured {
		if exists {
			return "已配置", p.green
		}
		return "路径不存在", p.amber
	}
	if exists {
		return "自动检测可用", p.green
	}
	return "未检测到", p.amber
}
