package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
)

func TestToastContentMaxHeight(t *testing.T) {
	title := "Copied:\n" + strings.Repeat("synthetic-service / branch 1.2.3.beta-1\n", 40) + "Send to Synthetic QA"
	var c *Context
	view := NewTester(func() { c = Current() }, 1000, 700)
	closed := false
	handle(func() {
		c.AddToast(Toast{Title: title, ContentMaxHeight: 360, Action: "Close",
			Timeout: 4 * time.Second, OnClose: func() { closed = true }})
	})
	view.Frame()
	e := view.e
	var textID nodeID
	view.walkLabeled(title, func(id nodeID) bool {
		if e.n(id).kind != kindText {
			return false
		}
		textID = id
		return true
	})
	if textID == 0 {
		t.Fatal("bounded toast did not retain the entire message")
	}
	scrollID := e.n(textID).parent
	if _, vertical := e.style(scrollID).scrolls(); !vertical {
		t.Fatal("bounded message was not in a vertical scroll area")
	}
	for _, size := range []Size{{Width: 1000, Height: 700}, {Width: 360, Height: 320}} {
		view.Resize(size.Width, size.Height)
		scroller := e.absRect(scrollID)
		action, found := view.Find("Close")
		limit := min(float32(360), size.Height-c.Theme().Space(18))
		if scroller.H > limit+1 || scroller.H <= 0 || scroller.Y < 0 ||
			scroller.Y+scroller.H > size.Height-24 || !found || action.X+1 < scroller.X+scroller.W ||
			action.Y < 0 || action.Y+action.H > size.Height {
			t.Fatalf("invalid scroll bounds or action at %v: %v, %v", size, scroller, action)
		}
	}
	scroller := e.absRect(scrollID)
	view.MoveTo(scroller.Center())
	view.Scroll(scroller.Center(), 0, 100000)
	_, y, _, bottom, _ := e.scrollLimits(scrollID)
	textBox := e.absRect(textID)
	if bottom <= 0 || y != bottom || textBox.Y+textBox.H < scroller.Y+scroller.H-2 ||
		textBox.Y+textBox.H > scroller.Y+scroller.H+2 {
		t.Fatalf("the final recipient line does not reach the viewport: offset %v/%v, text %v, scroll %v", y, bottom, textBox, scroller)
	}
	view.Advance(10 * time.Second)
	if closed {
		t.Fatal("the toast expired while the pointer was over its scroll area")
	}
	view.MoveTo(Point{})
	view.Advance(4 * time.Second)
	if !closed {
		t.Fatal("the toast did not resume its original timeout")
	}
}

func TestTrackedScrollIncludesScrollbarPressBeforeMovement(t *testing.T) {
	state := NewScrollState()
	var scroller Element
	var observed uint64
	view := NewTester(func() {
		Watch(state.InteractionVersion, func(version, _ uint64) { observed = version })
		scroller = ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).TrackScroll(state).KeepScrollbars(true)
		scroller.Children(func() { Box().Style(style.Height(1000), style.NoShrink(true)) })
	}, 200, 200)
	handle(func() { state.ScrollTo(0, 120) })
	view.Frame()
	handle(func() { state.ScrollTo(0, 0) })
	view.Frame()
	if state.InteractionVersion() != 0 {
		t.Fatal("programmatic scroll counted as scrollbar input")
	}

	g := view.e.barGeometry(scroller.node(), scroller.Bounds())
	press := g.v.Center()
	view.Press(press, 0)
	if state.InteractionVersion() != 1 || observed != 1 || state.Y() != 0 {
		t.Fatalf("capturing a thumb should increment once before motion, version %d observed %d offset %v", state.InteractionVersion(), observed, state.Y())
	}
	view.MoveTo(Point{X: press.X, Y: press.Y + 60})
	view.Release(Point{X: press.X, Y: press.Y + 60})
	if state.Y() <= 0 || state.InteractionVersion() != 1 {
		t.Fatalf("moving the thumb should only change the offset, version %d offset %v", state.InteractionVersion(), state.Y())
	}

	g = view.e.barGeometry(scroller.node(), scroller.Bounds())
	track := Point{X: g.vTrack.Center().X, Y: g.vTrack.Y + g.vTrack.H - 4}
	view.Press(track, 0)
	view.Release(track)
	if state.InteractionVersion() != 2 {
		t.Fatalf("pressing the track should also count once, version %d", state.InteractionVersion())
	}
}

func TestTrackedScrollSeesUntrackedDescendantScrollbar(t *testing.T) {
	state := NewScrollState()
	var child Element
	view := NewTester(func() {
		ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).TrackScroll(state).Children(func() {
			child = Box().Style(style.Overflow(style.ScrollX), style.Height(100), style.Width(style.Fill)).KeepScrollbars(true)
			child.Children(func() { Box().Style(style.Width(1400), style.Height(40), style.NoShrink(true)) })
			Box().Style(style.Height(800), style.NoShrink(true))
		})
	}, 600, 300)
	g := view.e.barGeometry(child.node(), child.Bounds())
	press := g.h.Center()
	view.Press(press, 0)
	if state.InteractionVersion() != 1 {
		t.Fatal("tracked ancestor missed a press on its descendant's scrollbar")
	}
	view.MoveTo(Point{X: press.X + 65, Y: press.Y})
	view.Release(Point{X: press.X + 65, Y: press.Y})
	x, _, _, _, _ := view.e.scrollLimits(child.node())
	if x <= 0 || state.Y() != 0 {
		t.Fatalf("child scrollbar did not scroll independently: child %v, ancestor %v", x, state.Y())
	}
}
