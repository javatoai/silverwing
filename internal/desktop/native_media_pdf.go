package desktop

import (
	"context"
	"fmt"
	"math"

	"silverwing-go/internal/media"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	pdfPageVerticalPadding = float32(16)
	pdfPageGap             = float32(16)
	pdfPageRenderCacheSize = 16
)

type pdfPageBitmap struct {
	key    string
	bitmap *ui.Bitmap
}

func (s *app) initializePDFReadingPosition(m *nativeMediaState) {
	if m == nil || m.kind != "pdf" {
		return
	}
	m.page = 0
	m.pageInput = "1"
	m.pdfRestoreIndex, m.pdfRestoreOffset = 0, 0
	m.pdfRestoreAnchor, m.pdfRestoreOffsetWait = false, false
	m.pdfRestoreScrollRequested = false
	m.pdfPositionReady = false
	position, _ := s.currentReadingPosition(false)
	if saved, ok := position.Lists["pdf-pages"]; ok && len(saved) > 0 {
		m.pdfRestoreIndex = clampInt(saved[0], 0, maxInt(0, m.pdfInfo.PageCount-1))
		if len(saved) > 1 {
			m.pdfRestoreOffset = clampInt(saved[1], 0, 100_000_000)
		}
		m.page = m.pdfRestoreIndex
		m.pageInput = fmt.Sprint(m.page + 1)
		m.pdfRestoreAnchor = m.pdfInfo.PageCount > 0
		m.pdfRestoreOffsetWait = false
		m.pdfPagePosition, m.pdfPageOffset = m.pdfRestoreIndex, m.pdfRestoreOffset
		m.pdfPositionReady = true
	}
	if m.pdfInfo.PageCount > 0 {
		m.pdfPageBitmaps = make(map[int]pdfPageBitmap)
		m.pdfPageErrors = make(map[int]string)
		m.pdfRenderTraceMu.Lock()
		if m.pdfRenderTraces == nil {
			m.pdfRenderTraces = make(map[string]pdfPageRenderJobTrace)
		}
		m.pdfRenderTraceMu.Unlock()
	}
}

func (s *app) renderContinuousPDF(p palette, m *nativeMediaState, viewportWidth, _ float32) {
	if m.pdfInfo.PageCount <= 0 {
		label("PDF 中没有可显示的页面。", 12, p.muted)
		return
	}
	if viewportWidth <= 0 {
		viewportWidth = 1000
	}
	changes := m.changes()
	window := ui.Current()
	if m.pdfPageScroll == nil {
		m.pdfPageScroll = ui.NewScrollState()
	}
	m.pdfPageElements = make(map[int]ui.Element)
	ui.Show(func() bool {
		_ = changes.Get()
		return m.showPDFText
	}, func() { s.renderPDFText(p, m) })

	pageWidth := func() float32 {
		_ = changes.Get()
		width := m.viewerWidth
		if width <= 0 {
			width = viewportWidth
		}
		return pdfPageDisplayWidth(width, m.zoom)
	}
	contentWidth := func() style.Length {
		width := m.viewerWidth
		if width <= 0 {
			width = viewportWidth
		}
		return style.Px(maxFloat32(width, pageWidth()+32))
	}
	scroll := ui.ScrollView().Key("native-pdf-horizontal").Style(
		style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Grow(1), style.MinHeight(0),
	).TrackScroll(s.readingScrollState("pdf-horizontal")).OnScroll(func(event ui.ScrollEvent) bool {
		if event.Mods&ui.Ctrl == 0 || event.DY == 0 {
			return false
		}
		step := 25
		if event.DY < 0 {
			step = -25
		}
		s.changePDFZoom(m, m.zoom+step)
		return true
	})
	scroll.Children(func() {
		pages := make([]int, m.pdfInfo.PageCount)
		for index := range pages {
			pages[index] = index
		}
		list := ui.List(pages, func(index int) int { return index }, func(index int, _ ui.ListRow) {
			s.renderPDFPage(p, m, window, index, pageWidth, contentWidth)
		})
		list.Key("native-pdf-pages")
		list.Style(
			style.Width(contentWidth), style.Grow(1), style.MinHeight(0), style.AlignSelf(style.Stretch),
			style.Gap(pdfPageGap), style.Padding(pdfPageVerticalPadding, 0),
		).EstimatedRowHeight(pageWidth() / pdfPageAspect(m.pdfInfo, 0))
		list.TrackScroll(m.pdfPageScroll)
		m.pdfPages = list
		ui.OnCleanup(func() {
			if m.pdfPages == list {
				m.pdfPages = nil
			}
		})
		type pdfLayout struct {
			size                     ui.Size
			width, offset, maxOffset float32
			restore                  uint64
			end                      bool
		}
		pending := false
		ui.Watch(func() pdfLayout {
			return pdfLayout{list.Size().Get(), pageWidth(), m.pdfPageScroll.Y(), m.pdfPageScroll.MaxY(),
				m.pdfRestoreID, list.AtEnd()}
		}, func(_, _ pdfLayout) {
			if pending {
				return
			}
			pending = true
			window.Post(func() {
				pending = false
				if m.closed || !list.Valid() || m.pdfPages != list {
					return
				}
				s.reconcilePDFViewport(m, pageWidth())
			})
		})
	})
}

