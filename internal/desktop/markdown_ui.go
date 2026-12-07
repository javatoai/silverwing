package desktop

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"silverwing-go/internal/editor"
	markdownui "silverwing-go/internal/ui/markdown"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const markdownSansFontFamily = "sans-serif"

type markdownEditorState struct {
	viewBinding            *readingScrollBinding
	viewRestored           bool
	componentReader        *markdownui.ReaderState
	componentEditor        *markdownui.EditorState
	live                   *markdown.EditorState
	liveVersion            uint64
	liveSource             string
	liveFramework          *frameworkMarkdownState
	liveIdentity           string
	liveError              string
	frameworkMarkdown      *frameworkMarkdownState
	contextMenu            func(*ui.Context, *ui.Menu)
	taskID                 string
	path                   string
	linkRoot               string
	onNavigateLocalLink    func(relativePath, fragment string)
	doc                    *editor.Document
	readOnly               bool
	commentReading         bool
	richTextReading        bool // Strip imported HTML span wrappers without changing image ownership.
	renderHTMLTables       bool
	closeBitmapViewer      func()
	detached               bool
	closed                 bool
	remoteImages           bool
	trustedImages          map[string]string
	localPreviewFiles      localPreviewFileResolver
	inlineImages           map[string]*markdownInlineImageState
	imagePool              *nativeImagePool
	imagePoolOwned         bool
	imageScope             markdownImageScope
	imageRenderSeen        map[string]bool
	readonlyReader         *readonlyMarkdownReaderState
	composingOwner         string
	zoom                   float32
	sourceMode             bool
	selectionPart          uint64
	selectionFrom          int
	selectionTo            int
	editFields             map[string]markdownEditFieldRef
	nativeFields           map[string]*markdownNativeFieldState
	richFields             map[uint64]*markdownRichFieldState
	structuredRichFields   map[string]*markdownStructuredRichFieldState
	selectedStructuredRich *markdownStructuredRichFieldState
	findScrolls            map[string]*ui.ScrollState
	partExpanded           map[uint64]bool
	richLink               *markdownRichLinkDialogState
	lastFocusRequest       uint64
	diagrams               map[uint64]*markdownDiagramState
	renderer               *editor.MermaidRenderer
	rendererError          string
	binding                *markdownEditorBinding
}

type markdownDiagramState struct {
	revision *ui.Signal[uint64]
	key      string
	source   string
	dark     bool
	bitmap   *ui.Bitmap
	error    string
	loading  bool
	cancel   context.CancelFunc
}

type markdownInlineImageState struct {
	revision   *ui.Signal[uint64]
	key        string
	sourcePath string
	bitmap     *ui.Bitmap
	error      string
	loading    bool
	waiting    bool
	cancel     context.CancelFunc
}

func (s *app) ensureMarkdownEditor() *markdownEditorState {
	taskID := s.taskUnit.currentTask().id
	if s.materialsUnit.state.markdown != nil && s.materialsUnit.state.markdown.taskID == taskID && s.materialsUnit.state.markdown.path == s.materialsUnit.state.documentPath && s.materialsUnit.state.markdown.doc != nil &&
		(s.materialsUnit.state.markdown.live == nil || s.markdownEditorIsCurrent(s.materialsUnit.state.markdown)) {
		s.materialsUnit.state.markdown.readOnly = !s.materialsMarkdownWritable(s.materialsUnit.state.documentPath)
		s.configureMarkdownSourceLimit(s.materialsUnit.state.markdown)
		if s.materialsUnit.state.markdown.live != nil {
			s.observeMaterialsMarkdownInput(s.materialsUnit.state.markdown)
			s.syncMaterialsMarkdownBuffer(s.materialsUnit.state.markdown, s.materialsUnit.state.documentContent)
		} else if s.materialsUnit.state.markdown.doc.Source() != s.materialsUnit.state.documentContent {
			s.materialsUnit.state.markdown.doc.SyncExternal(s.materialsUnit.state.documentContent)
		}
		s.ensureMaterialsMarkdownLiveState(s.materialsUnit.state.markdown)
		return s.materialsUnit.state.markdown
	}
	s.closeMarkdownEditor()
	s.materialsUnit.state.markdown = &markdownEditorState{
		taskID: taskID, path: s.materialsUnit.state.documentPath, doc: editor.NewDocument(s.materialsUnit.state.documentContent, taskID+"\x00"+s.materialsUnit.state.documentPath),
		zoom:     s.markdownZoom(),
		readOnly: !s.materialsMarkdownWritable(s.materialsUnit.state.documentPath), remoteImages: true, diagrams: make(map[uint64]*markdownDiagramState), inlineImages: make(map[string]*markdownInlineImageState),
	}
	s.configureMarkdownSourceLimit(s.materialsUnit.state.markdown)
	s.ensureMaterialsMarkdownLiveState(s.materialsUnit.state.markdown)
	return s.materialsUnit.state.markdown
}

