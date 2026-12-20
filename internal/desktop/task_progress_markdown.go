package desktop

import (
	"strings"

	"silverwing-go/internal/taskprogress"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// Plain logs and pasted URLs should retain their exact text and line breaks.
const progressMarkdownExtensions = parser.GFM &^ parser.ExtAutolinks

func progressMarkdownPreview(row taskprogress.TimelineRow, query string) (string, bool) {
	if !strings.ContainsAny(row.Text, "#|*_-+>~[`\n.") {
		return "", false
	}
	doc := parser.New(progressMarkdownExtensions)
	doc.Set(row.Text)
	markup := false
	for i := 1; i < doc.Len() && !markup; i++ {
		switch doc.Block(i).Kind {
		case parser.Heading, parser.Table, parser.List, parser.Quote, parser.CodeBlock, parser.ThematicBreak:
			markup = true
		case parser.Paragraph:
			for _, span := range doc.Inlines(i) {
				switch span.Kind {
				case parser.Code, parser.Emphasis, parser.Strong, parser.Strikethrough, parser.Link, parser.Image:
					markup = true
				}
			}
		}
	}
	if !markup {
		return "", false
	}
	// Collapse visible text, not a Markdown fragment cut mid-table or mid-link.
	blocks := markdown.TextBlocks(doc)
	headings := query == "" && len(blocks) != 0 && doc.Block(blocks[0].Index).Kind == parser.Heading
	var parts []string
	for _, block := range blocks {
		if headings && (len(parts) == 2 || doc.Block(block.Index).Kind != parser.Heading) {
			break
		}
		parts = append(parts, block.Text)
	}
	plain := strings.Join(strings.Fields(strings.Join(parts, " · ")), " ")
	if query != "" {
		plain = strings.TrimSpace(row.BeforeText + " " + plain + " " + row.AfterText)
	}
	if plain == "" || query != "" && !strings.Contains(strings.ToLower(plain), strings.ToLower(query)) {
		return row.Preview(query), true
	}
	return (taskprogress.TimelineRow{Body: plain}).Preview(query), true
}

func progressMarkdownBody(p palette, row taskprogress.TimelineRow) {
	meta := func(text string) {
		if text != "" {
			label(text, 12, p.muted).Style(style.Width(style.Fill), style.Wrap(true), style.NoShrink(true)).Selectable()
		}
	}
	meta(row.BeforeText)
	const fontSize = 14
	render := func(columnWidth int) {
		theme := frameworkMarkdownTheme(p, fontSize)
		theme.BlockSpacing = .55
		theme.TableMaxColumn = float32(columnWidth)
		for i, size := range [...]float32{1.25, 1.12, 1.06, 1, 1, 1} {
			theme.Headings[i] = markdown.HeadingStyle{Size: size, Top: .55, Bottom: .4}
		}
		// Keep pasted links and images inert. Checkboxes are read-only.
		markdown.View(row.Text, &markdown.Options{
			Theme: theme, Extensions: progressMarkdownExtensions, WrapCode: true, OnLink: func(string) {},
		}).Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true))
	}
	if strings.Contains(row.Text, "|") {
		// Allow four characters for a row label plus the padding of both
		// columns. Wide multi-column tables retain native horizontal scroll.
		host := ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true))
		size := host.Size()
		host.Children(func() {
			ui.DynamicOn(func() int { return min(52, max(6, int(size.Get().Width/fontSize)-7)) }, render)
		})
	} else {
		render(52)
	}
	meta(row.AfterText)
}
