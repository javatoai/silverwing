package desktop

import (
	"context"
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) openNativeImageViewer(m *nativeMediaState) {
	if m == nil || m.kind != "image" {
		return
	}
	defer m.publish()
	m.imageExpanded = true
	m.imageZoom = 1
	m.imageOffsetX, m.imageOffsetY = 0, 0
	m.imageDragging = false
	if m.imageExpandedBitmap != nil || m.imageExpandedLoading {
		return
	}
	s.requestNativeImageViewerBitmap(m)
}

func (s *app) requestNativeImageViewerBitmap(m *nativeMediaState) {
	if viewer := s.materialsUnit.state.markdownBitmapViewer; viewer != nil && viewer.media == m && viewer.sourcePath != "" {
		s.requestMarkdownLocalImageViewer(viewer)
		return
	}
	if m == nil || m.kind != "image" {
		return
	}
	defer m.publish()
	m.mu.Lock()
	if m.closed || m.image == nil || m.imageExpandedLoading {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.imageExpandedCancel = cancel
	m.imageExpandedGeneration++
	generation := m.imageExpandedGeneration
	m.imageExpandedLoading = true
	m.imageExpandedError = ""
	m.wg.Add(1)
	document := m.image
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		rendered, err := document.RenderRGBA(ctx, 0)
		var bitmap *ui.Bitmap
		if err == nil {
			bitmap = ui.NewBitmap(rendered.RGBA)
		}
		cancelled := ctx.Err() != nil
		cancel()
		s.updateNativeMedia(m, func() {
			if m.imageExpandedGeneration != generation {
				return
			}
			m.imageExpandedLoading = false
			m.imageExpandedCancel = nil
			if cancelled || !m.imageExpanded {
				return
			}
			if err != nil {
				m.imageExpandedError = err.Error()
				return
			}
			m.imageExpandedBitmap = bitmap
		})
	}()
}

func (s *app) closeNativeImageViewer(m *nativeMediaState) {
	if m == nil {
		return
	}
	defer m.publish()
	m.imageExpandedGeneration++
	if m.imageExpandedCancel != nil {
		m.imageExpandedCancel()
		m.imageExpandedCancel = nil
	}
	m.imageExpanded = false
	m.imageExpandedLoading = false
	m.imageExpandedBitmap = nil
	m.imageExpandedError = ""
	m.imageDragging = false
	m.imageOffsetX, m.imageOffsetY = 0, 0
}

