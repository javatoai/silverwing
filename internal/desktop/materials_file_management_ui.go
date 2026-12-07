package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
)

type materialsFileManagementState struct {
	taskID string
	root   string

	materialsSelection
	focused     bool
	tree        FileTreeState
	previewPath string

	pickerBusy       bool
	pickerGeneration uint64
	pathCopyRequest  *materialsPathCopyRequest

	contextOpen bool
	contextPath string

	conflict              *documents.FileOperationConflict
	conflictAlternateName string
	conflictPending       []documents.FileOperationRequest
	flowCompleted         []documents.FileOperationResult
	flowFailures          []documents.FileOperationFailure
	flowTaskID            string
	flowRoot              string
	flowOrigin            string
	flowActionKind        string
	flowPath              string
	flowActive            bool

	trashPreviewOpen    bool
	trashPreviewPending bool
	trashPaths          []string

	pendingSelectPath    string
	pendingEditPath      string
	pendingSelectDir     string
	windowRefreshPending bool
	liveRefresh          *materialsLiveRefreshState

	resultOpen bool
	resultText string
	resultRows []string
	lastError  string
}

func (s *app) ensureMaterialsFileManagementState() *materialsFileManagementState {
	if s.materialsUnit.state.materialsFileManagement == nil {
		s.materialsUnit.state.materialsFileManagement = &materialsFileManagementState{}
	}
	state := s.materialsUnit.state.materialsFileManagement
	task := s.taskUnit.currentTask()
	root := filepath.Clean(strings.TrimSpace(task.materialsPath))
	if task.id != state.taskID || normalizedReadingRoot(root) != normalizedReadingRoot(state.root) {
		if state.liveRefresh != nil {
			s.materialsUnit.retireMaterialsLiveRefresh(state.liveRefresh)
		}
		if state.pathCopyRequest != nil {
			state.pathCopyRequest.cancel()
		}
		pickerGeneration := state.pickerGeneration + 1
		*state = materialsFileManagementState{
			taskID:             task.id,
			root:               root,
			materialsSelection: materialsSelection{selected: make(map[string]materialsFileSelectionEntry)},
			pickerGeneration:   pickerGeneration,
		}
	}
	state.materialsSelection.ensure()
	return state
}

func (s *app) materialsDocumentProjection() materialsDocumentProjection {
	current := s.taskUnit.currentTask()
	key := materialsDocumentProjectionKey{generation: s.materialsUnit.state.documentsGeneration, taskID: current.id, taskPath: current.path, createdAt: current.createdAt, root: current.materialsPath}
	return s.materialsUnit.state.documentsProjection.project(key, s.materialsUnit.state.documents)
}

func (s *app) resetMaterialsFileSelection(state *materialsFileManagementState) {
	if state != nil {
		state.materialsSelection.reset()
	}
}

func (s *app) materialsEntryForDocument(document application.Document) (materialsFileSelectionEntry, bool) {
	return s.materialsDocumentProjection().entry(document)
}

func (s *app) visibleMaterialsEntries() []materialsFileSelectionEntry {
	return s.materialsDocumentProjection().visibleEntries(s.readingMaterialsSortOrder(), s.readingExpandedDirectories())
}

func (s *app) selectMaterialsEntry(state *materialsFileManagementState, document application.Document, modifiers ui.Modifiers, contextSelect bool) {
	entry, ok := s.materialsEntryForDocument(document)
	if state == nil || !ok {
		return
	}
	state.materialsSelection.ensure()
	if contextSelect {
		state.contextPath = entry.Path
		return
	}
	state.materialsSelection.apply(entry, s.visibleMaterialsEntries(), modifiers&(ui.Ctrl|ui.Super) != 0, modifiers&ui.Shift != 0)
	state.focused = true
}

func (s *app) materialsFileSelection(state *materialsFileManagementState) []materialsFileSelectionEntry {
	if state == nil {
		return nil
	}
	return state.materialsSelection.operationEntries()
}

func (s *app) materialsCurrentDirectory(state *materialsFileManagementState) (absolute, relative string) {
	task := s.taskUnit.currentTask()
	if state == nil || task.id == "" || task.id != state.taskID || task.materialsPath == "" {
		return "", ""
	}
	return state.materialsSelection.currentDirectory(s.materialsDocumentProjection(), s.materialsDefaultDirectory())
}

func (s *app) revealMaterialsPath(path string) {
	if path == "" || s.taskUnit.currentTask().materialsPath == "" {
		return
	}
	relative := s.materialsRelativePath(filepath.Clean(path))
	if relative == "" {
		return
	}
	parent := filepath.ToSlash(filepath.Dir(filepath.FromSlash(relative)))
	for parent != "" && parent != "." {
		s.setReadingDirectoryExpanded(parent, true)
		parent = filepath.ToSlash(filepath.Dir(filepath.FromSlash(parent)))
	}
}

func (s *app) selectMaterialsPath(path string) {
	state := s.ensureMaterialsFileManagementState()
	path = filepath.Clean(path)
	entry, ok := s.materialsDocumentProjection().find(path)
	if !ok {
		return
	}
	state.materialsSelection.selectOnly(entry)
	state.focused = true
	s.revealMaterialsPath(path)
	if entry.Directory {
		s.setReadingDirectoryExpanded(entry.Relative, true)
		return
	}
	s.selectDocument(path)
}

func (s *app) findMaterialsEntry(path string, items []application.Document) (materialsFileSelectionEntry, bool) {
	return (materialsDocumentProjection{root: s.taskUnit.currentTask().materialsPath, documents: items}).find(path)
}

type materialsTextClipboard struct{ clipboard ui.Clipboard }

func (c materialsTextClipboard) WriteClipboard(text string) { c.clipboard.SetText(text) }