func (s *app) renderPDFPage(p palette, m *nativeMediaState, context *ui.Context, index int,
	pageWidth func() float32, contentWidth func() style.Length) {
	changes := m.changes()
	aspect := pdfPageAspect(m.pdfInfo, index)
	height := func() style.Length {
		width := pageWidth()
		value := width / aspect
		if !nativeMediaFinitePositive(value) {
			value = width * float32(math.Sqrt2)
		}
		return style.Px(value)
	}
	width := func() style.Length { return style.Px(pageWidth()) }
	pixels := func() int { return maxInt(1, int(math.Round(float64(pageWidth())))) }
	ui.Box().Style(style.Width(contentWidth), style.Height(height), style.Align(style.Center), style.Justify(style.Center)).
		Children(func() {
			page := ui.Box().Style(style.Width(width), style.Height(height), style.Background(style.RGBA(255, 255, 255, 1)))
			m.pdfPageElements[index] = page
			ui.OnCleanup(func() {
				if m.pdfPageElements[index] == page {
					delete(m.pdfPageElements, index)
				}
			})
			page.Children(func() {
				type pdfPageView struct {
					bitmap  *ui.Bitmap
					failure string
				}
				ui.DynamicOn(func() pdfPageView {
					_ = changes.Get()
					target := pixels()
					if cached := m.pdfPageBitmaps[index]; cached.key == pdfPageRenderKey(index, target) {
						return pdfPageView{cached.bitmap, m.pdfPageErrors[index]}
					}
					return pdfPageView{}
				}, func(view pdfPageView) {
					switch {
					case view.bitmap != nil:
						image := ui.Image(view.bitmap).Style(style.Width(width), style.Height(height))
						s.bindPDFPageSelection(image, m, index, context)
						image.DrawOver(func(painter *ui.Painter, rect ui.Rect) { s.drawPDFSearchHighlights(painter, rect, m, index) })
						ui.Watch(changes.Get, func(_, _ uint64) { image.Repaint() })
					case view.failure != "":
						ui.Column().Style(style.Width(style.Fill), style.Padding(18), style.Gap(8), style.Align(style.Center), style.Justify(style.Center)).
							Children(func() {
								label(fmt.Sprintf("第 %d 页加载失败", index+1), 12, p.amber).Style(style.FontWeight(600))
								label(view.failure, 11, p.muted).Style(style.Wrap(true))
								actionButton(fmt.Sprintf("pdf-page-retry-%d", index), "refresh", "重试此页", p, false).OnClick(func() {
									delete(m.pdfPageErrors, index)
									s.requestPDFPageRender(m, index, pixels())
									m.publish()
								})
							})
					default:
						ui.Column().Style(style.Width(style.Fill), style.Padding(18), style.Gap(7), style.Align(style.Center), style.Justify(style.Center)).
							Children(func() { label(fmt.Sprintf("正在加载第 %d 页…", index+1), 12, p.muted) })
					}
				})
			})
			ui.Watch(pixels, func(target, _ int) {
				if pdfPageErrorForWidth(m, index, target) == "" {
					s.requestPDFPageRender(m, index, target)
				}
			})
		})
}

