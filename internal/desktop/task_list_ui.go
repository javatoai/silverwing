package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

const (
	taskIndexListPadding   = 8
	taskIndexListGap       = 4
	taskIndexRowHeight     = 40
	taskIndexDividerHeight = 1
	taskIndexDividerGap    = 4
)

func (s *app) taskIndex(c *ui.Context, p palette) {
	archived := s.page == "archive"
	state := s.taskIndexBrowsingFor(archived)
	rows := s.taskIndexRows(archived)
	state.visibleRows = rows
	s.prepareTaskIndexHandles(state, archived)
	ui.Column(c).Fill().MinWidth(0).Background(p.soft).Children(func() {
		s.taskIndexToolbar(c, p, state)
		ui.Divider(c)
		if len(rows) > 0 {
			catalog := s.taskUnit.taskCatalog()
			state.list.Key = func(position int) any { return catalog.keys[rows[position]] }
			if position, found := state.projection.keyPositions[state.revealTaskKey]; state.revealTaskKey != "" && found {
				state.list.ScrollIntoView(position)
			}
			list := ui.List(c.Key("task-index-"+s.page), &state.list, len(rows)).TrackScroll(&state.scroll).Grow(1).
				MinHeight(0).Padding(taskIndexListPadding).Gap(taskIndexListGap).Label("任务列表")
			firstCompleteIndex := state.projection.firstCompleteIndex
			var spareHeight float32
			if firstCompleteIndex >= 0 {
				viewportHeight := list.LayoutBounds().H
				contentHeight := 2*taskIndexListPadding + len(rows)*taskIndexRowHeight + (len(rows)-1)*taskIndexListGap +
					len(state.projection.groupStarts)*(taskIndexDividerHeight+taskIndexDividerGap)
				spareHeight = max(0, viewportHeight-float32(contentHeight))
				list.Draw(func(painter *ui.Painter, rect ui.Rect) {
					if rect.H != viewportHeight {
						painter.AnimationFrame()
					}
				})
			}
			list.Rows(func(row ui.ListRow) {
				index := rows[row.Index]
				if index == firstCompleteIndex && spareHeight > 0 {
					ui.Box(row.Context.Key("task-complete-spacer")).Height(spareHeight)
				}
				if state.projection.groupStarts[index] {
					ui.Box(row.Context.Key("task-group-divider")).AlignSelf(ui.Stretch).Height(taskIndexDividerHeight).
						Margin(0, 8, taskIndexDividerGap).Background(p.line)
				}
				s.taskIndexTask(row.Context, p, state, index)
			})
		} else {
			ui.Scroll(c.Key("task-index-empty-" + s.page)).Grow(1).MinHeight(0).Padding(8).Children(func() {
				if !archived && s.profileNeedsTaskRoot() {
					ui.Column(c).FillWidth().Padding(12).Gap(8).Children(func() {
						label(c, "请先选择存放研发任务的目录。", 12, p.muted).FillWidth().Wrap()
						if ui.Button(c.Key("task-index-choose-directory"), "选择任务目录").
							Disabled(s.busy || s.backend == nil || s.dialogOpen || s.settingsUnit.state.settingsPickerBusy).Clicked() {
							s.pickProfileTaskRoot()
						}
					})
					return
				}
				message := "还没有任务\n点击上方“新建任务”开始，也可从需求列表创建。"
				switch {
				case strings.TrimSpace(state.search) != "":
					message = "没有匹配的任务\n试试其他关键词，或清除搜索。"
				case archived:
					message = "还没有已归档任务。"
				}
				ui.Column(c).FillWidth().Padding(24, 12).Gap(8).Center().Children(func() {
					label(c, message, 12, p.muted).FillWidth().Wrap()
				})
			})
		}
		ui.Divider(c)
		b := ui.ButtonBase(c.Key("archive-link")).Height(48).Row().Gap(6).Center().Label("查看归档")
		b.Children(func() {
			icon(c, "archive", 18, p.blue)
			text := fmt.Sprintf("查看归档 (%d)", len(s.taskUnit.activeTasks(true)))
			if archived {
				text = "返回研发任务"
			}
			b.Tooltip(text)
			if s.taskIndexCompact() {
				b.Label(text)
			}
			if !s.taskIndexCompact() {
				label(c, text, 14, p.blue)
			}
		})
		if b.Clicked() {
			s.markReadingInteraction()
			// Default page selection is not an explicit task visit.
			s.switchTaskIndexCategory(!archived)
		}
	})
}