func (s *app) materialsEntryContextMenuWithClipboard(clipboard textClipboard, menu *ui.Menu, state *materialsFileManagementState, entry materialsFileSelectionEntry) {
	if entry.Path == "" || state == nil {
		return
	}
	taskID, root := state.taskID, state.root
	run := func(fn func()) func() {
		return s.completeMaterialsAction(func() {
			task := s.taskUnit.currentTask()
			if task.id == taskID && normalizedReadingRoot(task.materialsPath) == normalizedReadingRoot(root) {
				fn()
			}
		})
	}
	busy := s.materialsFileInputBusy() || s.backend == nil
	writable := s.materialsWritable(entry.Path, false)
	parent := entry.Path
	if !entry.Directory {
		parent = filepath.Dir(parent)
	}
	directoryWritable := s.materialsWritable(parent, true)
	systemBusy := s.materialsSystemOpenBusy(state)
	folder := entry.Directory
	if folder {
		labelText := "展开文件夹"
		if s.readingExpandedDirectories()[entry.Relative] {
			labelText = "收起文件夹"
		}
		menu.Item(labelText).Icon(menuIcon("folder")).Disabled(busy).OnClick(run(func() {
			s.setReadingDirectoryExpanded(entry.Relative, !s.readingExpandedDirectories()[entry.Relative])
		}))
	} else {
		menu.Item("打开文档").Icon(menuIcon("file")).Disabled(busy).OnClick(run(func() { s.selectMaterialsPath(entry.Path) }))
	}
	menu.Separator()
	menu.Item("新建文档").Icon(menuIcon("file")).Disabled(busy || !directoryWritable).OnClick(run(func() {
		s.openMaterialsFileNameForm("document.create", "新建文档", parent)
	}))
	menu.Item("新建文件夹").Icon(menuIcon("folder")).Disabled(busy || !directoryWritable).OnClick(run(func() {
		s.openMaterialsFileNameForm("document.mkdir", "新建文件夹", parent)
	}))
	menu.Separator()
	menu.Item("导入文件到此处…").Icon(menuIcon("plus")).Disabled(busy || !directoryWritable).OnClick(run(func() {
		s.selectMaterialsDirectory(entry)
		s.startMaterialsImportPicker()
	}))
	menu.Item("粘贴到此处").Icon(menuIcon("copy")).Disabled(busy || !directoryWritable).OnClick(run(func() {
		s.selectMaterialsDirectory(entry)
		s.pasteMaterialsIntoCurrentDirectory()
	}))
	menu.Item("重命名…").Icon(menuIcon("edit")).Disabled(busy || !writable).OnClick(run(func() {
		s.openMaterialsRenameForm(entry.Path)
	}))
	menu.Item("复制到剪贴板").Icon(menuIcon("copy")).Disabled(busy).OnClick(run(func() {
		s.withMaterialsContextSelection(state, entry, s.copyMaterialsSelectionToClipboard)
	}))
	menu.Item("复制路径").Icon(menuIcon("copy")).Disabled(busy || state.pathCopyRequest != nil).OnClick(run(func() {
		s.withMaterialsContextSelection(state, entry, func() { s.copyMaterialsSelectionPaths(clipboard) })
	}))
	if !folder {
		menu.Item("复制为新文档…").Icon(menuIcon("copy")).Disabled(busy || !directoryWritable).OnClick(run(func() { s.openMaterialsCopyForm(entry.Path) }))
		if materialsOpenWithAvailable() {
			menu.Item("选择应用打开").Icon(menuIcon("launch")).Disabled(systemBusy).OnClick(run(func() {
				s.act("system.open-with", taskID, "", "", entry.Path, "", nil)
			}))
		}
	}
	openBusy := systemBusy
	if folder {
		openBusy = s.materialsSystemRevealBusy(state)
	}
	menu.Item("在系统中打开").Icon(menuIcon("launch")).Disabled(openBusy).OnClick(run(func() {
		s.act("document.open", taskID, "", "", entry.Path, "", map[string]any{"desktopSystemOpenDirectory": folder})
	}))
	menu.Item("显示位置").Icon(menuIcon("folder")).Disabled(s.materialsSystemRevealBusy(state)).OnClick(run(func() {
		s.act("document.reveal", taskID, "", "", entry.Path, "", nil)
	}))
	menu.Separator()
	contextSelection := s.materialsContextSelection(state, entry)
	selectionCount := len(contextSelection)
	menu.Item(fmt.Sprintf("复制已选项目 (%d)", selectionCount)).Icon(menuIcon("copy")).Disabled(busy || selectionCount == 0).OnClick(run(func() {
		s.withMaterialsContextSelection(state, entry, s.copyMaterialsSelectionToClipboard)
	}))
	allWritable := true
	for _, selected := range contextSelection {
		allWritable = allWritable && s.materialsWritable(selected.Path, false)
	}
	menu.Item("移入回收站…").Icon(menuIcon("delete")).Disabled(busy || selectionCount == 0 || !allWritable).Danger().OnClick(run(func() {
		s.withMaterialsContextSelection(state, entry, s.requestMaterialsTrashPreview)
	}))
}

func (s *app) selectMaterialsDirectory(entry materialsFileSelectionEntry) {
	if entry.Directory {
		s.selectMaterialsPath(entry.Path)
		return
	}
	s.selectMaterialsPath(filepath.Dir(entry.Path))
}

func (s *app) openMaterialsFileNameForm(kind, title, directory string) {
	state := s.ensureMaterialsFileManagementState()
	if filepath.Clean(directory) == filepath.Clean(state.root) {
		directory = s.materialsDefaultDirectory()
	}
	if !s.requireMaterialsWritable(directory, true) {
		return
	}
	if s.materialsFileInputBusy() || s.backend == nil || state.root == "" {
		if s.backend == nil {
			s.lastError = "应用后端不可用。"
		}
		return
	}
	fields := []formField{{key: "name", label: "文件名", placeholder: "例如：说明.txt 或 Dockerfile"}}
	if kind == "document.mkdir" {
		fields[0] = formField{key: "name", label: "文件夹名", value: "新建文件夹"}
	}
	if kind == "document.create" {
		fields = append(fields, formField{key: "text", label: "初始内容", multiline: true, format: formFieldFileBody})
	}
	s.openForm(kind, title, state.taskID, "", "", directory, fields...)
}

