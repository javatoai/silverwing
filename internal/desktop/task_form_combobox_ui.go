package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func taskComboboxInputStyle(p palette, height float32) style.Attr {
	return style.Of(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.Height(height),
		style.Padding(0, 30, 0, 9), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8))
}

func taskComboboxPopupStyle(p palette, maxHeight float32) style.Attr {
	return style.Of(style.Padding(4), style.MaxHeight(maxHeight), style.Background(p.surface),
		style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9),
		style.Shadow(style.BoxShadow{Y: 5, Blur: 16, Color: style.RGBA(0, 0, 0, .14)}))
}

func taskComboboxOptionStyle(p palette) style.Attr {
	return style.Of(style.Width(style.Fill), style.Height(32), style.Padding(0, 9), style.Radius(6),
		style.Checked(style.Background(p.selected)))
}

func drawTaskComboboxChevron(input ui.Element, p palette) {
	input.DrawOver(func(draw *ui.Painter, rect ui.Rect) {
		var arrow ui.Path
		x, y := rect.X+rect.W-17, rect.Y+rect.H/2
		arrow.MoveTo(x-4, y-2).LineTo(x, y+2).LineTo(x+4, y-2)
		draw.StrokePath(&arrow, 1.5, p.muted)
	})
}
