package desktop

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	materialsDirectoryMinWidth        = float32(180)
	materialsDirectoryMaxWidth        = float32(420)
	materialsDirectoryMinPreviewWidth = float32(360)
	materialsDirectoryHandleWidth     = float32(4)
)

func (s *app) materials(p palette) {
	type owner struct{ id, path, root, status, reason, requirement string }
	desktopLayer(s.desktopState(), func() owner {
		task := s.taskUnit.currentTask()
		return owner{task.id, task.path, task.materialsPath, task.materialsStatus, task.materialsFailureReason, task.requirementURL}
	}, func() {
		task := s.taskUnit.currentTask()
		if task.id == "" {
			s.emptyTask(p)
			return
		}
		if !task.materialsReady() {
			s.materialsUnavailable(p, task)
			return
		}
		s.mountMaterials(p)
	})
}

func (s *app) completeMaterialsAction(action func()) func() {
	return func() {
		defer s.refreshDesktop()
		action()
	}
}

func (s *app) mountMaterials(p palette) {
	ctx := ui.Current()
	changes := s.desktopState().changes
	state := &s.materialsUnit.state
	s.materialsUnit.ensureMaterialsPickerState()
	ui.Shortcut(ui.Ctrl, ui.KeyP, s.completeMaterialsAction(s.materialsUnit.openMaterialsQuickPicker))
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyF, s.completeMaterialsAction(s.openMaterialsFullTextSearch))
	ui.Shortcut(ui.Ctrl, ui.KeyF, s.completeMaterialsAction(s.openDocumentFind))
	ui.Shortcut(ui.Super, ui.KeyF, s.completeMaterialsAction(s.openDocumentFind))
	ui.Shortcut(0, ui.KeyF3, s.completeMaterialsAction(func() { s.moveDocumentFind(1) }))
	ui.Shortcut(ui.Shift, ui.KeyF3, s.completeMaterialsAction(func() { s.moveDocumentFind(-1) }))
	ui.Shortcut(ui.Ctrl, ui.KeyW, s.completeMaterialsAction(func() {
		if state.documentPath != "" {
			s.closeDocumentTab(state.documentPath)
		}
	}))
	ui.Watch(changes.Get, func(_, _ uint64) {
		s.observeMaterialsWindowRefresh()
		if !state.documentsLoaded && !state.documentsRequested && !s.materialsFileReadBlocked() {
			s.loadDocuments()
		}
		s.prepareDocumentFind()
		s.initializeMaterialsTreeExpansion()
	})

	directoryWidth := ui.NewSignal(s.materialsDirectoryWidth())
	dragOver := ui.NewSignal(false)
	row := ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch),
		style.When(dragOver, style.BorderWidth(1), style.BorderColor(p.blue))).OnFileDragOver(dragOver.Set)
	row.OnFileDrop(func(files []string) {
		defer s.refreshDesktop()
		_, relative := s.materialsCurrentDirectory(s.ensureMaterialsFileManagementState())
		s.startMaterialsImport(files, "document.drop", relative)
	})
	available := func() float32 {
		if width := row.Size().Get().Width; width > 0 {
			return width
		}
		return ctx.Size().Get().Width
	}
	visibleWidth := func() float32 {
		changes.Get()
		return clampMaterialsDirectoryWidth(directoryWidth.Get(), available())
	}
	row.Children(func() {
		ui.Show(func() bool {
			changes.Get()
			return !state.documentsCollapsed
		}, func() {
			s.documentTreeWithWidth(p, visibleWidth)
			s.materialsDirectoryResizeHandle(p, directoryWidth, available)
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Background(p.surface)).Label("文档预览").Children(func() {
			s.documentToolbar(p)
			ui.DynamicOn(func() materialsPreviewKey {
				changes.Get()
				return s.materialsPreviewKey()
			}, func(key materialsPreviewKey) {
				s.renderMaterialsPreview(p, key)
			})
		})
	})
	s.materialQuickPickerDialog(p)
	s.materialFullTextSearchDialog(p)
}

type materialsPreviewKey struct {
	path, kind, mode, panel string
}

func (s *app) materialsPreviewKey() materialsPreviewKey {
	state := &s.materialsUnit.state
	key := materialsPreviewKey{path: state.documentPath, kind: state.documentKind, mode: s.readingMode()}
	switch {
	case state.documentKind == "unsupported", state.documentKind == "pdf", state.documentKind == "image":
		key.panel = state.documentKind
	case s.materialsTextEditingVisible():
		key.panel = "text-editor"
	case s.materialsTextPreviewVisible():
		key.panel = "source-reader"
	case s.materialsMarkdownEditorVisible():
		key.panel = "markdown-editor"
	case documentKindForPath(state.documentPath) != "markdown" && state.documentEditing:
		key.panel = "plain-editor"
	}
	return key
}

