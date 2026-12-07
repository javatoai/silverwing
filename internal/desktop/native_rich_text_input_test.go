package desktop

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func richInputView(f *nativeRichTextField, width float32) *ui.Tester {
	return ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			renderNativeRichTextField(setTheme(false), "probe", f)
		})
	}, width, 500)
}

func TestNativeRichInputGeometrySurrogateAndZoom(t *testing.T) {
	f := newNativeRichTextField("甲🙂乙", nil)
	r := ui.TextInputRange{Start: 1, End: 3}
	text, actual := f.TextForRange(r)
	if text != "🙂" || actual != r {
		t.Fatalf("emoji slice %q, range %+v", text, actual)
	}
	f.setSelection(ui.TextInputSelection{Range: ui.TextInputRange{Start: 3, End: 3}})
	f.moveHorizontal(-1, false)
	if f.selection.Range.Start != 1 {
		t.Fatalf("left split surrogate pair: %+v", f.selection)
	}
	f.moveHorizontal(1, false)
	if f.selection.Range.Start != 3 {
		t.Fatalf("right split surrogate pair: %+v", f.selection)
	}
	f.setZoom(1.5)
	bounds, _, ok := f.BoundsForRange(ui.TextInputRange{Start: 3, End: 3})
	index, hit := f.IndexForPoint(ui.Point{X: bounds.X, Y: bounds.Y + bounds.H/2})
	if !ok || !hit || index != 3 {
		t.Fatalf("scaled caret roundtrip got %d at %+v", index, bounds)
	}
}
func TestNativeRichInputCompositionAndCaretRetained(t *testing.T) {
	f := newNativeRichTextField("原稿", nil)
	commits := 0
	f.onReplace = func(start, end int, replacement string) (string, []ui.Span, error) {
		commits++
		if start != 0 || end != 2 {
			t.Fatalf("range [%d,%d) for full replacement", start, end)
		}
		return replacement, nil, nil
	}
	tt := richInputView(f, 380)
	if err := tt.Click("富文本编辑区"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Compose("新", 1)
	if !f.composing || f.text != "原稿" || f.draftText != "新" || commits != 0 {
		t.Fatalf("preedit changed committed text %q or sent %d commits", f.text, commits)
	}
	tt.Type("新稿🙂")
	if f.composing || f.text != "新稿🙂" || f.draftText != f.text || f.selection.Range.Start != 4 || commits != 1 {
		t.Fatalf("composition state %t, committed text %q, caret %d, commits %d", f.composing, f.text, f.selection.Range.Start, commits)
	}
	tt.Resize(180, 500)
	if !tt.Focused("富文本编辑区") || f.selection.Range.Start != 4 {
		t.Fatal("resizing lost focus or caret")
	}
	if len(tt.OwnedWrites()) != 0 {
		t.Fatalf("view wrote to signals while mounting: %v", tt.OwnedWrites())
	}
}
func TestNativeRichInputRetainsRejectedDraftAcrossSameSource(t *testing.T) {
	look := nativeRichSpanStyle{size: 15, weight: 700, color: style.Palette.Text}
	f := newNativeRichTextField("甲", []ui.Span{{Text: "甲", Style: look.attribute()}})
	f.onReplace = func(int, int, string) (string, []ui.Span, error) { return "", nil, errors.New("not committed") }
	f.ReplaceText(nil, "🙂")
	f.setContent("甲", []ui.Span{{Text: "甲", Style: look.attribute()}})
	if f.text != "甲" || f.draftText != "甲🙂" || !f.dirty || f.errorText == "" {
		t.Fatal("rejected draft was discarded on unchanged styled source")
	}
}
