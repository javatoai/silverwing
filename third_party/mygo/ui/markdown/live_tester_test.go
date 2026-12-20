package markdown

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

func typeEditorKey(t *ui.Tester, mods ui.Modifiers, key ui.Key, text string) {
	t.KeyPress(mods, key)
	t.Type(text)
	t.KeyRelease(mods, key)
}

func clickEditorAtWith(t *ui.Tester, mods ui.Modifiers, point ui.Point) {
	t.Press(point, mods)
	t.Release(point)
	t.HoldModifiers(0)
}

func clickEditorWith(t *ui.Tester, mods ui.Modifiers, text string) error {
	r, ok := t.Find(text)
	if !ok {
		return fmt.Errorf("editor text %q was not found", text)
	}
	clickEditorAtWith(t, mods, ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	return nil
}