func (s *app) configureMarkdownSourceLimit(state *markdownEditorState) {
	limit := editor.MaxDocumentBytes
	key := s.documentAutosaveKey(state.path)
	if state.binding != nil {
		key = state.binding.id
	}
	if ref, ok := s.materialsUnit.documentSaveRef(key); ok && ref.hasUTF8BOM {
		limit -= 3
	}
	state.doc.SetMaxSourceBytes(limit)
	if state.live != nil {
		state.live.Buffer().SetMaxSourceBytes(limit)
	}
}

func (s *app) syncMarkdownDocument(path, source string) {
	if documentKindForPath(path) != "markdown" {
		return
	}
	if s.materialsUnit.state.markdown == nil || s.materialsUnit.state.markdown.taskID != s.taskUnit.currentTask().id || s.materialsUnit.state.markdown.path != path || s.materialsUnit.state.markdown.doc == nil {
		s.ensureMarkdownEditor()
	}
	if s.materialsUnit.state.markdown.live != nil {
		s.syncMaterialsMarkdownBuffer(s.materialsUnit.state.markdown, source)
	} else if s.materialsUnit.state.markdown.doc.Source() != source {
		s.materialsUnit.state.markdown.doc.SyncExternal(source)
	}
}

func (s *app) syncMarkdownEditor() {
	if s.materialsUnit.state.markdown == nil || s.materialsUnit.state.markdown.doc == nil || s.materialsUnit.state.markdown.path != s.materialsUnit.state.documentPath {
		return
	}
	if s.materialsUnit.state.markdown.live != nil {
		_ = s.captureMaterialsMarkdownInput(s.materialsUnit.state.markdown)
		return
	}
	s.commitMarkdownEditorSource(s.materialsUnit.state.markdown, s.materialsUnit.state.markdown.doc.Source())
}

func (s *app) closeMarkdownEditor() {
	if s.materialsUnit.state.markdownLinkFile != nil && s.materialsUnit.state.markdownLinkFile.owner == s.materialsUnit.state.markdown {
		s.closeMarkdownLinkFile()
	}
	if s.materialsUnit.state.markdown == nil {
		return
	}
	s.captureMarkdownViewMemory(s.materialsUnit.state.markdown)
	s.clearMarkdownComposition(s.materialsUnit.state.markdown)
	closeMarkdownPreviewState(s.materialsUnit.state.markdown)
	s.materialsUnit.state.markdown = nil
}

func (s *app) commitMarkdownSource(source string) {
	if s.materialsUnit.state.markdown != nil && (s.materialsUnit.state.markdown.readOnly || s.materialsUnit.state.markdown.detached) {
		return
	}
	if source == s.materialsUnit.state.documentContent {
		return
	}
	s.materialsUnit.state.documentContent = source
	s.materialsUnit.state.documentDirty = true
	s.materialsUnit.state.documentDrafts[s.materialsUnit.state.documentPath] = source
	s.materialsUnit.state.documentDirtyMap[s.materialsUnit.state.documentPath] = true
	s.editMarkdownAutosave(s.materialsUnit.state.documentPath, source)
}

func (s *app) applyMarkdownEdit(state *markdownEditorState, edit func(*editor.Document) error) {
	if markdownReadingOnly || state == nil || state.doc == nil || state.readOnly || state.detached ||
		state.binding != nil && !s.markdownEditorIsCurrent(state) {
		return
	}
	if err := edit(state.doc); err != nil {
		s.lastError = err.Error()
		return
	}
	s.commitMarkdownEditorSource(state, state.doc.Source())
}

func (s *app) renderMarkdownDocument(p palette) {
	state := s.ensureMarkdownEditor()
	s.renderMarkdownPreview(p, state)
}