func (s *app) renderNativeImageViewer(p palette, m *nativeMediaState) {
	if m == nil || m.kind != "image" {
		return
	}
	if m.imageDialog == nil {
		m.imageDialog = ui.NewSignal(m.imageExpanded)
	}
	changes := m.changes()
	window := ui.Current().Size()
	ui.DialogBase(m.imageDialog, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, .72)))
		panel.Key("native-image-viewer").Label("图片查看器").Style(
			style.Width(func() style.Length { return style.Px(maxFloat32(1, window.Get().Width)) }),
			style.Height(func() style.Length { return style.Px(maxFloat32(1, window.Get().Height)) }),
			style.Padding(16), style.Overflow(style.Clip),
		)
		// This handler only receives pointer events that reach the backdrop
		// padding, while the canvas and retry/close controls own their input.
		panel.OnPointer(func(event ui.PointerEvent) {
			event.X, event.Y = event.X-16, event.Y-16
			s.handleNativeImageViewerPointer(m, event)
		})
		panel.OnShortcut(0, ui.KeyEscape, func() { s.dismissNativeImageViewer(m) })
		panel.OnShortcut(0, ui.KeyEqual, func() { s.scaleNativeImageViewer(m, 1.25) })
		panel.OnShortcut(0, ui.KeyMinus, func() { s.scaleNativeImageViewer(m, 1/1.25) })
		panel.OnShortcut(0, ui.Key0, func() { s.fitNativeImageViewer(m) })
		panel.OnShortcut(0, ui.Key1, func() { s.originalNativeImageViewer(m) })
		canvas := ui.Box().Key("native-image-canvas").Label("图片画布").Focusable().Style(
			style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.Overflow(style.Clip),
		)
		canvas.OnPointer(func(event ui.PointerEvent) { s.handleNativeImageViewerPointer(m, event) })
		canvas.OnScroll(func(event ui.ScrollEvent) bool { return s.handleNativeImageViewerWheel(m, event) })
		canvas.OnPinch(func(event ui.Pinch) { s.zoomNativeImageViewerAt(m, event.Scale, event.X, event.Y) })
		canvas.Draw(func(painter *ui.Painter, viewport ui.Rect) { drawNativeImageViewer(painter, viewport, m) })
		ui.Watch(canvas.Size().Get, func(size, _ ui.Size) { resizeNativeImageViewer(m, size) })
		ui.Watch(changes.Get, func(_, _ uint64) { canvas.Repaint() })
		canvas.Children(func() {
			type imageStatus struct {
				loading, hasBitmap bool
				failure            string
			}
			ui.DynamicOn(func() imageStatus {
				_ = changes.Get()
				return imageStatus{m.imageExpandedLoading, m.imageExpandedBitmap != nil, m.imageExpandedError}
			}, func(status imageStatus) {
				if status.loading {
					ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						label("正在读取图片…", 12, style.Hex("#FFFFFF"))
					})
				} else if status.failure != "" {
					ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
						label(status.failure, 12, style.Hex("#FFFFFF")).Style(style.Wrap(true))
						ui.Button("重试读取").Key("image-viewer-retry").OnClick(func() { s.requestNativeImageViewerBitmap(m) })
					})
				} else if !status.hasBitmap {
					label("图片尚未准备完成。", 12, style.Hex("#FFFFFF"))
				}
			})
		})
		close := ui.ButtonBase().Key("image-viewer-close").Label("关闭图片").Tooltip("关闭图片 · Esc").Style(
			style.Position(style.Absolute), style.Right(12), style.Top(12), style.Width(34), style.Height(34),
			style.Align(style.Center), style.Justify(style.Center), style.Radius(17), style.Background(style.RGBA(0, 0, 0, .28)),
		).OnClick(func() { s.dismissNativeImageViewer(m) })
		close.Children(func() { icon("close", 17, style.Hex("#FFFFFF")) })
	})
	ui.Watch(m.imageDialog.Get, func(open, _ bool) {
		if !open && m.imageExpanded {
			s.dismissNativeImageViewer(m)
		}
	})
}

func (s *app) dismissNativeImageViewer(m *nativeMediaState) {
	s.closeNativeImageViewer(m)
	if viewer := s.materialsUnit.state.markdownBitmapViewer; viewer != nil && viewer.media == m {
		s.dismissMarkdownBitmapViewer()
	}
	s.refreshDesktop()
}

func resizeNativeImageViewer(m *nativeMediaState, size ui.Size) {
	if size.Width <= 0 || size.Height <= 0 || m.imageViewportWidth == size.Width && m.imageViewportHeight == size.Height {
		return
	}
	previousWidth, previousHeight := m.imageViewportWidth, m.imageViewportHeight
	m.imageViewportWidth, m.imageViewportHeight = size.Width, size.Height
	if m.imageExpandedBitmap == nil {
		return
	}
	imageWidth, imageHeight := m.imageExpandedBitmap.Size()
	width, height := float32(imageWidth), float32(imageHeight)
	fit := nativeImageFitScale(width, height, size.Width, size.Height)
	if previousWidth > 0 && previousHeight > 0 && m.imageZoom != 1 {
		m.imageZoom *= nativeImageFitScale(width, height, previousWidth, previousHeight) / fit
	}
	m.imageZoom = boundNativeImageZoom(m.imageZoom, fit)
	m.imageOffsetX, m.imageOffsetY = boundNativeImageOffset(m.imageOffsetX, m.imageOffsetY,
		width, height, fit, m.imageZoom, size.Width, size.Height)
	m.publish()
}