func (s *app) reconcilePDFViewport(m *nativeMediaState, width float32) {
	first, last := m.visiblePDFPages()
	if m.pdfPages == nil || first < 0 || last < first {
		return
	}
	if m.pdfRestoreAnchor {
		target := m.pdfRestoreIndex
		if first != target && !(m.pdfPages.AtEnd() && target >= first && target <= last) {
			if !m.pdfRestoreScrollRequested {
				m.pdfRestoreScrollRequested = true
				m.pdfPages.ScrollTo(target, style.Start)
			}
		} else {
			m.pdfRestoreAnchor = false
			m.pdfRestoreScrollRequested = false
			offset := m.pdfPageInset(target, width)
			step := float32(m.pdfRestoreOffset) - offset
			m.pdfRestoreOffsetWait = math.Abs(float64(step)) > 1 && m.pdfPages.ScrollBy(step)
		}
	} else if m.pdfRestoreOffsetWait {
		m.pdfRestoreOffsetWait = false
	}
	if !m.pdfRestoreAnchor && !m.pdfRestoreOffsetWait {
		s.syncPDFVisiblePosition(m, m.viewerWidth)
	}
	pixels := maxInt(1, int(math.Round(float64(width))))
	if m.pdfRenders != nil {
		m.pdfRenders.viewport(first, last, pixels)
	}
	// Request visible renders first so indexing yields to viewer work.
	for page := first; page <= last; page++ {
		if pdfPageErrorForWidth(m, page, pixels) == "" {
			s.requestPDFPageRender(m, page, pixels)
		}
	}
	if s.win != nil && !s.win.IsDestroyed() && pdfTextIndexNeedsRead(m) {
		s.requestPDFTextIndex(m)
	}
	s.prunePDFPageBitmaps(m, first, last)
}

func (m *nativeMediaState) visiblePDFPages() (int, int) {
	if m.pdfPages == nil || !m.pdfPages.Valid() {
		return 0, -1
	}
	return m.pdfPages.Visible()
}

func (m *nativeMediaState) pdfPageInset(page int, pageWidth float32) float32 {
	if row := m.pdfPageElements[page]; row.Valid() && m.pdfPages != nil {
		if bounds := row.Bounds(); bounds.H > 0 {
			return m.pdfPages.Bounds().Y - bounds.Y
		}
	}
	if m.pdfPageScroll == nil {
		return 0
	}
	return m.pdfPageScroll.Y() - pdfPageTop(m.pdfInfo, page, pageWidth)
}

