package desktop

import (
	"context"
	"path/filepath"

	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
	markdownui "silverwing-go/internal/ui/markdown"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	md "github.com/egoist/mygo/ui/markdown"
)

type taskFilesPreview struct {
	relative                 string
	loading                  bool
	error                    string
	read                     application.TaskFilesReadResult
	reader                   *markdownui.ReaderState
	code                     nativeCodePreviewState
	native                   md.Options
	images                   map[string]*taskFilesInlineImage
	media                    *taskFilesMedia
	revealLine, revealColumn int
	revealFragment           string
	viewer                   string
	viewerZoom               int
	viewerScroll             *ui.ScrollState
}

func (view *taskFilesView) retirePreview(jobs *taskFilesJobs) {
	preview := view.preview
	if preview == nil {
		return
	}
	jobs.cancelPreview()
	position := view.position(preview.relative)
	if preview.reader != nil {
		position.reader = preview.reader.GetViewState()
		preview.reader.Close()
		preview.reader = nil
	}
	if preview.code.view != nil {
		position.code = preview.code.view.ScrollPosition()
		preview.code = nativeCodePreviewState{}
	}
	if preview.media != nil {
		preview.media.close(jobs)
	}
	preview.images = nil
	preview.native = md.Options{}
	preview.read = application.TaskFilesReadResult{}
	view.preview = nil
}

func (s *app) openTaskFilePreview(view *taskFilesView, relative string, refresh bool) {
	if !s.taskFilesCurrent(view) {
		return
	}
	if _, ok := taskFilesRelative(relative); !ok || relative == "" {
		return
	}
	entry, known := view.entry(relative)
	if known && (entry.Directory || entry.RestrictedReason != "") {
		if entry.RestrictedReason != "" {
			view.operationError = entry.RestrictedReason
		}
		return
	}
	view.selected, view.opened = relative, relative
	if known && entry.Kind == "external" {
		// Re-entering an existing preview must also clear messages left by a
		// different, rejected tree selection, without reloading the preview.
		view.operationError, view.operationMessage = "", ""
	}
	if view.preview != nil && view.preview.relative == relative && !refresh {
		return
	}
	view.retirePreview(&s.taskFilesUnit.jobs)
	preview := &taskFilesPreview{relative: relative, loading: true, images: make(map[string]*taskFilesInlineImage)}
	view.preview = preview
	if known && entry.Kind == "external" {
		preview.loading = false
		preview.read = application.TaskFilesReadResult{Root: view.root, RelativePath: relative,
			Content: documents.Content{Path: taskFilesAbsolute(view.root, relative), Kind: "external", ReadOnly: true}}
		return
	}
	backend, identity := s.backend, view.identity
	s.runTaskFilesJob(view, "preview:read", func(ctx context.Context) (any, error) {
		return taskFilesRead(ctx, backend, identity, relative)
	}, func(value any, err error) {
		preview.loading = false
		if err == nil {
			read := value.(application.TaskFilesReadResult)
			err = view.acceptRoot(read.Root)
			if err == nil {
				preview.read = read
				s.bindTaskFilesPreview(view, preview)
				return
			}
		}
		preview.error = err.Error()
	}, nil)
}

func (s *app) bindTaskFilesPreview(view *taskFilesView, preview *taskFilesPreview) {
	position := view.position(preview.relative)
	if preview.read.FallbackReason != "" {
		return
	}
	switch preview.read.Content.Kind {
	case "markdown":
		preview.reader = markdownui.NewReaderState(markdownui.Document{ID: view.identity.documentID(preview.relative),
			Path: preview.read.Content.Path, Source: preview.read.Content.Text})
		if position.reader.DocumentID != "" {
			if err := preview.reader.RestoreViewState(position.reader); err != nil {
				preview.error = err.Error()
			}
		}
		preview.reader.RevealLocation(preview.revealLine, preview.revealFragment)
	case "image", "pdf":
		s.requestTaskFilesMedia(view, preview)
	default:
		if taskFilesTextKind(preview.read.Content.Kind) {
			state := preview.code.bind(view.identity.documentID(preview.relative), preview.read.Content.Path, preview.read.Content.Text)
			state.SetScrollPosition(position.code)
			if preview.revealLine > 0 {
				at := markdownLinkLocationOffset(state.Buffer.Snapshot().String(), preview.revealLine, preview.revealColumn)
				state.Select(at, at)
			}
		}
	}
}

func taskFilesTextKind(kind string) bool {
	switch kind {
	case "text", "code", "json", "table", "csv", "yaml", "xml":
		return true
	}
	return false
}

type taskFilePreviewKind uint8

const (
	taskFilePreviewLoading taskFilePreviewKind = iota
	taskFilePreviewFailure
	taskFilePreviewExternal
	taskFilePreviewFallback
	taskFilePreviewMarkdown
	taskFilePreviewCode
	taskFilePreviewMedia
	taskFilePreviewUnsupported
)