func (s *app) renderMaterialsPreview(p palette, key materialsPreviewKey) {
	switch key.panel {
	case "unsupported":
		s.renderMaterialsPreviewFallback(p, "此格式暂不支持预览")
		return
	case "pdf", "image":
		s.renderNativeMediaControls(p)
		// Media owns its bounded viewport and its own scroll positions.
		ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
			s.renderNativeMedia(p, ui.Rect{})
		})
		return
	case "text-editor":
		s.renderMaterialsTextEditor(p)
		return
	case "source-reader":
		if documentKindForPath(key.path) == "markdown" {
			s.renderMarkdownSourceContent(p)
		} else {
			s.renderDetectedMaterialsText(p)
		}
		return
	case "markdown-editor":
		s.renderMaterialsMarkdownEditor(p)
		return
	}

	state := &s.materialsUnit.state
	changes := s.desktopState().changes
	markdown := documentKindForPath(key.path) == "markdown"
	scrollID, padding := "text", style.Padding(30, 38)
	if markdown {
		scrollID = "markdown-native"
		if key.mode == "SOURCE" {
			scrollID, padding = "source-vertical", style.Padding(12)
		}
	}
	scroll := s.readingScrollState(scrollID)
	s.watchReadingScroll(scroll)
	preview := ui.ScrollView().Key("materials-document-viewport").TrackScroll(scroll).
		Style(style.Grow(1), style.MinHeight(0), padding).
		Draw(func(_ *ui.Painter, rect ui.Rect) { s.ensureDocumentFindState().viewport = rect })
	if markdown && key.mode == "RENDERED" {
		preview.OnScroll(s.handleMarkdownZoomScroll)
	}
	if markdown {
		ctx := ui.Current()
		editor := s.ensureMarkdownEditor()
		s.bindMaterialsReadingContextMenu(editor)
		preview.ContextMenu(func(menu *ui.Menu) {
			menu.EditItems()
			editor.contextMenu(ctx, menu)
		})
	}
	ui.Watch(changes.Get, func(_, _ uint64) { s.applyDocumentFindNavigation(scrollID) })
	preview.Children(func() {
		if key.path == "" {
			hint := "选择一份任务资料，或从工具栏新建文档。"
			if s.projectMaterials != nil {
				hint = "选择文件，或从工具栏新建文档。"
			}
			label(hint, 13, p.muted)
			return
		}
		if key.panel == "plain-editor" {
			text := ui.NewSignal(state.documentContent)
			ui.Watch(func() string {
				changes.Get()
				return state.documentContent
			}, func(value, _ string) { text.Set(value) })
			ui.TextArea(text).Key("document-editor-"+key.path).
				Style(style.Width(style.Fill), style.Height(540), style.Padding(14), style.Font("Consolas"), style.FontSize(13), style.Background(p.surface),
					style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).
				OnChange(s.completeMaterialsAction(func() {
					state.documentContent, state.documentDirty = text.Peek(), true
					state.documentDrafts[key.path], state.documentDirtyMap[key.path] = state.documentContent, true
				}))
			return
		}
		type readingPreview struct {
			source, searchLocation, query string
			offset                        int
			pending                       bool
			zoom                          float32
		}
		ui.DynamicOn(func() readingPreview {
			changes.Get()
			hit, matching := s.materialsSearchSourcePreviewHit()
			location := ""
			if matching {
				location = searchHitLocation(hit)
			}
			return readingPreview{state.documentContent, location, hit.Query, hit.Offset, state.documentReadPending, float32(s.readingMarkdownZoom())}
		}, func(view readingPreview) {
			if view.source == "" && !view.pending {
				label("文档内容为空。", 13, p.muted)
				return
			}
			if s.renderMaterialsSearchSourcePreview(p) {
				return
			}
			switch {
			case markdown && key.mode == "SOURCE":
				s.renderMarkdownSourceContent(p)
			case markdown:
				s.renderMarkdownDocument(p)
			case strings.EqualFold(filepath.Ext(key.path), ".csv"):
				s.renderCSVPreview(p, view.source)
			}
		})
	})
}

func (s *app) handleMarkdownZoomScroll(event ui.ScrollEvent) bool {
	if event.Mods&ui.Ctrl == 0 || event.DY == 0 {
		return false
	}
	step := -0.1
	if event.DY < 0 {
		step = 0.1
	}
	s.setReadingMarkdownZoom(math.Round((s.readingMarkdownZoom()+step)*10) / 10)
	s.refreshDesktop()
	return true
}

