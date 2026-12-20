package ui

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

func TestPreciseWheelZoomFallsBackToRetainedScroll(t *testing.T) {
	fill := style.Of(style.Width(style.Fill), style.Height(style.Fill))
	for _, tc := range []struct {
		name    string
		scale   float32
		pinches bool
	}{
		{name: "scroll", scale: 1},
		{name: "scroll with content zoom", scale: 2},
		{name: "pinch", scale: 1, pinches: true},
		{name: "pinch with content zoom", scale: 2, pinches: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			zoomCalls, scrollCalls := 0, 0
			var scrolled ScrollEvent
			view := NewTester(func() {
				Column().Style(fill).OnScroll(func(event ScrollEvent) bool {
					scrollCalls++
					scrolled = event
					return true
				}).Children(func() {
					content := Box().Style(fill)
					if tc.pinches {
						content.OnPinch(func(event Pinch) {
							zoomCalls++
							if math.Abs(float64(event.Scale-1.1)) > 0.001 {
								t.Errorf("pinch scale = %v", event.Scale)
							}
						})
					}
				})
			}, 400, 300)
			view.SetZoom(tc.scale)
			took := view.send(platform.SurfaceEvent{
				Kind: platform.PointerZoom, X: 100, Y: 100, Scale: 1.1,
				DY: -24.75, Mods: platform.Modifiers(Ctrl), Precise: true,
			})
			if !took {
				t.Fatal("precise wheel was not handled")
			}
			if tc.pinches {
				if zoomCalls != 1 || scrollCalls != 0 {
					t.Fatalf("calls: pinch = %d, scroll = %d", zoomCalls, scrollCalls)
				}
				return
			}
			if scrollCalls != 1 || math.Abs(float64(scrolled.DY+24.75/tc.scale)) > 0.001 ||
				scrolled.Mods&Ctrl == 0 || !scrolled.Precise {
				t.Fatalf("wheel payload lost or transformed twice: calls=%d event=%+v", scrollCalls, scrolled)
			}
		})
	}
}

func TestNativePinchDoesNotInventScroll(t *testing.T) {
	scrolls := 0
	view := NewTester(func() {
		Box().Style(style.Width(style.Fill), style.Height(style.Fill)).OnScroll(func(ScrollEvent) bool {
			scrolls++
			return true
		})
	}, 300, 200)
	view.Pinch(Point{X: 20, Y: 20}, 1.2)
	if scrolls != 0 {
		t.Fatal("native pinch without a wheel payload scrolled")
	}
}

func TestMenuItemTooltipLeavesEscapeToMenu(t *testing.T) {
	const tip = "Refresh the requirement list"
	view := NewTester(func() {
		Current().SetMenuPresentation(PopoverMenus)
		Button("Requirement").ContextMenu(func(menu *Menu) { menu.Item("Refresh").Tooltip(tip) })
	}, 240, 260)
	view.Key(0, KeyTab)
	view.Key(Shift, KeyF10)
	view.Advance(time.Second)
	if !view.HasText(tip) {
		t.Fatalf("expected a keyboard-focused item's tooltip, showing %q", view.Texts())
	}
	view.Key(0, KeyEscape)
	if view.HasText(tip) || view.HasText("Refresh") || !view.Focused("Requirement") {
		t.Fatalf("single Escape should dismiss both menu and tooltip and restore focus, showing %q", view.Texts())
	}
}

func TestDrawnContextMenuLongActionsRemainClickable(t *testing.T) {
	for _, tc := range []struct {
		width, height int
		anchor        Point
	}{
		{1168, 854, Point{X: 373, Y: 414}},
		{360, 280, Point{X: 180, Y: 140}},
		{360, 280, Point{X: 330, Y: 250}},
	} {
		chosen := 0
		view := NewTester(func() {
			Current().SetMenuPresentation(PopoverMenus)
			Button("Document").Style(style.Width(style.Fill), style.Height(style.Fill)).ContextMenu(func(menu *Menu) {
				for i := range 35 {
					menu.Item(fmt.Sprintf("Entry %02d", i))
				}
				menu.Item("Live editor")
				menu.Item("Read-only preview")
				menu.Item("Markdown source").OnClick(func() { chosen++ })
			})
		}, float32(tc.width), float32(tc.height))
		view.RightClickAt(tc.anchor)
		first, found := view.Find("Entry 00")
		if !found {
			t.Fatalf("menu did not open in window %dx%d", tc.width, tc.height)
		}
		view.Scroll(first.Center(), 0, 10000)
		for _, label := range []string{"Live editor", "Read-only preview", "Markdown source"} {
			r, found := view.Find(label)
			if !found || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 ||
				r.X+r.W > float32(tc.width)+1 || r.Y+r.H > float32(tc.height)+1 {
				t.Fatalf("action %q outside %dx%d: %v", label, tc.width, tc.height, r)
			}
		}
		if err := view.Click("Markdown source"); err != nil || chosen != 1 {
			t.Fatalf("last action should run once, calls=%d err=%v", chosen, err)
		}
	}
}

func TestDrawnContextMenuCanUseFullViewport(t *testing.T) {
	for _, useViewport := range []bool{false, true} {
		const height = 560
		chosen := 0
		view := NewTester(func() {
			Button("Task").Style(style.Width(style.Fill), style.Height(style.Fill)).PopoverMenu(func(menu *Menu) {
				if useViewport {
					menu.UseViewportHeight()
				}
				for i := range 15 {
					menu.Item(fmt.Sprintf("Entry %02d", i))
				}
				menu.Item("Archive").OnClick(func() { chosen++ })
			})
		}, 640, height)
		view.RightClickAt(Point{X: 290, Y: height / 2})
		trigger, ok := view.e.menuOpen.(*menuTrigger)
		if !ok || trigger.dm == nil {
			t.Fatal("menu did not open")
		}
		panel := trigger.dm.panel.Bounds()
		_, _, _, overflow, _ := view.e.scrollLimits(trigger.dm.panel.node())
		if !useViewport {
			if overflow <= 0 || panel.H > height/2 {
				t.Fatalf("default should still stay on one side: panel %v, overflow %v", panel, overflow)
			}
			continue
		}
		if panel.H <= height/2 || panel.Y < 0 || panel.Y+panel.H > height || overflow > 0 {
			t.Fatalf("option should expose all actions inside the window: panel %v, overflow %v", panel, overflow)
		}
		if err := view.Click("Archive"); err != nil || chosen != 1 {
			t.Fatalf("last action not reachable without scrolling: calls=%d err=%v", chosen, err)
		}
	}
}
