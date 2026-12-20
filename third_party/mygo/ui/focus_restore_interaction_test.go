package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

func TestPointerInteractionFollowsCurrentDispatch(t *testing.T) {
	var clicks, updates, posted []bool
	var press, move, release bool
	version := NewSignal(0)
	tt := NewTester(func() {
		c := Current()
		Watch(version.Get, func(current, _ int) {
			if current != 0 {
				updates = append(updates, c.PointerInteraction())
			}
		})
		Button("Activate").OnPointer(func(event PointerEvent) {
			switch event.Kind {
			case PointerPress:
				press = c.PointerInteraction()
			case PointerMove:
				move = c.PointerInteraction()
			case PointerRelease:
				release = c.PointerInteraction()
			}
		}).OnClick(func() {
			clicks = append(clicks, c.PointerInteraction())
			version.Set(version.Peek() + 1)
			c.Post(func() { posted = append(posted, c.PointerInteraction()) })
		})
	}, 400, 300)
	at := box(t, tt, "Activate").Center()
	tt.Drag(at, Point{X: at.X + 1, Y: at.Y})
	if !tt.Focused("Activate") || !press || !move || !release {
		t.Fatalf("pointer press=%t move=%t release=%t, focused=%t", press, move, release, tt.Focused("Activate"))
	}
	// Enter and Space still count as keyboard activations when the
	// button was originally focused by a pointer.
	tt.Key(0, KeyEnter)
	tt.Key(0, KeySpace)
	for _, node := range tt.e.accessTree().Nodes {
		if node.Role == platform.RoleButton && node.Label == "Activate" {
			tt.send(platform.SurfaceEvent{Kind: platform.AccessAction, ID: node.ID, Action: platform.AccessPress})
			break
		}
	}
	tt.Frame()
	want := []bool{true, false, false, false}
	if !slices.Equal(clicks, want) || !slices.Equal(updates, want) {
		t.Fatalf("input sources: click=%v updates=%v, want %v", clicks, updates, want)
	}
	if tt.e.ctx.PointerInteraction() || !slices.Equal(posted, []bool{false, false, false, false}) {
		t.Fatalf("pointer context leaked outside input handling: posted=%v", posted)
	}
}

func TestFocusWithoutIndicatorUpdatesSameElementTooltip(t *testing.T) {
	const tip = "The control still has focus"
	var opener Element
	tt := NewTester(func() {
		Column().Style(style.Align(style.Start), style.Padding(40)).Children(func() {
			Button("Open").Tooltip(tip).Ref(&opener).AutoFocus(FocusOptions{WithoutIndicator: true})
		})
	}, 400, 300)
	outside := Point{X: 399, Y: 299}
	tt.MoveTo(outside)
	assert := func(visible bool) {
		t.Helper()
		if !opener.Focused() || opener.FocusVisible() != visible || tt.HasText(tip) != visible {
			t.Fatalf("focus=%t indicator=%t tip=%t, want focus with indicator and tip=%t",
				opener.Focused(), opener.FocusVisible(), tt.HasText(tip), visible)
		}
	}
	assert(false)
	opener.Focus()
	tt.Frame()
	assert(true)
	opener.Focus(FocusOptions{WithoutIndicator: true, PreventScroll: true})
	tt.Frame()
	assert(false)

	tt.Advance(time.Second)
	if err := tt.Hover("Open"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText(tip) {
		t.Fatal("a pointer hover showed the tooltip before its delay")
	}
	tt.Advance(time.Second)
	if !tt.HasText(tip) || opener.FocusVisible() {
		t.Fatal("normal hover should show the tooltip without the keyboard indicator")
	}
	tt.MoveTo(outside)
	assert(false)
}

func TestPopoverPointerDismissRespectsNewFocus(t *testing.T) {
	open := NewSignal(false)
	var anchor, next Element
	tt := NewTester(func() {
		Column().Style(style.Align(style.Start), style.Padding(20), style.Gap(110)).Children(func() {
			anchor = Button("Open").OnClick(func() { open.Set(true) })
			PopoverBase(anchor, open, func(panel Element) {
				panel.Style(style.Width(150), style.Height(50))
				Button("Item").AutoFocus()
			})
			next = Button("Other control")
		})
	}, 400, 300)
	if err := tt.Click("Open"); err != nil || !tt.Focused("Item") {
		t.Fatalf("could not focus popover item: %v", err)
	}
	if err := tt.Click("Other control"); err != nil {
		t.Fatal(err)
	}
	if open.Peek() || !next.Focused() || next.FocusVisible() || anchor.Focused() {
		t.Fatal("the popover should close and leave pointer focus on the clicked control")
	}
}

func TestPopoverEscapeShowsFocusKeptByAnchor(t *testing.T) {
	open := NewSignal(false)
	var anchor Element
	tt := NewTester(func() {
		anchor = Button("Open").OnClick(func() { open.Set(true) })
		PopoverBase(anchor, open, func(panel Element) { Button("Item") })
		Button("Next")
	}, 400, 300)
	if err := tt.Click("Open"); err != nil || !open.Peek() || !anchor.Focused() || anchor.FocusVisible() {
		t.Fatalf("mouse opening did not keep silent focus on the anchor: %v", err)
	}
	tt.Key(0, KeyEscape)
	if open.Peek() || !anchor.FocusVisible() {
		t.Fatal("Escape should close the popover and reveal the anchor's focus")
	}
	tt.Key(0, KeyTab)
	if !tt.Focused("Next") {
		t.Fatal("Tab should continue from the anchor")
	}
}
