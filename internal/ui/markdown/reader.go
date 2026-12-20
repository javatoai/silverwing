package markdownui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	code "github.com/egoist/mygo/ui/editor"
	md "github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// CopyNativeOptions copies only public configuration. The private resource
// cache stays with the receiving component and is never copied across owners.
func CopyNativeOptions(dst, src *md.Options) {
	if src == nil {
		src = &md.Options{}
	}
	dst.Theme, dst.Extensions, dst.OnLink, dst.LoadImage = src.Theme, src.Extensions, src.OnLink, src.LoadImage
	dst.CodeBlock, dst.Code, dst.WrapCode = src.CodeBlock, src.Code, src.WrapCode
	dst.CodeWrapToggleLabel = src.CodeWrapToggleLabel
	dst.LinkMenu, dst.Preview, dst.LinkIcon, dst.LinkColor = src.LinkMenu, src.Preview, src.LinkIcon, src.LinkColor
	dst.OnTask, dst.Resolve, dst.CodeLink = src.OnTask, src.Resolve, src.CodeLink
	dst.Anchor, dst.AnchorBlock = src.Anchor, src.AnchorBlock
	dst.Math, dst.InlineMath, dst.HTML, dst.Block = src.Math, src.InlineMath, src.HTML, src.Block
	dst.SourcePrefix = src.SourcePrefix
	dst.Reveal, dst.ShareSelection = src.Reveal, src.ShareSelection
	dst.TransformText, dst.OnText, dst.Image, dst.Link, dst.BlockLink = src.TransformText, src.OnText, src.Image, src.Link, src.BlockLink
	dst.LinkView = src.LinkView
	dst.ImageContent, dst.OnImageOpen, dst.ValidateImage = src.ImageContent, src.OnImageOpen, src.ValidateImage
	dst.CopySource, dst.CopyCode, dst.ContextMenu = src.CopySource, src.CopyCode, src.ContextMenu
}

