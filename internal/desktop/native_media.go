package desktop

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"

	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
	"silverwing-go/internal/media"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type nativeMediaState struct {
	mu               sync.Mutex
	ctx              context.Context
	cancel           context.CancelFunc
	wg               sync.WaitGroup
	closed           bool
	renderGeneration uint64

	path string
	kind string

	pdf       *media.PDFDocument
	image     *media.ImageDocument
	pdfInfo   media.DocumentInfo
	imageInfo media.ImageInfo
	textIndex *media.TextIndex

	page            int
	zoom            int
	fit             bool
	bitmap          *ui.Bitmap
	bitmapKey       string
	wantedRenderKey string
	renderLoading   bool
	renderCancel    context.CancelFunc
	openLoading     bool
	textLoading     bool
	textError       string
	search          string
	searchKey       string
	searchResults   []pdfTextMatch
	searchResult    int
	materialsHit    *documents.SearchHit
	pdfSelection    pdfTextSelection
	pdfPageElements map[int]ui.Element
	selecting       bool
	showPDFText     bool
	pageInput       string
	viewerWidth     float32
	viewerHeight    float32
	previewError    string
	viewChanges     *ui.Signal[uint64]
	pageDraft       *ui.Signal[string]
	searchDraft     *ui.Signal[string]

	pdfPages                  *ui.ListElement[int, int]
	pdfPageScroll             *ui.ScrollState
	pdfPageBitmaps            map[int]pdfPageBitmap
	pdfRenders                *pdfRenderQueue
	pdfPageErrors             map[int]string
	pdfRestoreIndex           int
	pdfRestoreOffset          int
	pdfRestoreID              uint64
	pdfRestoreAnchor          bool
	pdfRestoreOffsetWait      bool
	pdfRestoreScrollRequested bool
	pdfPagePosition           int
	pdfPageOffset             int
	pdfPositionReady          bool
	pdfRenderTraceMu          sync.Mutex
	pdfRenderTraces           map[string]pdfPageRenderJobTrace

	imageExpanded           bool
	imageDialog             *ui.Signal[bool]
	imageExpandedBitmap     *ui.Bitmap
	imageExpandedLoading    bool
	imageExpandedError      string
	imageExpandedCancel     context.CancelFunc
	imageExpandedGeneration uint64
	imageZoom               float32
	imageOffsetX            float32
	imageOffsetY            float32
	imageDragging           bool
	imageDragX              float32
	imageDragY              float32
	imagePressX             float32
	imagePressY             float32
	imagePressOutside       bool
	imageMoved              bool
	imageViewportWidth      float32
	imageViewportHeight     float32
}

type pdfTextMatch struct {
	page       int
	start, end int
	text       string
}

func (m *nativeMediaState) changes() *ui.Signal[uint64] {
	if m.viewChanges == nil {
		m.viewChanges = ui.NewSignal(uint64(0))
	}
	return m.viewChanges
}

// Model mutations are committed on the window thread. Bindings and rendering
// jobs observe the values they need without replacing the mounted viewer.
func (m *nativeMediaState) publish() {
	if m.imageDialog != nil {
		m.imageDialog.Set(m.imageExpanded)
	}
	if m.pageDraft != nil {
		m.pageDraft.Set(m.pageInput)
	}
	if m.searchDraft != nil {
		m.searchDraft.Set(m.search)
	}
	if m.viewChanges != nil {
		m.viewChanges.Update(func(value uint64) uint64 { return value + 1 })
	}
}

func (m *nativeMediaState) task(run func(context.Context)) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return false
	}
	ctx := m.ctx
	m.wg.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		run(ctx)
	}()
	return true
}

