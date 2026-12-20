package desktop

import (
	"fmt"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	markdownui "silverwing-go/internal/ui/markdown"
)

func TestMarkdownLiveCodePresentationAndLanguagePlacement(t *testing.T) {
	body := "SELECT id, name" + strings.Repeat(", fields", 32) + "\nFROM materials;"
	source := "# 四要素齐全的有效支付配置\n\n```sql\n" + body + "\n```\n\n正文、表格和链接继续使用实时编辑。\n"
	for _, width := range []int{420, 960} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark-%t", width, dark), func(t *testing.T) {
				state := markdownui.NewEditorState(markdownui.Document{ID: "live-code-visual", Source: source})
				t.Cleanup(state.Close)
				view := ui.NewTester(func() {
					p := setTheme(dark)
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(p.bg)).Children(func() {
						markdownui.MarkdownEditor(state, markdownui.EditorOptions{}).Style(s.Grow(1))
					})
				}, float32(width), 480)
				view.SetLocale("zh-Hans")
				card, ok := view.Find("Code, sql")
				language, hasLanguage := view.Find("代码语言")
				wrap, hasWrap := view.Find("自动换行")
				copy, hasCopy := view.Find("复制代码")
				if !ok || !hasLanguage || !hasWrap || !hasCopy || language.X < card.X || language.X+language.W > wrap.X+1 ||
					wrap.X+wrap.W > copy.X+1 || copy.X+copy.W > card.X+card.W || copy.X+copy.W < card.X+card.W-20 {
					t.Fatalf("code actions should stay in order at the right edge: card=%+v language=%+v wrap=%+v copy=%+v", card, language, wrap, copy)
				}
				for _, action := range []ui.Rect{language, wrap, copy} {
					if action.Y < card.Y || action.Y > card.Y+50 || action.Y >= wrap.Y+wrap.H || action.Y+action.H <= wrap.Y {
						t.Fatalf("code action is outside its header row: card=%+v wrap=%+v action=%+v", card, wrap, action)
					}
				}
				if view.Checked("自动换行") {
					t.Fatal("code wrap should be off when the document opens")
				}
				if err := view.Click("自动换行"); err != nil {
					t.Fatal(err)
				}
				wrapped, _ := view.Find("Code, sql")
				if !view.Checked("自动换行") || wrapped.H <= card.H || state.Snapshot().Source != source {
					t.Fatalf("code did not reflow without editing source: before=%+v after=%+v", card, wrapped)
				}
				captureDesktopTestFrame(t, view, fmt.Sprintf("live-code-%d-dark-%t-wrapped", width, dark))
				if err := view.Click(body); err != nil {
					t.Fatal(err)
				}
				view.Key(0, ui.KeyEnd)
				view.Type(" -- 实时编辑")
				if !strings.Contains(state.Snapshot().Source, " -- 实时编辑") || view.HasText("```sql") || !view.Checked("自动换行") {
					t.Fatal("typing in the code card exposed or bypassed its rendered body")
				}
				captureDesktopTestFrame(t, view, fmt.Sprintf("live-code-%d-dark-%t-editing", width, dark))
				if err := view.Click("代码语言"); err != nil {
					t.Fatal(err)
				}
				if !view.HasText("Python") || !view.HasText("JavaScript") {
					t.Fatal("native language menu omitted the requested formats")
				}
				captureDesktopTestFrame(t, view, fmt.Sprintf("live-code-%d-dark-%t-language", width, dark))
				if err := view.Click("Python"); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(state.Snapshot().Source, "```python\n") || !strings.Contains(state.Snapshot().Source, " -- 实时编辑") || !view.Checked("自动换行") {
					t.Fatal("language selection failed to retain the edited code body")
				}
				captureDesktopTestFrame(t, view, fmt.Sprintf("live-code-%d-dark-%t-python", width, dark))
			})
		}
	}
}
