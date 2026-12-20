package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
	"silverwing-go/internal/asyncjob"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/tools"
)

const (
	qrToolTab         = "二维码"
	qrSourceByteLimit = 8 * 1024
	qrGenerateMode    = 0
	qrDecodeMode      = 1
)

type qrToolOperation uint8

const (
	qrGenerate qrToolOperation = iota
	qrDecode
	qrSave
)

type qrToolImage struct {
	png     []byte
	preview *ui.Bitmap
}

type qrToolReply struct {
	image *qrToolImage
	text  string
	err   error
}

type qrToolRequest struct {
	operation qrToolOperation
	revision  uint64
	lease     *asyncjob.Lease
	reply     chan qrToolReply
}

// The view owns this state. The worker receives immutable inputs and returns
// one reply, and only the view accepts the result or changes editor state.
type qrToolState struct {
	mode          int
	input, output codeeditor.State
	inputVersion  uint64
	revision      uint64
	work          *qrToolRequest
	image         *qrToolImage
	decoded       bool
	message       string
	err           string
}

func (q *qrToolState) invalidate() {
	q.revision++
	if q.work != nil {
		q.work.lease.Cancel()
	}
	q.image = nil
	q.message, q.err = "", ""
	if q.decoded {
		q.output.Buffer = codeeditor.NewBufferPreservingLineEndings("")
		q.output.Refresh()
		q.decoded = false
	}
}

func (q *qrToolState) syncInput() {
	if q.input.Buffer == nil {
		return
	}
	if version := q.input.Buffer.Version(); q.inputVersion != version {
		q.inputVersion = version
		q.invalidate()
	}
}

func (q *qrToolState) poll(visible bool) {
	request := q.work
	if request == nil {
		return
	}
	select {
	case result := <-request.reply:
		q.work = nil
		if !visible || request.revision != q.revision || errors.Is(result.err, context.Canceled) {
			return
		}
		if result.err != nil {
			q.err = result.err.Error()
			return
		}
		switch request.operation {
		case qrGenerate:
			q.image = result.image
		case qrDecode:
			q.output.Buffer = codeeditor.NewBufferPreservingLineEndings(result.text)
			q.output.Select(0, 0)
			q.decoded = true
		case qrSave:
			q.message = "二维码图片已保存"
		}
	default:
	}
}

func (s *app) startQRToolWork(state *toolPageState, c *ui.Context, operation qrToolOperation, compute func(context.Context) qrToolReply) {
	q := &state.qrTool
	if q.work != nil || !s.utilityToolVisible(state, qrToolTab) {
		return
	}
	jobs := s.ensureDeveloperToolJobs()
	lease, err := jobs.lifecycle.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return
	}
	request := &qrToolRequest{operation: operation, revision: q.revision, lease: lease, reply: make(chan qrToolReply, 1)}
	q.work = request
	q.message, q.err = "", ""
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		ctx := lease.Context()
		var result qrToolReply
		if ctx.Err() == nil {
			result = compute(ctx)
		}
		if err := ctx.Err(); err != nil {
			result = qrToolReply{err: err}
		}
		request.reply <- result
		c.Post(func() {
			q.syncInput()
			q.poll(s.utilityToolVisible(state, qrToolTab))
			s.publishDeveloperToolChange()
		})
	}()
	s.publishDeveloperToolChange()
}

func (s *app) qrCanAct(state *toolPageState, mode int) bool {
	q := &state.qrTool
	if !s.utilityToolVisible(state, qrToolTab) || q.mode != mode || s.win != nil && s.win.IsDestroyed() {
		return false
	}
	q.syncInput()
	return q.work == nil
}

func (s *app) generateQRToolImage(state *toolPageState, c *ui.Context) {
	q := &state.qrTool
	if !s.qrCanAct(state, qrGenerateMode) || q.input.Buffer == nil || q.input.Buffer.Len() == 0 {
		return
	}
	source := q.input.Buffer.OriginalText()
	q.invalidate()
	s.startQRToolWork(state, c, qrGenerate, func(ctx context.Context) qrToolReply {
		data, err := tools.GenerateQR(source)
		if err != nil {
			return qrToolReply{err: err}
		}
		if err := ctx.Err(); err != nil {
			return qrToolReply{err: err}
		}
		preview, err := qrPreviewBitmap(data)
		if err != nil {
			return qrToolReply{err: fmt.Errorf("无法预览二维码图片：%w", err)}
		}
		return qrToolReply{image: &qrToolImage{png: data, preview: preview}}
	})
}

func qrPreviewBitmap(data []byte) (*ui.Bitmap, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	// Keep one pixel for each QR module, including the quiet zone. MyGO's
	// pixelated sampling then enlarges the preview without smoothing modules.
	size := tools.QRModulePixels
	bounds := img.Bounds()
	modules := image.NewGray(image.Rect(0, 0, bounds.Dx()/size, bounds.Dy()/size))
	for y := range modules.Bounds().Dy() {
		for x := range modules.Bounds().Dx() {
			modules.Set(x, y, img.At(bounds.Min.X+x*size, bounds.Min.Y+y*size))
		}
	}
	return ui.NewBitmap(modules).Pixelated(), nil
}