func (s *app) renderMarkdownPreview(p palette, state *markdownEditorState) {
	if state == nil || state.doc == nil || state.closed {
		label("Markdown 预览暂不可用。", 13, p.muted)
		return
	}
	if state.doc.PartCount() == 0 {
		s.pruneMarkdownImagePreviews(state, nil)
		label("文档内容为空。", 13, p.muted)
		return
	}
	if reader := state.readonlyReader; reader != nil {
		state.zoom = clampMarkdownZoom(reader.zoom)
	} else if state.detached {
		state.zoom = 1
	} else {
		state.zoom = s.markdownZoom()
	}
	// Retained blocks do not mount again on each refresh. The document,
	// not the latest render pass, determines which resources still have owners.
	if len(state.inlineImages) != 0 {
		native := ensureFrameworkMarkdown(state)
		seen := make(map[string]bool, len(native.imageTargets))
		for _, target := range native.imageTargets {
			seen[target] = true
		}
		s.pruneMarkdownImagePreviews(state, seen)
	}
	s.renderFrameworkMarkdown(p, state)
}

func (s *app) renderMarkdownSourceContent(p palette) {
	s.renderDetectedMaterialsText(p)
}

func (s *app) markdownZoom() float32 {
	return clampMarkdownZoom(float32(s.readingMarkdownZoom()))
}

func clampMarkdownZoom(zoom float32) float32 {
	if zoom < .7 || zoom > 1.6 {
		return 1
	}
	return zoom
}

func scaleMarkdownSize(size, zoom float32) float32 {
	return size * clampMarkdownZoom(zoom)
}

func markdownFoldablePart(kind editor.PartKind) bool {
	return kind == editor.PartOriginal || kind == editor.PartMetadata || kind == editor.PartDivider || kind == editor.PartImage
}

func markdownRawPartExpanded(state *markdownEditorState, part editor.Part) bool {
	if expanded, ok := state.partExpanded[part.ID]; ok {
		return expanded
	}
	return part.Kind != editor.PartMetadata && part.Kind != editor.PartImage
}

func markdownHeadingSize(level int) float32 {
	// The source RichEditor sizes headings relative to its 15sp body text.
	sizes := [...]float32{0, 30, 22.5, 17.55, 16.8, 12.45, 11.25}
	if level < 1 {
		level = 1
	}
	if level >= len(sizes) {
		level = len(sizes) - 1
	}
	return sizes[level]
}

func (s *app) markdownFindStateFor(state *markdownEditorState) *documentFindState {
	if state == nil {
		return nil
	}
	if state.readonlyReader != nil || state.detached {
		reader := state.readonlyReader
		if reader == nil || !reader.findOpen {
			return nil
		}
		return &reader.find
	}
	if !s.materialsUnit.state.documentFindOpen || s.materialsUnit.state.markdown != state {
		return nil
	}
	return s.ensureDocumentFindState()
}

func (s *app) renderMarkdownLinkPreview(p palette, state *markdownEditorState, part editor.Part, node editor.Node, _ float32, findKey string, textOffset *int, find *documentFindState) {
	target := strings.TrimSpace(node.Destination)
	if target == "" {
		return
	}
	title := strings.TrimSpace(node.Text)
	if title == "" || title == target {
		title = "飞书文档"
	}
	host := target
	if parsed, err := url.Parse(target); err == nil && parsed.Host != "" {
		host = parsed.Host
	}
	detail := host
	if node.Text != "" && node.Text != title {
		detail = node.Text
	}
	baseOffset := *textOffset
	*textOffset += len(node.Text)
	var scroll *ui.ScrollState
	if find != nil {
		if state.readonlyReader != nil {
			scroll = readonlyMarkdownReaderScroll(state.readonlyReader, false)
		} else {
			scroll = s.readingScrollState("markdown-native")
		}
	}
	textRow := func(text string, size float32, weight int, color mygostyle.Color) {
		size = scaleMarkdownSize(size, state.zoom)
		plain := []ui.Span{{Text: text, Style: mygostyle.TextColor(color)}}
		matches := find != nil && node.Text == text
		element := ui.Spans(func() []ui.Span {
			if matches {
				return find.spans(findKey, text, baseOffset, color, nil)
			}
			return plain
		}).Style(mygostyle.Width(mygostyle.Fill), mygostyle.SingleLine(true),
			mygostyle.FontSize(size), mygostyle.FontWeight(weight)).Tooltip(target)
		if matches {
			revealDocumentFindRichText(element, findKey, text, baseOffset, find, scroll)
		}
	}
	key := fmt.Sprintf("markdown-link-preview-%d-%d", part.ID, node.Range.Start)
	ui.ButtonBase().Key(key).Style(mygostyle.Direction(mygostyle.Horizontal), mygostyle.Width(mygostyle.Fill),
		mygostyle.MinHeight(46), mygostyle.Padding(7, 11), mygostyle.Gap(9), mygostyle.Radius(8),
		mygostyle.BorderWidth(1), mygostyle.BorderColor(p.line), mygostyle.Background(p.soft),
		mygostyle.Hover(mygostyle.Background(p.surface)), mygostyle.TextColor(p.text)).
		Label("打开文档：" + title).Tooltip(target).OnClick(func() {
		s.openMarkdownLink(state, target)
	}).Children(func() {
		ui.Box().Style(mygostyle.Width(30), mygostyle.Height(30), mygostyle.Align(mygostyle.Center),
			mygostyle.Justify(mygostyle.Center), mygostyle.Radius(7), mygostyle.Background(p.surface)).
			Children(func() { icon("file", 16, p.blue) })
		ui.Column().Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
			textRow(title, 13, 500, p.text)
			textRow(detail, 10, 400, p.muted)
		})
		icon("launch", 14, p.blue)
	})
}