func (s *app) openMaterialsRenameForm(path string) {
	if !s.requireMaterialsWritable(path, false) {
		return
	}
	if path == "" || s.materialsFileInputBusy() || s.backend == nil {
		return
	}
	state := s.ensureMaterialsFileManagementState()
	s.openForm("document.rename", "重命名", state.taskID, "", "", path,
		formField{key: "name", label: "新文件名", value: filepath.Base(path)})
}

func (s *app) openMaterialsCopyForm(path string) {
	if path == "" || s.materialsFileInputBusy() || s.backend == nil {
		return
	}
	state := s.ensureMaterialsFileManagementState()
	s.openForm("document.copy", "复制文档", state.taskID, "", "", path,
		formField{key: "name", label: "副本文件名"})
}

func (s *app) startMaterialsImportPicker() {
	state := s.ensureMaterialsFileManagementState()
	if state.pickerBusy || state.root == "" || s.win == nil || s.materialsFileInputBusy() || s.backend == nil {
		return
	}
	directory, relative := s.materialsCurrentDirectory(state)
	if !s.requireMaterialsWritable(directory, true) {
		return
	}
	state.pickerBusy = true
	state.pickerGeneration++
	generation := state.pickerGeneration
	taskID, root, win := state.taskID, state.root, s.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win, Title: "导入到任务资料", DefaultPath: directory,
			Message: "选择要复制到任务资料中的文件。", Multiple: true,
		})
		if win.IsDestroyed() {
			return
		}
		s.postDesktop(win, func() {
			current := s.materialsUnit.state.materialsFileManagement
			if current != state || state.pickerGeneration != generation || s.taskUnit.currentTask().id != taskID || normalizedReadingRoot(s.taskUnit.currentTask().materialsPath) != normalizedReadingRoot(root) {
				return
			}
			state.pickerBusy = false
			if err != nil {
				state.lastError = err.Error()
				s.lastError = err.Error()
				return
			}
			if len(paths) > 0 {
				s.startMaterialsImport(paths, "document.import", relative)
			}
		})
	}()
}

func (s *app) startMaterialsImport(paths []string, kind, relativeDirectory string) {
	state := s.ensureMaterialsFileManagementState()
	if relativeDirectory == "" {
		relativeDirectory = s.materialsRelativePath(s.materialsDefaultDirectory())
	}
	if !s.requireMaterialsWritable(filepath.Join(state.root, filepath.FromSlash(relativeDirectory)), true) {
		return
	}
	if s.materialsFileInputBusy() || s.backend == nil || state.root == "" || len(paths) == 0 {
		if s.backend == nil {
			s.lastError = "应用后端不可用。"
		}
		return
	}
	paths = distinctMaterialsSourcePaths(paths)
	if len(paths) == 0 {
		return
	}
	state.beginFlow(kind)
	state.focused = true
	s.act(kind, state.taskID, "", "", "", "", map[string]any{
		"directory": filepath.ToSlash(relativeDirectory),
		"paths":     paths,
	})
}

func distinctMaterialsSourcePaths(paths []string) []string {
	seen := make(map[string]bool, len(paths))
	result := make([]string, 0, len(paths))
	for _, raw := range paths {
		path := filepath.Clean(strings.TrimSpace(raw))
		if path == "" || path == "." || !filepath.IsAbs(path) {
			continue
		}
		key := normalizedReadingPath(path)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, path)
	}
	return result
}

func (state *materialsFileManagementState) beginFlow(kind string) {
	state.flowActive = true
	state.flowOrigin = kind
	state.flowActionKind = kind
	state.flowTaskID = state.taskID
	state.flowRoot = state.root
	state.flowPath = ""
	state.flowCompleted = nil
	state.flowFailures = nil
	state.conflict = nil
	state.conflictAlternateName = ""
	state.conflictPending = nil
	state.lastError = ""
	state.resultRows = nil
}

func (s *app) copyMaterialsSelectionToClipboard() {
	state := s.ensureMaterialsFileManagementState()
	entries := s.materialsFileSelection(state)
	if len(entries) == 0 {
		return
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		paths = append(paths, entry.Path)
	}
	if s.materialsFileInputBusy() || s.backend == nil {
		if s.backend == nil {
			s.lastError = "应用后端不可用。"
		}
		return
	}
	state.beginFlow("document.copy-files")
	s.act("document.copy-files", state.taskID, "", "", "", "", map[string]any{"paths": paths})
}

func (s *app) pasteMaterialsIntoCurrentDirectory() {
	state := s.ensureMaterialsFileManagementState()
	directory, relative := s.materialsCurrentDirectory(state)
	if !s.requireMaterialsWritable(directory, true) {
		return
	}
	if s.materialsFileInputBusy() || s.backend == nil {
		if s.backend == nil {
			s.lastError = "应用后端不可用。"
		}
		return
	}
	state.beginFlow("document.paste")
	s.act("document.paste", state.taskID, "", "", "", "", map[string]any{"directory": filepath.ToSlash(relative)})
}

func (s *app) requestMaterialsTrashPreview() {
	state := s.ensureMaterialsFileManagementState()
	entries := s.materialsFileSelection(state)
	if len(entries) == 0 || s.materialsFileInputBusy() || s.backend == nil {
		if s.backend == nil {
			s.lastError = "应用后端不可用。"
		}
		return
	}
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !s.requireMaterialsWritable(entry.Path, false) {
			return
		}
		paths = append(paths, entry.Path)
	}
	state.beginFlow("document.trash-preview")
	state.trashPreviewOpen = false
	state.trashPaths = nil
	state.trashPreviewPending = true
	s.act("document.trash-preview", state.taskID, "", "", "", "", map[string]any{"paths": paths})
}