func (s *app) taskIndexToolbar(c *ui.Context, p palette, state *taskIndexBrowsingState) {
	ui.Column(c).FillWidth().MinWidth(0).Padding(10, 8).Gap(7).Children(func() {
		ui.Row(c).FillWidth().MinWidth(0).Gap(4).AlignItems(ui.Center).Children(func() {
			search := ui.TextInput(c.Key("task-index-search-"+s.page), &state.search).
				Bind(&state.searchInput).Grow(1).MinWidth(0).Height(34).
				Placeholder("搜索任务名、需求标题或编号").Label("搜索任务").Tooltip("支持任务名、需求标题、需求编号、服务名和分支名").
				Background(p.surface).Border(1, p.line).Radius(7)
			search.OnChange(func() {
				state.scroll.X, state.scroll.Y = 0, 0
				s.markReadingInteraction()
			})
			if s.taskIndexCompact() {
				search.Padding(0, 6)
			}
			search.OnShortcut(0, ui.KeyEscape, func() { s.clearTaskIndexSearch(c, state) })
			search.OnShortcut(0, ui.KeyDown, func() { s.focusTaskIndexRow(c, state, 0) })
			search.OnShortcut(0, ui.KeyUp, func() { s.focusTaskIndexRow(c, state, len(state.visibleRows)-1) })
			search.OnSubmit(func() {
				if len(state.visibleRows) > 0 {
					index := state.visibleRows[0]
					s.openTaskIndex(index)
					s.focusTaskIndexRow(c, state, 0)
				}
			})
			if state.search != "" && !s.taskIndexCompact() {
				clear := ui.ButtonBase(c.Key("task-index-clear-search")).Width(26).Height(28).Shrink(0).
					Center().Radius(6).Label("清除任务搜索").Tooltip("清除搜索 (Esc)")
				if clear.Hovered() {
					clear.Background(p.side)
				}
				clear.Children(func() { icon(c, "close", 15, p.muted) })
				if clear.Clicked() {
					s.clearTaskIndexSearch(c, state)
				}
			}
			if s.page == "tasks" && !s.profileNeedsTaskRoot() && iconButtonDisabled(c, "task-index-create", "plus", "新建任务", p, s.busy || s.backend == nil || s.dialogOpen).
				Width(30).Height(34).Shrink(0).FocusRing(true).Tooltip("新建任务，需求和服务都可以不选").Clicked() {
				s.openTaskCreateForm("新建任务", "", "")
			}
		})
		if s.page == "archive" {
			s.taskIndexArchiveBatchToolbar(c, p, state)
		}
		if message := s.taskNavigationFor().error; message != "" {
			label(c, "任务导航偏好未保存", 11, p.danger).FillWidth().SingleLine().Tooltip(message)
		}
	})
}

func (s *app) taskIndexArchiveBatchToolbar(c *ui.Context, p palette, state *taskIndexBrowsingState) {
	ui.Row(c.Key("archive-batch-toolbar")).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
		if !state.archiveBatchSelecting {
			if archiveBatchButton(c, "archive-batch-select", "批量选择", p, !s.busy).Clicked() {
				state.archiveBatchSelecting = true
				state.archiveBatchSelected = make(map[string]task)
			}
			return
		}

		selectedOutsideSearch := s.archiveBatchSelectedOutsideSearch(state)
		countLabel := fmt.Sprintf("已选 %d 项", len(state.archiveBatchSelected))
		if selectedOutsideSearch > 0 {
			countLabel += fmt.Sprintf(" · 搜索外 %d 项", selectedOutsideSearch)
		}
		label(c, countLabel, 11, p.muted).Grow(1).MinWidth(0).Wrap()

		rows := slices.Clone(state.visibleRows)
		allSelected := len(rows) > 0
		for _, index := range rows {
			if _, selected := state.archiveBatchSelected[archiveBatchTaskKey(s.taskUnit.state.tasks[index])]; !selected {
				allSelected = false
				break
			}
		}
		selectLabel := "全选搜索结果"
		if allSelected {
			selectLabel = "取消选择搜索结果"
		}
		if archiveBatchButton(c, "archive-batch-select-results", selectLabel, p, len(rows) > 0 && !s.busy).Clicked() {
			s.setArchiveBatchSearchResultsSelected(rows, !allSelected)
		}
		if archiveBatchButton(c, "archive-batch-delete", "删除所选", p, len(state.archiveBatchSelected) > 0 && !s.busy && s.backend != nil).Clicked() && len(state.archiveBatchSelected) > 0 && !s.busy && s.backend != nil {
			selected := s.orderedArchiveBatchSelection(state)
			if len(selected) > 0 {
				s.openArchiveBatchDelete(selected)
			}
		}
		if archiveBatchButton(c, "archive-batch-cancel", "取消", p, true).Clicked() {
			s.clearArchiveBatchSelection()
		}
	})
}

