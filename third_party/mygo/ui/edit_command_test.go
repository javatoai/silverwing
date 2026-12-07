package ui

import "testing"

func TestFocusedCustomEditCommandAndNativeFallback(t *testing.T) {
	var copies int
	view := NewTester(func() {
		Column().Children(func() {
			Button("Page").OnEditCommand(func(name string, run bool) bool {
				if name != "copy" {
					return false
				}
				if run {
					copies++
				}
				return true
			})
			TextInput(NewSignal("Keep the regular clipboard")).Label("Input").
				OnEditCommand(func(string, bool) bool { return false })
		})
	}, 420, 200)
	if err := view.Click("Page"); err != nil {
		t.Fatal(err)
	}
	if !view.e.command("copy", false) || copies != 0 {
		t.Fatalf("query ran edit command or left it unavailable: copies=%d", copies)
	}
	if !view.Command("copy") || copies != 1 {
		t.Fatalf("copy did not reach the focused page exactly once: copies=%d", copies)
	}
	if err := view.Click("Input"); err != nil {
		t.Fatal(err)
	}
	view.Key(Cmd, KeyA)
	if !view.Command("copy") || view.Clipboard() != "Keep the regular clipboard" || copies != 1 {
		t.Fatalf("native editor fallback got clipboard %q, copies=%d", view.Clipboard(), copies)
	}
}