func (s *app) openNativeMedia(path, kind string) {
	defer s.refreshDesktop()
	s.materialsUnit.closeNativeMedia()
	if path == "" {
		s.materialsUnit.state.nativeMedia = &nativeMediaState{path: s.materialsUnit.state.documentPath, kind: kind, previewError: "后端未返回经过校验的文件路径，无法打开媒体预览。"}
		return
	}
	// Every accepted document.read is a new disk snapshot, including an
	// explicit reread or window-activation refresh of the same path.
	ctx, cancel := context.WithCancel(context.Background())
	zoom := 100
	if kind == "pdf" {
		zoom = s.readingZoom()
	}
	m := &nativeMediaState{ctx: ctx, cancel: cancel, path: path, kind: kind, zoom: zoom, fit: true, openLoading: true, pageInput: "1"}
	s.materialsUnit.state.nativeMedia = m
	m.task(func(ctx context.Context) {
		var (
			pdfDoc   *media.PDFDocument
			imageDoc *media.ImageDocument
			err      error
		)
		if kind == "pdf" {
			pdfDoc, err = media.OpenPDF(ctx, path, media.Options{PDFiumPath: nativePDFiumPath()})
		} else {
			imageDoc, err = media.OpenImage(ctx, path, media.Options{})
		}
		if err != nil {
			s.updateNativeMedia(m, func() {
				m.openLoading = false
				if ctx.Err() == nil {
					m.previewError = err.Error()
				}
			})
			return
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			if pdfDoc != nil {
				_ = pdfDoc.Close()
			}
			if imageDoc != nil {
				_ = imageDoc.Close()
			}
			return
		}
		m.pdf, m.image = pdfDoc, imageDoc
		var pdfInfo media.DocumentInfo
		var imageInfo media.ImageInfo
		if pdfDoc != nil {
			pdfInfo = pdfDoc.Info()
		}
		if imageDoc != nil {
			imageInfo = imageDoc.Info()
		}
		m.mu.Unlock()
		s.updateNativeMedia(m, func() {
			m.pdfInfo, m.imageInfo = pdfInfo, imageInfo
			m.openLoading = false
			if pdfDoc != nil {
				s.initializePDFReadingPosition(m)
			} else {
				m.pageInput = "1"
			}
		})
	})
}

func nativePDFiumPath() string {
	resources, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return ""
	}
	name := "libpdfium.so"
	if runtime.GOOS == "windows" {
		name = "pdfium.dll"
	} else if runtime.GOOS == "darwin" {
		name = "libpdfium.dylib"
	}
	return filepath.Join(resources, "native", name)
}

func (s *materialsController) closeNativeMedia() {
	m := s.state.nativeMedia
	s.state.nativeMedia = nil
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	if m.cancel != nil {
		m.cancel()
	}
	m.pdfRenders.close()
	if m.imageExpandedCancel != nil {
		m.imageExpandedCancel()
		m.imageExpandedCancel = nil
	}
	if m.renderCancel != nil {
		m.renderCancel()
		m.renderCancel = nil
	}
	m.mu.Unlock()
	m.imageExpanded = false
	m.publish()
	go func() {
		m.wg.Wait()
		m.mu.Lock()
		pdfDoc, imageDoc := m.pdf, m.image
		m.pdf, m.image = nil, nil
		m.mu.Unlock()
		if pdfDoc != nil {
			_ = pdfDoc.Close()
		}
		if imageDoc != nil {
			_ = imageDoc.Close()
		}
	}()
}

func (s *app) updateNativeMedia(m *nativeMediaState, update func()) bool {
	win := s.win
	if win == nil || win.IsDestroyed() {
		return false
	}
	s.postDesktop(win, func() {
		if s.materialsUnit.state.nativeMedia != m || m.closed {
			return
		}
		update()
		m.publish()
	})
	return true
}

func (s *app) nativeMediaOwner() *nativeMediaState {
	_ = s.desktopState().changes.Get()
	return s.materialsUnit.state.nativeMedia
}

func (s *app) renderNativeMediaControls(p palette) {
	ui.DynamicOn(s.nativeMediaOwner, func(m *nativeMediaState) {
		if m == nil {
			ui.Row().Style(style.Height(38), style.Padding(0, 14)).Children(func() {
				label("正在准备本地预览…", 12, p.muted)
			})
			return
		}
		ui.Row().Style(style.Height(42), style.NoShrink(true), style.Padding(0, 12), style.Gap(6),
			style.Background(p.surface), style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.line), style.Align(style.Center),
		).Children(func() {
			if m.kind == "pdf" {
				s.renderPDFControls(p, m)
			} else {
				s.renderImageControls(p, m)
			}
		})
	})
}