func (s *app) materialsUnavailable(p palette, t task) {
	configured := strings.TrimSpace(s.configString("requirementMaterialsRoot")) != "" && strings.TrimSpace(s.configString("requirementMaterialsSubdirectory")) != ""
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10), style.Padding(24), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16)).Children(func() {
		icon("folder", 26, p.muted)
		title := "任务资料目录尚未关联"
		if t.materialsFailed() {
			title = "任务资料关联失败"
		}
		label(title, 16, p.text).Style(style.FontWeight(600))
		message := "可在当前任务目录中准备本地资料。"
		if t.requirementURL != "" && !configured {
			message = "请先配置任务资料仓库和任务角色名。"
		} else if t.materialsFailed() && strings.TrimSpace(t.materialsFailureReason) != "" {
			message = t.materialsFailureReason
		} else if t.requirementURL != "" {
			message = "关联后可在此浏览和编辑任务资料。"
		}
		label(message, 12, p.muted)
		retry := func() { s.act("task.materials-retry", t.id, "", "", "", "", nil) }
		switch {
		case t.requirementURL == "":
			actionButton("materials-prepare-local", "folder", "准备本地资料", p, true).OnClick(retry)
		case !configured:
			actionButton("materials-open-settings", "settings", "配置任务资料", p, false).OnClick(s.completeMaterialsAction(func() {
				s.page, s.settingsUnit.state.settingsTab, s.settingsUnit.state.settingsPage, s.settingsUnit.state.settingsLoaded = "settings", "资料与说明", "paths", ""
			}))
		default:
			actionButton("materials-associate", "refresh", map[bool]string{true: "重试关联", false: "关联任务资料"}[t.materialsFailed()], p, true).OnClick(retry)
		}
	})
}

func (s *app) documentTree(p palette, width float32) {
	s.documentTreeWithWidth(p, func() float32 { return width })
}

