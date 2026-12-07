package desktop

import (
	"path/filepath"
	"strings"

	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

// All source previews share one native read-only editor and its selection,
// finder and scroll viewport. Rendered Markdown and valid CSV keep their views.
func (s *app) materialsTextPreviewVisible() bool {
	if s.materialsUnit.state.documentPath == "" || s.materialsUnit.state.documentEditing {
		return false
	}
	switch s.materialsUnit.state.documentKind {
	case "unsupported", "pdf", "image":
		return false
	}
	if s.materialsSearchSourcePreviewActive() {
		return true
	}
	if documentKindForPath(s.materialsUnit.state.documentPath) == "markdown" {
		if s.materialsMarkdownWritable(s.materialsUnit.state.documentPath) {
			return false
		}
		return s.readingMode() == "SOURCE"
	}
	if strings.EqualFold(filepath.Ext(s.materialsUnit.state.documentPath), ".csv") {
		find := s.ensureDocumentFindState()
		find.preparePreview(s.materialsUnit.state.documentPath, s.materialsUnit.state.documentKind, s.materialsUnit.state.documentContent)
		return find.csvErr != ""
	}
	return true
}

func (s *app) materialsTextPreviewIdentity() string {
	task := s.taskUnit.currentTask()
	mode := "text"
	if documentKindForPath(s.materialsUnit.state.documentPath) == "markdown" {
		mode = s.readingMode()
	}
	return strings.Join([]string{s.snapshot.Home, task.id, task.path, task.materialsPath, s.materialsUnit.state.documentPath, mode}, "\x00")
}

func (s *app) currentMaterialsTextPreview() *codeeditor.State {
	if s.materialsTextEditingVisible() {
		if state := s.currentMaterialTextEditor(); state != nil {
			return state.view
		}
	}
	find := s.materialsUnit.state.documentFind
	if find == nil || find.nativePreview == nil || !s.materialsTextPreviewVisible() {
		return nil
	}
	owner := find.nativePreview
	if owner.identity != s.materialsTextPreviewIdentity() || owner.source != s.materialsUnit.state.documentContent {
		return nil
	}
	return owner.view
}

func (s *app) renderDetectedMaterialsText(p palette) *nativeCodePreviewState {
	type document struct {
		identity, path, source string
	}
	changes := s.desktopState().changes
	owner := &nativeCodePreviewState{}
	ui.Column().Key("materials-detected-text").Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Padding(12)).Children(func() {
		ui.DynamicOn(func() document {
			_ = changes.Get()
			return document{s.materialsTextPreviewIdentity(), s.materialsUnit.state.documentPath, s.materialsUnit.state.documentContent}
		}, func(doc document) {
			s.mountDetectedMaterialsText(p, owner, doc.identity, doc.path, doc.source)
		})
	})
	return owner
}

func (s *app) mountDetectedMaterialsText(p palette, owner *nativeCodePreviewState, identity, path, source string) {
	c := ui.Current()
	changes := s.desktopState().changes
	find := s.ensureDocumentFindState()
	find.preparePreview(path, s.materialsUnit.state.documentKind, source)
	view := owner.bind(identity, filepath.Base(path), source)
	language := workspace.WorkspaceFileLanguageFromPath(path)
	verticalID, horizontalID := "text", "code-horizontal"
	markdownSource := documentKindForPath(path) == "markdown"
	if markdownSource {
		verticalID, horizontalID = "source-vertical", "source-horizontal"
		language = workspace.FileLanguagePlainText
		view.Buffer.SetLanguage(nil)
		state := s.ensureMarkdownEditor()
		s.bindMaterialsReadingContextMenu(state)
		view.ContextMenu = func(menu *ui.Menu) { state.contextMenu(c, menu) }
	} else {
		view.Buffer.SetLanguage(workspaceFilePreviewLanguage(path, language))
	}
	view.NoFolding = language != workspace.FileLanguageJSON || !find.jsonValid
	view.TabSize = 4
	view.SoftWrap = !markdownSource && documentKindForPath(path) != "unsupported" &&
		(language == workspace.FileLanguagePlainText || language == workspace.FileLanguageJSON)
	view.Font = codeeditor.Font{Family: "monospace", Size: textEditorFontSize}
	if markdownSource {
		view.Font.Size *= s.markdownZoom()
	}
	view.LineHeight = textEditorLineHeight
	view.Theme = &codeeditor.Theme{Background: p.surface, Text: p.text, LineNumber: p.muted}
	view.ClipboardWrite = func(text string) bool {
		defer s.refreshDesktop()
		return s.copyTextToClipboard(c, text, "")
	}

	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		if !find.jsonValid && source != "" {
			label("JSON 解析失败，显示原文。", 12, p.amber).Style(style.NoShrink(true))
		}
	case ".csv":
		if find.csvErr != "" {
			label("CSV 解析失败，显示原文。", 12, p.amber).Style(style.NoShrink(true))
		}
	}
	renderNativeCodePreviewView(p, view, "materials-text-code", view.Theme).Style(style.Grow(1))
	find.nativePreview = owner
	ui.OnCleanup(func() {
		if find.nativePreview == owner && owner.view == view {
			find.nativePreview = nil
		}
	})
	s.bindMaterialTextReadingPosition(view, verticalID, horizontalID)
	if markdownSource {
		ui.Watch(func() float32 {
			_ = changes.Get()
			return textEditorFontSize * s.markdownZoom()
		}, func(size, _ float32) {
			if view.Font.Size != size {
				view.Font.Size = size
				view.Refresh()
			}
		})
	}
	ui.Watch(changes.Get, func(_, _ uint64) {
		if find.nativePreview != owner || owner.view != view {
			return
		}
		s.revealMaterialTextTarget(view, source)
	})
}