func (s *app) confirmMaterialsTrash() {
	state := s.ensureMaterialsFileManagementState()
	if state.trashPreviewPending || len(state.trashPaths) == 0 || s.materialsFileInputBusy() || s.backend == nil {
		return
	}
	paths := append([]string(nil), state.trashPaths...)
	state.trashPreviewOpen = false
	state.beginFlow("document.trash")
	s.act("document.trash", state.taskID, "", "", "", "", map[string]any{"paths": paths, "confirmed": true})
}

func (s *app) cancelMaterialsTrashPreview() {
	state := s.ensureMaterialsFileManagementState()
	if state.trashPreviewPending {
		return
	}
	state.trashPreviewOpen = false
	state.trashPaths = nil
}

func (s *app) requestMaterialsConflictResolution(choice documents.FileConflictChoice, alternateName string) {
	state := s.ensureMaterialsFileManagementState()
	if state.conflict == nil || s.materialsFileInputBusy() || s.backend == nil {
		return
	}
	conflict := *state.conflict
	if conflict.Request.Kind == documents.FileOperationRename {
		if choice == documents.FileConflictCancel {
			state.conflict = nil
			state.conflictAlternateName = ""
			state.conflictPending = nil
			state.finishFlow(s, application.ActionResult{Message: "重命名已取消"}, nil)
			return
		}
		if choice == documents.FileConflictSaveAs {
			oldPath := filepath.Join(state.root, filepath.FromSlash(filepath.ToSlash(conflict.Request.RelativePath)))
			state.conflict = nil
			state.conflictAlternateName = ""
			state.conflictPending = nil
			state.flowActive = false
			state.flowActionKind = ""
			s.openForm("document.rename", "重命名", state.taskID, "", "", oldPath,
				formField{key: "name", label: "新文件名", value: alternateName})
			return
		}
		state.lastError = "重命名不能替换已有文件，请另存或取消。"
		s.lastError = state.lastError
		return
	}
	if choice == documents.FileConflictReplace && (!conflict.CanReplace || conflict.Request.Kind == documents.FileOperationRename) {
		state.lastError = "此文件冲突不能替换，请另存或取消。"
		s.lastError = state.lastError
		return
	}
	if choice == documents.FileConflictSaveAs {
		if err := validateMaterialsFileName(alternateName); err != nil {
			state.lastError = err.Error()
			s.lastError = state.lastError
			return
		}
	}
	state.conflictAlternateName = ""
	state.flowActive = true
	state.flowActionKind = "document.conflict-resolve"
	state.flowTaskID = state.taskID
	state.flowRoot = state.root
	state.lastError = ""
	s.lastError = ""
	s.act("document.conflict-resolve", state.taskID, "", "", "", "", map[string]any{
		"conflict":      conflict,
		"choice":        string(choice),
		"alternateName": alternateName,
		"pending":       append([]documents.FileOperationRequest(nil), state.conflictPending...),
	})
}

func (state *materialsFileManagementState) finishFlow(s *app, result application.ActionResult, resultErr error) {
	if state == nil {
		return
	}
	state.flowActive = false
	state.flowActionKind = ""
	state.conflict = nil
	state.conflictAlternateName = ""
	state.conflictPending = nil
	if resultErr != nil {
		state.lastError = resultErr.Error()
		s.lastError = resultErr.Error()
		return
	}
	state.lastError = ""
	state.resultText = strings.TrimSpace(result.Message)
	if state.resultText == "" {
		state.resultText = materialsFileSourceResultSummary(state.flowCompleted, state.flowFailures)
	}
	if state.resultText != "" {
		s.lastMessage = state.resultText
	}
	state.resultRows = state.resultRows[:0]
	for _, failure := range state.flowFailures {
		path := failure.Request.Name
		if failure.Request.RelativePath != "" {
			path = failure.Request.RelativePath
		}
		state.resultRows = append(state.resultRows, path+"："+failure.Message)
	}
	if len(state.flowFailures) > 0 {
		state.resultOpen = true
	}
	if len(state.flowCompleted) > 0 {
		last := state.flowCompleted[len(state.flowCompleted)-1]
		if last.RelativePath != "" && !last.IsDirectory {
			state.pendingSelectPath = filepath.Join(state.root, filepath.FromSlash(last.RelativePath))
		} else if last.RelativePath != "" && last.IsDirectory {
			state.pendingSelectDir = filepath.ToSlash(last.RelativePath)
		}
	}
	if state.flowOrigin == "document.trash" {
		paths := make([]string, 0, len(state.flowCompleted))
		for _, removed := range state.flowCompleted {
			if removed.RelativePath != "" {
				paths = append(paths, filepath.Join(state.root, filepath.FromSlash(removed.RelativePath)))
			}
		}
		s.removeMaterialTextEditors(paths)
		state.trashPaths = nil
		state.trashPreviewOpen = false
		state.pendingSelectPath = ""
		state.pendingSelectDir = ""
	}
	if state.flowOrigin == "document.copy-files" {
		state.pendingSelectPath, state.pendingSelectDir = "", ""
	}
	if state.flowOrigin == "document.trash-preview" {
		state.flowActive = false
		return
	}
	if (state.flowOrigin != "document.copy-files" && len(state.flowCompleted) > 0) || state.flowOrigin == "document.trash" {
		s.reloadMaterialsDocuments()
	}
}

