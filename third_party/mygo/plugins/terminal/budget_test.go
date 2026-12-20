package terminal

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The view's work follows what changed: output changing a row makes and
// paints that row alone, lays nothing out and runs no binding; the
// cursor's blink paints its row; a line scrolling in makes one row, the
// others moving up.
func TestBudget(t *testing.T) {
	loadLib(t)
	term, err := New(Options{Conn: newPipe()})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	tt := newTester(func() { show(term) }, 400, 300)
	var b strings.Builder
	for i := range 10 {
		b.WriteString("line " + itoa(i) + "\r\n")
	}
	term.Feed([]byte(b.String()))
	tt.Frame()
	v := term.v
	if len(v.lines) < 12 {
		t.Fatalf("%d rows", len(v.lines))
	}
	type counts struct{ built, painted, measured, bindings, made int }
	step := func(what string, fn func()) counts {
		t.Helper()
		s0, b0, p0 := tt.Stats(), v.built, v.painted
		fn()
		s := tt.Stats()
		return counts{v.built - b0, v.painted - p0, s.Measured - s0.Measured, s.Bindings - s0.Bindings, s.Made - s0.Made}
	}
	// The cursor hidden, a row written over.
	term.Feed([]byte("\x1b[?25l"))
	tt.Frame()
	got := step("a row written", func() {
		term.Feed([]byte("\x1b[4;1Hchanged"))
		tt.Frame()
	})
	if got != (counts{built: 1, painted: 1}) {
		t.Errorf("writing a row: %+v, want 1 row made and painted, nothing else", got)
	}
	// The cursor shown and blinking, its phase changing.
	term.Feed([]byte("\x1b[?25h\x1b[1 q"))
	tt.Frame()
	got = step("a blink", func() { tt.Advance(blinkPeriod) })
	if got.built != 0 || got.painted != 1 || got.measured != 0 || got.bindings != 0 {
		t.Errorf("the cursor blinking: %+v, want its row painted alone", got)
	}
	// A line scrolling in: one row made, the others moved.
	term.Feed([]byte("\x1b[?25l\x1b[" + itoa(len(v.lines)) + ";1H"))
	tt.Frame()
	got = step("a line", func() {
		term.Feed([]byte("\r\nnew line"))
		tt.Frame()
	})
	if got.built != 1 || got.measured != 0 || got.bindings != 0 || got.made != 0 {
		t.Errorf("a line scrolling in: %+v, want 1 row made, nothing laid out", got)
	}
	// Idle: nothing.
	got = step("idle", func() { tt.Advance(time.Second) })
	if got != (counts{}) {
		t.Errorf("idle: %+v", got)
	}
}

// OnHoverLink follows the link Command is held over, and its end.
func TestOnHoverLink(t *testing.T) {
	loadLib(t)
	var links []string
	term, err := New(Options{Conn: newPipe(), OnHoverLink: func(link string, path bool, at ui.Rect) {
		links = append(links, link)
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Feed([]byte("see https://example.com/page here"))
	tt := newTester(func() { show(term) }, 600, 200)
	x, y := cellCenter(term, 8, 0)
	tt.Move(x, y)
	tt.HoldModifiers(ui.Cmd)
	tt.HoldModifiers(0)
	if want := []string{"https://example.com/page", ""}; !slices.Equal(links, want) {
		t.Errorf("OnHoverLink saw %q, want %q", links, want)
	}
}
