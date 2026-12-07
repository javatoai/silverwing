package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestViewSourcePrefixBlockUpdatesWhenItsLengthIsUnchanged(t *testing.T) {
	source := ui.NewSignal("meta: one\n# Body\n")
	o := &Options{
		SourcePrefix: func(src string) int { return strings.IndexByte(src, '\n') + 1 },
		Block: func(d *parser.Document, i int) bool {
			if b := d.Block(i); b.Kind == parser.SourcePrefix {
				ui.Text(strings.TrimSpace(d.Source()[b.Start:b.End]))
				return true
			}
			return false
		},
	}
	tt := ui.NewTester(func() { View(source, o) }, 500, 250)
	if !tt.HasText("meta: one") || !tt.HasText("Body") {
		t.Fatalf("initial content %v", tt.Texts())
	}
	source.Set("meta: two\n# Body\n")
	tt.Frame()
	if !tt.HasText("meta: two") || tt.HasText("meta: one") || !tt.HasText("Body") {
		t.Fatalf("updated content %v", tt.Texts())
	}
}

func TestViewAlertTitleSupportsFindAndSourceCopy(t *testing.T) {
	const source = ">\r\n> [!wArning]\r\n> Mind the *gap*."
	var observed string
	o := &Options{OnText: func(_ ui.Element, block, offset int, spans []ui.Span) {
		if block == 1 && offset == 0 && len(spans) == 1 {
			observed = spans[0].Text
		}
	}}
	_, st := rvView(t, source, o)
	blocks := TextBlocks(st.doc)
	if observed != "Warning" || len(blocks) == 0 || blocks[0] != (TextBlock{Index: 1, Text: observed}) {
		t.Fatalf("alert title is missing from find: observed %q, blocks %+v", observed, blocks)
	}
	title := rvPart(rvElemOf(t, st, 1), observed, 0, len(observed))
	bodyText := rvParaText(t, st, 2)
	body := rvPart(rvElemOf(t, st, 2), bodyText, 0, len(bodyText))
	if got := st.copyMarkdown([]ui.SelectedText{title, body}); got != source {
		t.Errorf("copy Markdown for whole alert = %q, want %q", got, source)
	}
	const marker = ">\r\n> [!wArning]"
	if got := st.copyMarkdown([]ui.SelectedText{title}); got != marker {
		t.Errorf("copy Markdown for alert title = %q, want %q", got, marker)
	}
}
