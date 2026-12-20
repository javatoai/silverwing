package editor

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestDiffSplitDragKeepsGrabPositionAtPaneLimits(t *testing.T) {
	d := &DiffState{Old: NewBuffer("old"), New: NewBuffer("new")}
	tester := ui.NewTester(func() { DiffView(d).Style(style.Width(style.Fill), style.Height(style.Fill)) }, 901, 400)
	divider, ok := tester.Find("Divider")
	if !ok {
		t.Fatal("split diff has no divider")
	}
	grab := divider.Center()
	grab.X++ // Grabbing near the edge of the handle should preserve the offset.
	tester.PressButton(grab, 0, 1)
	defer tester.ReleaseButton(grab, 0)

	tester.MoveTo(ui.Point{X: 20, Y: grab.Y})
	limited, _ := tester.Find("Divider")
	tester.MoveTo(ui.Point{X: 40, Y: grab.Y})
	stillLimited, _ := tester.Find("Divider")
	if math.Abs(float64(stillLimited.X-limited.X)) > .01 {
		t.Fatalf("divider moved from %v to %v while the pointer was still beyond the limit", limited.X, stillLimited.X)
	}

	tester.MoveTo(grab)
	back, _ := tester.Find("Divider")
	if math.Abs(float64(back.X-divider.X)) > .01 {
		t.Fatalf("pointer returned to its original x; divider = %v, want %v", back.X, divider.X)
	}
}

func TestDiffViewerUnequalWidthsKeepWrappedLinesAligned(t *testing.T) {
	common := strings.Repeat("long_source_identifier ", 24)
	for _, ratio := range []float32{.25, .75} {
		d := &DiffState{Old: NewBuffer(common + "\nold\n" + common + "\ntail"),
			New:    NewBuffer(common + "\nnew\ninserted\n" + common + "\ntail"),
			Layout: DiffSplit, SplitPercent: ratio * 100, ExpandUnchanged: true, Wrap: true}
		tester := ui.NewTester(func() { DiffView(d).Style(style.Width(style.Fill), style.Height(style.Fill)) }, 1000, 500)
		tester.Frame()
		old, current := &d.eds[0].view.heights, &d.eds[1].view.heights
		if old.total() != current.total() {
			t.Fatalf("ratio %v produces different side heights: %v vs %v", ratio, old.total(), current.total())
		}
		for _, lines := range [][2]int{{0, 0}, {2, 3}, {3, 4}} {
			if a, b := old.geometry(lines[0]).rows, current.geometry(lines[1]).rows; a != b {
				t.Fatalf("ratio %v misaligned unchanged lines %v: %v vs %v", ratio, lines, a, b)
			}
		}
	}
}

func TestDiffSplitRatioDividerKeepsFractionAndDoubleClickReset(t *testing.T) {
	d := &DiffState{Old: NewBuffer("old"), New: NewBuffer("new"), SplitPercent: 40}
	tester := ui.NewTester(func() { DiffView(d).Style(style.Width(style.Fill), style.Height(style.Fill)) }, 901, 400)
	divider, found := tester.Find("Divider")
	if !found {
		t.Fatal("split diff has no keyboard-accessible divider")
	}
	x, y := divider.X+divider.W/2, divider.Y+divider.H/2
	tester.ClickAt(ui.Point{X: x, Y: y})
	if !tester.Focused("Divider") {
		t.Fatal("click did not focus the divider")
	}
	tester.Key(0, ui.KeyRight)
	if d.SplitPercent <= 40 {
		t.Fatalf("keyboard adjustment did not move the split: %v%%", d.SplitPercent)
	}
	divider, _ = tester.Find("Divider")
	x = divider.X + divider.W/2
	tester.ClickCount(ui.Point{X: x, Y: y}, 2)
	if d.SplitPercent != 50 {
		t.Fatalf("double-click reset split to %v%%, want 50%%", d.SplitPercent)
	}
}

func TestDiffViewportTracksNavigationAndDivider(t *testing.T) {
	d := &DiffState{
		Old:    NewBuffer("head\nold one\nkeep\nold two\ntail\n"),
		New:    NewBuffer("head\nnew one\nkeep\nnew two\ntail\n"),
		Layout: DiffSplit, SplitPercent: 40,
	}
	var observed DiffViewport
	tester := ui.NewTester(func() {
		DiffView(d).Style(style.Width(style.Fill), style.Height(style.Fill))
		ui.Watch(d.Viewport, func(value, _ DiffViewport) { observed = value })
	}, 900, 400)
	if observed.HunkCount != 2 || observed.SplitPercent != 40 {
		t.Fatalf("initial diff viewport: %+v", observed)
	}
	d.GoToHunk(1)
	tester.Frame()
	if observed.Hunk != 1 || !observed.InsideHunk || observed.Cursor <= 0 {
		t.Fatalf("navigation not observed: %+v", observed)
	}
	tester.ClickAt(d.eds[0].r.Center())
	if observed.ActiveSide != DiffOld {
		t.Fatalf("old pane focus not observed: %+v", observed)
	}
	divider, ok := tester.Find("Divider")
	if !ok {
		t.Fatal("native split divider not found")
	}
	tester.ClickAt(divider.Center())
	tester.ClickCount(divider.Center(), 2)
	if observed.SplitPercent != 50 {
		t.Fatalf("divider reset not observed: %+v, actual split=%v viewport=%+v divider=%+v grip=%+v", observed, d.SplitPercent, d.Viewport(), divider, d.grip.Bounds())
	}
}