func (preview *taskFilesPreview) kind() taskFilePreviewKind {
	switch {
	case preview.loading:
		return taskFilePreviewLoading
	case preview.error != "":
		return taskFilePreviewFailure
	case preview.read.Content.Kind == "external":
		return taskFilePreviewExternal
	case preview.read.FallbackReason != "":
		return taskFilePreviewFallback
	case preview.reader != nil:
		return taskFilePreviewMarkdown
	case preview.code.view != nil:
		return taskFilePreviewCode
	case preview.media != nil:
		return taskFilePreviewMedia
	default:
		return taskFilePreviewUnsupported
	}
}

func (s *app) renderTaskFilePreview(p palette, view *taskFilesView, viewport ui.Reader[ui.Size]) {
	ui.DynamicOn(func() *taskFilesPreview { view.observe(); return view.preview }, func(preview *taskFilesPreview) {
		if preview == nil {
			return
		}
		ui.DynamicOn(func() taskFilePreviewKind { view.observe(); return preview.kind() }, func(kind taskFilePreviewKind) {
			switch kind {
			case taskFilePreviewLoading:
				label("正在读取文件…", 13, p.muted).Style(style.Padding(20))
			case taskFilePreviewFailure:
				ui.Column().Style(style.Width(style.Fill), style.Padding(20), style.Gap(10)).Children(func() {
					view.renderMessage(func() string { return preview.error }, p.amber, 13, 0)
					ui.Button("重试读取文件").OnClick(func() {
						s.openTaskFilePreview(view, preview.relative, true)
						view.publish()
					})
				})
			case taskFilePreviewExternal:
				s.renderTaskFilesFallback(p, view, preview, "")
			case taskFilePreviewFallback:
				s.renderTaskFilesFallback(p, view, preview, preview.read.FallbackReason)
			case taskFilePreviewMarkdown:
				s.renderTaskFilesMarkdownPreview(p, view, preview)
			case taskFilePreviewCode:
				renderNativeCodePreview(p, &preview.code, view.identity.documentID(preview.relative), preview.read.Content.Path,
					preview.read.Content.Text, "task-file-code").Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0))
			case taskFilePreviewMedia:
				s.renderTaskFilesMedia(p, view, preview, viewport)
			default:
				s.renderTaskFilesFallback(p, view, preview, "此文件类型不支持内置预览。")
			}
		})
	})
}

func (s *app) renderTaskFilesMarkdownPreview(p palette, view *taskFilesView, preview *taskFilesPreview) {
	ctx := ui.Current()
	preview.native.Image = func(_, _, _ int, destination, alt string) {
		s.renderTaskFilesMarkdownImage(p, view, preview, destination, alt)
	}
	ui.Column().Key("task-file-markdown").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0),
		style.MinWidth(0), style.Padding(12, 18),
	).Children(func() {
		markdownui.MarkdownReader(preview.reader, markdownui.ReaderOptions{
			Theme: transientMarkdownTheme(p), Native: &preview.native,
			OnNavigate: func(target markdownui.LinkTarget) { s.navigateTaskFilesLink(view, preview, target) },
			OnError: func(err error) {
				ctx.Post(func() {
					if s.taskFilesCurrent(view) && view.preview == preview {
						view.operationError = err.Error()
						view.publish()
					}
				})
			},
		}).Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0))
	})
	s.renderTaskFilesInlineViewer(p, view, preview)
}

func (s *app) renderTaskFilesFallback(p palette, view *taskFilesView, preview *taskFilesPreview, reason string) {
	ui.Column().Key("task-file-fallback").Style(style.Grow(1), style.Width(style.Fill), style.Padding(20), style.Gap(10)).Children(func() {
		if reason != "" {
			label(reason, 13, p.muted).Style(style.Wrap(true))
		}
		ui.Button("使用系统应用打开").OnClick(func() {
			if s.taskFilesCurrent(view) && view.preview == preview {
				s.taskFilesExternalAction(view, preview.relative, "task.files.open")
				view.publish()
			}
		})
	})
}

func (s *app) navigateTaskFilesLink(view *taskFilesView, preview *taskFilesPreview, target markdownui.LinkTarget) {
	if !s.taskFilesCurrent(view) || view.preview != preview {
		return
	}
	defer view.publish()
	if target.URL != "" {
		s.act("system.open", "", "", "", target.URL, "", nil)
		return
	}
	relative, err := filepath.Rel(view.root, target.Path)
	relative = filepath.ToSlash(relative)
	if _, ok := taskFilesRelative(relative); err != nil || !ok || relative == "" {
		view.operationError = "链接超出当前任务工作目录"
		return
	}
	if relative == preview.relative {
		preview.reader.RevealLocation(target.Line, target.Fragment)
		return
	}
	s.openTaskFilePreview(view, relative, false)
	if next := view.preview; next != nil && next.relative == relative {
		next.revealLine, next.revealColumn, next.revealFragment = target.Line, target.Column, target.Fragment
		if next.reader != nil {
			next.reader.RevealLocation(target.Line, target.Fragment)
		}
	}
	view.revealPath = relative
	parent := filepath.ToSlash(filepath.Dir(relative))
	for parent != "." && parent != "" {
		view.expanded[parent] = true
		parent = filepath.ToSlash(filepath.Dir(parent))
	}
	s.continueTaskFilesReveal(view)
}