func (s *app) documentTreeWithWidth(p palette, width func() float32) {
	state := s.ensureMaterialsFileManagementState()
	changes := s.desktopState().changes
	ctx := ui.Current()
	loading := func() bool {
		changes.Get()
		return !s.materialsUnit.state.documentsLoaded || s.materialsUnit.state.documentsRequested
	}
	canWrite := func() bool {
		changes.Get()
		directory, _ := s.materialsCurrentDirectory(state)
		return s.materialsWritable(directory, true)
	}
	ui.Column().Style(style.Width(width), style.NoShrink(true), style.MinHeight(0), style.Background(p.side), style.BorderWidth(0, 1, 0, 0), style.BorderColor(p.line)).Children(func() {
		ui.Row().Style(style.Height(34), style.NoShrink(true), style.Padding(0, 8), style.Gap(2), style.Align(style.Center)).Children(func() {
			label("资料", 13, p.text).Style(style.FontWeight(600))
			selectedCount := func() int {
				changes.Get()
				return len(s.materialsFileSelection(state))
			}
			ui.Text(func() string {
				if count := selectedCount(); count > 0 {
					return fmt.Sprintf("已选 %d", count)
				}
				count := s.materialsDocumentProjection().count()
				if loading() && count == 0 {
					return "加载中"
				}
				return fmt.Sprintf("(%d)", count)
			}).Style(style.FontSize(11), style.TextColor(p.muted), style.SingleLine(true), style.Shrink(1), style.MinWidth(0),
				style.When(func() bool { return selectedCount() > 0 }, style.TextColor(p.blue)))
			ui.Spacer()
			ui.Show(func() bool { return width() >= materialsTreeInlineActionsMinWidth }, func() {
				s.materialsTreeHeaderActions(p, canWrite)
			})
			ui.DynamicOn(func() string {
				changes.Get()
				return s.readingMaterialsSortOrder()
			}, func(order string) {
				label := map[string]string{"NAME": "按名称排序", "MODIFIED_DESC": "最近修改排序"}[order]
				miniButton(p, "materials-sort", "sort", label, order == "MODIFIED_DESC").Menu(func(menu *ui.Menu) {
					menu.Item("按名称").OnClick(s.completeMaterialsAction(func() { s.setReadingMaterialsSortOrder("NAME") }))
					menu.Item("最近修改").OnClick(s.completeMaterialsAction(func() { s.setReadingMaterialsSortOrder("MODIFIED_DESC") }))
				})
			})
			task := s.taskUnit.currentTask()
			s.overflowMenuOwned(p, "materials-more", "materials-more-"+s.snapshot.Home+"-"+task.id+"-"+task.path, "更多资料操作", false, func(menu *overflowMenuBuilder) {
				menu.Item("quick-open", "快速打开文件 (Ctrl+P)").Icon("search").OnChoose(s.completeMaterialsAction(s.materialsUnit.openMaterialsQuickPicker))
				menu.Item("search-all", "搜索全部资料 (Ctrl+Shift+F)").Icon("search").OnChoose(s.completeMaterialsAction(s.openMaterialsFullTextSearch))
				writable := canWrite()
				menu.Item("new-document", "新建文档").Icon("file").Disabled(!writable).OnChoose(s.completeMaterialsAction(func() { s.openMaterialsNewEntry("document.create", "新建文档") }))
				menu.Item("new-folder", "新建文件夹").Icon("folder").Disabled(!writable).OnChoose(s.completeMaterialsAction(func() { s.openMaterialsNewEntry("document.mkdir", "新建文件夹") }))
				menu.Item("import", "导入文件…").Icon("plus").Disabled(!writable).OnChoose(s.completeMaterialsAction(s.startMaterialsImportPicker))
				menu.Item("paste", "粘贴文件或图片").Icon("copy").Disabled(!writable).OnChoose(s.completeMaterialsAction(s.pasteMaterialsIntoCurrentDirectory))
				menu.Separator()
				busy := s.materialsFileInputBusy()
				menu.Item("copy-selection", "复制所选项").Icon("copy").Disabled(len(state.selected) == 0 || busy).OnChoose(s.completeMaterialsAction(s.copyMaterialsSelectionToClipboard))
				menu.Separator()
				menu.Item("refresh", "刷新资料").Icon("refresh").OnChoose(s.completeMaterialsAction(s.reloadMaterialsDocuments))
				if project := s.projectMaterials; project != nil {
					title := "立即同步"
					if project.syncing() {
						title = "正在同步…"
					}
					menu.Item("sync-project-instructions", title).Icon("refresh").Disabled(project.syncing()).OnChoose(s.completeMaterialsAction(project.syncNow))
				}
				menu.Item("collapse-folders", "收起全部文件夹").Icon("collapse-folders").OnChoose(s.completeMaterialsAction(s.collapseMaterialsTreeDirectories))
				menu.Separator()
				s.documentMoreMenu(menu)
				menu.Separator()
				canTrash := len(state.selected) > 0
				for _, entry := range s.materialsFileSelection(state) {
					canTrash = canTrash && s.materialsWritable(entry.Path, false)
				}
				menu.Item("trash-selection", "移入回收站…").Icon("delete").Disabled(!canTrash || busy).Dangerous().OnChoose(s.completeMaterialsAction(s.requestMaterialsTrashPreview))
			})
			miniButton(p, "materials-collapse", "chevron-left", "收起文档列表", false).OnClick(s.completeMaterialsAction(func() {
				s.materialsUnit.state.documentsCollapsed = true
			}))
		})
		scroll := s.readingScrollState("directory")
		s.watchReadingScroll(scroll)
		FileTree(p, FileTreeProps{
			Key: "materials-file-tree", Root: FileTreeRow{ID: "@root", Name: filepath.Base(state.root), Path: state.root, Directory: true},
			HideRoot: true, State: &state.tree, Scroll: scroll, AcceptFiles: true,
			Read: func() FileTreeData {
				projection := s.materialsDocumentProjection()
				empty := "此任务资料目录为空。"
				if s.projectMaterials != nil {
					empty = "此目录为空。"
				}
				if loading() {
					empty = "正在加载资料目录…"
				}
				opened := materialsFileEntryKey(projection.relativePath(s.materialsUnit.state.documentPath), false)
				prepared := s.materialsUnit.state.documentsTree.prepare(projection.documentIndex(), s.readingMaterialsSortOrder(), s.materialsTreePermissions(), s.readingExpandedDirectories(), opened)
				selected := make(map[string]bool, len(state.selected))
				for id := range state.selected {
					selected[id] = true
				}
				return FileTreeData{Prepared: prepared, Selected: selected, Empty: empty,
					SuppressTooltip: s.dialogOpen || s.overflowMenus != nil && s.overflowMenus.openKey != ""}
			},
			OnInput: func(input FileTreeInput) {
				defer s.refreshDesktop()
				s.materialsTreeInput(state, input)
			},
			ContextMenu: func(row FileTreeRow, menu *ui.Menu) {
				if row.ID != "@root" {
					if entry, ok := s.materialsDocumentProjection().find(row.Path); ok {
						s.materialsEntryContextMenuWithClipboard(materialsTextClipboard{ctx.Clipboard()}, menu, state, entry)
					}
				}
			},
			Shortcuts: func(element ui.Element) {
				element.OnShortcut(ui.Cmd, ui.KeyC, s.completeMaterialsAction(s.copyMaterialsSelectionToClipboard))
				element.OnShortcut(ui.Cmd, ui.KeyV, s.completeMaterialsAction(s.pasteMaterialsIntoCurrentDirectory))
			},
		})
	})
}