func (s *app) reloadMaterialsDocuments() {
	if s.materialsFileReadBlocked() || s.backend == nil || s.taskUnit.currentTask().id == "" {
		return
	}
	s.materialsUnit.state.documentsLoaded = false
	s.materialsUnit.state.documentsRequested = false
	s.loadDocuments()
}

func (s *app) applyPendingMaterialsFileSelection() {
	state := s.materialsUnit.state.materialsFileManagement
	if state == nil || s.taskUnit.currentTask().id != state.taskID || normalizedReadingRoot(s.taskUnit.currentTask().materialsPath) != normalizedReadingRoot(state.root) {
		return
	}
	if state.pendingSelectDir != "" {
		relative := state.pendingSelectDir
		state.pendingSelectDir = ""
		s.setReadingDirectoryExpanded(relative, true)
		absolute := filepath.Join(state.root, filepath.FromSlash(relative))
		if entry, ok := s.materialsEntryForDocument(application.Document{Path: absolute, Name: filepath.Base(absolute), Kind: "directory"}); ok {
			state.materialsSelection.selectOnly(entry)
		}
	}
	if state.pendingSelectPath != "" {
		path := state.pendingSelectPath
		state.pendingSelectPath = ""
		s.selectMaterialsPath(path)
	}
}

func (s *app) reconcileMaterialsDocuments(entries []application.Document) {
	state := s.materialsUnit.state.materialsFileManagement
	current := s.taskUnit.currentTask()
	stateBelongsToTask := state != nil && state.taskID == current.id && normalizedReadingRoot(state.root) == normalizedReadingRoot(current.materialsPath)
	projection := s.materialsDocumentProjection()
	var available map[string]materialsFileSelectionEntry
	if stateBelongsToTask {
		available = state.materialsSelection.reconcile(projection)
		if _, exists := available[normalizedReadingPath(state.previewPath)]; !exists {
			state.previewPath = ""
		}
	} else {
		available, _ = projection.entryIndex("")
	}
	oldPath := s.materialsUnit.state.documentPath
	oldTabs := append([]string(nil), s.materialsUnit.state.documentTabs...)
	filteredTabs := make([]string, 0, len(oldTabs))
	for _, path := range oldTabs {
		if _, ok := available[normalizedReadingPath(path)]; ok {
			filteredTabs = append(filteredTabs, path)
		}
	}
	if stateBelongsToTask && state.pendingEditPath != "" {
		if _, ok := available[normalizedReadingPath(state.pendingEditPath)]; !ok {
			state.pendingEditPath = ""
		}
	}
	if oldPath == "" {
		s.materialsUnit.state.documentTabs = filteredTabs
		return
	}
	if _, ok := available[normalizedReadingPath(oldPath)]; ok {
		s.materialsUnit.state.documentTabs = filteredTabs
		return
	}
	s.materialsUnit.closeNativeMedia()
	s.closeMarkdownEditor()
	s.materialsUnit.state.documentPath, s.materialsUnit.state.documentContent, s.materialsUnit.state.documentHash = "", "", ""
	s.materialsUnit.state.documentKind, s.materialsUnit.state.documentReadOnly = "", false
	s.materialsUnit.state.documentDirty, s.materialsUnit.state.documentEditing, s.materialsUnit.state.documentReadPending = false, false, false
	delete(s.materialsUnit.state.documentDrafts, oldPath)
	delete(s.materialsUnit.state.documentDirtyMap, oldPath)
	s.materialsUnit.state.documentTabs = filteredTabs
	if stateBelongsToTask && normalizedReadingPath(state.pendingEditPath) == normalizedReadingPath(oldPath) {
		state.pendingEditPath = ""
	}

	removedTabIndex := -1
	for index, path := range oldTabs {
		if normalizedReadingPath(path) == normalizedReadingPath(oldPath) {
			removedTabIndex = index
			break
		}
	}
	selected := ""
	if removedTabIndex >= 0 {
		for index := removedTabIndex + 1; index < len(oldTabs); index++ {
			if entry, ok := available[normalizedReadingPath(oldTabs[index])]; ok {
				selected = entry.Path
				break
			}
		}
		for index := removedTabIndex - 1; selected == "" && index >= 0; index-- {
			if entry, ok := available[normalizedReadingPath(oldTabs[index])]; ok {
				selected = entry.Path
			}
		}
	} else if len(filteredTabs) > 0 {
		if entry, ok := available[normalizedReadingPath(filteredTabs[0])]; ok {
			selected = entry.Path
		}
	}
	if selected == "" {
		selected = firstDocument(entries)
	}
	if entry, ok := available[normalizedReadingPath(selected)]; ok {
		s.selectDocument(entry.Path)
	}
}

func (s *app) applyMaterialsFileReadResult(action application.Action) {
	state := s.materialsUnit.state.materialsFileManagement
	if state == nil || action.TaskID != state.taskID || action.Path != state.pendingEditPath {
		return
	}
	state.pendingEditPath = ""
}

func (s *app) applyMaterialsFileActionFailure(action application.Action, err error) bool {
	if !isMaterialsFileManagementAction(action.Kind) {
		return false
	}
	state := s.materialsUnit.state.materialsFileManagement
	if state == nil || action.TaskID != state.taskID || action.TaskID != s.taskUnit.currentTask().id {
		return true
	}
	state.flowActionKind = ""
	state.flowActive = action.Kind == "document.conflict-resolve" && state.conflict != nil
	state.trashPreviewPending = false
	if action.Kind == "document.trash-preview" {
		state.trashPreviewOpen = false
		state.trashPaths = nil
	}
	state.lastError = err.Error()
	s.lastError = err.Error()
	return true
}

func isMaterialsFileManagementAction(kind string) bool {
	switch kind {
	case "document.create", "document.mkdir", "document.copy", "document.copy-files", "document.import", "document.drop", "document.paste", "document.conflict-resolve", "document.trash-preview", "document.trash":
		return true
	default:
		return false
	}
}

