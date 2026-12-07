package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Reserve space for the title, count and the sort, menu, and pane controls.
const materialsTreeInlineActionsMinWidth = float32(320)

func (s *app) materialsTreeHeaderActions(p palette, canWrite func() bool) {
	ui.Row().Style(style.Gap(0), style.NoShrink(true), style.Align(style.Center)).Children(func() {
		ui.Row().Disabled(func() bool { return !canWrite() || s.materialsFileInputBusy() }).Children(func() {
			fileTreeIconButton(p, "materials-header-new-file", "file-plus", "新建文档").OnClick(s.completeMaterialsAction(func() {
				s.openMaterialsNewEntry("document.create", "新建文档")
			}))
			fileTreeIconButton(p, "materials-header-new-folder", "folder-plus", "新建文件夹").OnClick(s.completeMaterialsAction(func() {
				s.openMaterialsNewEntry("document.mkdir", "新建文件夹")
			}))
		})
		fileTreeIconButton(p, "materials-header-refresh", "refresh", "刷新资料").OnClick(s.completeMaterialsAction(func() {
			s.reloadMaterialsDocuments()
		}))
		fileTreeIconButton(p, "materials-header-collapse", "collapse-folders", "收起全部文件夹").OnClick(s.completeMaterialsAction(func() {
			s.collapseMaterialsTreeDirectories()
		}))
	})
}

func (s *app) openMaterialsNewEntry(kind, title string) {
	directory, _ := s.materialsCurrentDirectory(s.ensureMaterialsFileManagementState())
	s.openMaterialsFileNameForm(kind, title, directory)
}

func (s *app) collapseMaterialsTreeDirectories() {
	for directory := range s.readingExpandedDirectories() {
		s.setReadingDirectoryExpanded(directory, false)
	}
}