func (s *app) materialsDirectoryResizeHandle(p palette, width *ui.Signal[float32], available func() float32) {
	highlight := ui.NewSignal(false)
	hover, dragging := false, false
	start, original := float32(0), float32(0)
	handle := ui.Box().Key("materials-directory-resize").Focusable().Role(ui.RoleSplitter).Label("拖动调整目录宽度").Tooltip("拖动调整目录宽度").
		Style(style.Width(materialsDirectoryHandleWidth), style.Height(style.Fill), style.Cursor(style.CursorResizeEW), style.Align(style.Center), style.Justify(style.Center))
	handle.OnHover(func(in bool) {
		hover = in
		highlight.Set(hover || dragging)
	})
	handle.OnPointer(func(event ui.PointerEvent) {
		switch event.Kind {
		case ui.PointerPress:
			if event.Button == 0 {
				start, original = event.Window.X, clampMaterialsDirectoryWidth(width.Peek(), available())
				dragging = true
			}
		case ui.PointerMove:
			if dragging {
				value := clampMaterialsDirectoryWidth(original+event.Window.X-start, available())
				*s.materialsDirectoryWidthRef() = value
				width.Set(value)
			}
		case ui.PointerRelease, ui.PointerCancel:
			dragging = false
			s.refreshDesktop()
		}
		highlight.Set(hover || dragging)
	})
	handle.Children(func() {
		ui.Box().Style(style.Width(2), style.Height(style.Fill), style.Margin(16, 0), style.Background(p.line), style.When(highlight, style.Background(p.blue)))
	})
}

func clampMaterialsDirectoryWidth(preferredWidth, availableWidth float32) float32 {
	maximum := min(materialsDirectoryMaxWidth, max(materialsDirectoryMinWidth,
		availableWidth-materialsDirectoryHandleWidth-materialsDirectoryMinPreviewWidth))
	return max(materialsDirectoryMinWidth, min(preferredWidth, maximum))
}

func (s *app) materialsRelativePath(path string) string {
	return s.materialsDocumentProjection().relativePath(path)
}

func (s *app) initializeMaterialsTreeExpansion() {
	if !s.materialsUnit.state.documentsLoaded || s.readingExpansionInitialized() {
		return
	}
	material := s.currentReadingMaterials(true)
	if material == nil {
		return
	}
	expanded := []string{}
	limit := s.materialsExpansionDepth()
	if limit > 0 {
		var visit func([]application.Document, int)
		visit = func(items []application.Document, depth int) {
			for _, item := range items {
				if !isDocumentDirectory(item) {
					continue
				}
				path := s.materialsRelativePath(item.Path)
				if path != "" {
					expanded = append(expanded, path)
				}
				if depth < limit {
					visit(item.Children, depth+1)
				}
			}
		}
		visit(s.materialsUnit.state.documents, 1)
	}
	material.ExpandedDirectories = expanded
	s.markReadingExpansionInitialized()
}

func (s *app) documentTabsBar(p palette) {
	state := &s.materialsUnit.state
	changes := s.desktopState().changes
	ui.Row().Style(style.Height(36), style.NoShrink(true), style.Padding(0, 10), style.Gap(2), style.Background(p.soft),
		style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.line), style.Align(style.Center)).Children(func() {
		ui.Show(func() bool {
			changes.Get()
			return state.documentsCollapsed
		}, func() {
			miniButton(p, "materials-expand", "chevron", "展开文档列表", false).OnClick(s.completeMaterialsAction(func() { state.documentsCollapsed = false }))
		})
		ui.For(func() []string {
			changes.Get()
			return slices.Clone(state.documentTabs)
		}, func(path string) string { return path }, func(path string) {
			name := filepath.Base(path)
			selected := func() bool {
				changes.Get()
				return path == state.documentPath
			}
			ui.ButtonBase().Key("materials-open-tab-"+path).Label(name).
				Style(style.Direction(style.Horizontal), style.Height(30), style.Padding(0, 10), style.Gap(7), style.Radius(6),
					style.When(selected, style.Background(p.selected))).
				OnClick(s.completeMaterialsAction(func() { s.selectDocument(path) })).Children(func() {
				label(name, 12, p.text).Style(style.FontWeight(500), style.NoWrap(true), style.When(selected, style.TextColor(p.blue)))
				ui.Show(func() bool {
					changes.Get()
					return state.documentDirtyMap[path]
				}, func() {
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(p.amber))
				})
				iconButton("close-doc-"+path, "close", "关闭文档标签", p).OnClick(s.completeMaterialsAction(func() { s.closeDocumentTab(path) }))
			})
		})
		ui.Spacer()
	})
}