func (s *app) renderMarkdownMermaid(p palette, state *markdownEditorState, part editor.Part) {
	c := ui.Current()
	source := part.Source
	if fence := editor.FindFence(part.Source); fence != nil {
		source = fence.Code(part.Source)
	}
	if state.diagrams == nil {
		state.diagrams = make(map[uint64]*markdownDiagramState)
	}
	diagram := state.diagrams[part.ID]
	if diagram == nil {
		diagram = &markdownDiagramState{}
		state.diagrams[part.ID] = diagram
	}
	if diagram.revision == nil {
		diagram.revision = ui.NewSignal(uint64(0))
	}
	ui.Watch(func() bool { return c.Theme().Dark }, func(dark, _ bool) {
		key := source
		if dark {
			key += "\x00dark"
		}
		if diagram.key != key {
			s.renderMermaidDiagram(state, part.ID, source, key, diagram)
			diagram.refresh()
		}
	})
	previewKey := fmt.Sprint(part.ID)
	ui.Column().Style(mygostyle.Width(mygostyle.Fill),
		mygostyle.Padding(8, 11, 11, 11), mygostyle.Gap(2), mygostyle.Background(p.surface),
		mygostyle.BorderWidth(1), mygostyle.BorderColor(p.line), mygostyle.Radius(8)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(34), mygostyle.Gap(2), mygostyle.Align(mygostyle.Center)).Children(func() {
			label("Mermaid 图表", scaleMarkdownSize(10, state.zoom), p.muted).Style(mygostyle.FontWeight(600))
			ui.Spacer()
			ui.Row().Style(mygostyle.Gap(2), mygostyle.Align(mygostyle.Center)).KeepFocus().Children(func() {
				ui.Show(func() bool {
					diagram.revision.Get()
					return diagram.bitmap != nil
				}, func() {
					iconButton(markdownEditorControlKey(state, "mermaid-expand-"+previewKey), "expand", "放大查看", p).
						Style(mygostyle.Width(30), mygostyle.Height(30)).OnClick(func() {
						s.openMarkdownBitmapViewer(state, diagram.bitmap)
					})
				})
				s.overflowMenu(p, markdownEditorControlKey(state, "mermaid-more-"+previewKey), "更多图表操作", false, func(menu *overflowMenuBuilder) {
					menu.Item("copy-source", "复制图表源码").Icon("copy").OnChoose(func() {
						s.copyTextToClipboard(c, source, "")
					})
				})
			})
		})
		type preview struct {
			bitmap  *ui.Bitmap
			loading bool
			message string
		}
		ui.DynamicOn(func() preview {
			diagram.revision.Get()
			return preview{bitmap: diagram.bitmap, loading: diagram.loading, message: diagram.error}
		}, func(current preview) {
			if bitmap := current.bitmap; bitmap != nil {
				width, height := bitmap.Size()
				if width < 1 || height < 1 {
					width, height = 640, 360
				}
				image := ui.Image(bitmap).Fit(ui.Contain).Key(markdownEditorControlKey(state, "mermaid-preview-"+previewKey)).
					Style(mygostyle.Width(minFloat32(float32(width), 1000)), mygostyle.MaxWidth(mygostyle.Percent(100)),
						mygostyle.Height(mygostyle.Auto), mygostyle.AspectRatio(float32(width)/float32(height)), mygostyle.MaxHeight(700)).
					Label("Mermaid 图表预览")
				// The live editor uses a press on the diagram body to reveal its source.
				if state.live == nil || state.readOnly ||
					state.componentEditor != nil && state.componentEditor.Mode() == markdownui.Preview {
					image.OnClick(func() { s.openMarkdownBitmapViewer(state, bitmap) })
				}
			}
			if current.loading {
				label("正在离线渲染图表…", scaleMarkdownSize(11, state.zoom), p.muted)
			}
			if current.message != "" {
				message := current.message
				if current.bitmap != nil {
					message = "图表更新失败，仍显示上一次有效结果：" + message
				}
				label(message, scaleMarkdownSize(11, state.zoom), p.amber).Style(mygostyle.Wrap(true))
			}
		})
	})
}