func (s *ReaderState) prepare(options ReaderOptions) *md.Options {
	c := ui.Current()
	CopyNativeOptions(&s.native, options.Native)
	if s.native.CodeWrapToggleLabel == "" {
		s.native.CodeWrapToggleLabel = "自动换行"
	}
	s.configureProperties(&s.native, nil, nil, options.CopyProperty)
	if options.Theme != nil {
		s.native.Theme = options.Theme
	}
	theme := readerTypography(c.Theme(), s.native.Theme)
	if s.zoom != 1 {
		if theme.FontSize == 0 {
			theme.FontSize = md.DefaultTheme(c.Theme()).FontSize
		}
		theme.FontSize *= s.zoom
	}
	s.native.Theme = theme
	if options.OnNavigate != nil {
		s.native.OnLink = func(raw string) {
			if s.closed {
				return
			}
			target, err := ResolveLink(s.document.Path, raw)
			if err != nil {
				s.errorText = err.Error()
				s.publish()
				if options.OnError != nil {
					options.OnError(err)
				}
				return
			}
			options.OnNavigate(target)
		}
	}
	parsed := func() *parser.Document {
		if s.parsed == nil {
			s.parsed = parser.New(parser.Default)
			s.parsed.SetWithPolicy(s.document.Source, s.native.SourcePrefix(s.document.Source), nil)
		}
		return s.parsed
	}
	baseAnchor := s.native.AnchorBlock
	s.native.AnchorBlock = func(doc *parser.Document, anchor string) int {
		if block, ok := strings.CutPrefix(anchor, readerFindAnchor); ok {
			index, err := strconv.Atoi(block)
			if err == nil && index > 0 && index < doc.Len() {
				return index
			}
			return -1
		}
		if anchor != readerLineAnchor {
			if baseAnchor != nil {
				return baseAnchor(doc, anchor)
			}
			return -1
		}
		for block := 1; block < doc.Len(); block++ {
			span := doc.Block(block)
			start := strings.Count(doc.Source()[:span.Start], "\n") + 1
			end := start + strings.Count(doc.Source()[span.Start:span.End], "\n")
			if s.revealLine >= start && s.revealLine <= end {
				return block
			}
		}
		return -1
	}
	find := s.find
	view := find.view()
	baseTransform := s.native.TransformText
	var texts map[int]string
	ui.Watch(func() struct {
		source string
		query  string
		mode   Mode
	} {
		v := s.presentation.Get()
		return struct {
			source string
			query  string
			mode   Mode
		}{v.document.Source, view.query.Get(), v.mode}
	}, func(v, _ struct {
		source string
		query  string
		mode   Mode
	}) {
		remapOnly := s.findModeChanged && v.query == s.findModeQuery && find.Current == s.findModeCurrent && !find.reveal
		s.findModeChanged = false
		find.Query = v.query
		texts = make(map[int]string)
		var matches []findMatch
		if v.mode == Source {
			source := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(v.source)
			for _, hit := range foldedMatches(source, v.query) {
				matches = append(matches, findMatch{-1, hit[0], hit[1], s.document.ID})
			}
		} else if v.query != "" {
			for _, block := range md.TextBlocks(parsed()) {
				texts[block.Index] = block.Text
				for _, hit := range foldedMatches(block.Text, v.query) {
					matches = append(matches, findMatch{block.Index, hit[0], hit[1], s.document.ID})
				}
			}
		}
		find.update(s.document.ID, matches)
		if remapOnly {
			find.reveal = false
		}
	})
	s.native.TransformText = func(block, offset int, spans []ui.Span) []ui.Span {
		if baseTransform != nil {
			spans = baseTransform(block, offset, spans)
		}
		query := view.query.Get()
		if query == "" {
			return spans
		}
		return highlight(spans, offset, foldedMatches(texts[block], query), style.RGBA(242, 178, 41, .35))
	}
	baseMenu := s.native.ContextMenu
	s.native.ContextMenu = func(menu *ui.Menu) {
		if baseMenu != nil {
			baseMenu(menu)
		}
		if options.ContextMenu != nil {
			options.ContextMenu(c, menu)
		}
		if !options.ContentOnly {
			menu.Separator()
			menu.Item("查找正文 · Ctrl+F").OnClick(s.openFind)
		}
		if s.onModeChanged != nil || options.ContentOnly && s.mode != Source {
			return
		}
		next, name := Source, "查看 Markdown 源码"
		if s.mode == Source {
			next, name = Preview, "查看 Markdown 预览"
		}
		menu.Item(name).OnClick(func() { s.SetMode(next); find.requestReveal() })
	}
	return &s.native
}