func (s *app) applyMaterialsFileActionResult(action application.Action, result application.ActionResult) bool {
	if action.Kind == "document.rename" {
		operation, err := decodeSingleMaterialsData[documents.FileOperationResult](result.Data)
		state := s.materialsUnit.state.materialsFileManagement
		stateMatchesCurrent := state != nil && action.TaskID == s.taskUnit.currentTask().id && action.TaskID == state.taskID &&
			normalizedReadingRoot(s.taskUnit.currentTask().materialsPath) == normalizedReadingRoot(state.root)
		if err != nil {
			if stateMatchesCurrent {
				state.lastError = "重命名结果无法读取：" + err.Error()
				s.lastError = state.lastError
			}
			return true
		}
		if operation.Status == documents.FileOperationConflicted && operation.Conflict != nil {
			if stateMatchesCurrent {
				state.flowActionKind = ""
				state.lastError = ""
				state.beginFlow("document.rename")
				state.flowPath = action.Path
				state.conflict = operation.Conflict
				state.conflictAlternateName = operation.Conflict.SuggestedName
				state.conflictPending = nil
			}
			return true
		}
		if operation.Status == documents.FileOperationCompleted {
			// The original bridge remaps per-task reading state even when the user
			// has since selected another task. Only its visible editor updates are
			// guarded by current-task identity.
			s.applyMaterialsRenameResult(action, result)
			if stateMatchesCurrent {
				state.flowActionKind = ""
				state.lastError = ""
			}
		}
		return true
	}
	if !isMaterialsFileManagementAction(action.Kind) {
		return false
	}
	state := s.materialsUnit.state.materialsFileManagement
	if state == nil || action.TaskID != s.taskUnit.currentTask().id || action.TaskID != state.taskID || normalizedReadingRoot(s.taskUnit.currentTask().materialsPath) != normalizedReadingRoot(state.root) {
		return true
	}
	state.flowActionKind = ""
	state.lastError = ""
	switch action.Kind {
	case "document.copy-files":
		state.finishFlow(s, result, nil)
		return true
	case "document.trash-preview":
		state.trashPreviewPending = false
		preview, err := decodeSingleMaterialsData[struct {
			Paths                []string `json:"paths"`
			RequiresConfirmation bool     `json:"requiresConfirmation"`
		}](result.Data)
		if err != nil {
			state.flowActive = false
			state.lastError = "删除预览结果无法读取：" + err.Error()
			s.lastError = state.lastError
			return true
		}
		if !preview.RequiresConfirmation || len(preview.Paths) == 0 {
			state.flowActive = false
			state.lastError = "后端没有返回可确认的删除路径，请刷新资料后重试。"
			s.lastError = state.lastError
			return true
		}
		state.trashPaths = append([]string(nil), preview.Paths...)
		state.trashPreviewOpen = true
		state.flowActive = false
		return true
	case "document.trash":
		outcomes, err := decodeData[documents.TrashItemResult](result.Data)
		if err != nil {
			state.lastError = "回收站结果无法读取：" + err.Error()
			s.lastError = state.lastError
			return true
		}
		state.flowOrigin = "document.trash"
		state.flowCompleted = nil
		state.flowFailures = nil
		for _, outcome := range outcomes {
			relative := s.materialsRelativePath(outcome.Path)
			if outcome.Error != "" || outcome.Cancelled {
				message := outcome.Error
				if outcome.Cancelled {
					message = "系统回收操作已取消"
				}
				state.flowFailures = append(state.flowFailures, documents.FileOperationFailure{
					Request: documents.FileOperationRequest{RelativePath: relative}, Message: message,
				})
				continue
			}
			state.flowCompleted = append(state.flowCompleted, documents.FileOperationResult{Status: documents.FileOperationCompleted, RelativePath: relative})
		}
		state.finishFlow(s, result, nil)
		return true
	}
	if action.Kind == "document.create" || action.Kind == "document.mkdir" || action.Kind == "document.copy" {
		operation, err := decodeSingleMaterialsData[documents.FileOperationResult](result.Data)
		if err != nil {
			state.lastError = "文件操作结果无法读取：" + err.Error()
			s.lastError = state.lastError
			return true
		}
		state.beginFlow(action.Kind)
		state.flowTaskID, state.flowRoot = action.TaskID, state.root
		s.acceptMaterialsFileOperation(result, operation, nil)
		return true
	}
	if action.Kind == "document.trash-preview" || action.Kind == "document.trash" {
		return true
	}
	batch, operation, single, err := decodeMaterialsFileOperationResult(result.Data)
	if err != nil {
		state.lastError = "文件操作结果无法读取：" + err.Error()
		s.lastError = state.lastError
		return true
	}
	if !state.flowActive || state.flowTaskID != action.TaskID || normalizedReadingRoot(state.flowRoot) != normalizedReadingRoot(state.root) {
		state.beginFlow(action.Kind)
	}
	state.flowActionKind = action.Kind
	if single {
		s.acceptMaterialsFileOperation(result, operation, nil)
	} else {
		s.acceptMaterialsFileOperation(result, documents.FileOperationResult{}, &batch)
	}
	return true
}

func decodeMaterialsFileOperationResult(data any) (documents.FileOperationBatchResult, documents.FileOperationResult, bool, error) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return documents.FileOperationBatchResult{}, documents.FileOperationResult{}, false, err
	}
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &shape); err != nil {
		return documents.FileOperationBatchResult{}, documents.FileOperationResult{}, false, err
	}
	if _, ok := shape["status"]; ok {
		var operation documents.FileOperationResult
		if err := json.Unmarshal(encoded, &operation); err != nil {
			return documents.FileOperationBatchResult{}, documents.FileOperationResult{}, true, err
		}
		return documents.FileOperationBatchResult{}, operation, true, nil
	}
	var batch documents.FileOperationBatchResult
	if err := json.Unmarshal(encoded, &batch); err != nil {
		return documents.FileOperationBatchResult{}, documents.FileOperationResult{}, false, err
	}
	if batch.Completed == nil {
		batch.Completed = []documents.FileOperationResult{}
	}
	if batch.Failures == nil {
		batch.Failures = []documents.FileOperationFailure{}
	}
	return batch, documents.FileOperationResult{}, false, nil
}