func (d *markdownDiagramState) refresh() {
	if d.revision != nil {
		d.revision.Set(d.revision.Peek() + 1)
	}
}

func (s *app) renderMermaidDiagram(state *markdownEditorState, partID uint64, source, key string, diagram *markdownDiagramState) {
	if state.rendererError != "" {
		diagram.key, diagram.source, diagram.error = key, source, state.rendererError
		return
	}
	if diagram.cancel != nil {
		diagram.cancel()
	}
	lease, leaseErr := s.beginMarkdownPreviewJob()
	if leaseErr != nil {
		diagram.key, diagram.loading = key, false
		return
	}
	ctx, cancel := context.WithCancel(lease.Context())
	dark := key == source+"\x00dark"
	diagram.cancel, diagram.key, diagram.source, diagram.dark, diagram.loading = cancel, key, source, dark, true
	diagram.error = ""
	renderer := state.renderer
	owner := s.mermaidInitializerFor()
	win := s.win
	post := func(apply func()) {
		if win == nil || win.IsDestroyed() {
			cancel()
			lease.Cancel()
			return
		}
		win.Update(func() {
			defer cancel()
			defer lease.Cancel()
			if s.win != win || s.markdownPreviewJobsClosed() {
				return
			}
			apply()
		})
	}
	go func() {
		defer lease.Complete(nil)
		if renderer == nil {
			var message string
			renderer, message = owner.load(ctx)
			if message != "" {
				post(func() {
					if markdownMermaidResultRelevant(state, s.materialsUnit.state.markdown, diagram, partID, key, ctx, s.materialsUnit.state.documentPath) {
						diagram.loading, diagram.error = false, message
						diagram.refresh()
					}
				})
				return
			}
		}
		if ctx.Err() != nil {
			cancel()
			lease.Cancel()
			return
		}
		result := renderer.RenderDebounced(ctx, source, dark)
		var bitmap *ui.Bitmap
		var err error
		if result.Success() {
			bitmap, err = ui.DecodeBitmap(result.PNG)
		} else if result.Error != "" {
			err = fmt.Errorf("%s", result.Error)
		}
		post(func() {
			if !markdownMermaidResultRelevant(state, s.materialsUnit.state.markdown, diagram, partID, key, ctx, s.materialsUnit.state.documentPath) {
				return
			}
			defer diagram.refresh()
			diagram.loading = false
			if err != nil {
				diagram.error = err.Error()
				return
			}
			diagram.bitmap = bitmap
		})
	}()
}

// markdownMermaidResultRelevant is the production stale-result gate shared by
// Mermaid completion and the MAT04 manual proof. It deliberately checks the
// captured document state, diagram identity, source/theme key, and cancellation
// before allowing an asynchronous render to replace the last valid bitmap.
func markdownMermaidResultRelevant(state, currentState *markdownEditorState, diagram *markdownDiagramState, partID uint64, key string, ctx context.Context, currentPath string) bool {
	if state == nil || diagram == nil || ctx == nil || state.closed {
		return false
	}
	if state.binding != nil {
		if state.binding.isCurrent == nil || !state.binding.isCurrent() {
			return false
		}
	} else if !state.detached && (currentState != state || state.path != currentPath) {
		return false
	}
	return state.diagrams[partID] == diagram && diagram.key == key && ctx.Err() == nil
}

func minFloat32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}