// MarkdownReader renders a self-contained, read-only document. ContentOnly
// allows a composed page to keep its own scroll container and combined find.
func MarkdownReader(s *ReaderState, options ReaderOptions) ui.Element {
	if s == nil || s.closed {
		return ui.Text("Markdown 预览暂不可用。")
	}
	if s.presentation == nil {
		s.presentation = ui.NewSignal(readerPresentation{s.document, s.mode, s.zoom, s.closed, s.errorText, 0})
	}
	root := ui.Column().Key("markdown-reader-"+s.document.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0))
	onScroll := options.OnScroll
	if onScroll == nil {
		onScroll = s.zoomInput
	}
	if !options.ContentOnly {
		root.Style(style.AlignSelf(style.Stretch))
		root.Focusable().ContextMenu(func(menu *ui.Menu) {
			menu.EditItems()
			if s.native.ContextMenu != nil {
				s.native.ContextMenu(menu)
			}
		})
		root.OnShortcut(ui.Cmd, ui.KeyF, s.openFind)
		root.OnShortcut(0, ui.KeyF3, func() { s.moveFind(1) })
		root.OnShortcut(ui.Shift, ui.KeyF3, func() { s.moveFind(-1) })
		root.OnScroll(onScroll)
	}
	if options.PropertiesWidth > 0 {
		s.properties.setViewportWidth(options.PropertiesWidth)
	} else {
		ui.Watch(root.Size().Get, func(size, _ ui.Size) {
			if size.Width > 0 {
				s.properties.setViewportWidth(size.Width)
			}
		})
	}
	type identity struct {
		id, path string
		closed   bool
	}
	return root.Children(func() {
		ui.DynamicOn(func() identity {
			v := s.presentation.Get()
			return identity{v.document.ID, v.document.Path, v.closed}
		}, func(owner identity) {
			if owner.closed {
				ui.Text("Markdown 预览暂不可用。")
				return
			}
			if options.Find != nil && s.find != options.Find {
				s.find.remove(s.document.ID)
				s.find = options.Find
				s.findModeChanged = false
			}
			find := s.find.view()
			if !options.ContentOnly {
				ui.Show(find.open, func() { s.renderFind() })
				ui.Show(func() bool { return s.presentation.Get().error != "" }, func() {
					ui.Text(func() string { return s.presentation.Get().error }).Style(style.FontSize(12), style.TextColor(style.Hex("#c43d3d")))
				})
			}
			type body struct {
				mode Mode
				zoom float32
			}
			ui.DynamicOn(func() body {
				v := s.presentation.Get()
				return body{v.mode, v.zoom}
			}, func(v body) {
				native := s.prepare(options)
				if v.mode == Source {
					if options.ContentOnly {
						s.renderEmbeddedSource()
					} else {
						s.renderSource(native, onScroll)
					}
					return
				}
				render := func() {
					markdown := md.View(func() string { return s.presentation.Get().document.Source }, native)
					markdown.Element.Style(style.Width(style.Fill), style.MinWidth(0))
					ui.Watch(func() [2]uint64 {
						return [2]uint64{s.presentation.Get().reveal, find.position.Get().Request}
					}, func(_, _ [2]uint64) {
						anchor := s.revealFragment
						if s.revealLine > 0 {
							anchor = readerLineAnchor
						}
						if anchor != "" {
							if markdown.ScrollToAnchor(anchor) {
								s.revealLine, s.revealFragment = 0, ""
							}
							return
						}
						if hit, ok := s.find.revealFor(s.document.ID); ok && hit.block > 0 &&
							markdown.ScrollToAnchor(readerFindAnchor+strconv.Itoa(hit.block)) {
							s.find.revealed(hit)
						}
					})
				}
				if options.ContentOnly {
					render()
				} else {
					ui.ScrollView().Key("markdown-scroll").TrackScroll(s.scroll).Style(
						style.Width(style.Fill), style.MinWidth(0), style.Grow(1), style.MinHeight(0),
					).Children(render)
					ui.Watch(func() [4]float32 {
						return [4]float32{s.scroll.X(), s.scroll.Y(), s.scroll.MaxX(), s.scroll.MaxY()}
					}, func(position, _ [4]float32) {
						if position != [4]float32{} {
							s.restoreScroll = nil
						}
					})
				}
			})
		})
	})
}

const (
	readerLineAnchor = "\x00silverwing-line"
	readerFindAnchor = "\x00silverwing-find:"
)

// RevealBlock scrolls the rendered document to its parsed Markdown block.
func (s *ReaderState) RevealBlock(block int) {
	if s != nil && !s.closed && block > 0 {
		s.RevealLocation(0, readerFindAnchor+strconv.Itoa(block))
	}
}

func (s *ReaderState) renderSource(native *md.Options, onScroll func(ui.ScrollEvent) bool) {
	s.ensureSourceView()
	view := s.sourceView
	view.Font = code.Font{Family: "monospace", Size: 14 * s.zoom}
	view.ContextMenu = func(menu *ui.Menu) { native.ContextMenu(menu) }
	view.OnInput = func(event code.InputEvent) bool {
		return event.Kind == code.InputScroll && onScroll(ui.ScrollEvent{Mods: event.Mods, DY: event.DY})
	}
	code.View(view).Key("markdown-source").Style(style.Grow(1), style.Width(style.Fill))
	find := s.find.view()
	type sourceRequest struct {
		document string
		reveal   uint64
		find     findPosition
	}
	ui.Watch(func() sourceRequest {
		v := s.presentation.Get()
		return sourceRequest{v.document.Source, v.reveal, find.position.Get()}
	}, func(v, prev sourceRequest) {
		if view.Buffer.OriginalText() != v.document {
			view.Buffer.Reset(v.document)
		}
		if at, ok := locationOffset(view.Buffer.Snapshot().String(), s.revealLine, 0, s.revealFragment); ok {
			view.Select(at, at)
			s.revealLine, s.revealFragment = 0, ""
		}
		view.FindHighlights = nil
		for i, hit := range s.find.matches {
			if hit.documentID == s.document.ID {
				view.FindHighlights = append(view.FindHighlights, code.FindHighlight{Start: hit.start, End: hit.end, Current: i == s.find.Current})
			}
		}
		if hit, ok := s.find.revealFor(s.document.ID); ok && hit.block == -1 {
			view.Select(hit.start, hit.end)
			s.find.revealed(hit)
		}
		view.Refresh()
	})
}