func archiveBatchButton(c *ui.Context, key, text string, p palette, enabled bool) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Row().Height(30).Shrink(0).Padding(0, 9).Gap(5).Radius(7).Label(text).Disabled(!enabled)
	foreground := p.blue
	if !enabled {
		foreground = p.muted
	} else if b.Hovered() {
		b.Background(p.side)
	}
	b.Children(func() { label(c, text, 12, foreground).NoWrap() })
	return b
}

func archiveBatchTaskKey(item task) string {
	if item.id == "" || item.path == "" || !item.archived {
		return ""
	}
	return strings.Join([]string{item.id, item.path, item.createdAt, "archived"}, "\x00")
}

// reconcileArchiveBatchSelection keeps choices only for the same archived task
// incarnation and clears them as soon as the user leaves the archive page.
func (s *app) reconcileArchiveBatchSelection() {
	state := s.taskIndexBrowsingFor(true)
	if s.page != "archive" {
		s.clearArchiveBatchSelection()
		return
	}
	if len(state.archiveBatchSelected) == 0 {
		return
	}
	valid := make(map[string]bool, len(s.taskUnit.activeTasks(true)))
	for _, index := range s.taskUnit.activeTasks(true) {
		valid[archiveBatchTaskKey(s.taskUnit.state.tasks[index])] = true
	}
	for key := range state.archiveBatchSelected {
		if !valid[key] {
			delete(state.archiveBatchSelected, key)
		}
	}
	if len(state.archiveBatchSelected) == 0 {
		s.clearArchiveBatchSelection()
	}
}

// clearArchiveBatchSelection ends the session-only selection. Batch-delete
// completion should call this after reporting all item results.
func (s *app) clearArchiveBatchSelection() {
	state := s.taskIndexBrowsingFor(true)
	state.archiveBatchSelecting = false
	state.archiveBatchSelected = nil
}

func (s *app) setArchiveBatchTaskSelected(item task, selected bool) {
	state := s.taskIndexBrowsingFor(true)
	key := archiveBatchTaskKey(item)
	if key == "" || s.page != "archive" || !state.archiveBatchSelecting {
		return
	}
	current := s.taskUnit.taskByID(item.id)
	if archiveBatchTaskKey(current) != key {
		return
	}
	if selected {
		if state.archiveBatchSelected == nil {
			state.archiveBatchSelected = make(map[string]task)
		}
		state.archiveBatchSelected[key] = current
		return
	}
	delete(state.archiveBatchSelected, key)
}

func (s *app) setArchiveBatchSearchResultsSelected(rows []int, selected bool) {
	for _, index := range rows {
		if index < 0 || index >= len(s.taskUnit.state.tasks) {
			continue
		}
		s.setArchiveBatchTaskSelected(s.taskUnit.state.tasks[index], selected)
	}
}

func (s *app) archiveBatchSelectedOutsideSearch(state *taskIndexBrowsingState) int {
	visible := make(map[string]bool, len(state.visibleRows))
	for _, index := range state.visibleRows {
		visible[archiveBatchTaskKey(s.taskUnit.state.tasks[index])] = true
	}
	outside := 0
	for key := range state.archiveBatchSelected {
		if !visible[key] {
			outside++
		}
	}
	return outside
}