func (s *app) renderPDFControls(p palette, m *nativeMediaState) {
	changes := m.changes()
	if m.pageDraft == nil {
		m.pageDraft = ui.NewSignal(m.pageInput)
	}
	ui.Watch(m.pageDraft.Get, func(value, _ string) { m.pageInput = value })
	jump := func() {
		var page int
		if _, err := fmt.Sscanf(m.pageInput, "%d", &page); err == nil && page >= 1 && page <= m.pdfInfo.PageCount {
			s.navigatePDFPage(m, page-1)
		}
	}
	miniButton(p, "pdf-prev", "chevron-left", "上一页", false).OnClick(func() {
		if m.pdfInfo.PageCount > 0 && m.page > 0 {
			s.navigatePDFPage(m, m.page-1)
		}
	})
	ui.Text(func() string {
		_ = changes.Get()
		if m.pdfInfo.PageCount > 0 {
			return fmt.Sprintf("第 %d / %d 页", m.page+1, m.pdfInfo.PageCount)
		}
		return "PDF"
	}).Style(style.FontSize(12), style.TextColor(p.text), style.NoWrap(true))
	miniButton(p, "pdf-next", "chevron", "下一页", false).OnClick(func() {
		if m.page+1 < m.pdfInfo.PageCount {
			s.navigatePDFPage(m, m.page+1)
		}
	})
	actionButton("pdf-go", "arrow", "跳转", p, false).OnClick(jump)
	ui.TextInput(m.pageDraft).Placeholder("页").OnSubmit(jump).Key("pdf-page-input").
		Style(style.Width(48), style.Height(28))
	ui.Box().Style(style.Width(1), style.Height(20), style.Background(p.line))
	miniButton(p, "pdf-zoom-out", "minus", "缩小", false).OnClick(func() { s.changePDFZoom(m, m.zoom-25) })
	ui.Text(func() string {
		_ = changes.Get()
		return fmt.Sprintf("%d%%", m.zoom)
	}).Style(style.FontSize(11), style.TextColor(p.muted), style.Width(42), style.NoWrap(true))
	miniButton(p, "pdf-zoom-in", "plus", "放大", false).OnClick(func() { s.changePDFZoom(m, m.zoom+25) })
	actionButton("pdf-fit", "expand", "适合宽度", p, false).OnClick(func() { s.changePDFZoom(m, 100) })
	ui.Spacer()
	miniButton(p, "pdf-outline", "list", "文档目录", false).Menu(func(menu *ui.Menu) {
		if len(m.pdfInfo.Outline) == 0 {
			menu.Item("此 PDF 没有目录").Disabled(true)
			return
		}
		for _, entry := range m.pdfInfo.Outline {
			name := strings.Repeat("　", maxInt(entry.Depth, 0)) + entry.Title
			menu.Item(name).OnClick(func() { s.navigatePDFPage(m, entry.PageIndex) })
		}
	})
	ui.DynamicOn(func() bool {
		_ = changes.Get()
		return m.showPDFText
	}, func(shown bool) {
		title := "查找文本"
		if shown {
			title = "隐藏文本"
		}
		actionButton("pdf-text-toggle", "file", title, p, shown).OnClick(func() {
			m.showPDFText = !m.showPDFText
			if m.showPDFText {
				s.openDocumentFind()
				s.requestPDFTextIndex(m)
			}
			m.publish()
			s.refreshDesktop()
		})
	})
}