func drawNativeImageViewer(painter *ui.Painter, viewport ui.Rect, m *nativeMediaState) {
	bitmap := m.imageExpandedBitmap
	if bitmap == nil || m.imageExpandedLoading || m.imageExpandedError != "" {
		return
	}
	imageWidth, imageHeight := bitmap.Size()
	fit := nativeImageFitScale(float32(imageWidth), float32(imageHeight), viewport.W, viewport.H)
	zoom := boundNativeImageZoom(m.imageZoom, fit)
	width, height := float32(imageWidth)*fit*zoom, float32(imageHeight)*fit*zoom
	bounds := ui.Rect{
		X: viewport.X + (viewport.W-width)/2 + m.imageOffsetX,
		Y: viewport.Y + (viewport.H-height)/2 + m.imageOffsetY,
		W: width, H: height,
	}
	painter.Clip(viewport, 0, func() { painter.Image(bitmap, bounds, ui.Contain) })
}

func (s *app) handleNativeImageViewerPointer(m *nativeMediaState, event ui.PointerEvent) {
	if m == nil || !m.imageExpanded {
		return
	}
	fit := nativeImageFitScale(float32(m.imageInfo.Width), float32(m.imageInfo.Height), m.imageViewportWidth, m.imageViewportHeight)
	zoom := boundNativeImageZoom(m.imageZoom, fit)
	imageContains := func(x, y float32) bool {
		if m.imageExpandedBitmap == nil {
			return false
		}
		width, height := float32(m.imageInfo.Width)*fit*zoom, float32(m.imageInfo.Height)*fit*zoom
		left, top := (m.imageViewportWidth-width)/2+m.imageOffsetX, (m.imageViewportHeight-height)/2+m.imageOffsetY
		return x >= 0 && y >= 0 && x < m.imageViewportWidth && y < m.imageViewportHeight &&
			x >= left && y >= top && x < left+width && y < top+height
	}
	switch event.Kind {
	case ui.PointerPress:
		if event.Button != 0 {
			return
		}
		m.imageDragging = true
		m.imageDragX, m.imageDragY = event.X, event.Y
		m.imagePressX, m.imagePressY = event.X, event.Y
		m.imagePressOutside, m.imageMoved = !imageContains(event.X, event.Y), false
		return
	case ui.PointerMove:
		if !m.imageDragging {
			return
		}
		m.imageMoved = m.imageMoved || math.Hypot(float64(event.X-m.imagePressX), float64(event.Y-m.imagePressY)) >= 4
		if m.imagePressOutside {
			return
		}
		m.imageOffsetX += event.X - m.imageDragX
		m.imageOffsetY += event.Y - m.imageDragY
		m.imageDragX, m.imageDragY = event.X, event.Y
		m.imageOffsetX, m.imageOffsetY = boundNativeImageOffset(m.imageOffsetX, m.imageOffsetY,
			float32(m.imageInfo.Width), float32(m.imageInfo.Height), fit, zoom, m.imageViewportWidth, m.imageViewportHeight)
		m.publish()
	case ui.PointerRelease:
		if !m.imageDragging {
			return
		}
		m.imageDragging = false
		if m.imagePressOutside && !m.imageMoved && !imageContains(event.X, event.Y) {
			s.dismissNativeImageViewer(m)
		}
		return
	case ui.PointerCancel:
		m.imageDragging = false
	}
}

func (s *app) handleNativeImageViewerWheel(m *nativeMediaState, event ui.ScrollEvent) bool {
	if m == nil || !m.imageExpanded {
		return false
	}
	if m.imageExpandedBitmap == nil {
		return true
	}
	if event.DY == 0 {
		return false
	}
	factor := float32(1.15)
	if event.DY > 0 {
		factor = 1 / factor
	}
	s.zoomNativeImageViewerAt(m, factor, event.X, event.Y)
	return true
}