func (s *app) requestPDFPageRender(m *nativeMediaState, pageIndex, widthPx int) {
	if m == nil || m.kind != "pdf" || pageIndex < 0 || pageIndex >= m.pdfInfo.PageCount || widthPx < 1 {
		return
	}
	// NewWindow may draw its first frame before returning to the caller. Wait
	// for its assignment before launching work whose result needs Window.Update.
	window := s.win
	if window == nil || window.IsDestroyed() {
		return
	}
	key := pdfPageRenderKey(pageIndex, widthPx)
	if cached, ok := m.pdfPageBitmaps[pageIndex]; ok && cached.key == key && cached.bitmap != nil {
		return
	}
	m.mu.Lock()
	if m.closed || m.pdf == nil {
		m.mu.Unlock()
		return
	}
	startWorker := m.pdfRenders == nil
	if startWorker {
		m.pdfRenders = newPDFRenderQueue(m.ctx)
		m.wg.Add(1)
	}
	queue, document := m.pdfRenders, m.pdf
	m.mu.Unlock()
	if startWorker {
		go func() { defer m.wg.Done(); queue.run() }()
	}
	queue.enqueue(pageIndex, widthPx, func(ctx context.Context, request *pdfPageRenderRequest) {
		recordPDFPageRenderStage(m, key, pageIndex, widthPx, "render-start", nil)
		rendered, err := document.RenderPageRGBA(ctx, pageIndex, widthPx)
		recordPDFPageRenderStage(m, key, pageIndex, widthPx, "render-return", err)
		var bitmap *ui.Bitmap
		if err == nil {
			recordPDFPageRenderStage(m, key, pageIndex, widthPx, "decode-start", nil)
			bitmap = ui.NewBitmap(rendered.RGBA)
			recordPDFPageRenderStage(m, key, pageIndex, widthPx, "decode-return", err)
		}
		cancelled := ctx.Err() != nil
		recordPDFPageRenderStage(m, key, pageIndex, widthPx, "update-post", err)
		posted := s.updateNativeMedia(m, func() {
			recordPDFPageRenderStage(m, key, pageIndex, widthPx, "update-closure-enter", nil)
			queue.ack(pageIndex, request)
			// Cancellation can happen after this result was queued. Recheck the
			// request, window and current layout before publishing either a
			// bitmap or an error for the page.
			if !request.accepts(s, m, window, pageIndex, widthPx, cancelled) {
				recordPDFPageRenderStage(m, key, pageIndex, widthPx, "update-stale", nil)
				return
			}
			if err != nil {
				if m.pdfPageErrors == nil {
					m.pdfPageErrors = make(map[int]string)
				}
				if m.pdfPageBitmaps == nil {
					m.pdfPageBitmaps = make(map[int]pdfPageBitmap)
				}
				// A page error belongs to this render width, just like its bitmap.
				// Resizing must be able to request a fresh render for the new size.
				m.pdfPageBitmaps[pageIndex] = pdfPageBitmap{key: key}
				m.pdfPageErrors[pageIndex] = err.Error()
				recordPDFPageRenderStage(m, key, pageIndex, widthPx, "update-applied-error", err)
				return
			}
			if m.pdfPageBitmaps == nil {
				m.pdfPageBitmaps = make(map[int]pdfPageBitmap)
			}
			m.pdfPageBitmaps[pageIndex] = pdfPageBitmap{key: key, bitmap: bitmap}
			delete(m.pdfPageErrors, pageIndex)
			recordPDFPageRenderStage(m, key, pageIndex, widthPx, "update-applied-bitmap", nil)
		})
		if !posted {
			queue.ack(pageIndex, request)
			recordPDFPageRenderStage(m, key, pageIndex, widthPx, "update-window-unavailable", nil)
		}
	})
}

func (s *app) cancelPDFPageRenders(m *nativeMediaState) {
	if m == nil {
		return
	}
	m.pdfRenders.invalidateAll()
}

func (s *app) prunePDFPageBitmaps(m *nativeMediaState, first, last int) {
	if m == nil || len(m.pdfPageBitmaps) <= pdfPageRenderCacheSize {
		return
	}
	if last < first {
		first, last = maxInt(0, m.page-2), minInt(m.pdfInfo.PageCount-1, m.page+2)
	}
	first, last = maxInt(0, first-2), minInt(m.pdfInfo.PageCount-1, last+2)
	for index := range m.pdfPageBitmaps {
		if index < first || index > last {
			delete(m.pdfPageBitmaps, index)
		}
	}
	for index := range m.pdfPageErrors {
		if index < first || index > last {
			delete(m.pdfPageErrors, index)
		}
	}
}