func (s *app) renderImageControls(p palette, m *nativeMediaState) {
	changes := m.changes()
	position := func() ([]string, int) {
		images := s.imageDocuments()
		for i, path := range images {
			if path == m.path {
				return images, i
			}
		}
		return images, -1
	}
	move := func(step int) {
		images, i := position()
		if next := i + step; i >= 0 && next >= 0 && next < len(images) {
			s.selectDocument(images[next])
			s.refreshDesktop()
		}
	}
	miniButton(p, "image-prev", "chevron-left", "上一张图片", false).OnClick(func() { move(-1) })
	type imagePosition struct{ index, count int }
	ui.DynamicOn(func() imagePosition {
		_ = s.desktopState().changes.Get()
		images, index := position()
		return imagePosition{index, len(images)}
	}, func(pos imagePosition) {
		if pos.index >= 0 {
			label(fmt.Sprintf("%d / %d", pos.index+1, pos.count), 11, p.muted).Style(style.NoWrap(true))
		}
	})
	miniButton(p, "image-next", "chevron", "下一张图片", false).OnClick(func() { move(1) })
	ui.Box().Style(style.Width(1), style.Height(20), style.Background(p.line))
	ui.DynamicOn(func() bool {
		_ = changes.Get()
		return m.fit
	}, func(fit bool) {
		actionButton("image-fit", "expand", "适合窗口", p, fit).OnClick(func() {
			m.fit = true
			m.publish()
		})
	})
	ui.DynamicOn(func() bool {
		_ = changes.Get()
		return !m.fit && m.zoom == 100
	}, func(actual bool) {
		actionButton("image-actual", "image", "原始大小", p, actual).OnClick(func() {
			m.fit, m.zoom = false, 100
			m.publish()
		})
	})
	scale := func(step int) {
		if m.fit {
			m.fit, m.zoom = false, 100
		}
		m.zoom = clampInt(m.zoom+step, 10, 400)
		m.publish()
	}
	miniButton(p, "image-zoom-out", "minus", "缩小", false).OnClick(func() { scale(-10) })
	miniButton(p, "image-zoom-in", "plus", "放大", false).OnClick(func() { scale(10) })
	ui.Text(func() string {
		_ = changes.Get()
		zoom := m.zoom
		if m.fit {
			zoom = s.fitImageZoom(m)
		}
		return fmt.Sprintf("%d%%", zoom)
	}).Style(style.FontSize(11), style.TextColor(p.muted), style.Width(42), style.NoWrap(true))
	actionButton("image-expand", "expand", "放大查看图片", p, false).OnClick(func() { s.openNativeImageViewer(m) })
	ui.Spacer()
	ui.Text(func() string {
		_ = changes.Get()
		return fmt.Sprintf("%d × %d · %s", m.imageInfo.Width, m.imageInfo.Height, strings.ToUpper(m.imageInfo.Format))
	}).Style(style.FontSize(11), style.TextColor(p.muted), style.NoWrap(true))
}

func (s *app) renderNativeMedia(p palette, viewport ui.Rect) {
	ui.DynamicOn(s.nativeMediaOwner, func(m *nativeMediaState) {
		if m == nil {
			label("正在准备本地预览…", 13, p.muted)
			return
		}
		s.mountNativeMedia(p, m, viewport)
	})
}

func (s *app) mountNativeMedia(p palette, m *nativeMediaState, viewport ui.Rect) {
	changes := m.changes()
	box := ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
	window, measured := ui.Current().Size(), box.Size()
	size := func() ui.Size {
		area := measured.Get()
		if area.Width <= 0 {
			area.Width = viewport.W
			if area.Width <= 0 {
				area.Width = window.Get().Width
			}
		}
		if area.Height <= 0 {
			area.Height = viewport.H
			if area.Height <= 0 {
				area.Height = window.Get().Height
			}
		}
		return area
	}
	ui.Watch(size, func(area, _ ui.Size) {
		m.viewerWidth, m.viewerHeight = area.Width, area.Height
		m.publish()
	})
	type mediaPhase struct {
		opening, closed bool
		error           string
	}
	box.Children(func() {
		ui.DynamicOn(func() mediaPhase {
			_ = changes.Get()
			return mediaPhase{m.openLoading, m.closed, m.previewError}
		}, func(phase mediaPhase) {
			if phase.closed {
				return
			}
			if phase.error != "" {
				s.renderMaterialsPreviewFallback(p, "无法预览此文件："+phase.error)
				return
			}
			if phase.opening {
				label("正在读取并解码文件…", 13, p.muted)
				return
			}
			if m.kind == "pdf" {
				s.renderContinuousPDF(p, m, m.viewerWidth, m.viewerHeight)
				return
			}
			type inlineRender struct {
				width, height  float32
				requestedWidth int
			}
			ui.Watch(func() inlineRender {
				_ = changes.Get()
				return inlineRender{m.viewerWidth, m.viewerHeight, s.nativeImageRenderWidth(m)}
			}, func(value, _ inlineRender) {
				s.requestNativeMediaRender(m, value.width, value.height)
				m.publish()
			})
			ui.Show(func() bool {
				_ = changes.Get()
				return m.bitmap != nil && m.bitmapKey == m.wantedRenderKey
			}, func() {
				s.renderImageCanvas(p, m, m.viewerWidth, m.viewerHeight)
			}, func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(220), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					label("正在生成页面图像…", 13, p.muted)
				})
			})
			s.renderNativeImageViewer(p, m)
		})
	})
}

