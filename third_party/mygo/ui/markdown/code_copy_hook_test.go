package markdown

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDefaultCodeBlockCopyHookPreservesNativeLayoutAndFailureFeedback(t *testing.T) {
	source := "```go\nraw()\n```\n"
	tester, _ := rvView(t, source, nil)
	tester.SetLocale("en")
	if err := tester.Click("Copy code"); err != nil || tester.Clipboard() != "raw()\n" || !tester.HasText("Copied") {
		t.Fatalf("default code copy: %v, clipboard=%q", err, tester.Clipboard())
	}

	succeed, calls := true, 0
	options := &Options{CopyCode: func(block *CodeBlockView) bool {
		calls++
		if block.Language != "go" || block.Code() != "raw()\n" {
			t.Fatal("native code metadata was lost")
		}
		if succeed {
			ui.Current().WriteClipboard("original()\r\n")
		}
		return succeed
	}}
	tester, _ = rvView(t, source, options)
	tester.SetLocale("en")
	if !tester.HasText("Code, go") || !tester.HasText("raw()") {
		t.Fatal("copy hook replaced the native code layout")
	}
	if err := tester.Click("Copy code"); err != nil || tester.Clipboard() != "original()\r\n" || !tester.HasText("Copied") {
		t.Fatalf("successful host copy lost original bytes or native feedback: %v", err)
	}
	succeed = false
	tester.SetClipboard("keep")
	if err := tester.Click("Copy code"); err != nil {
		t.Fatal(err)
	}
	if tester.Clipboard() != "keep" || tester.HasText("Copied") || calls != 2 {
		t.Fatal("failed host copy changed the clipboard or kept the old success indicator")
	}
}