func (s *app) zoomNativeImageViewerAt(m *nativeMediaState, factor, x, y float32) {
	if m == nil || !m.imageExpanded || m.imageExpandedBitmap == nil {
		return
	}
	width, height := float32(m.imageInfo.Width), float32(m.imageInfo.Height)
	fit := nativeImageFitScale(width, height, m.imageViewportWidth, m.imageViewportHeight)
	zoom := boundNativeImageZoom(m.imageZoom, fit)
	next := boundNativeImageZoom(zoom*factor, fit)
	pointX, pointY := x-m.imageViewportWidth/2, y-m.imageViewportHeight/2
	m.imageOffsetX = pointX + (m.imageOffsetX-pointX)*(next/zoom)
	m.imageOffsetY = pointY + (m.imageOffsetY-pointY)*(next/zoom)
	m.imageZoom = next
	m.imageOffsetX, m.imageOffsetY = boundNativeImageOffset(m.imageOffsetX, m.imageOffsetY,
		width, height, fit, next, m.imageViewportWidth, m.imageViewportHeight)
	m.publish()
}

func (s *app) scaleNativeImageViewer(m *nativeMediaState, factor float32) {
	if m == nil {
		return
	}
	defer m.publish()
	fit := nativeImageFitScale(float32(m.imageInfo.Width), float32(m.imageInfo.Height), m.imageViewportWidth, m.imageViewportHeight)
	m.imageZoom = boundNativeImageZoom(m.imageZoom*factor, fit)
	m.imageOffsetX, m.imageOffsetY = boundNativeImageOffset(m.imageOffsetX, m.imageOffsetY,
		float32(m.imageInfo.Width), float32(m.imageInfo.Height), fit, m.imageZoom, m.imageViewportWidth, m.imageViewportHeight)
}

func (s *app) fitNativeImageViewer(m *nativeMediaState) {
	if m == nil {
		return
	}
	defer m.publish()
	m.imageZoom = 1
	m.imageOffsetX, m.imageOffsetY = 0, 0
}

func (s *app) originalNativeImageViewer(m *nativeMediaState) {
	if m == nil {
		return
	}
	defer m.publish()
	fit := nativeImageFitScale(float32(m.imageInfo.Width), float32(m.imageInfo.Height), m.imageViewportWidth, m.imageViewportHeight)
	if fit > 0 {
		m.imageZoom = boundNativeImageZoom(1/fit, fit)
	}
	m.imageOffsetX, m.imageOffsetY = 0, 0
}

func nativeImageFitScale(imageWidth, imageHeight, viewportWidth, viewportHeight float32) float32 {
	if !nativeMediaFinitePositive(imageWidth) || !nativeMediaFinitePositive(imageHeight) || !nativeMediaFinitePositive(viewportWidth) || !nativeMediaFinitePositive(viewportHeight) {
		return 1
	}
	fit := minFloat64(float64(viewportWidth/imageWidth), float64(viewportHeight/imageHeight))
	if fit <= 0 || math.IsNaN(fit) || math.IsInf(fit, 0) {
		return 1
	}
	return float32(fit)
}

func boundNativeImageZoom(zoom, fit float32) float32 {
	if !nativeMediaFinitePositive(fit) {
		fit = 1
	}
	if math.IsNaN(float64(zoom)) || math.IsInf(float64(zoom), 0) || zoom <= 0 {
		zoom = 1
	}
	minimum := minFloat32(.1/fit, 1)
	maximum := maxFloat32(8/fit, 1)
	return minFloat32(maxFloat32(zoom, minimum), maximum)
}

func boundNativeImageOffset(x, y, imageWidth, imageHeight, fit, zoom, viewportWidth, viewportHeight float32) (float32, float32) {
	if !nativeMediaFinitePositive(viewportWidth) || !nativeMediaFinitePositive(viewportHeight) {
		return 0, 0
	}
	if !nativeMediaFinitePositive(fit) || !nativeMediaFinitePositive(zoom) {
		return 0, 0
	}
	maxX := maxFloat32(0, (imageWidth*fit*zoom-viewportWidth)/2)
	maxY := maxFloat32(0, (imageHeight*fit*zoom-viewportHeight)/2)
	return clampImageOffset(x, maxX), clampImageOffset(y, maxY)
}

func clampImageOffset(value, maximum float32) float32 {
	if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) || maximum <= 0 {
		return 0
	}
	return minFloat32(maxFloat32(value, -maximum), maximum)
}