func (s *app) renderImageCanvas(p palette, m *nativeMediaState, width, height float32) {
	changes := m.changes()
	display := func() (float32, float32) {
		_ = changes.Get()
		scale := float32(m.zoom) / 100
		if m.fit {
			scale = float32(s.fitImageZoom(m)) / 100
		}
		if scale <= 0 {
			scale = 1
		}
		return float32(m.imageInfo.Width) * scale, float32(m.imageInfo.Height) * scale
	}
	ui.Show(func() bool {
		w, h := display()
		return w >= 1 && h >= 1
	}, func() {
		ui.ScrollView().Style(style.Overflow(style.ScrollBoth), style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).
			Focusable().Label("资料图片画布").
			OnScroll(func(event ui.ScrollEvent) bool { return s.handleNativeImageCanvasWheel(m, event) }).
			OnKey(func(event ui.KeyEvent) bool { return s.handleNativeImageCanvasKey(m, event) }).
			Children(func() {
				ui.Box().Style(
					style.Width(func() style.Length {
						w, _ := display()
						return style.Px(maxFloat32(w, positiveMediaExtent(m.viewerWidth, width)))
					}),
					style.Height(func() style.Length {
						_, h := display()
						return style.Px(maxFloat32(h, positiveMediaExtent(m.viewerHeight, height)))
					}),
					style.Align(style.Center), style.Justify(style.Center),
				).Children(func() {
					ui.Image(func() ui.ImageSource { _ = changes.Get(); return m.bitmap }).Style(
						style.Width(func() style.Length { w, _ := display(); return style.Px(w) }),
						style.Height(func() style.Length { _, h := display(); return style.Px(h) }),
					)
				})
			})
	}, func() { label("图片尺寸无效。", 12, p.amber) })
}

func positiveMediaExtent(measured, fallback float32) float32 {
	if measured > 0 {
		return measured
	}
	return fallback
}

func (s *app) handleNativeImageCanvasWheel(m *nativeMediaState, event ui.ScrollEvent) bool {
	if m == nil || event.DY == 0 || event.Mods&ui.Shift != 0 {
		return false
	}
	if m.fit {
		m.zoom = s.fitImageZoom(m)
	}
	m.fit = false
	if event.DY < 0 {
		m.zoom = minInt(m.zoom+10, 400)
	} else {
		m.zoom = maxInt(m.zoom-10, minInt(10, s.fitImageZoom(m)))
	}
	m.publish()
	return true
}

func (s *app) handleNativeImageCanvasKey(m *nativeMediaState, event ui.KeyEvent) bool {
	if m == nil || event.Mods&ui.Cmd == 0 {
		return false
	}
	switch event.Key {
	case ui.KeyMinus:
		m.fit, m.zoom = false, maxInt(m.zoom-10, 10)
	case ui.KeyEqual:
		m.fit, m.zoom = false, minInt(m.zoom+10, 400)
	case ui.Key0:
		m.fit = true
	default:
		return false
	}
	m.publish()
	return true
}

func (s *app) requestPDFTextIndex(m *nativeMediaState) {
	if m == nil || m.kind != "pdf" || m.textIndex != nil || m.textLoading {
		return
	}
	m.mu.Lock()
	if m.closed || m.pdf == nil {
		m.mu.Unlock()
		return
	}
	m.textLoading = true
	m.textError = ""
	m.wg.Add(1)
	pdfDoc, ctx := m.pdf, m.ctx
	m.mu.Unlock()
	m.publish()
	first, last := m.visiblePDFPages()
	if last < first {
		first, last = m.page, m.page
	}
	visible := make([]int, 0, maxInt(0, last-first+1))
	for page := first; page <= last; page++ {
		visible = append(visible, page)
	}
	go func() {
		defer m.wg.Done()
		index, err := pdfDoc.TextIndexPrioritized(ctx, visible)
		s.updateNativeMedia(m, func() {
			m.textLoading = false
			if err != nil {
				if ctx.Err() == nil {
					m.textError = err.Error()
				}
				return
			}
			m.textIndex = &index
			m.searchKey = ""
			if m.search != "" {
				s.updatePDFSearch(m)
			}
		})
	}()
}