func readerTypography(window *ui.Theme, native *md.Theme) *md.Theme {
	theme := md.Theme{}
	if native != nil {
		theme = *native
	}
	if theme.ProseMaxWidth == 0 {
		theme.ProseMaxWidth = 52
	}
	theme.LineHeight = max(theme.LineHeight, 1.65)
	theme.BlockSpacing = max(theme.BlockSpacing, .95)
	for i := range theme.Headings {
		heading := &theme.Headings[i]
		heading.Top = max(heading.Top, 1.65)
		heading.Bottom = max(heading.Bottom, .65)
	}
	if theme.TableStripe.A == 0 {
		theme.TableStripe = window.Text.Alpha(.03)
	}
	return &theme
}

func (s *ReaderState) zoomInput(event ui.ScrollEvent) bool {
	if event.Mods&ui.Ctrl == 0 || event.DY == 0 {
		return false
	}
	if event.DY > 0 {
		s.zoom = max(.5, s.zoom-.1)
	} else {
		s.zoom = min(3, s.zoom+.1)
	}
	s.publish()
	return true
}

func (s *ReaderState) openFind() {
	s.find.Open = true
	s.find.Refresh()
}

func (s *ReaderState) renderFind() {
	find := s.find
	view := find.view()
	ui.Row().Key("markdown-find").Style(style.Width(style.Fill), style.Gap(6), style.Padding(4), style.Align(style.Center)).Children(func() {
		input := ui.TextInput(view.query).Placeholder("查找正文").Key("query").Label("查找正文").
			Style(style.Grow(1), style.MinWidth(40), style.Height(30))
		input.AutoFocus()
		input.OnChange(func() {
			find.Query = view.query.Peek()
			find.Current = 0
			find.requestReveal()
		})
		ui.Text(func() string {
			value := view.position.Get()
			return fmt.Sprintf("%d / %d", min(value.Index+1, value.Count), value.Count)
		}).Style(style.FontSize(12))
		ui.Button("上一个").OnClick(func() { s.moveFind(-1) })
		ui.Button("下一个").OnClick(func() { s.moveFind(1) })
		closeFind := func() {
			find.Open = false
			find.Query = ""
			find.Refresh()
		}
		ui.Button("关闭").OnClick(closeFind)
		input.OnShortcut(0, ui.KeyEnter, func() { s.moveFind(1) }).
			OnShortcut(ui.Shift, ui.KeyEnter, func() { s.moveFind(-1) }).OnShortcut(0, ui.KeyEscape, closeFind)
	})
}

func (s *ReaderState) moveFind(delta int) { s.find.move(delta) }

// PlainLinkLabel extracts the visible label while retaining the original label
// source separately when only the destination is edited.
func PlainLinkLabel(source string, in parser.Inline) string {
	if in.Start < 0 || in.End > len(source) || in.Start >= in.End {
		return in.Dest
	}
	doc := parser.Parse(source)
	for block := 1; block < doc.Len(); block++ {
		inlines := doc.Inlines(block)
		for index, link := range inlines {
			if link.Kind != parser.Link || link.Start != in.Start || link.End != in.End {
				continue
			}
			var text strings.Builder
			for child := index + 1; child < link.Next; child++ {
				node := inlines[child]
				switch node.Kind {
				case parser.Text, parser.Code, parser.Math:
					text.WriteString(node.Text)
				case parser.SoftBreak, parser.LineBreak:
					text.WriteByte(' ')
				case parser.Image:
					child = node.Next - 1
				}
			}
			if text.Len() > 0 {
				return text.String()
			}
			return in.Dest
		}
	}
	return in.Dest
}
