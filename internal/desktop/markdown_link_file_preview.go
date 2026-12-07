package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/png"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
	"silverwing-go/internal/media"
	markdownui "silverwing-go/internal/ui/markdown"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
)

type markdownLinkFilePreview struct {
	open, loading             bool
	home                      string
	originScope               string
	owner                     *markdownEditorState
	ownerVersion              uint64
	composer                  *requirementCommentComposer
	draftID                   string
	target                    markdownui.LinkTarget
	ctx                       context.Context
	cancel                    context.CancelFunc
	content                   documents.Content
	errorText                 string
	reader                    *markdownui.ReaderState
	code                      nativeCodePreviewState
	positioned                bool
	bitmap                    *ui.Bitmap
	bitmapWidth, bitmapHeight int
	pdf                       *media.PDFDocument
	page, pages               int
	request                   uint64
}

func (s *app) markdownLinkFileCurrent(viewer *markdownLinkFilePreview) bool {
	if viewer == nil || s.materialsUnit.state.markdownLinkFile != viewer || !viewer.open || viewer.ctx.Err() != nil || s.snapshot.Home != viewer.home || viewer.owner == nil || viewer.owner.closed {
		return false
	}
	if viewer.originScope != "" && viewer.originScope != s.markdownLinkOriginScope() {
		return false
	}
	if viewer.owner.doc == nil || viewer.owner.doc.Snapshot().Version != viewer.ownerVersion {
		return false
	}
	if isCommentDraftMarkdownOwner(viewer.owner) {
		state, composers := viewer.composer, s.requirementUnit.state.commentComposers
		return composers != nil && state != nil && composers.active == state && state.open &&
			state.navigation == s.commentComposerNavigation() && viewer.owner.taskID == "comment-draft:"+viewer.draftID &&
			s.commentMarkdownCurrent(state, viewer.owner, viewer.draftID)
	}
	if isSkillMarkdownPreview(viewer.owner) {
		return s.skillMarkdownPreviewCurrent(viewer.owner)
	}
	if !viewer.owner.detached {
		return s.markdownEditorIsCurrent(viewer.owner)
	}
	return true
}

func (s *app) markdownLinkOriginScope() string {
	task := s.taskUnit.currentTask()
	return strings.Join([]string{s.snapshot.Home, s.page, fmt.Sprint(s.tab), s.settingsUnit.state.settingsPage, s.materialsUnit.state.documentPath, task.id, task.createdAt, task.materialsPath}, "\x00")
}

func (s *app) closeMarkdownLinkFile() {
	s.closeMarkdownLinkFilePreview(s.materialsUnit.state.markdownLinkFile)
}

func (s *app) closeMarkdownLinkFilePreview(viewer *markdownLinkFilePreview) {
	if viewer == nil {
		return
	}
	if s.materialsUnit.state.markdownLinkFile == viewer {
		s.materialsUnit.state.markdownLinkFile = nil
	}
	viewer.open = false
	if viewer.cancel != nil {
		viewer.cancel()
	}
	if viewer.reader != nil {
		viewer.reader.Close()
	}
	if viewer.pdf != nil {
		document := viewer.pdf
		viewer.pdf = nil
		go document.Close()
	}
	s.refreshDesktop()
}

func (s *app) openMarkdownFileLink(owner *markdownEditorState, target markdownui.LinkTarget) {
	if owner == nil || owner.closed || owner.doc == nil {
		return
	}
	defer s.refreshDesktop()
	if owner.live != nil {
		if err := s.captureMarkdownEditorInput(owner); err != nil {
			s.lastError = err.Error()
			return
		}
	}
	s.closeMarkdownLinkFile()
	ctx, cancel := context.WithCancel(context.Background())
	viewer := &markdownLinkFilePreview{open: true, loading: true, home: s.snapshot.Home, owner: owner, ownerVersion: owner.doc.Snapshot().Version, target: target, ctx: ctx, cancel: cancel}
	viewer.originScope = s.markdownLinkOriginScope()
	if isCommentDraftMarkdownOwner(owner) && s.requirementUnit.state.commentComposers != nil {
		viewer.composer = s.requirementUnit.state.commentComposers.active
		if viewer.composer != nil {
			viewer.draftID = viewer.composer.draft.ID
		}
	}
	s.materialsUnit.state.markdownLinkFile = viewer
	if !s.markdownLinkFileCurrent(viewer) {
		s.closeMarkdownLinkFilePreview(viewer)
		return
	}
	action := application.Action{Kind: "document.link-preview", Path: target.Path, Payload: map[string]any{"sourcePath": owner.path}}
	if !owner.detached && owner.binding == nil && owner.taskID == s.taskUnit.currentTask().id {
		task := s.taskUnit.currentTask()
		action.TaskID = task.id
		action.Payload["draftTaskPath"] = task.path
		action.Payload["draftMaterialsRoot"] = task.materialsPath
		action.Payload["desktopRenameTaskCreatedAt"] = task.createdAt
		action.Payload["materialsHome"] = s.snapshot.Home
	}
	backend, window := s.backend, s.win
	if backend == nil || window == nil || window.IsDestroyed() {
		viewer.loading = false
		viewer.errorText = "窗口或文件读取服务不可用"
		return
	}
	go func() {
		result, err := backend.Dispatch(ctx, action)
		if ctx.Err() != nil || window.IsDestroyed() {
			return
		}
		s.postDesktop(window, func() {
			if !s.markdownLinkFileCurrent(viewer) {
				return
			}
			viewer.loading = false
			if err != nil {
				viewer.errorText = err.Error()
				return
			}
			encoded, encodeErr := json.Marshal(result.Data)
			if encodeErr != nil {
				viewer.errorText = encodeErr.Error()
				return
			}
			if err := json.Unmarshal(encoded, &viewer.content); err != nil {
				viewer.errorText = err.Error()
				return
			}
			viewer.content.ReadOnly = true
			if viewer.content.Kind == "markdown" {
				viewer.reader = markdownui.NewReaderState(markdownui.Document{ID: "link-file:" + viewer.content.Path, Path: viewer.content.Path, Source: viewer.content.Text})
				viewer.reader.RevealLocation(viewer.target.Line, viewer.target.Fragment)
			}
			if viewer.content.Kind == "image" || viewer.content.Kind == "pdf" {
				s.loadMarkdownLinkMedia(viewer)
			}
		})
	}()
}

