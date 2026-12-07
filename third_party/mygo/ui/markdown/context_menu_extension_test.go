package markdown

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestViewContextMenuAppendKeepsNativeCopy(t *testing.T) {
	const source = "Some **bold** text.\n\nAnother paragraph."
	const original = "Some **bold** text.\r\n\r\nAnother paragraph."
	calls := 0
	o := &Options{
		ContextMenu: func(m *ui.Menu) {
			m.Separator()
			m.Item("Document action").OnClick(func() { calls++ })
		},
		CopySource: func(start, end int) string {
			if start != 0 || end != len(source) {
				t.Fatalf("copy source range %d:%d", start, end)
			}
			return original
		},
	}
	tt := ui.NewTester(func() { View(source, o) }, 400, 200)
	r, ok := tt.Find("Some bold text.")
	if !ok {
		t.Fatal("first paragraph is missing")
	}
	point := ui.Point{X: r.X + 2, Y: r.Center().Y}
	tt.ClickAt(point)
	tt.Command("selectAll")
	tt.RightClickAt(point)
	for _, label := range []string{"Copy", "Select All", "Copy as Markdown", "Document action"} {
		if !slices.Contains(tt.Menu(), label) {
			t.Fatalf("menu %q", tt.Menu())
		}
	}
	if calls != 0 {
		t.Fatal("action executed on open")
	}
	if err := tt.ChooseMenuItem("Copy as Markdown"); err != nil {
		t.Fatal(err)
	}
	if tt.Clipboard() != original {
		t.Fatalf("copy %q", tt.Clipboard())
	}
	tt.RightClickAt(point)
	if err := tt.ChooseMenuItem("Document action"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("action calls %d", calls)
	}
}