func decodeSingleMaterialsData[T any](data any) (T, error) {
	var value T
	if data == nil {
		return value, errors.New("操作结果为空")
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return value, err
	}
	if err := json.Unmarshal(encoded, &value); err != nil {
		return value, err
	}
	return value, nil
}

func (s *app) acceptMaterialsFileOperation(result application.ActionResult, operation documents.FileOperationResult, batch *documents.FileOperationBatchResult) {
	state := s.materialsUnit.state.materialsFileManagement
	if state == nil {
		return
	}
	if batch != nil {
		state.flowCompleted = append(state.flowCompleted, batch.Completed...)
		state.flowFailures = append(state.flowFailures, batch.Failures...)
		if batch.Conflict != nil {
			conflict := *batch.Conflict
			state.conflict = &conflict
			state.conflictAlternateName = conflict.SuggestedName
			state.conflictPending = append([]documents.FileOperationRequest(nil), batch.Pending...)
			state.flowActive = true
			state.flowActionKind = "document.conflict-resolve"
			return
		}
		state.finishFlow(s, result, nil)
		return
	}
	switch operation.Status {
	case documents.FileOperationConflicted:
		if operation.Conflict == nil {
			state.lastError = "文件冲突结果缺少冲突信息，请重新执行操作。"
			s.lastError = state.lastError
			return
		}
		conflict := *operation.Conflict
		state.conflict = &conflict
		state.conflictAlternateName = conflict.SuggestedName
		state.conflictPending = nil
		state.flowActive = true
		state.flowActionKind = "document.conflict-resolve"
	case documents.FileOperationCompleted:
		state.flowCompleted = append(state.flowCompleted, operation)
		state.finishFlow(s, result, nil)
	case documents.FileOperationCancelled:
		state.finishFlow(s, result, nil)
	default:
		state.lastError = "文件操作返回未知状态，请刷新资料后确认结果。"
		s.lastError = state.lastError
	}
}

func (s *app) renderMaterialsFileManagementDialogs(p palette) {
	changes := s.desktopState().changes
	ui.DynamicOn(func() *materialsFileManagementState {
		changes.Get()
		return s.materialsUnit.state.materialsFileManagement
	}, func(state *materialsFileManagementState) {
		if state == nil {
			return
		}
		ui.DynamicOn(func() *documents.FileOperationConflict {
			changes.Get()
			return state.conflict
		}, func(conflict *documents.FileOperationConflict) {
			if conflict != nil {
				s.renderMaterialsFileConflictDialog(p, state)
			}
		})
		ui.Show(func() bool {
			changes.Get()
			return state.trashPreviewOpen || state.trashPreviewPending
		}, func() { s.renderMaterialsTrashPreviewDialog(p, state) })
		ui.Show(func() bool {
			changes.Get()
			return state.resultOpen
		}, func() { s.renderMaterialsFileResultDialog(p, state) })
	})
}

func materialsFileDialogStyle(p palette, backdrop, panel ui.Element, width, height float32) {
	size := ui.Current().Size()
	backdrop.Style(style.Background(style.RGBA(0, 0, 0, .34)))
	panel.Style(style.Width(func() float32 { return max(380, min(width, size.Get().Width-64)) }),
		style.MaxHeight(height), style.Padding(18), style.Gap(12), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12))
}

func (s *app) renderMaterialsFileConflictDialog(p palette, state *materialsFileManagementState) {
	conflict := state.conflict
	open := ui.NewSignal(true)
	draft := ui.NewSignal(firstNonEmpty(state.conflictAlternateName, conflict.SuggestedName))
	resolve := func(choice documents.FileConflictChoice) func() {
		return s.completeMaterialsAction(func() {
			if state.conflict == conflict {
				s.requestMaterialsConflictResolution(choice, draft.Peek())
			}
		})
	}
	cancel := resolve(documents.FileConflictCancel)
	ui.Watch(open.Get, func(value, previous bool) {
		if previous && !value && !s.materialsFileInputBusy() {
			cancel()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		materialsFileDialogStyle(p, backdrop, panel, 560, 560)
		panel.Key("materials-file-conflict").OnShortcut(0, ui.KeyEscape, cancel)
		panel.Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
				label("同名项已存在", 16, p.text).Style(style.FontWeight(600), style.Grow(1))
				actionButton("materials-file-conflict-close", "close", "取消本项", p, false).OnClick(cancel)
			})
			name := firstNonEmpty(conflict.Request.Name, conflict.SuggestedName)
			label(fmt.Sprintf("“%s”已存在。可以另存为新名称，或取消当前项。", name), 12, p.muted)
			parent := conflict.Request.Directory
			if conflict.Request.RelativePath != "" {
				parent = filepath.ToSlash(filepath.Dir(filepath.FromSlash(conflict.Request.RelativePath)))
			}
			if parent != "" && parent != "." {
				label("目标目录："+filepath.Join(state.root, filepath.FromSlash(parent)), 11, p.muted).Style(style.SingleLine(true))
			}
			canReplace := conflict.CanReplace && conflict.Request.Kind != documents.FileOperationRename
			if canReplace {
				label("替换会覆盖目标位置中的现有内容。", 11, p.amber)
			}
			field := ui.TextInput(draft).Placeholder("另存为")
			field.Key("materials-file-conflict-name").Style(style.Width(style.Fill), style.Height(36)).AutoFocus()
			field.OnChange(func() { state.conflictAlternateName = draft.Peek() }).OnSubmit(resolve(documents.FileConflictSaveAs))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Spacer()
				actionButton("materials-file-conflict-cancel", "close", "取消", p, false).OnClick(cancel)
				if canReplace {
					actionButton("materials-file-conflict-replace", "refresh", "替换", p, false).OnClick(resolve(documents.FileConflictReplace))
				}
				actionButton("materials-file-conflict-save-as", "save", "另存为", p, true).OnClick(resolve(documents.FileConflictSaveAs))
			})
			ui.Text(func() string { s.desktopState().changes.Get(); return state.lastError }).Style(style.FontSize(11), style.TextColor(p.amber)).
				Hidden(func() bool { s.desktopState().changes.Get(); return state.lastError == "" })
		})
	})
}