func (s *app) chooseQRToolImage(state *toolPageState, c *ui.Context) {
	q := &state.qrTool
	if !s.qrCanAct(state, qrDecodeMode) || s.settingsUnit.state.settingsPickerBusy {
		return
	}
	revision := q.revision
	s.pickNativePath("选择二维码图片", s.snapshot.Home, false, []mygo.FileFilter{
		{Name: "二维码图片", Extensions: []string{"png", "jpg", "jpeg", "webp"}},
	}, func(path string) {
		if s.qrCanAct(state, qrDecodeMode) && q.revision == revision {
			q.invalidate()
			s.decodeQRToolImage(state, c, path, nil)
		}
	})
}

func (s *app) decodeQRToolImage(state *toolPageState, c *ui.Context, path string, data []byte) {
	s.startQRToolWork(state, c, qrDecode, func(ctx context.Context) qrToolReply {
		text, err := tools.DecodeQR(ctx, path, data)
		return qrToolReply{text: text, err: err}
	})
}

func (s *app) decodeQRToolClipboard(state *toolPageState, c *ui.Context) {
	q := &state.qrTool
	if !s.qrCanAct(state, qrDecodeMode) || s.settingsUnit.state.settingsPickerBusy {
		return
	}
	q.invalidate()
	revision := q.revision
	var data []byte
	var err error
	if s.win != nil {
		data, err = mygo.Clipboard.ReadFormat(transfer.PNG)
	} else {
		data, err = c.Clipboard().Data(transfer.PNG).Read(transfer.PNG)
	}
	// Some native clipboard providers pump nested events during a read.
	if !s.qrCanAct(state, qrDecodeMode) || q.revision != revision {
		return
	}
	switch {
	case errors.Is(err, transfer.ErrFormat) || err == nil && len(data) == 0:
		q.err = "剪贴板中没有图片，请先截图或复制图片。"
	case err != nil:
		q.err = "读取剪贴板失败：" + err.Error()
	default:
		s.decodeQRToolImage(state, c, "", data)
	}
}

func (s *app) copyQRToolData(state *toolPageState, c *ui.Context, data transfer.Data, message string) {
	q := &state.qrTool
	revision, mode := q.revision, q.mode
	var err error
	if s.win != nil {
		err = mygo.Clipboard.Write(data)
	} else {
		c.Clipboard().SetData(data)
	}
	if !s.qrCanAct(state, mode) || q.revision != revision {
		return
	}
	q.message, q.err = message, ""
	if err != nil {
		q.message, q.err = "", "复制失败："+err.Error()
	}
}

func (s *app) saveQRToolImage(state *toolPageState, c *ui.Context) {
	q := &state.qrTool
	if !s.qrCanAct(state, qrGenerateMode) || q.image == nil || s.settingsUnit.state.settingsPickerBusy {
		return
	}
	revision := q.revision
	s.chooseSavePath("保存二维码图片", filepath.Join(s.snapshot.Home, "qrcode.png"), []mygo.FileFilter{
		{Name: "PNG 图片", Extensions: []string{"png"}},
	}, func(path string) {
		if !s.qrCanAct(state, qrGenerateMode) || q.revision != revision || q.image == nil {
			return
		}
		data := q.image.png
		s.startQRToolWork(state, c, qrSave, func(ctx context.Context) qrToolReply {
			if err := ctx.Err(); err != nil {
				return qrToolReply{err: err}
			}
			if err := storage.WriteFileAtomic(path, data, 0o600); err != nil {
				return qrToolReply{err: fmt.Errorf("保存二维码图片失败：%w", err)}
			}
			return qrToolReply{}
		})
	})
}

type qrToolPresentation struct {
	image                      *qrToolImage
	err, busyLabel, message    string
	hasInput, decoded, picking bool
}