func (s *app) documentToolbar(p palette) {
	changes := s.desktopState().changes
	ui.DynamicOn(func() materialsPreviewKey {
		changes.Get()
		return s.materialsPreviewKey()
	}, func(materialsPreviewKey) {
		s.renderMaterialsTextEditorHeader(p)
		s.renderMaterialsMarkdownHeader(p)
	})
	ui.Show(func() bool {
		changes.Get()
		return s.materialsUnit.state.documentsCollapsed
	}, func() {
		ui.Row().Style(style.Height(36), style.NoShrink(true), style.Padding(0, 12), style.Gap(8), style.Align(style.Center), style.Background(p.soft), style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.line)).Children(func() {
			miniButton(p, "materials-expand-list", "chevron", "展开文档列表", false).OnClick(s.completeMaterialsAction(func() {
				s.materialsUnit.state.documentsCollapsed = false
			}))
			label("文档列表已收起", 11, p.muted)
			ui.Spacer()
		})
	})
	lastError := func() string {
		changes.Get()
		if state := s.materialsUnit.state.materialsFileManagement; state != nil {
			return state.lastError
		}
		return ""
	}
	ui.Show(func() bool { return lastError() != "" }, func() {
		ui.Row().Style(style.Height(30), style.NoShrink(true), style.Padding(0, 12), style.Gap(8), style.Align(style.Center), style.Background(p.soft)).Children(func() {
			icon("warning", 13, p.amber)
			ui.Text(lastError).Style(style.Grow(1), style.SingleLine(true), style.FontSize(11), style.TextColor(p.amber)).Tooltip(lastError)
			actionButton("materials-file-error-dismiss", "close", "关闭错误提示", p, false).OnClick(s.completeMaterialsAction(func() {
				if state := s.materialsUnit.state.materialsFileManagement; state != nil {
					state.lastError = ""
				}
			}))
		})
	})
	location := func() string {
		changes.Get()
		if hit, ok := s.materialsSearchSourcePreviewHit(); ok {
			return "全文搜索命中 · " + searchHitLocation(hit)
		}
		return ""
	}
	ui.Show(func() bool { return location() != "" }, func() {
		ui.Row().Style(style.Height(32), style.NoShrink(true), style.Padding(0, 12), style.Gap(8), style.Align(style.Center), style.Background(p.soft)).Children(func() {
			ui.Text(location).Style(style.Grow(1), style.SingleLine(true), style.FontSize(11), style.TextColor(p.blue))
			actionButton("materials-search-return-preview", "eye", "返回阅读预览", p, false).OnClick(s.completeMaterialsAction(s.materialsUnit.closeMaterialsSearchSourcePreview))
		})
	})
	s.renderDocumentFindBar(p)
}

func (s *app) documentMoreMenu(menu *overflowMenuBuilder) {
	state := &s.materialsUnit.state
	path, taskID := state.documentPath, s.taskUnit.currentTask().id
	if path == "" {
		return
	}
	clipboard := materialsTextClipboard{ui.Current().Clipboard()}
	run := func(fn func()) func() {
		return s.completeMaterialsAction(func() {
			if state.documentPath == path && s.taskUnit.currentTask().id == taskID {
				fn()
			}
		})
	}
	ext := strings.ToLower(filepath.Ext(path))
	markdown := ext == ".md" || ext == ".markdown"
	menu.Separator()
	menu.Item("find", "查找当前文档").Icon("search").OnChoose(run(func() {
		if s.currentMaterialsTextPreview() == nil && state.documentFindOpen {
			s.closeDocumentFind()
		} else {
			s.openDocumentFind()
		}
	}))
	if markdown && !s.materialsMarkdownWritable(path) {
		label, next := "查看 Markdown 原文", "SOURCE"
		if s.readingMode() == "SOURCE" {
			label, next = "返回 Markdown 预览", "RENDERED"
		}
		menu.Item("markdown-mode", label).Icon("file").OnChoose(run(func() { s.setReadingMode(next) }))
	}
	if s.materialsMarkdownWritable(path) {
		menu.Item("markdown-save", "立即保存").Icon("save").OnChoose(run(func() { s.saveMarkdownEditor(state.markdown) }))
	}
	if state.documentDirty && !markdown {
		menu.Item("save", "保存").Icon("save").OnChoose(run(func() {
			if s.currentMaterialTextEditor() != nil {
				s.flushMaterialTextAutosave()
			} else {
				s.act("document.save", taskID, "", "", path, state.documentContent, map[string]any{"expectedHash": state.documentHash})
			}
		}))
	}
	menu.Item("reload", "重新读取").Icon("refresh").OnChoose(run(func() {
		reload := run(func() { s.rereadSelectedMaterial(true) })
		if state.documentDirty {
			s.confirmNative("放弃本地修改并重新读取？", "当前尚未保存的内容将被丢弃。", filepath.Base(path), reload)
		} else {
			reload()
		}
	}))
	menu.Separator()
	menu.Item("copy-content", "复制文件原文").Icon("copy").OnChoose(run(func() {
		s.copyTextToClipboard(clipboard, state.documentContent, "已复制文档内容")
	}))
	menu.Item("rename", "重命名").Icon("edit").OnChoose(run(func() {
		s.openForm("document.rename", "重命名文档", taskID, "", "", path, formField{key: "name", label: "新文件名", value: filepath.Base(path)})
	}))
	menu.Item("duplicate", "复制文档").Icon("copy").OnChoose(run(func() {
		s.openForm("document.copy", "复制文档", taskID, "", "", path, formField{key: "name", label: "副本文件名"})
	}))
	menu.Separator()
	busy := s.materialsSystemOpenBusy(state.materialsFileManagement)
	if materialsOpenWithAvailable() {
		menu.Item("open-with", "选择应用打开").Icon("launch").Disabled(busy).OnChoose(run(func() { s.act("system.open-with", taskID, "", "", path, "", nil) }))
	}
	menu.Item("open", "打开文档").Icon("launch").Disabled(busy).OnChoose(run(func() { s.act("document.open", taskID, "", "", path, "", nil) }))
	menu.Item("reveal", "显示位置").Icon("folder").Disabled(s.materialsSystemRevealBusy(state.materialsFileManagement)).OnChoose(run(func() { s.act("document.reveal", taskID, "", "", path, "", nil) }))
	menu.Separator()
	menu.Item("trash", "移至回收站").Icon("delete").Dangerous().OnChoose(run(func() {
		s.selectMaterialsPath(path)
		s.requestMaterialsTrashPreview()
	}))
}