func (s *app) loadMarkdownLinkMedia(viewer *markdownLinkFilePreview) {
	if !s.markdownLinkFileCurrent(viewer) || s.win == nil || viewer.loading {
		return
	}
	viewer.loading = true
	viewer.request++
	generation := viewer.request
	window, ctx := s.win, viewer.ctx
	pdf, page, path, kind := viewer.pdf, viewer.page, viewer.content.Path, viewer.content.Kind
	go func() {
		var bitmap *ui.Bitmap
		var err error
		var width, height, pages int
		opened := false
		if kind == "image" {
			bitmap, err = decodeNativeImagePreview(ctx, path, 1400)
			if err == nil {
				document, openErr := media.OpenImage(ctx, path, media.Options{})
				if openErr == nil {
					info := document.Info()
					width, height = info.Width, info.Height
					_ = document.Close()
				}
			}
		} else {
			if pdf == nil {
				pdf, err = media.OpenPDF(ctx, path, media.Options{PDFiumPath: nativePDFiumPath()})
				opened = err == nil
			}
			if err == nil {
				pages = pdf.Info().PageCount
				var rendered media.RenderedPage
				rendered, err = pdf.RenderPagePNG(ctx, page, 1200)
				if err == nil {
					bitmap, err = ui.DecodeBitmap(rendered.PNG)
					if config, _, e := image.DecodeConfig(bytes.NewReader(rendered.PNG)); e == nil {
						width, height = config.Width, config.Height
					}
				}
			}
		}
		if ctx.Err() != nil || window.IsDestroyed() {
			if opened && pdf != nil {
				_ = pdf.Close()
			}
			return
		}
		s.postDesktop(window, func() {
			if !s.markdownLinkFileCurrent(viewer) || viewer.request != generation {
				if opened && pdf != nil {
					go pdf.Close()
				}
				return
			}
			viewer.loading = false
			if opened {
				viewer.pdf = pdf
			}
			if err != nil {
				viewer.errorText = err.Error()
				return
			}
			viewer.bitmap, viewer.bitmapWidth, viewer.bitmapHeight = bitmap, width, height
			viewer.pages = pages
		})
	}()
}

func (s *app) renderMarkdownLinkFile(p palette) {
	if viewer := s.materialsUnit.state.markdownLinkFile; viewer != nil && viewer.composer != nil {
		return // The owning composer is drawn later in the frame.
	}
	s.renderMarkdownLinkFileLayer(p)
}

func (s *app) renderCommentDraftMarkdownLinkFile(p palette) {
	if viewer := s.materialsUnit.state.markdownLinkFile; viewer != nil && viewer.composer != nil {
		s.renderMarkdownLinkFileLayer(p)
	}
}