func (s *app) renderQRTool(p palette, state *toolPageState) {
	c := ui.Current()
	q := &state.qrTool
	if q.input.Buffer == nil {
		q.input = newUtilityTextEditor("二维码输入", "输入或粘贴文字、链接", qrSourceByteLimit, false)
		q.output = newUtilityTextEditor("二维码识别结果", "识别结果将在这里显示", -1, true)
	}
	q.input.ClipboardWrite = s.utilityClipboardWriter(c)
	q.output.ClipboardWrite = s.utilityClipboardWriter(c)
	q.input.OnLimitExceeded = func() {
		q.invalidate()
		q.err = "二维码输入不能超过 8 KiB。"
		s.publishDeveloperToolChange()
	}
	q.syncInput()
	mode := ui.NewSignal(q.mode)
	presentation := projectDeveloperTool(state, func() qrToolPresentation {
		view := qrToolPresentation{image: q.image, err: q.err, message: q.message, hasInput: q.input.Buffer.Len() != 0,
			decoded: q.decoded, picking: s.settingsUnit.state.settingsPickerBusy}
		if q.work != nil {
			view.busyLabel = q.pendingLabel()
		}
		return view
	})
	ui.Watch(q.input.Version, func(_ uint64, _ uint64) {
		q.syncInput()
		s.publishDeveloperToolChange()
	})
	ui.Watch(mode.Get, func(next, _ int) {
		if q.mode != next {
			q.mode = next
			q.invalidate()
			s.publishDeveloperToolChange()
		}
	})
	ui.Column().Key("qr-tool").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Gap(10)).Children(func() {
		ui.Row().Key("qr-toolbar").Style(style.Width(style.Fill), style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Tabs(mode, "生成二维码", "识别二维码").Key("qr-modes")
			ui.Show(func() bool { return mode.Get() == qrDecodeMode }, func() {
				canChoose := func() bool {
					view := presentation.Get()
					return view.busyLabel == "" && !view.picking
				}
				reactiveToolButton("qr-choose-image", "选择图片", p, true, canChoose).OnClick(func() {
					s.chooseQRToolImage(state, c)
					s.publishDeveloperToolChange()
				})
				reactiveToolButton("qr-from-clipboard", "从剪贴板识别", p, false, canChoose).OnClick(func() {
					s.decodeQRToolClipboard(state, c)
					s.publishDeveloperToolChange()
				})
				reactiveToolButton("qr-copy-text", "复制文本", p, false, func() bool {
					view := presentation.Get()
					return view.decoded && view.busyLabel == ""
				}).OnClick(func() {
					if s.qrCanAct(state, qrDecodeMode) && q.decoded {
						s.copyQRToolData(state, c, transfer.TextData(q.output.Buffer.OriginalText()), "识别结果已复制")
						s.publishDeveloperToolChange()
					}
				})
			}, func() {
				reactiveToolButton("qr-generate", "生成", p, true, func() bool {
					view := presentation.Get()
					return view.hasInput && view.busyLabel == ""
				}).OnClick(func() { s.generateQRToolImage(state, c) })
				reactiveToolButton("qr-save-image", "保存 PNG", p, false, func() bool {
					view := presentation.Get()
					return view.image != nil && view.busyLabel == "" && !view.picking
				}).OnClick(func() {
					s.saveQRToolImage(state, c)
					s.publishDeveloperToolChange()
				})
			})
		})
		notice := func() string {
			view := presentation.Get()
			return firstNonEmpty(view.err, view.busyLabel, view.message)
		}
		ui.Show(func() bool { return notice() != "" }, func() {
			ui.Text(notice).Style(style.FontSize(12), style.Wrap(true), style.TextColor(func() style.Color {
				view := presentation.Get()
				switch {
				case view.err != "":
					return p.danger
				case view.busyLabel != "":
					return p.muted
				default:
					return p.green
				}
			}))
		})
		ui.Show(func() bool { return mode.Get() == qrDecodeMode }, func() {
			renderUtilityEditor(p, "qr-decoded-text", "识别结果", &q.output)
		}, func() { s.renderQRGenerator(p, state, presentation) })
	})
}

func (q *qrToolState) pendingLabel() string {
	if q.work.revision != q.revision {
		return "正在取消…"
	}
	switch q.work.operation {
	case qrDecode:
		return "正在识别…"
	case qrSave:
		return "正在保存…"
	default:
		return "正在生成…"
	}
}

func (s *app) renderQRGenerator(p palette, state *toolPageState, presentation *ui.Signal[qrToolPresentation]) {
	c := ui.Current()
	size := c.Size()
	q := &state.qrTool
	ui.Box().Key("qr-panes").Style(
		style.Width(style.Fill), style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Gap(10), style.Align(style.Stretch),
		style.Direction(func() style.Axis {
			if size.Get().Width >= 720 {
				return style.Horizontal
			}
			return style.Vertical
		}),
	).Children(func() {
		renderUtilityEditor(p, "qr-input", "输入", &q.input)
		ui.Column().Key("qr-preview-panel").Style(
			style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(12), style.Gap(8),
			style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10),
		).Children(func() {
			label("预览", 13, p.text).Style(style.FontWeight(600))
			ui.DynamicOn(func() *qrToolImage { return presentation.Get().image }, func(image *qrToolImage) {
				if image == nil {
					ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						label("生成的二维码将在这里显示", 12, p.muted).Style(style.Wrap(true))
					})
					return
				}
				ui.Column().Key("qr-preview-content").Style(
					style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(8),
				).Children(func() {
					ui.Image(image.preview).Fit(ui.Contain).Key("qr-preview").Style(
						style.Width(320), style.MaxWidth(style.Percent(100)), style.AspectRatio(1), style.Shrink(1), style.MinHeight(0),
					).Label("二维码预览")
					reactiveToolButton("qr-copy-image", "复制图片", p, false,
						func() bool { return presentation.Get().busyLabel == "" },
					).OnClick(func() {
						if s.qrCanAct(state, qrGenerateMode) && q.image == image {
							data := transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, image.png)))
							s.copyQRToolData(state, c, data, "二维码图片已复制")
							s.publishDeveloperToolChange()
						}
					})
				})
			})
		})
	})
}