func (s *app) renderPDFText(p palette, m *nativeMediaState) {
	window := ui.Current()
	changes := m.changes()
	if m.searchDraft == nil {
		m.searchDraft = ui.NewSignal(m.search)
	}
	find := func(query string) {
		s.changePDFDocumentFindQuery(m, query)
		m.publish()
		s.refreshDesktop()
	}
	move := func(step int) {
		s.movePDFDocumentFind(m, step)
		m.publish()
		s.refreshDesktop()
	}
	ui.Watch(m.searchDraft.Get, func(query, _ string) {
		if query != m.search {
			find(query)
		}
	})
	ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Gap(8), style.Background(p.soft),
		style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10),
	).Children(func() {
		ui.Row().Style(style.Gap(8)).Children(func() {
			ui.TextInput(m.searchDraft).Placeholder("查找 PDF 文本").OnSubmit(func() { move(1) }).Key("pdf-text-search").
				Style(style.Grow(1), style.Height(32)).
				OnShortcut(0, ui.KeyEscape, func() { s.closeDocumentFind(); s.refreshDesktop() })
			actionButton("pdf-search", "search", "查找", p, false).OnClick(func() { find(m.searchDraft.Peek()) })
			actionButton("pdf-match-prev", "chevron-left", "上一个匹配", p, false).OnClick(func() { move(-1) })
			actionButton("pdf-match-next", "chevron", "下一个匹配", p, false).OnClick(func() { move(1) })
			ui.Show(func() bool {
				_ = changes.Get()
				return m.searchResult >= 0 && m.searchResult < len(m.searchResults)
			}, func() {
				ui.Text(func() string {
					_ = changes.Get()
					if m.searchResult < 0 || m.searchResult >= len(m.searchResults) {
						return ""
					}
					match := m.searchResults[m.searchResult]
					return fmt.Sprintf("%d / %d · 第 %d 页", m.searchResult+1, len(m.searchResults), match.page+1)
				}).Style(style.FontSize(11), style.TextColor(p.muted), style.NoWrap(true))
				actionButton("pdf-search-go", "arrow", "跳转到匹配", p, false).OnClick(func() {
					if m.searchResult >= 0 && m.searchResult < len(m.searchResults) {
						s.restorePDFSearchMatch(m, m.searchResults[m.searchResult].page)
					}
				})
			})
		})
		type pdfTextView struct {
			loading, ready bool
			failure, text  string
			page           int
		}
		ui.DynamicOn(func() pdfTextView {
			_ = changes.Get()
			view := pdfTextView{loading: m.textLoading, failure: m.textError, page: m.page}
			if m.textIndex != nil && m.page >= 0 && m.page < len(m.textIndex.Pages) {
				view.ready, view.text = true, m.textIndex.Pages[m.page].Text
			}
			return view
		}, func(view pdfTextView) {
			switch {
			case view.loading:
				label("正在提取 PDF 文本…", 11, p.muted)
			case view.failure != "":
				label(view.failure, 11, p.amber).Style(style.Wrap(true))
				actionButton("pdf-text-retry", "refresh", "重试读取文本", p, false).OnClick(func() {
					s.requestPDFTextIndex(m)
					m.publish()
				})
			case view.ready && view.text == "":
				label("此页没有可搜索的文本层。", 11, p.muted)
			case view.ready:
				ui.Row().Style(style.Gap(8)).Children(func() {
					ui.DynamicOn(func() bool {
						_ = changes.Get()
						return selectedPDFText(m) != ""
					}, func(hasSelection bool) {
						title := "复制本页文本"
						if hasSelection {
							title = "复制所选文本"
						}
						actionButton("pdf-copy-page-text", "copy", title, p, false).OnClick(func() {
							s.copyTextToClipboard(window, firstNonEmpty(selectedPDFText(m), view.text), "")
							s.refreshDesktop()
						})
					})
					ui.Text(func() string {
						_ = changes.Get()
						if selected := selectedPDFText(m); selected != "" {
							return fmt.Sprintf("已选 %d 个字符", len([]rune(selected)))
						}
						return ""
					}).Style(style.FontSize(11), style.TextColor(p.blue))
					label("在页面文字上拖动选择；扫描页需要 OCR 文本层才可搜索。", 11, p.muted).Style(style.Wrap(true))
				})
				ui.ScrollView().Style(style.Width(style.Fill), style.Height(132), style.Padding(8),
					style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8),
				).Children(func() {
					label(view.text, 12, p.text).Style(style.Font("Consolas"), style.LineHeight(1.55), style.Wrap(true)).Selectable()
				})
			}
		})
	})
}

