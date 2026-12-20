package desktop

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestOverflowMenuFocusFollowsInteraction(t *testing.T) {
	const (
		trigger = "更多操作"
		first   = "第一项"
		second  = "第二项"
		outside = "其他控件"
	)
	s := &app{}
	var chosen string
	var opener ui.Element
	p := colors(false)
	tester := ui.NewTester(func() {
		setTheme(false)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16)).Children(func() {
			opener = ui.ButtonBase().Style(style.Width(34), style.Height(34))
			s.renderOverflowMenu(p, opener, "focus-fixture", trigger, false, ui.Placement{Side: ui.SideBottom}, func(menu *overflowMenuBuilder) {
				menu.Item("first", first).OnChoose(func() { chosen = first })
				menu.Item("second", second).OnChoose(func() { chosen = second })
			})
			ui.Spacer().Style(style.Grow(1))
			ui.Button(outside)
		})
	}, 440, 260)

	if err := tester.Click(trigger); err != nil {
		t.Fatal(err)
	}
	if !tester.Focused(first) || overlayFocusBorderPainted(t, tester, first, p.blue) {
		t.Fatal("pointer opening did not silently focus the first menu item")
	}
	if err := tester.Click(first); err != nil {
		t.Fatal(err)
	}
	tester.Advance(time.Second)
	if chosen != first || !tester.Focused(trigger) || overlayFocusBorderPainted(t, tester, trigger, p.blue) || overflowMenuHasTriggerTip(tester, trigger) {
		t.Fatal("pointer selection left a keyboard indicator on the restored trigger")
	}

	if err := tester.Click(trigger); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyEscape)
	if !tester.Focused(trigger) || !overlayFocusBorderPainted(t, tester, trigger, p.blue) {
		t.Fatalf("keyboard dismissal did not show the restored trigger's focus: focused=%t, visible=%t, menu=%t",
			tester.Focused(trigger), opener.FocusVisible(), tester.HasText(first))
	}
	tester.Key(0, ui.KeyDown)
	if !tester.Focused(first) || !overlayFocusBorderPainted(t, tester, first, p.blue) {
		t.Fatal("keyboard opening did not visibly focus the first menu item")
	}
	tester.Key(0, ui.KeyDown)
	tester.Key(0, ui.KeyEnter)
	if chosen != second || !tester.Focused(trigger) || !overlayFocusBorderPainted(t, tester, trigger, p.blue) {
		t.Fatal("keyboard selection lost navigation or the focus indicator")
	}

	if err := tester.Click(trigger); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click(outside); err != nil {
		t.Fatal(err)
	}
	if !tester.Focused(outside) || tester.HasText(first) || overlayFocusBorderPainted(t, tester, trigger, p.blue) || overflowMenuHasTriggerTip(tester, trigger) {
		t.Fatal("outside click did not leave focus on the clicked control")
	}
	if err := tester.Hover(trigger); err != nil {
		t.Fatal(err)
	}
	tester.Advance(100 * time.Millisecond)
	if overflowMenuHasTriggerTip(tester, trigger) {
		t.Fatal("normal pointer tooltip appeared without its delay")
	}
	tester.Advance(700 * time.Millisecond)
	if !overflowMenuHasTriggerTip(tester, trigger) {
		t.Fatal("normal pointer tooltip did not reappear after hovering")
	}
}

func overflowMenuHasTriggerTip(tester *ui.Tester, title string) bool {
	count := 0
	for _, text := range tester.Texts() {
		if text == title {
			count++
		}
	}
	return count > 1
}

func overlayFocusBorderPainted(t *testing.T, tester *ui.Tester, label string, border style.Color) bool {
	t.Helper()
	rect, ok := tester.Find(label)
	if !ok {
		t.Fatalf("focus target %q is missing", label)
	}
	frame := tester.Image()
	want := color.RGBA{R: border.R, G: border.G, B: border.B, A: border.A}
	for y := max(0, int(rect.Y)-2); y < min(frame.Bounds().Max.Y, int(rect.Y+rect.H)+2); y++ {
		for x := max(0, int(rect.X)-2); x < min(frame.Bounds().Max.X, int(rect.X+rect.W)+2); x++ {
			if frame.RGBAAt(x, y) == want {
				return true
			}
		}
	}
	return false
}