func (s *app) orderedArchiveBatchSelection(state *taskIndexBrowsingState) []task {
	catalog := s.taskUnit.taskCatalog()
	order := projectTaskIndexOrder(catalog.categories[1], catalog.keys, s.taskNavigationFor().value.Pinned, func(int) bool { return true })
	selected := make([]task, 0, len(state.archiveBatchSelected))
	for _, index := range order {
		item := s.taskUnit.state.tasks[index]
		if _, ok := state.archiveBatchSelected[archiveBatchTaskKey(item)]; ok {
			selected = append(selected, item)
		}
	}
	return selected
}

func (s *app) clearTaskIndexSearch(c *ui.Context, state *taskIndexBrowsingState) {
	state.search = ""
	state.scroll.X, state.scroll.Y = 0, 0
	state.searchInput.Focus(c)
	s.markReadingInteraction()
}

func (s *app) prepareTaskIndexHandles(state *taskIndexBrowsingState, archived bool) {
	catalog := s.taskUnit.taskCatalog()
	if state.rowHandles == nil {
		state.rowHandles = make(map[string]*ui.Handle)
	}
	if state.handlesValid && state.handlesRevision == s.taskUnit.state.tasksRevision {
		return
	}
	state.handlesValid, state.handlesRevision = true, s.taskUnit.state.tasksRevision
	valid := make(map[string]bool)
	for _, index := range s.taskUnit.activeTasks(archived) {
		key := catalog.keys[index]
		valid[key] = true
	}
	for key, handle := range state.rowHandles {
		if !valid[key] {
			handle.CancelFocus()
			delete(state.rowHandles, key)
		}
	}
	if !valid[state.pendingFocusKey] {
		state.pendingFocusKey = ""
	}
	if !valid[state.revealTaskKey] {
		state.revealTaskKey = ""
	}
}

func (s *app) focusTaskIndexRow(c *ui.Context, state *taskIndexBrowsingState, position int) {
	if position < 0 || position >= len(state.visibleRows) {
		return
	}
	key := s.taskUnit.taskCatalog().keys[state.visibleRows[position]]
	if state.rowHandles[key] == nil {
		state.rowHandles[key] = &ui.Handle{}
	}
	state.rowHandles[key].Focus(c)
	state.revealTaskKey, state.pendingFocusKey = key, key
	state.list.ScrollIntoView(position)
	s.markReadingInteraction()
}