func (s *app) renderMarkdownLinkFileLayer(p palette) {
	c := ui.Current()
	viewer := s.materialsUnit.state.markdownLinkFile
	if viewer == nil {
		return
	}
	changes := s.desktopState().changes
	open := ui.NewSignal(viewer.open)
	size := c.Size()
	ui.Watch(func() bool { changes.Get(); return s.markdownLinkFileCurrent(viewer) }, func(current, _ bool) {
		if !current {
			open.Set(false)
		}
	})
	ui.Watch(open.Get, func(show, _ bool) {
		if !show {
			s.closeMarkdownLinkFilePreview(viewer)
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, .32)))
		panel.Key("markdown-file-link-preview").Style(
			style.Width(func() style.Length { return style.Px(max(240, min(1150, size.Get().Width-48))) }),
			style.Height(func() style.Length { return style.Px(max(200, size.Get().Height-70)) }),
			style.Padding(16), style.Gap(10), style.Background(p.surface), style.Radius(12),
		)
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				label(filepath.Base(viewer.target.Path)+" · 只读", 15, p.text).Style(style.FontWeight(600), style.SingleLine(true))
				label(viewer.target.Path, 11, p.muted).Style(style.SingleLine(true)).Tooltip(viewer.target.Path)
			})
			action("link-file-return", "chevron-left", "返回原文", p, false).OnClick(func() { open.Set(false) })
		})
		loading := func() bool { changes.Get(); return viewer.loading }
		ui.Show(loading, func() { label("正在读取文件…", 13, p.muted) })
		ui.Show(func() bool { changes.Get(); return viewer.errorText != "" }, func() {
			ui.Text(func() string { changes.Get(); return viewer.errorText }).Style(style.FontSize(13), style.TextColor(p.danger), style.Wrap(true))
		})
		ui.DynamicOn(func() string {
			changes.Get()
			if viewer.loading || viewer.errorText != "" {
				return ""
			}
			return viewer.content.Kind
		}, func(kind string) {
			switch kind {
			case "markdown":
				markdownui.MarkdownReader(viewer.reader, markdownui.ReaderOptions{
					Theme: &md.Theme{Font: markdownSansFontFamily, FontSize: 15, Text: p.text, Muted: p.muted, Link: p.blue,
						CodeFont: "monospace", TableBorder: p.line, TableHeader: p.soft},
					OnNavigate: func(target markdownui.LinkTarget) {
						if !s.markdownLinkFileCurrent(viewer) {
							return
						}
						if target.URL != "" {
							s.act("system.open", "", "", "", target.URL, "", nil)
						} else {
							s.openMarkdownFileLink(viewer.owner, target)
						}
					}, OnError: func(err error) { viewer.errorText = err.Error(); s.refreshDesktop() },
				}).Style(style.Grow(1))
			case "text", "json", "table":
				view := viewer.code.bind("link-file:"+viewer.content.Path, viewer.content.Path, viewer.content.Text)
				if !viewer.positioned && viewer.target.Line > 0 {
					at := markdownLinkLocationOffset(viewer.content.Text, viewer.target.Line, viewer.target.Column)
					view.Select(at, at)
					viewer.positioned = true
				}
				renderNativeCodePreview(p, &viewer.code, "link-file:"+viewer.content.Path, viewer.content.Path,
					viewer.content.Text, "link-file-code").Style(style.Grow(1))
			case "image", "pdf":
				s.renderMarkdownLinkMedia(p, viewer, size, changes)
			case "":
				return
			default:
				label("此格式暂不支持应用内预览。", 13, p.muted)
			}
		})
		ui.Show(func() bool {
			changes.Get()
			return viewer.errorText != "" || viewer.content.Kind == "unsupported"
		}, func() {
			action("link-file-system-open", "external-link", "使用系统程序打开", p, false).OnClick(func() {
				if s.markdownLinkFileCurrent(viewer) {
					s.act("system.open", "", "", "", viewer.target.Path, "", nil)
				}
			})
		})
	})
}

func (s *app) renderMarkdownLinkMedia(p palette, viewer *markdownLinkFilePreview, size ui.Reader[ui.Size], changes ui.Reader[uint64]) {
	if viewer.pages > 0 {
		move := func(delta int) {
			page := viewer.page + delta
			if !s.markdownLinkFileCurrent(viewer) || viewer.loading || page < 0 || page >= viewer.pages {
				return
			}
			viewer.page = page
			s.loadMarkdownLinkMedia(viewer)
			s.refreshDesktop()
		}
		ui.Row().Style(style.Gap(8)).Children(func() {
			ui.Button("上一页").Disabled(viewer.page == 0).OnClick(func() { move(-1) })
			label(fmt.Sprintf("%d / %d", viewer.page+1, viewer.pages), 12, p.text)
			ui.Button("下一页").Disabled(viewer.page+1 >= viewer.pages).OnClick(func() { move(1) })
		})
	}
	if viewer.bitmap == nil {
		return
	}
	width := func() float32 { return max(1, min(1050, size.Get().Width-100)) }
	height := func() float32 {
		if viewer.bitmapWidth <= 0 {
			return width()
		}
		return width() * float32(viewer.bitmapHeight) / float32(viewer.bitmapWidth)
	}
	ui.ScrollView().Style(style.Overflow(style.ScrollBoth), style.Grow(1)).Children(func() {
		ui.DynamicOn(func() *ui.Bitmap { changes.Get(); return viewer.bitmap }, func(bitmap *ui.Bitmap) {
			if bitmap != nil {
				ui.Image(bitmap).Style(style.Width(func() style.Length { return style.Px(width()) }),
					style.Height(func() style.Length { return style.Px(height()) }))
			}
		})
	})
}

func markdownLinkLocationOffset(source string, line, column int) int {
	source = strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
	at := 0
	for current := 1; current < line; current++ {
		next := strings.IndexByte(source[at:], '\n')
		if next < 0 {
			return len(source)
		}
		at += next + 1
	}
	for current := 1; current < column && at < len(source) && source[at] != '\n'; current++ {
		_, size := utf8.DecodeRuneInString(source[at:])
		at += size
	}
	return at
}