func (s *app) renderMaterialsTrashPreviewDialog(p palette, state *materialsFileManagementState) {
	open := ui.NewSignal(true)
	changes := s.desktopState().changes
	cancel := s.completeMaterialsAction(s.cancelMaterialsTrashPreview)
	pending := func() bool { changes.Get(); return state.trashPreviewPending }
	ui.Watch(open.Get, func(value, previous bool) {
		if previous && !value {
			cancel()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		materialsFileDialogStyle(p, backdrop, panel, 620, 600)
		panel.Key("materials-trash-preview").OnShortcut(0, ui.KeyEscape, cancel)
		panel.Children(func() {
			label("移入系统回收站？", 16, p.text).Style(style.FontWeight(600))
			ui.Show(pending, func() {
				label("正在校验所选路径…", 12, p.muted)
			}, func() {
				paths := func() []string {
					changes.Get()
					return slices.Clone(state.trashPaths)
				}
				ui.Text(func() string {
					return fmt.Sprintf("所选 %d 项将移入系统回收站，文件夹包含内部内容。", len(paths()))
				}).Style(style.FontSize(12), style.TextColor(p.muted), style.Wrap(true))
				ui.ScrollView().Style(style.Width(style.Fill), style.Height(func() float32 { return min(300, float32(24*len(paths())+12)) }), style.Gap(3)).Children(func() {
					ui.For(paths, func(path string) string { return path }, func(path string) {
						label(materialsTrashDisplayPath(state.root, path), 11, p.text).Style(style.Wrap(true)).Tooltip(path)
					})
				})
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Spacer()
				actionButton("materials-trash-cancel", "close", "取消", p, false).AutoFocus().OnClick(cancel)
				actionButton("materials-trash-confirm", "trash", "移入回收站", p, true).Disabled(pending).OnClick(s.completeMaterialsAction(s.confirmMaterialsTrash))
			})
		})
	})
}

func materialsTrashDisplayPath(root, path string) string {
	root = strings.TrimSpace(root)
	path = strings.TrimSpace(path)
	if root == "" || path == "" {
		return path
	}
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil || relative == "." || relative == ".." || filepath.IsAbs(relative) || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return path
	}
	return filepath.ToSlash(relative)
}

func (s *app) renderMaterialsFileResultDialog(p palette, state *materialsFileManagementState) {
	open := ui.NewSignal(true)
	changes := s.desktopState().changes
	close := s.completeMaterialsAction(func() { state.resultOpen = false })
	ui.Watch(open.Get, func(value, previous bool) {
		if previous && !value {
			close()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		materialsFileDialogStyle(p, backdrop, panel, 620, 560)
		panel.Key("materials-file-result").OnShortcut(0, ui.KeyEscape, close)
		panel.Children(func() {
			label("部分资料操作未完成", 16, p.text).Style(style.FontWeight(600))
			ui.Text(func() string { changes.Get(); return state.resultText }).Style(style.FontSize(12), style.TextColor(p.muted))
			rows := func() []string {
				changes.Get()
				return slices.Clone(state.resultRows)
			}
			ui.ScrollView().Style(style.Width(style.Fill), style.Height(func() float32 { return min(320, float32(25*len(rows())+12)) }), style.Gap(5)).Children(func() {
				ui.For(rows, func(row string) string { return row }, func(row string) {
					label(row, 11, p.amber).Style(style.Wrap(true))
				})
			})
			ui.Row().Style(style.Width(style.Fill)).Children(func() {
				ui.Spacer()
				actionButton("materials-file-result-close", "check", "完成", p, true).OnClick(close)
			})
		})
	})
}

func materialsFileManagementActionLabel(kind string) string {
	switch kind {
	case "document.create":
		return "新建文档"
	case "document.mkdir":
		return "新建文件夹"
	case "document.copy-files":
		return "复制所选项"
	case "document.import", "document.drop":
		return "导入资料"
	case "document.paste":
		return "粘贴资料"
	case "document.trash-preview", "document.trash":
		return "移入回收站"
	case "document.conflict-resolve":
		return "处理文件冲突"
	default:
		return kind
	}
}

func materialsFileSourceResultSummary(completed []documents.FileOperationResult, failures []documents.FileOperationFailure) string {
	return fmt.Sprintf("完成 %d 项，失败 %d 项", len(completed), len(failures))
}

func decodeMaterialsPaths(data any) ([]string, error) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var paths []string
	if err := json.Unmarshal(encoded, &paths); err != nil {
		return nil, err
	}
	return paths, nil
}

func validateMaterialsFileName(name string) error {
	if err := documents.ValidateFileName(name); err != nil {
		return fmt.Errorf("文件名无效：%w", err)
	}
	return nil
}

func normalizeMaterialsFileDialogPath(root, path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("文件路径不能为空")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, absolute)
	if err != nil || relative == ".." || filepath.IsAbs(relative) || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("文件路径超出任务资料目录")
	}
	return filepath.Clean(absolute), nil
}

func materialsOpenWithAvailable() bool {
	return runtime.GOOS == "windows"
}