func (s *app) syncPDFVisiblePosition(m *nativeMediaState, viewportWidth float32) {
	if m == nil || m.pdfInfo.PageCount == 0 {
		return
	}
	first, last := m.visiblePDFPages()
	if first < 0 || first >= m.pdfInfo.PageCount || last < first {
		return
	}
	page := first
	if m.pdfPages != nil && m.pdfPages.AtEnd() && m.pdfPageScroll != nil && m.pdfPageScroll.Y() > 0 {
		page = m.pdfInfo.PageCount - 1
	}
	page = clampInt(page, 0, m.pdfInfo.PageCount-1)
	if m.page != page {
		m.page = page
		m.pageInput = fmt.Sprint(page + 1)
		m.publish()
	}
	width := pdfPageDisplayWidth(viewportWidth, m.zoom)
	offset := int(math.Round(float64(m.pdfPageInset(first, width))))
	if offset < 0 {
		offset = 0
	}
	if m.pdfPositionReady && m.pdfPagePosition == first && m.pdfPageOffset == offset {
		return
	}
	position, save := s.currentReadingPosition(true)
	if save == nil {
		return
	}
	position.SetListPosition("pdf-pages", first, offset)
	save(position)
	m.pdfPagePosition, m.pdfPageOffset = first, offset
	m.pdfPositionReady = true
	s.observeReadingSession()
}

func (s *app) navigatePDFPage(m *nativeMediaState, page int) {
	if m == nil || m.pdfInfo.PageCount <= 0 {
		return
	}
	s.setPDFPageTarget(m, page)
	m.publish()
}

func (s *app) setPDFPageTarget(m *nativeMediaState, page int) {
	if m == nil || m.pdfInfo.PageCount <= 0 {
		return
	}
	page = clampInt(page, 0, m.pdfInfo.PageCount-1)
	m.page = page
	m.pageInput = fmt.Sprint(page + 1)
	m.pdfRestoreIndex, m.pdfRestoreOffset = page, 0
	m.pdfRestoreAnchor, m.pdfRestoreOffsetWait = true, false
	m.pdfRestoreScrollRequested = false
	m.pdfRestoreID++
}

func (s *app) changePDFZoom(m *nativeMediaState, requested int) {
	if m == nil || m.kind != "pdf" {
		return
	}
	requested = clampInt(requested, 25, 200)
	if requested == m.zoom {
		return
	}
	page := m.page
	first, _ := m.visiblePDFPages()
	if m.pdfPages != nil && m.pdfPages.AtEnd() && m.pdfPageScroll != nil && m.pdfPageScroll.Y() > 0 {
		page = m.pdfInfo.PageCount - 1
	} else if first >= 0 && first < m.pdfInfo.PageCount {
		page = first
	}
	viewportWidth := m.viewerWidth
	oldWidth := pdfPageDisplayWidth(viewportWidth, m.zoom)
	pageOffset := float32(0)
	if page == first {
		pageOffset = m.pdfPageInset(page, oldWidth)
	}
	if pageOffset < 0 {
		pageOffset = 0
	}
	m.pdfRestoreIndex = clampInt(page, 0, maxInt(0, m.pdfInfo.PageCount-1))
	m.pdfRestoreOffset = int(math.Round(float64(pageOffset) * float64(requested) / float64(maxInt(1, m.zoom))))
	m.pdfRestoreAnchor = true
	m.pdfRestoreOffsetWait = false
	m.pdfRestoreScrollRequested = false
	m.pdfRestoreID++
	m.zoom = requested
	m.pdfPageBitmaps = make(map[int]pdfPageBitmap)
	m.pdfPageErrors = make(map[int]string)
	s.cancelPDFPageRenders(m)
	s.setReadingZoom(requested)
	m.publish()
}

