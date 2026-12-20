package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type taskServiceChoiceRowProps struct {
	key, name, detail string
	buttonLabel       string
	selected, active  bool
	disabled          bool
	onClick           func()
	onSelectionChange func(bool)
	read              func() taskServiceChoiceVisual
}

type taskServiceChoiceVisual struct {
	detail           string
	selected, active bool
	disabled         bool
}

// renderTaskServiceChoiceRow keeps inclusion and editor focus as separate
// controls. Callers may still choose their own row-click semantics.
func renderTaskServiceChoiceRow(p palette, props taskServiceChoiceRowProps) {
	buttonLabel := firstNonEmpty(props.buttonLabel, props.name)
	visual := props.read
	if visual == nil {
		visual = func() taskServiceChoiceVisual {
			return taskServiceChoiceVisual{props.detail, props.selected, props.active, props.disabled}
		}
	}
	background := func() s.Color {
		switch state := visual(); {
		case state.active:
			return p.selected
		case state.selected:
			return p.soft
		default:
			return p.surface
		}
	}
	border := func() s.Color {
		if visual().active {
			return p.blue
		}
		return p.line
	}
	ui.Row().Key(props.key+"-row").Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(5), s.Align(s.Center), s.Padding(4, 6),
		s.Background(background), s.BorderWidth(1), s.BorderColor(border), s.Radius(9),
	).Children(func() {
		checked := ui.NewSignal(visual().selected)
		ui.Watch(func() bool { return visual().selected }, func(selected, _ bool) { checked.Set(selected) })
		ui.Checkbox(checked, "").Key(props.key + "-include").Style(s.NoShrink(true)).
			Disabled(func() bool { return visual().disabled }).Label("选择服务：" + props.name).OnChange(func() {
			if props.onSelectionChange != nil {
				props.onSelectionChange(checked.Peek())
			}
		})
		ui.ButtonBase().Key(props.key+"-focus").Style(s.Direction(s.Horizontal), s.Grow(1), s.MinWidth(0), s.Height(46),
			s.Padding(4, 5), s.Radius(7), s.Background(background),
		).Label(buttonLabel).Tooltip(props.name).Disabled(func() bool { return visual().disabled }).FocusRing(true).
			OnClick(props.onClick).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				label(props.name, 12, p.text).Style(s.FontWeight(600), s.Width(s.Fill), s.SingleLine(true)).Tooltip(props.name)
				detail := func() string { return visual().detail }
				ui.Show(func() bool { return detail() != "" }, func() {
					taskCreationText(detail, 10, p.muted).Style(s.Width(s.Fill), s.SingleLine(true)).Tooltip(detail)
				})
			})
			ui.Show(func() bool { return visual().active }, func() {
				label("正在设置", 10, p.blue).Style(s.NoShrink(true), s.NoWrap(true))
			})
		})
	})
}