func (s *app) updatePDFSearch(m *nativeMediaState) {
	if m == nil || m.closed {
		return
	}
	if m.materialsHit != nil && m.materialsHit.Query != m.search {
		m.materialsHit = nil
	}
	if m.textIndex == nil {
		if pdfTextIndexNeedsRead(m) {
			s.requestPDFTextIndex(m)
		}
		return
	}
	m.searchKey = m.search
	m.searchResults = findPDFMatches(*m.textIndex, m.search)
	m.searchResult = 0
	s.applyMaterialsPDFHit(m)
	if len(m.searchResults) > 0 {
		s.restorePDFSearchMatch(m, m.searchResults[m.searchResult].page)
	}
}

func findPDFMatches(index media.TextIndex, query string) []pdfTextMatch {
	if query == "" {
		return nil
	}
	needle := []rune(strings.ToLower(query))
	if len(needle) == 0 {
		return nil
	}
	var matches []pdfTextMatch
	for pageIndex, page := range index.Pages {
		text := []rune(page.Text)
		lower := make([]rune, len(text))
		for i, r := range text {
			lower[i] = unicode.ToLower(r)
		}
		for _, start := range findRuneMatches(lower, needle) {
			matches = append(matches, pdfTextMatch{page: pageIndex, start: start, end: start + len(needle), text: query})
			if len(matches) >= documentFindMatchLimit {
				return matches
			}
		}
	}
	return matches
}

func findRuneMatches(source, needle []rune) []int {
	if len(needle) == 0 || len(needle) > len(source) {
		return nil
	}
	prefix := make([]int, len(needle))
	for i, matched := 1, 0; i < len(needle); i++ {
		for matched > 0 && needle[i] != needle[matched] {
			matched = prefix[matched-1]
		}
		if needle[i] == needle[matched] {
			matched++
		}
		prefix[i] = matched
	}
	var matches []int
	for i, matched := 0, 0; i < len(source); i++ {
		for matched > 0 && source[i] != needle[matched] {
			matched = prefix[matched-1]
		}
		if source[i] == needle[matched] {
			matched++
		}
		if matched == len(needle) {
			matches = append(matches, i-len(needle)+1)
			matched = 0
		}
	}
	return matches
}

func (s *app) drawPDFSearchHighlights(painter *ui.Painter, rect ui.Rect, m *nativeMediaState, pageIndex int) {
	if painter == nil || m == nil || m.textIndex == nil || pageIndex < 0 || pageIndex >= len(m.textIndex.Pages) {
		return
	}
	page := m.textIndex.Pages[pageIndex]
	searchActive := m.searchKey != "" && m.searchKey == m.search
	type pageMatch struct {
		pdfTextMatch
		index int
	}
	var matches []pageMatch
	if searchActive {
		for matchIndex, match := range m.searchResults {
			if match.page == pageIndex {
				matches = append(matches, pageMatch{pdfTextMatch: match, index: matchIndex})
			}
		}
	}
	matchIndex := 0
	for _, glyph := range page.Glyphs {
		for matchIndex < len(matches) && matches[matchIndex].end <= glyph.Start {
			matchIndex++
		}
		if matchIndex >= len(matches) || matches[matchIndex].start >= glyph.End {
			continue
		}
		color := style.RGBA(255, 205, 76, .42)
		if matches[matchIndex].index == m.searchResult {
			color = style.RGBA(53, 106, 230, .38)
		}
		left := rect.X + float32(glyph.Left)*rect.W
		top := rect.Y + float32(glyph.Top)*rect.H
		right := rect.X + float32(glyph.Right)*rect.W
		bottom := rect.Y + float32(glyph.Bottom)*rect.H
		if right > left && bottom > top {
			painter.Fill(ui.Rect{X: left, Y: top, W: right - left, H: bottom - top}, color, 1)
		}
	}
	if start, end, selected := m.pdfSelection.rangeForPage(pageIndex, len([]rune(page.Text))); selected {
		for _, glyph := range page.Glyphs {
			if glyph.End <= start || glyph.Start >= end {
				continue
			}
			left := rect.X + float32(glyph.Left)*rect.W
			top := rect.Y + float32(glyph.Top)*rect.H
			right := rect.X + float32(glyph.Right)*rect.W
			bottom := rect.Y + float32(glyph.Bottom)*rect.H
			if right > left && bottom > top {
				painter.Fill(ui.Rect{X: left, Y: top, W: right - left, H: bottom - top}, style.RGBA(80, 145, 255, .38), 1)
			}
		}
	}
}