func (s *app) revealMaterialTextTarget(view *codeeditor.State, source string) {
	if line, column := markdownLinkLocation(s.materialsUnit.state.documentLinkFragment); line > 0 {
		at := markdownLinkLocationOffset(source, line, column)
		view.Select(at, at)
		s.materialsUnit.state.documentLinkFragment = ""
	}
	if hit, ok := s.materialsSearchSourcePreviewHit(); ok && s.materialsUnit.state.materialsPicker.sourcePreviewReveal {
		// Search results use source UTF-16 offsets; the editor caret uses LF
		// byte offsets. Its buffer still retains the original line endings.
		start := materialsTextPreviewOffset(source, hit.Offset)
		view.Select(start, start)
		view.Find(strings.ReplaceAll(hit.Query, "\r\n", "\n"))
		s.materialsUnit.state.materialsPicker.sourcePreviewReveal = false
	}
}

func (s *app) bindMaterialTextReadingPosition(view *codeeditor.State, verticalID, horizontalID string) {
	session := s.readingSession
	vertical, horizontal := s.nativeReadingScroll(verticalID), s.nativeReadingScroll(horizontalID)
	if vertical.nativePosition == nil || horizontal.nativePosition == nil {
		return
	}
	c := ui.Current()
	mounted := true
	ui.OnCleanup(func() { mounted = false })
	ui.Watch(func() ui.Point {
		return ui.Point{X: horizontal.nativePosition.Get(), Y: vertical.nativePosition.Get()}
	}, func(position, _ ui.Point) {
		current := view.ScrollPosition()
		if current.X != position.X || float32(current.Y) != position.Y {
			view.SetScrollPosition(codeeditor.ScrollPosition{X: position.X, Y: float64(position.Y)})
		}
	})
	type observation struct {
		position codeeditor.ScrollPosition
		laidOut  bool
	}
	ui.Watch(func() observation {
		viewport := view.Viewport()
		return observation{viewport.Position, viewport.Width > 0 && viewport.Height > 0}
	}, func(observed, _ observation) {
		if !observed.laidOut {
			return
		}
		c.Post(func() {
			if !mounted || s.readingSession != session || session.closed || view.ScrollPosition() != observed.position {
				return
			}
			x, y := observed.position.X, float32(observed.position.Y)
			if horizontal.nativePosition.Peek() != x || vertical.nativePosition.Peek() != y {
				horizontal.nativePosition.Set(x)
				vertical.nativePosition.Set(y)
				s.observeReadingSession()
			}
		})
	})
}

func materialsTextPreviewOffset(source string, utf16Offset int) int {
	end := utf16OffsetToByte(source, utf16Offset)
	if end > 0 && end < len(source) && source[end-1] == '\r' && source[end] == '\n' {
		end--
	}
	return end - strings.Count(source[:end], "\r\n")
}
