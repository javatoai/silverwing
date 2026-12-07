package desktop

import "github.com/egoist/mygo/ui"

// The materials tree keeps its management menu. These are reading actions only.
func (s *app) bindMaterialsReadingContextMenu(state *markdownEditorState) {
	home, taskID, path := s.snapshot.Home, s.taskUnit.currentTask().id, s.materialsUnit.state.documentPath
	state.contextMenu = func(_ *ui.Context, menu *ui.Menu) {
		current := func() bool {
			return home == s.snapshot.Home && taskID == s.taskUnit.currentTask().id && path == s.materialsUnit.state.documentPath && s.markdownEditorIsCurrent(state)
		}
		if !current() {
			return
		}
		menu.Separator()
		menu.Item("查找正文 · Ctrl+F").OnClick(s.openDocumentFind)
		mode, next := "查看 Markdown 源码", "SOURCE"
		materialsEditor := state.live != nil && s.materialsMarkdownWritable(path)
		if materialsEditor && s.materialsUnit.state.documentEditing && state.live.SourceMode || !materialsEditor && s.readingMode() == "SOURCE" {
			mode, next = "查看 Markdown 预览", "RENDERED"
		}
		if state.componentEditor == nil {
			menu.Item(mode).OnClick(func() {
				if !current() {
					return
				}
				if materialsEditor {
					if next == "SOURCE" {
						s.setMaterialsMarkdownMode("source")
					} else {
						s.setMaterialsMarkdownMode("live")
					}
				} else {
					s.setReadingMode(next)
				}
				s.refreshDesktop()
			})
		}
		menu.Item("重新读取文档").Disabled(s.materialsUnit.state.documentReadPending || s.materialsFileInputBusy()).OnClick(func() {
			if current() {
				s.rereadSelectedMaterial(true)
			}
		})
	}
}
