package desktop

import (
	"fmt"
	"strconv"
	"strings"

	"silverwing-go/internal/editor"
	markdownui "silverwing-go/internal/ui/markdown"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const markdownDocumentFontSize float32 = 15

// The application owns source, resource trust and reader state. MyGO owns the
// complete ordinary Markdown view, including lists, tables and highlighted code.
type frameworkMarkdownState struct {
	original         string
	richTextReading  bool
	renderHTMLTables bool
	projection       editor.ReadingProjection
	document         *parser.Document
	imageTargets     []string
	blocks           []documentFindBlock
	options          markdown.Options
	sourceOffset     func(int) int
}

func frameworkMarkdownImageTargets(doc *parser.Document) []string {
	var targets []string
	seen := make(map[string]bool)
	for index := 1; index < doc.Len(); index++ {
		for _, inline := range doc.Inlines(index) {
			if inline.Kind == parser.Image {
				target := strings.TrimSpace(inline.Dest)
				if target != "" && !seen[target] {
					targets = append(targets, target)
					seen[target] = true
				}
			}
		}
	}
	return targets
}

func (native *frameworkMarkdownState) originalOffset(offset int) int {
	if native.sourceOffset != nil {
		return native.sourceOffset(offset)
	}
	return native.projection.OriginalOffset(offset)
}

func ensureFrameworkMarkdown(state *markdownEditorState) *frameworkMarkdownState {
	source := state.doc.Source()
	if cached := state.frameworkMarkdown; cached != nil && cached.original == source &&
		cached.richTextReading == state.richTextReading && cached.renderHTMLTables == state.renderHTMLTables {
		return cached
	}
	projection := editor.ProjectReading(source)
	if state.richTextReading {
		projection = editor.ProjectRichTextReading(source)
	}
	native := &frameworkMarkdownState{
		original: source, richTextReading: state.richTextReading, renderHTMLTables: state.renderHTMLTables, projection: projection,
	}
	if state.renderHTMLTables {
		preview, tableOffset := editor.ProjectHTMLTables(projection.Source)
		if tableOffset != nil {
			native.projection.Source = preview
			native.sourceOffset = func(offset int) int {
				return projection.OriginalOffset(tableOffset(offset))
			}
		}
	}
	native.document = parser.Parse(native.projection.Source)
	native.imageTargets = frameworkMarkdownImageTargets(native.document)
	native.blocks = frameworkMarkdownBlocks(native.document)
	state.frameworkMarkdown = native
	return native
}

func frameworkMarkdownKey(index int) string { return fmt.Sprintf("mygo-markdown:%d", index) }

func frameworkMarkdownBlocks(doc *parser.Document) []documentFindBlock {
	var blocks []documentFindBlock
	for _, visible := range markdown.TextBlocks(doc) {
		index := visible.Index
		block := doc.Block(index)
		blocks = append(blocks, documentFindBlock{key: frameworkMarkdownKey(index), text: visible.Text,
			scrollY: float32(strings.Count(doc.Source()[:block.Start], "\n")) * 24, lineSize: 24})
	}
	return blocks
}

func frameworkMarkdownFindBlocks(state *markdownEditorState) []documentFindBlock {
	if state == nil || state.doc == nil || state.closed {
		return nil
	}
	return ensureFrameworkMarkdown(state).blocks
}

func (native *frameworkMarkdownState) partAt(state *markdownEditorState, offset int) editor.Part {
	raw := native.originalOffset(offset)
	for _, part := range state.doc.Parts() {
		if raw >= part.Range.Start && raw < part.Range.End {
			return part
		}
	}
	return editor.Part{ID: uint64(raw+1) | 1<<63}
}

func (s *app) renderFrameworkMarkdown(p palette, state *markdownEditorState) {
	native := ensureFrameworkMarkdown(state)
	s.configureFrameworkMarkdown(p, state, native)
	document := markdownui.Document{ID: s.snapshot.Home + "\x00" + markdownEditorHostID(state), Source: native.projection.Source, Path: state.path}
	if state.componentReader == nil {
		state.componentReader = markdownui.NewReaderState(document)
	} else {
		state.componentReader.SetDocument(document)
	}
	if s.materialsUnit.state.markdown == state && s.materialsUnit.state.documentLinkFragment != "" {
		line, _ := markdownLinkLocation(s.materialsUnit.state.documentLinkFragment)
		state.componentReader.RevealLocation(line, s.materialsUnit.state.documentLinkFragment)
		s.materialsUnit.state.documentLinkFragment = ""
	}
	options := markdownui.ReaderOptions{Native: &native.options, ContentOnly: true}
	if isSkillMarkdownPreview(state) {
		options.CopyProperty = func(_ *ui.Context, value string) { s.copySkillMarkdownProperty(value) }
	}
	if reader := state.readonlyReader; reader != nil {
		options.PropertiesWidth = reader.propertiesWidth
	}
	component := state.componentReader
	view := markdownui.MarkdownReader(component, options).Key("framework-markdown-"+s.snapshot.Home+"-"+markdownEditorHostID(state)).Style(style.Width(style.Fill), style.MinWidth(0))
	if reader := state.readonlyReader; reader != nil {
		find := &reader.find
		c := ui.Current()
		ui.Watch(find.revision, func(revision, _ uint64) {
			active, ok := find.current()
			key, matched := strings.CutPrefix(active.block, "mygo-markdown:")
			if !ok || !matched {
				return
			}
			block, err := strconv.Atoi(key)
			if err != nil {
				return
			}
			// Give the laid-out text its exact reveal first. The native block
			// can reveal a target whose text has not reported its size yet.
			c.Post(func() {
				if view.Valid() && find.navigation == revision && find.lastReveal != revision && find.lastBlockReveal != revision {
					find.lastBlockReveal = revision
					component.RevealBlock(block)
				}
			})
		})
	}
}

func frameworkMarkdownTheme(p palette, size float32) *markdown.Theme {
	return &markdown.Theme{Font: markdownSansFontFamily, FontSize: size, LineHeight: 1.6,
		Text: p.text, Muted: p.muted, Link: p.blue, Strong: p.text, Code: p.text, CodeFont: "monospace",
		CodeSize: textEditorFontSize / markdownDocumentFontSize, CodeLineHeight: textEditorLineHeight, CodeColors: markdownCodeColors(p),
		CodeBackground: p.soft, CodeBlockBackground: p.soft, CodeBlockBorder: p.line,
		TableBorder: p.line, TableHeader: p.soft, QuoteBar: p.line, QuoteText: p.muted}
}

func (s *app) configureFrameworkMarkdown(p palette, state *markdownEditorState, native *frameworkMarkdownState, live ...func() *frameworkMarkdownState) {
	current := func() *frameworkMarkdownState { return native }
	if len(live) > 0 {
		current = live[0]
	}
	c := ui.Current()
	find := s.markdownFindStateFor(state)
	if state.readonlyReader != nil {
		find = &state.readonlyReader.find
	} else if s.materialsUnit.state.markdown == state {
		find = s.ensureDocumentFindState()
	}
	o := &native.options
	o.Theme = frameworkMarkdownTheme(p, markdownDocumentFontSize*state.zoom)
	if s.materialsUnit.state.markdown == state {
		s.bindMaterialsReadingContextMenu(state)
	}
	o.ContextMenu = func(menu *ui.Menu) {
		if state.contextMenu != nil {
			state.contextMenu(c, menu)
		}
	}
	o.OnLink = func(target string) { s.openMarkdownLink(state, target) }
	o.CopySource = func(start, end int) string {
		native := current()
		return native.original[native.originalOffset(start):native.originalOffset(end)]
	}
	o.TransformText = func(block, offset int, spans []ui.Span) []ui.Span {
		if find == nil {
			return spans
		}
		find.revision()
		if find.query == "" {
			return spans
		}
		var decorated []ui.Span
		for _, span := range spans {
			for _, hit := range find.spans(frameworkMarkdownKey(block), span.Text, offset, style.Color{}, nil) {
				copy := span
				copy.Text = hit.Text
				copy.Style = style.Of(span.Style, hit.Style)
				decorated = append(decorated, copy)
			}
			offset += len(span.Text)
		}
		return decorated
	}
	o.OnText = func(element ui.Element, block, offset int, spans []ui.Span) {
		if find == nil || find.query == "" {
			return
		}
		var text strings.Builder
		for _, span := range spans {
			text.WriteString(span.Text)
		}
		var scroll *ui.ScrollState
		if state.readonlyReader != nil {
			scroll = readonlyMarkdownReaderScroll(state.readonlyReader, false)
		} else {
			scroll = s.readingScrollState("markdown-native")
		}
		// OnText already follows the latest native layout and the find revision
		// read by TransformText. The target may be outside the current viewport.
		applyDocumentFindRichTextReveal(element, frameworkMarkdownKey(block), text.String(), offset, find, scroll)
	}
	o.Image = func(block, start, end int, target, alt string) {
		native := current()
		part := native.partAt(state, start)
		node := editor.Node{Kind: "image", Destination: target, Text: alt, Range: editor.SourceRange{Start: native.originalOffset(start), End: native.originalOffset(end)}}
		s.renderMarkdownImage(p, state, part, node, markdownDocumentFontSize*state.zoom)
	}
	o.ImageContent = func(block, start, end int, target, alt string) {
		native := current()
		part := native.partAt(state, start)
		node := editor.Node{Kind: "image", Destination: target, Text: alt, Range: editor.SourceRange{Start: native.originalOffset(start), End: native.originalOffset(end)}}
		s.renderMarkdownImage(p, state, part, node, markdownDocumentFontSize*state.zoom, true)
	}
	o.OnImageOpen = func(info markdown.ImageInfo) {
		native := current()
		part := native.partAt(state, info.Start)
		node := editor.Node{Kind: "image", Destination: info.Destination, Text: info.Alt, Range: editor.SourceRange{Start: native.originalOffset(info.Start), End: native.originalOffset(info.End)}}
		image, err := s.ensureMarkdownImage(state, part, node)
		if err != nil {
			state.liveError = err.Error()
			return
		}
		if image.bitmap != nil {
			if image.sourcePath != "" && state.commentReading && state.detached {
				s.openMarkdownLocalImageViewer(state, image.sourcePath)
			} else {
				s.openMarkdownBitmapViewer(state, image.bitmap)
			}
		}
	}
	o.ValidateImage = func(target string) error {
		resolved, err := markdownui.ResolveLink(state.path, target)
		if err != nil {
			return err
		}
		if resolved.URL != "" {
			return nil
		}
		if state.detached {
			if path := state.trustedImages[target]; path != "" {
				_, err := validateTrustedMarkdownImage(path)
				return err
			}
			return fmt.Errorf("图片引用不属于当前文档")
		}
		_, _, err = s.resolveTaskMarkdownImage(state, target)
		return err
	}
	o.Link = func(in *parser.Inline, block, offset int) bool {
		native := current()
		raw := native.originalOffset(in.Start)
		for _, preview := range native.projection.LinkPreviews {
			if preview.Range.Start == raw && preview.Destination == in.Dest {
				part := native.partAt(state, in.Start)
				s.renderMarkdownLinkPreview(p, state, part, preview, 15*state.zoom, frameworkMarkdownKey(block), &offset, find)
				return true
			}
		}
		return false
	}
	o.BlockLink = func(in *parser.Inline) bool {
		native := current()
		raw := native.originalOffset(in.Start)
		for _, preview := range native.projection.LinkPreviews {
			if preview.Range.Start == raw && preview.Destination == in.Dest {
				return true
			}
		}
		return false
	}
	o.Code = map[string]func(*markdown.CodeBlockView){"mermaid": func(b *markdown.CodeBlockView) {
		native := current()
		part := native.partAt(state, native.document.Block(b.Index).Start)
		if part.Kind != editor.PartMermaid {
			part.Source = "```mermaid\n" + b.Code() + "```"
			part.Kind = editor.PartMermaid
		}
		s.renderMarkdownMermaid(p, state, part)
	}}
	// The native reader owns code layout, selection, highlighting and copy UI.
	// Only clipboard delivery maps back to the host's untouched source bytes.
	o.CodeBlock = nil
	o.CopyCode = func(b *markdown.CodeBlockView) bool {
		native := current()
		part := native.partAt(state, native.document.Block(b.Index).Start)
		code := b.Code()
		if part.Kind == editor.PartCode {
			if fence := editor.FindFence(part.Source); fence != nil {
				code = fence.Code(part.Source)
			}
		}
		return s.copyTextToClipboard(c, code, "已复制")
	}
}
