package desktop

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const taskFilesInlineImageLimit = 8

type taskFilesInlineImage struct {
	bitmap  *ui.Bitmap
	loading bool
	error   string
}

// Markdown resources use the document's task-relative directory. URL escaping
// is decoded before rejecting traversal; absolute/network/file URLs cannot
// grant access to files outside the task. The backend also validates every hop.
func taskFilesImageTarget(document, raw string) (relative, remote string, err error) {
	u, err := url.Parse(strings.ReplaceAll(strings.TrimSpace(raw), " ", "%20"))
	if err != nil {
		return "", "", err
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		if _, err := parseNativeRemoteImageURL(u.String()); err != nil {
			return "", "", err
		}
		return "", u.String(), nil
	}
	if u.Scheme != "" || u.Host != "" || u.Path == "" || strings.HasPrefix(u.Path, "/") || strings.Contains(u.Path, `\`) || strings.ContainsAny(u.Path, "\x00\r\n:") {
		return "", "", fmt.Errorf("图片地址必须位于当前任务工作目录")
	}
	result := path.Clean(path.Join(path.Dir(document), u.Path))
	if _, ok := taskFilesRelative(result); !ok || result == "" {
		return "", "", fmt.Errorf("图片地址超出当前任务工作目录")
	}
	return result, "", nil
}

func (s *app) requestTaskFilesInlineImage(view *taskFilesView, preview *taskFilesPreview, raw string) *taskFilesInlineImage {
	if image := preview.images[raw]; image != nil {
		return image
	}
	image := &taskFilesInlineImage{loading: true}
	if len(preview.images) >= taskFilesInlineImageLimit {
		return &taskFilesInlineImage{error: "此文档图片较多，请使用系统应用查看其余图片"}
	}
	preview.images[raw] = image
	relative, remote, err := taskFilesImageTarget(preview.relative, raw)
	if err != nil {
		image.loading, image.error = false, err.Error()
		return image
	}
	backend, identity := s.backend, view.identity
	jobs := &s.taskFilesUnit.jobs
	s.runTaskFilesJob(view, "preview:image:"+raw, func(ctx context.Context) (any, error) {
		release, err := jobs.acquireMedia(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
		if remote != "" {
			bitmap, err := fetchNativeRemoteImagePreview(ctx, remote, 1200)
			if err == nil {
				width, height := bitmap.Size()
				if int64(width)*int64(height) > 2_000_000 {
					return nil, fmt.Errorf("图片过大，请使用系统应用查看")
				}
			}
			return bitmap, err
		}
		read, err := taskFilesRead(ctx, backend, identity, relative)
		if err != nil {
			return nil, err
		}
		if read.Content.Kind != "image" || read.FallbackReason != "" {
			return nil, fmt.Errorf("图片不支持内置预览，请使用系统应用查看")
		}
		snapshot, err := taskFilesReadMedia(ctx, backend, identity, read)
		if err != nil {
			return nil, err
		}
		bitmap, err := decodeTaskFilesImage(ctx, read.Content.Path, snapshot.MediaBytes, 1200, 2_000_000)
		if err == nil {
			err = checkTaskFilesMediaSource(ctx, backend, identity, read)
		}
		return bitmap, err
	}, func(value any, err error) {
		image.loading = false
		if err != nil {
			image.error = err.Error()
			return
		}
		image.bitmap = value.(*ui.Bitmap)
	}, nil)
	return image
}

func (s *app) renderTaskFilesMarkdownImage(p palette, view *taskFilesView, preview *taskFilesPreview, raw, alt string) {
	if !s.taskFilesCurrent(view) || view.preview != preview {
		return
	}
	ctx := ui.Current()
	image := ui.NewSignal(preview.images[raw])
	if image.Peek() == nil {
		ctx.Post(func() {
			if s.taskFilesCurrent(view) && view.preview == preview {
				image.Set(s.requestTaskFilesInlineImage(view, preview, raw))
			}
		})
	}
	bitmap := func() *ui.Bitmap {
		view.observe()
		if resource := image.Get(); resource != nil {
			return resource.bitmap
		}
		return nil
	}
	ui.Show(func() bool { return bitmap() != nil }, func() {
		ui.DynamicOn(bitmap, func(active *ui.Bitmap) {
			if active == nil {
				return
			}
			width, height := active.Size()
			if width <= 0 || height <= 0 {
				return
			}
			aspectRatio := float32(width) / float32(height)
			ui.Image(active).Key("task-file-markdown-image:"+raw).
				Style(style.Width(min(float32(width), 800, 480*aspectRatio)), style.MaxWidth(style.Fill),
					style.Height(style.Auto), style.AspectRatio(aspectRatio)).
				Label("Markdown 图片：" + alt).OnClick(func() {
				if s.taskFilesCurrent(view) && view.preview == preview {
					preview.viewer, preview.viewerZoom = raw, 100
					preview.viewerScroll = ui.NewScrollState()
					view.publish()
				}
			})
		})
	}, func() {
		ui.Text(func() string {
			view.observe()
			text := firstNonEmpty(alt, "图片")
			resource := image.Get()
			if resource == nil || resource.loading {
				return text + " · 正在读取…"
			}
			if resource.error != "" {
				return text + " · " + resource.error
			}
			return text
		}).Style(style.FontSize(12), style.TextColor(p.muted), style.Wrap(true)).Tooltip(raw)
	})
}

func (s *app) renderTaskFilesInlineViewer(p palette, view *taskFilesView, preview *taskFilesPreview) {
	size := ui.Current().Size()
	ui.DynamicOn(func() string {
		view.observe()
		return preview.viewer
	}, func(raw string) {
		image := preview.images[raw]
		if raw == "" || image == nil || image.bitmap == nil || preview.viewerScroll == nil {
			return
		}
		open := ui.NewSignal(true)
		bitmap := image.bitmap
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(style.RGBA(0, 0, 0, .72)))
			panel.Key("task-files-inline-image-viewer").Label("任务文件图片查看器").Style(
				style.Width(func() style.Length { return style.Px(max(1, size.Get().Width-32)) }),
				style.Height(func() style.Length { return style.Px(max(1, size.Get().Height-32)) }),
				style.Padding(12), style.Background(p.surface), style.Radius(8),
			)
			ui.Row().Style(style.Width(style.Fill), style.Height(34), style.Gap(6), style.Align(style.Center)).Children(func() {
				label("图片", 13, p.text).Style(style.Grow(1))
				miniButton(p, "task-file-inline-minus", "minus", "缩小图片", false).OnClick(func() {
					preview.viewerZoom = max(25, preview.viewerZoom-25)
					view.publish()
				})
				ui.Text(func() string { view.observe(); return fmt.Sprintf("%d%%", preview.viewerZoom) }).
					Style(style.FontSize(11), style.TextColor(p.muted))
				miniButton(p, "task-file-inline-plus", "plus", "放大图片", false).OnClick(func() {
					preview.viewerZoom = min(300, preview.viewerZoom+25)
					view.publish()
				})
				miniButton(p, "task-file-inline-close", "close", "关闭图片", false).OnClick(func() { open.Set(false) })
			})
			ui.ScrollView().Style(style.Overflow(style.ScrollBoth), style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
				Key("task-file-inline-image-scroll").TrackScroll(preview.viewerScroll).Children(func() {
				width, height := bitmap.Size()
				scale := func() float32 {
					view.observe()
					viewport := size.Get()
					return nativeImageFitScale(float32(width), float32(height), viewport.Width-80, viewport.Height-100) *
						float32(preview.viewerZoom) / 100
				}
				ui.Image(bitmap).Style(style.Width(func() style.Length { return style.Px(float32(width) * scale()) }),
					style.Height(func() style.Length { return style.Px(float32(height) * scale()) }),
				)
			})
		})
		ui.Watch(open.Get, func(show, _ bool) {
			if !show && view.preview == preview && preview.viewer == raw {
				preview.viewer = ""
				view.publish()
			}
		})
	})
}