func (s *app) restorePDFSearchMatch(m *nativeMediaState, page int) {
	if m == nil || m.pdfInfo.PageCount == 0 {
		return
	}
	s.setPDFPageTarget(m, page)
	defer m.publish()
	if m.searchKey != m.search || m.searchResult < 0 || m.searchResult >= len(m.searchResults) {
		return
	}
	match := m.searchResults[m.searchResult]
	if match.page != m.page {
		return
	}
	glyph, ok := pdfSearchMatchGlyph(m.textIndex, match)
	if !ok {
		return
	}
	pageWidth := pdfPageDisplayWidth(m.viewerWidth, m.zoom)
	pageHeight := pageWidth / pdfPageAspect(m.pdfInfo, m.page)
	m.pdfRestoreOffset = int(math.Round(float64(pageHeight * glyph.Top)))
	if horizontal := s.readingScrollState("pdf-horizontal"); horizontal != nil {
		contentWidth := maxFloat32(m.viewerWidth, pageWidth+32)
		left := (contentWidth-pageWidth)/2 + glyph.Left*pageWidth
		right := (contentWidth-pageWidth)/2 + glyph.Right*pageWidth
		horizontal.ScrollTo(pdfFindHorizontalOffset(left, right, horizontal.X(), m.viewerWidth), horizontal.Y())
	}
}

func pdfTextIndexNeedsRead(m *nativeMediaState) bool {
	return m != nil && m.kind == "pdf" && !m.closed && !m.openLoading && m.textIndex == nil && !m.textLoading && m.textError == ""
}

func pdfSearchMatchGlyph(index *media.TextIndex, match pdfTextMatch) (media.Glyph, bool) {
	if index == nil || match.page < 0 || match.page >= len(index.Pages) || match.end <= match.start {
		return media.Glyph{}, false
	}
	for _, glyph := range index.Pages[match.page].Glyphs {
		if glyph.Start < match.end && glyph.End > match.start {
			return glyph, true
		}
	}
	return media.Glyph{}, false
}

func pdfFindHorizontalOffset(left, right, current, viewportWidth float32) float32 {
	switch {
	case left < current:
		return maxFloat32(0, float32(math.Round(float64(left-16))))
	case right > current+viewportWidth:
		return maxFloat32(0, float32(math.Round(float64(right-viewportWidth+16))))
	default:
		return current
	}
}

func pdfPageRenderKey(pageIndex, widthPx int) string {
	return fmt.Sprintf("pdf:%d:%d", pageIndex, widthPx)
}

func pdfPageErrorForWidth(m *nativeMediaState, pageIndex, widthPx int) string {
	if m == nil || m.pdfPageBitmaps[pageIndex].key != pdfPageRenderKey(pageIndex, widthPx) {
		return ""
	}
	return m.pdfPageErrors[pageIndex]
}

func pdfPageDisplayWidth(viewportWidth float32, zoom int) float32 {
	fitWidth := maxFloat32(64, viewportWidth-32)
	width := fitWidth * float32(clampInt(zoom, 25, 200)) / 100
	if width < 1 || math.IsNaN(float64(width)) || math.IsInf(float64(width), 0) {
		return 64
	}
	return width
}

func pdfPageAspect(info media.DocumentInfo, index int) float32 {
	if index >= 0 && index < len(info.Pages) {
		aspect := info.Pages[index].AspectRatio
		if aspect > 0 && !math.IsNaN(aspect) && !math.IsInf(aspect, 0) {
			return float32(aspect)
		}
	}
	return float32(1 / math.Sqrt2)
}

func pdfPageTop(info media.DocumentInfo, pageIndex int, pageWidth float32) float32 {
	pageIndex = clampInt(pageIndex, 0, maxInt(0, info.PageCount))
	top := pdfPageVerticalPadding
	for index := 0; index < pageIndex; index++ {
		top += pageWidth/pdfPageAspect(info, index) + pdfPageGap
	}
	return top
}

func nativeMediaFinitePositive(value float32) bool {
	return value > 0 && !math.IsNaN(float64(value)) && !math.IsInf(float64(value), 0)
}