func (s *app) requestNativeMediaRender(m *nativeMediaState, viewportWidth, viewportHeight float32) {
	if m == nil || m.kind != "image" || m.openLoading || m.previewError != "" {
		return
	}
	m.viewerWidth, m.viewerHeight = viewportWidth, viewportHeight
	width := s.nativeImageRenderWidth(m)
	key := fmt.Sprintf("%s:%d", m.kind, width)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	if m.bitmap != nil && m.bitmapKey == key {
		// Returning to a cached width also invalidates an in-flight render for
		// another width, including a result already queued on the UI thread.
		if m.renderLoading {
			m.renderGeneration++
		}
		if m.renderCancel != nil {
			m.renderCancel()
			m.renderCancel = nil
		}
		m.wantedRenderKey = key
		m.renderLoading = false
		m.mu.Unlock()
		return
	}
	if m.wantedRenderKey == key && m.renderLoading {
		m.mu.Unlock()
		return
	}
	// A first frame can be built before NewWindow returns. Do not leave a
	// request marked as loading when its result cannot be posted to a window.
	window := s.win
	if window == nil || window.IsDestroyed() {
		m.mu.Unlock()
		return
	}
	if m.renderCancel != nil {
		m.renderCancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.renderCancel = cancel
	m.renderGeneration++
	generation := m.renderGeneration
	m.wantedRenderKey = key
	m.renderLoading = true
	m.wg.Add(1)
	imageDoc := m.image
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		var rendered media.RenderedRGBA
		var err error
		if imageDoc != nil {
			rendered, err = imageDoc.RenderRGBA(ctx, width)
		} else {
			err = fmt.Errorf("媒体文档未打开")
		}
		var bitmap *ui.Bitmap
		if err == nil {
			bitmap = ui.NewBitmap(rendered.RGBA)
		}
		cancelled := ctx.Err() != nil
		cancel()
		s.updateNativeMedia(m, func() {
			if s.win != window {
				return
			}
			s.applyNativeImageRender(m, generation, key, bitmap, err, cancelled)
		})
	}()
}

func (s *app) nativeImageRenderWidth(m *nativeMediaState) int {
	zoom := m.zoom
	if m.fit {
		zoom = s.fitImageZoom(m)
	}
	if zoom >= 100 {
		// RenderPNG uses zero for the original image. Clamp only downscales.
		return 0
	}
	return maxInt(1, int(float32(m.imageInfo.Width)*float32(zoom)/100))
}

// applyNativeImageRender runs on the UI thread. The generation, not only the
// width key, identifies a request when zoom changes away and back again.
func (s *app) applyNativeImageRender(m *nativeMediaState, generation uint64, key string, bitmap *ui.Bitmap, err error, cancelled bool) {
	if m == nil || s.materialsUnit.state.nativeMedia != m || m.closed || m.renderGeneration != generation || m.wantedRenderKey != key {
		return
	}
	m.renderLoading = false
	m.renderCancel = nil
	if cancelled || key != fmt.Sprintf("%s:%d", m.kind, s.nativeImageRenderWidth(m)) {
		return
	}
	if err != nil {
		m.previewError = err.Error()
		return
	}
	m.bitmap = bitmap
	m.bitmapKey = key
}

func (s *app) fitImageZoom(m *nativeMediaState) int {
	if m == nil || m.imageInfo.Width <= 0 || m.imageInfo.Height <= 0 {
		return 100
	}
	w, h := m.viewerWidth-64, m.viewerHeight-96
	if w < 300 {
		w = 900
	}
	if h < 200 {
		h = 620
	}
	scale := minFloat64(float64(w)/float64(m.imageInfo.Width), float64(h)/float64(m.imageInfo.Height))
	if scale > 1 {
		scale = 1
	}
	return maxInt(1, int(math.Round(scale*100)))
}

func (s *app) imageDocuments() []string {
	var paths []string
	var walk func([]application.Document)
	walk = func(items []application.Document) {
		for _, item := range items {
			if item.Kind == "image" || documentKindForPath(item.Path) == "image" {
				paths = append(paths, item.Path)
			}
			walk(item.Children)
		}
	}
	walk(s.materialsUnit.state.documents)
	return paths
}

func documentKindForPath(path string) string {
	return documents.Kind(path)
}

func maxFloat32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func minFloat64(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
