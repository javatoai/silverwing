package desktop

import (
	"path/filepath"

	"silverwing-go/internal/documents"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

func (s *app) materialsTextEditingVisible() bool {
	state := s.currentMaterialTextEditor()
	return state != nil && state.editing && documents.EditableMaterialText(state.path) && !s.materialsUnit.state.documentReadOnly && !s.materialsSearchSourcePreviewActive()
}

func (s *app) renderMaterialsTextEditor(p palette) {
	type binding struct {
		owner *materialTextEditorState
		view  *codeeditor.State
	}
	changes := s.desktopState().changes
	ui.DynamicOn(func() binding {
		_ = changes.Get()
		state := s.currentMaterialTextEditor()
		if state == nil || !s.materialsTextEditingVisible() {
			return binding{}
		}
		return binding{state, state.view}
	}, func(current binding) {
		if current.view == nil {
			return
		}
		state, view := current.owner, current.view
		c := ui.Current()
		s.materialsUnit.state.materialTextActive = state
		view.Label = filepath.Base(state.path)
		view.ReadOnly = s.materialsFileReadBlocked() || state.discarding
		view.TabSize = 4
		view.SoftWrap = textEditorLanguage(state.path) == nil
		view.ClipboardWrite = func(text string) bool {
			defer s.refreshDesktop()
			return s.copyTextToClipboard(c, text, "")
		}
		view.OnInput = func(event codeeditor.InputEvent) bool {
			if view != state.view || !s.materialTextBindingCurrent(state) || s.materialsFileReadBlocked() || state.discarding {
				return true
			}
			if event.Kind == codeeditor.InputKeyDown && event.Key == ui.KeyS && (event.Mods&ui.Ctrl != 0 || event.Mods&ui.Super != 0) {
				s.flushMaterialTextAutosave()
				s.refreshDesktop()
				return true
			}
			return false
		}
		ui.Column().Key("material-text-editor-"+state.key).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Padding(12)).Children(func() {
			TextEditor(p, view).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
		})
		ui.Watch(func() bool {
			_ = changes.Get()
			return s.materialsFileReadBlocked() || state.discarding
		}, func(readOnly, _ bool) {
			if view.ReadOnly != readOnly {
				view.ReadOnly = readOnly
				view.Refresh()
			}
		})
		ui.Watch(func() uint64 { return view.Viewport().Version }, func(_, _ uint64) {
			if state.view != view || !s.materialTextBindingCurrent(state) || view.Composing() || view.Buffer.Version() == state.version {
				return
			}
			_ = s.captureMaterialTextState(state)
			c.Post(s.refreshDesktop)
		})
		ui.OnCleanup(func() {
			if state.view != view {
				return
			}
			_ = s.captureMaterialTextState(state)
			if s.materialsUnit.state.materialTextActive == state {
				s.materialsUnit.state.materialTextActive = nil
			}
		})
	})
}

func (s *app) toggleMaterialsTextEditing() {
	state := s.currentMaterialTextEditor()
	if state == nil {
		return
	}
	defer s.refreshDesktop()
	if err := s.captureMaterialTextInput(); err != nil {
		s.lastError = err.Error()
		return
	}
	state.editing = !state.editing
	s.materialsUnit.state.documentEditing = state.editing
}

type materialTextHeader struct {
	owner                     *materialTextEditorState
	message, toggle           string
	conflict, retry, restored bool
}

func (s *app) currentMaterialTextHeader() materialTextHeader {
	state := s.currentMaterialTextEditor()
	if state == nil || s.materialsUnit.state.documentReadOnly {
		return materialTextHeader{}
	}
	status := s.materialsUnit.state.markdownAutosave.Status(state.key)
	header := materialTextHeader{owner: state, conflict: status.Conflict, retry: status.Error != "" || status.CacheError != "" || state.restored, restored: state.restored}
	switch {
	case state.inputError != "":
		header.message = state.inputError
	case status.Conflict:
		header.message = "文件有外部修改"
	case status.Error != "":
		header.message = "自动保存失败：" + status.Error
	case status.CacheError != "":
		header.message = "草稿缓存失败：" + status.CacheError
	case state.restored:
		header.message = "有未保存草稿"
	}
	if kind := documents.Kind(state.path); kind == "json" || kind == "table" {
		header.toggle = "编辑源码"
		if state.editing {
			header.toggle = "预览"
		}
	}
	return header
}

// Keep one fixed header slot; successful autosaves are silent.
func (s *app) renderMaterialsTextEditorHeader(p palette) {
	changes := s.desktopState().changes
	ui.DynamicOn(func() materialTextHeader {
		_ = changes.Get()
		return s.currentMaterialTextHeader()
	}, func(header materialTextHeader) {
		state := header.owner
		if state == nil {
			return
		}
		ui.Row().Key("material-text-editor-header").Style(style.Height(32), style.NoShrink(true), style.Padding(0, 12), style.Gap(7), style.Align(style.Center)).Children(func() {
			label(header.message, 11, p.amber).Style(style.Grow(1), style.SingleLine(true)).Tooltip(header.message)
			if header.conflict {
				action("material-text-use-disk", "refresh", "使用磁盘版本", p, false).OnClick(func() {
					defer s.refreshDesktop()
					s.confirmNative("使用磁盘版本？", "确认后将丢弃当前文件的本地草稿。", filepath.Base(state.path), func() { s.discardMaterialTextAndReload(state) })
				})
				action("material-text-overwrite", "save", "覆盖磁盘版本", p, true).OnClick(func() {
					defer s.refreshDesktop()
					s.confirmNative("覆盖磁盘版本？", "确认后将用当前本地内容替换磁盘上的外部修改。", filepath.Base(state.path), func() { s.retryMaterialTextAutosave(state, true) })
				})
			} else if header.retry {
				action("material-text-retry", "refresh", "重试保存", p, false).OnClick(func() { s.retryMaterialTextAutosave(state, false) })
				if header.restored {
					action("material-text-discard", "close", "丢弃草稿", p, false).OnClick(func() {
						defer s.refreshDesktop()
						s.confirmNative("丢弃草稿？", "确认后将使用磁盘上的当前版本。", filepath.Base(state.path), func() { s.discardMaterialTextAndReload(state) })
					})
				}
			}
			if header.toggle != "" {
				action("material-text-toggle-source", "edit", header.toggle, p, false).OnClick(s.toggleMaterialsTextEditing)
			}
		})
	})
}