func (s *app) taskIndexTask(c *ui.Context, p palette, state *taskIndexBrowsingState, i int) {
	t := s.taskUnit.state.tasks[i]
	key := s.taskUnit.taskCatalog().keys[i]
	if state.rowHandles[key] == nil {
		state.rowHandles[key] = &ui.Handle{}
	}
	selected := s.taskUnit.state.selected == i
	row := ui.Row(c.Key("task-row-" + key)).FillWidth().MinWidth(0).Height(taskIndexRowHeight).Radius(8).AlignItems(ui.Center)
	if selected {
		row.Background(p.selected)
	} else if row.Hovered() {
		row.Background(p.side)
	}
	row.Children(func() {
		if selected {
			ui.Box(c).Width(1).FillHeight().Background(p.blue)
		}
		button := ui.ButtonBase(c.Key("task-"+key)).Bind(state.rowHandles[key]).Grow(1).MinWidth(0).
			FillHeight().Padding(5, 8).Radius(7).Label(t.title)
		pinned := s.taskNavigationFor().pinned[key]
		if pinned {
			button.Description("已置顶")
		}
		if s.taskIndexCompact() {
			status := s.taskRequirementStatus(t)
			if status == "" {
				status = "未标记"
			}
			description := "状态：" + status
			if pinned {
				description = "已置顶；" + description
			}
			button.Description(description)
		}
		button.Children(func() {
			gap := float32(8)
			if s.taskIndexCompact() {
				gap = 4
			}
			ui.Row(c).FillWidth().MinWidth(0).Gap(gap).AlignItems(ui.Center).Children(func() {
				if pinned {
					pinSize := float32(16)
					if s.taskIndexCompact() {
						pinSize = 12
					}
					ui.Icon(c, icons["pin"]).Width(pinSize).Height(pinSize).Shrink(0).TextColor(p.blue).
						Role(ui.RoleImage).Label("已置顶：" + t.title).Tooltip("已置顶")
				}
				weight := 400
				if selected {
					weight = 600
				}
				minimum := float32(48)
				if s.taskIndexCompact() {
					minimum = 0
				}
				label(c, t.title, 14, p.text).FontWeight(weight).Grow(1).MinWidth(minimum).SingleLine()
				status := s.taskRequirementStatus(t)
				if s.taskIndexCompact() {
					if status == "" {
						status = "未标记"
					}
					_, fg := statusBadgeColors(status, p)
					ui.Box(c.Key("task-status-dot")).Size(8, 8).Shrink(0).Radius(4).Background(fg).Label(status).Tooltip(status)
				} else {
					taskIndexStatus(c, status, p)
				}
			})
		})
		if state.revealTaskKey == key {
			button.ScrollIntoView()
			state.revealTaskKey = ""
		}
		if state.pendingFocusKey == key {
			button.Focus()
			state.pendingFocusKey = ""
		}
		// Direction keys move focus only; Enter/Space use the button's normal
		// activation without changing the list's stable pin-first order.
		button.OnShortcut(0, ui.KeyUp, func() {
			position := state.projection.positions[i]
			if position == 0 {
				state.searchInput.Focus(c)
			} else {
				s.focusTaskIndexRow(c, state, position-1)
			}
		})
		button.OnShortcut(0, ui.KeyDown, func() { s.focusTaskIndexRow(c, state, state.projection.positions[i]+1) })
		button.OnShortcut(0, ui.KeyHome, func() { s.focusTaskIndexRow(c, state, 0) })
		button.OnShortcut(0, ui.KeyEnd, func() { s.focusTaskIndexRow(c, state, len(state.visibleRows)-1) })
		button.OnShortcut(0, ui.KeyEscape, func() { state.searchInput.Focus(c) })
		if button.Clicked() {
			s.openTaskIndex(i)
		}
		if state.archiveBatchSelecting && t.archived {
			checked := false
			if _, selected := state.archiveBatchSelected[archiveBatchTaskKey(t)]; selected {
				checked = true
			}
			ui.Checkbox(c.Key("archive-batch-task-"+key), &checked, "").Shrink(0).Label("选择已归档任务：" + t.title).
				Tooltip("选择任务：" + t.title).Disabled(s.busy || archiveBatchTaskKey(t) == "").OnChange(func() {
				s.setArchiveBatchTaskSelected(t, checked)
			})
		}
	})
	row.ContextMenu(func(menu *ui.Menu) { s.taskContextMenu(c.Services(), t, menu) })
}

func (s *app) taskIndexCompact() bool {
	width := s.taskListPaneLayout().width
	return width > 0 && width < 160
}

func taskIndexStatus(c *ui.Context, text string, p palette) {
	if text == "" {
		text = "未标记"
	}
	bg, fg := statusBadgeColors(text, p)
	ui.Box(c).Shrink(1).MinWidth(0).MaxWidth(96).Padding(2, 7).Radius(20).
		Border(1, p.line).Background(bg).Clip().Tooltip(text).Children(func() {
		label(c, text, 11, fg).MinWidth(0).SingleLine()
	})
}

func (s *app) taskRequirementStatus(t task) string {
	if strings.TrimSpace(t.requirementURL) != "" {
		state := s.taskRequirementMetadataFor(t)
		switch state.Status {
		case requirementMetadataLoading:
			return "读取中"
		case requirementMetadataFailed:
			return "读取失败"
		case requirementMetadataLoaded:
			if state.Metadata.Status != nil {
				return *state.Metadata.Status
			}
			return "未标记"
		default:
			return "未读取"
		}
	}
	return t.status
}

func (s *app) selectTaskIndex(i int) bool {
	transition := newTaskTransition(s.taskUnit.currentTask(), taskLifecycleSelectionAt(s.taskUnit.state.tasks, i), taskTransitionUser, i != s.taskUnit.state.selected)
	if !transition.indexChanged && i >= 0 && i < len(s.taskUnit.state.tasks) {
		s.markReadingInteraction()
		s.taskUnit.selectIndex(i)
		s.refreshWorkspaceTaskSelection(true)
		return true
	}
	if err := s.prepareFeatureTaskSelection(transition); err != nil {
		s.lastError = err.Error()
		return false
	}
	s.taskUnit.selectIndex(i)
	s.materialsUnit.resetTaskPresentation(transition, s)
	s.afterReadingTaskSelection()
	s.refreshWorkspaceTaskSelection(true)
	return true
}