func miniButton(p palette, key, image, accessible string, selected bool) ui.Element {
	button := ui.ButtonBase().Key(key).Label(accessible).Tooltip(accessible).
		Style(style.Direction(style.Horizontal), style.Width(30), style.Height(30), style.Radius(6), style.Align(style.Center), style.Justify(style.Center))
	foreground := p.muted
	if selected {
		button.Style(style.Background(p.selected))
		foreground = p.blue
	} else {
		button.Style(style.Hover(style.Background(p.soft)))
	}
	button.Children(func() { icon(image, 16, foreground) })
	return button
}

func (s *app) closeDocumentTab(path string) {
	if path == s.materialsUnit.state.documentPath {
		if err := s.captureMarkdownEditorInput(s.materialsUnit.state.markdown); err != nil {
			s.lastError = err.Error()
			return
		}
		if err := s.captureMaterialTextInput(); err != nil {
			s.lastError = err.Error()
			return
		}
	}
	for index, opened := range s.materialsUnit.state.documentTabs {
		if opened == path {
			s.materialsUnit.state.documentTabs = append(s.materialsUnit.state.documentTabs[:index], s.materialsUnit.state.documentTabs[index+1:]...)
			break
		}
	}
	if s.materialsUnit.state.documentPath != path {
		return
	}
	s.materialsUnit.closeNativeMedia()
	s.closeMarkdownEditor()
	if len(s.materialsUnit.state.documentTabs) == 0 {
		s.materialsUnit.state.documentPath, s.materialsUnit.state.documentContent, s.materialsUnit.state.documentHash = "", "", ""
		s.materialsUnit.state.documentKind, s.materialsUnit.state.documentReadOnly = "", false
		s.materialsUnit.state.documentDirty, s.materialsUnit.state.documentEditing = false, false
		return
	}
	s.selectDocument(s.materialsUnit.state.documentTabs[len(s.materialsUnit.state.documentTabs)-1])
}

func (s *app) fileText() string { return s.materialsUnit.state.documentContent }

func countDocuments(items []application.Document) int {
	count := 0
	for _, item := range items {
		count++
		count += countDocuments(item.Children)
	}
	return count
}

func renderMarkdown(p palette, source string) {
	renderMarkdownScaled(p, source, 1)
}

func renderMarkdownScaled(p palette, source string, zoom float32) {
	zoom = clampMarkdownZoom(zoom)
	ui.Column().Style(style.Width(style.Fill), style.Gap(10), style.Font(markdownSansFontFamily), style.FontSize(scaleMarkdownSize(15, zoom)), style.LineHeight(1.6)).Children(func() {
		renderMarkdownFallback(p, source, zoom)
	})
}

func renderMarkdownFallback(p palette, source string, zoom float32) {
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	for index := 0; index < len(lines); {
		line := strings.TrimSpace(lines[index])
		switch {
		case line == "":
			ui.Box().Style(style.Height(8))
			index++
		case strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~"):
			fence := line[:3]
			index++
			var code []string
			for index < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[index]), fence) {
				code = append(code, lines[index])
				index++
			}
			if index < len(lines) {
				index++
			}
			ui.Column().Style(style.Width(style.Fill), style.Margin(10, 0), style.Background(p.soft), style.Radius(6)).Children(func() {
				label(strings.Join(code, "\n"), scaleMarkdownSize(14, zoom), p.text).Style(style.Width(style.Fill), style.Padding(12), style.Font("Consolas, monospace"), style.LineHeight(1.5)).Selectable()
			})
		case strings.HasPrefix(line, "#"):
			level := 0
			for level < len(line) && level < 6 && line[level] == '#' {
				level++
			}
			text := strings.TrimSpace(line[level:])
			label(text, scaleMarkdownSize(markdownHeadingSize(level), zoom), p.text).Style(style.FontWeight(700))
			index++
		case strings.HasPrefix(line, ">"):
			text := strings.TrimSpace(strings.TrimPrefix(line, ">"))
			ui.Row().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
				ui.Box().Style(style.Width(2), style.Height(style.Fill), style.Background(p.blue))
				label(text, scaleMarkdownSize(15, zoom), p.muted).Style(style.LineHeight(1.6))
			})
			index++
		case isTableLine(line):
			rows := make([][]string, 0)
			for index < len(lines) && isTableLine(strings.TrimSpace(lines[index])) {
				cells := tableCells(strings.TrimSpace(lines[index]))
				if !tableDivider(cells) {
					rows = append(rows, cells)
				}
				index++
			}
			renderMarkdownTable(p, rows, zoom)
		case strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "+ "):
			for index < len(lines) {
				item := strings.TrimSpace(lines[index])
				if !strings.HasPrefix(item, "- ") && !strings.HasPrefix(item, "* ") && !strings.HasPrefix(item, "+ ") {
					break
				}
				checked := strings.HasPrefix(item, "- [x] ") || strings.HasPrefix(item, "- [X] ")
				if strings.HasPrefix(item, "- [") && len(item) >= 6 {
					item = strings.TrimSpace(item[6:])
				} else {
					item = strings.TrimSpace(item[2:])
				}
				ui.Row().Style(style.Gap(8)).Children(func() {
					mark := "•"
					if checked {
						mark = "✓"
					}
					label(mark, scaleMarkdownSize(15, zoom), p.blue)
					label(item, scaleMarkdownSize(15, zoom), p.text).Style(style.LineHeight(1.6))
				})
				index++
			}
		case strings.HasPrefix(line, "---") || strings.HasPrefix(line, "***"):
			ui.Divider()
			index++
		default:
			paragraph := []string{line}
			index++
			for index < len(lines) {
				next := strings.TrimSpace(lines[index])
				if next == "" || strings.HasPrefix(next, "#") || strings.HasPrefix(next, "-") || strings.HasPrefix(next, "*") || strings.HasPrefix(next, ">") || strings.HasPrefix(next, "```") || isTableLine(next) {
					break
				}
				paragraph = append(paragraph, next)
				index++
			}
			label(strings.Join(paragraph, " "), scaleMarkdownSize(15, zoom), p.text).Style(style.LineHeight(1.6))
		}
	}
}

func isTableLine(line string) bool {
	return strings.HasPrefix(line, "|") && strings.Contains(line, "|")
}

func tableCells(line string) []string {
	line = strings.Trim(line, "|")
	cells := strings.Split(line, "|")
	for index := range cells {
		cells[index] = strings.TrimSpace(cells[index])
	}
	return cells
}

func tableDivider(cells []string) bool {
	if len(cells) == 0 {
		return false
	}
	for _, cell := range cells {
		cell = strings.ReplaceAll(cell, ":", "")
		cell = strings.ReplaceAll(cell, "-", "")
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

func renderMarkdownTable(p palette, rows [][]string, zoom float32) {
	if len(rows) == 0 {
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).Children(func() {
		for rowIndex, row := range rows {
			line := ui.Row().Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(10))
			if rowIndex == 0 {
				line.Style(style.Background(p.soft))
			} else {
				line.Style(style.BorderWidth(1, 0, 0, 0), style.BorderColor(p.line))
			}
			line.Children(func() {
				for column, cell := range row {
					color := p.muted
					if rowIndex == 0 {
						color = p.text
					}
					content := label(cell, scaleMarkdownSize(15, zoom), color).Style(style.Grow(1))
					if column == 0 {
						content.Style(style.FontWeight(500))
					}
				}
			})
		}
	})
}
