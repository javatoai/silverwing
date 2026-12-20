package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	taskIndexListPadding     = 8
	taskIndexListGap         = 4
	taskIndexRowHeight       = 40
	taskPriorityCompactWidth = 220
)

type taskIndexEntry struct {
	key, id string
}

type taskIndexView struct {
	archived   bool
	search     *ui.Signal[string]
	focus      *ui.Signal[string]
	items      *ui.Signal[[]taskIndexEntry]
	work       *ui.Signal[taskIndexWork]
	entriesFor taskIndexProjectionKey
	list       *ui.ListElement[taskIndexEntry, string]
}

func (s *app) taskIndex(p palette) {
	archived := s.page == "archive"
	state := s.taskIndexBrowsingFor(archived)
	view := &taskIndexView{
		archived: archived,
		search:   ui.NewSignal(state.search),
		focus:    ui.NewSignal(""),
		work:     ui.NewSignalFunc(taskIndexWork(nil), nil),
		items:    ui.NewSignalFunc(s.taskIndexEntries(state, archived), slices.Equal),
	}
	s.bindTaskIndexWork(view)
	view.entriesFor = state.projection.key
	state.view = view
	ui.OnCleanup(func() {
		if state.view == view {
			state.view = nil
			state.searchInput = ui.Element{}
		}
	})
	ui.Watch(view.search.Get, func(query, _ string) {
		if state.search != query {
			state.search = query
			state.scroll.ScrollTo(0, 0)
			s.markReadingInteraction()
			s.refreshDesktop()
		}
	})
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.Background(p.soft)).Children(func() {
		s.taskIndexToolbar(p, state, view)
		ui.Divider()
		ui.Show(func() bool { return len(view.items.Get()) > 0 }, func() {
			s.taskIndexList(p, state, view)
		}, func() {
			s.taskIndexEmpty(p, state, view)
		})
		ui.Divider()
		s.taskIndexArchiveFooter(p, state, archived)
	})
}

func (s *app) taskIndexArchiveFooter(p palette, state *taskIndexBrowsingState, archived bool) {
	shell := s.desktopState()
	showBatch := ui.NewMemo(func() bool {
		_ = shell.changes.Get()
		return !archived && s.page == "tasks" && s.backend != nil && s.hasCompletedTasks()
	})
	text := func() string {
		if archived {
			return "返回研发任务"
		}
		_ = shell.changes.Get()
		return fmt.Sprintf("查看归档 (%d)", len(s.taskUnit.activeTasks(true)))
	}
	compact := s.taskIndexCompactBinding
	textOnly := func() bool {
		width := shell.shownListWidth.Get()
		return showBatch.Get() && !compact() && width > 0 && width < 220
	}
	ui.Row().Style(style.Height(48), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center),
		style.Gap(8), style.When(compact, style.Gap(4))).Children(func() {
		ui.ButtonBase().Key("archive-link").Style(style.Direction(style.Horizontal), style.Gap(6),
			style.Align(style.Center), style.Justify(style.Center), style.Height(48), style.Grow(1),
			style.When(showBatch.Get, style.Grow(0), style.Height(32), style.Padding(0, 6), style.Radius(7)),
			style.Hover(style.Background(p.selected))).
			Label(func() string {
				if compact() {
					return text()
				}
				return "查看归档"
			}).Tooltip(text).OnClick(func() {
			s.markReadingInteraction()
			// Default page selection is not an explicit task visit.
			s.switchTaskIndexCategory(!archived)
		}).Children(func() {
			ui.Show(func() bool { return !textOnly() }, func() { icon("archive", 18, p.blue) })
			ui.Show(func() bool { return !compact() }, func() {
				ui.Text(func() string {
					if textOnly() {
						return "查看归档"
					}
					return text()
				}).Style(style.FontSize(14), style.TextColor(p.blue), style.NoWrap(true))
			})
		})
		ui.Show(showBatch.Get, func() {
			ui.Box().Style(style.Width(1), style.Height(14), style.Background(p.line))
			ui.ButtonBase().Key("task-index-archive-completed").Label("批量归档已结束任务").Tooltip("批量归档已结束任务").
				Style(style.Height(32), style.Padding(0, 6), style.Align(style.Center), style.Justify(style.Center),
					style.Radius(7), style.Hover(style.Background(p.selected))).
				Disabled(func() bool {
					_ = shell.changes.Get()
					return s.busy || s.loading || s.dialogOpen || s.backend == nil
				}).OnClick(func() {
				s.openCompletedTaskArchive(state)
				s.refreshDesktop()
			}).Children(func() {
				ui.Text("批量归档").Style(style.FontSize(13), style.TextColor(p.muted), style.NoWrap(true))
			})
		})
	})
}

// The cached projection remains the authority for filtering and grouping. The
// visible list keeps rows by task key when their position or neighbors change.
func (s *app) taskIndexEntries(state *taskIndexBrowsingState, archived bool) []taskIndexEntry {
	rows := s.taskIndexRows(archived)
	state.visibleRows = rows
	s.prepareTaskIndexHandles(state, archived)
	catalog := s.taskUnit.taskCatalog()
	entries := make([]taskIndexEntry, 0, len(rows))
	for _, index := range rows {
		entries = append(entries, taskIndexEntry{key: catalog.keys[index], id: s.taskUnit.state.tasks[index].id})
	}
	return entries
}

func (s *app) publishTaskIndex() {
	archived := s.page == "archive"
	if !archived && s.page != "tasks" && s.page != "materials" {
		return
	}
	state := s.taskIndexBrowsingFor(archived)
	view := state.view
	if view == nil {
		return
	}
	view.search.Set(state.search)
	s.taskIndexRows(archived)
	if view.entriesFor != state.projection.key {
		view.items.Set(s.taskIndexEntries(state, archived))
		view.entriesFor = state.projection.key
	}
	s.revealTaskIndexRow(state, view)
}

func (s *app) taskIndexList(p palette, state *taskIndexBrowsingState, view *taskIndexView) {
	c := ui.Current()
	shell := s.desktopState()
	list := ui.List(view.items, func(row taskIndexEntry) string { return row.key }, func(row taskIndexEntry, _ ui.ListRow) {
		heading := ui.NewMemo(func() taskIndexGroupHeading {
			_ = shell.changes.Get()
			position, ok := state.projection.keyPositions[row.key]
			if !ok {
				return taskIndexGroupHeading{}
			}
			return state.projection.headings[state.projection.rows[position]]
		})
		ui.Column().Style(style.Width(style.Fill), style.Gap(0)).Children(func() {
			ui.Show(func() bool { return heading.Get().count > 0 }, func() {
				listGroupHeading(p, "task-group-heading", func() string {
					current := heading.Get()
					return fmt.Sprintf("%s · %d", taskIndexGroupTitles[current.group], current.count)
				})
			})
			s.taskIndexTask(p, state, view, row)
		})
	}).EstimatedRowHeight(taskIndexRowHeight).Label("任务列表").Style(
		style.Grow(1), style.MinHeight(0), style.Padding(taskIndexListPadding), style.Gap(taskIndexListGap),
	)
	list.Element.Key("task-index-" + s.page).TrackScroll(state.scroll)
	view.list = list
	ui.OnCleanup(func() {
		if view.list == list {
			view.list = nil
		}
	})
	c.Post(func() { s.revealTaskIndexRow(state, view) })
}

func (s *app) taskIndexEmpty(p palette, state *taskIndexBrowsingState, view *taskIndexView) {
	shell := s.desktopState()
	needsRoot := func() bool {
		_ = shell.changes.Get()
		return !view.archived && s.profileNeedsTaskRoot()
	}
	ui.ScrollView().Key("task-index-empty-"+s.page).Style(style.Grow(1), style.MinHeight(0), style.Padding(8)).Children(func() {
		ui.Show(needsRoot, func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Gap(8)).Children(func() {
				label("请先选择存放研发任务的目录。", 12, p.muted).Style(style.Width(style.Fill), style.Wrap(true))
				ui.Button("选择任务目录").Key("task-index-choose-directory").Disabled(func() bool {
					_ = shell.changes.Get()
					return s.busy || s.backend == nil || s.dialogOpen || s.settingsUnit.state.settingsPickerBusy
				}).OnClick(func() {
					defer s.refreshDesktop()
					s.pickProfileTaskRoot()
				})
			})
		}, func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(24, 12), style.Gap(8), style.Align(style.Center), style.Justify(style.Center)).
				Children(func() {
					ui.Text(func() string {
						switch {
						case strings.TrimSpace(view.search.Get()) != "":
							return "没有匹配的任务\n试试其他关键词，或清除搜索。"
						case view.archived:
							return "还没有已归档任务。"
						default:
							return "还没有任务\n点击上方“新建任务”开始，也可从需求列表创建。"
						}
					}).Style(style.FontSize(12), style.TextColor(p.muted), style.Width(style.Fill), style.Wrap(true))
				})
		})
	})
}

func (s *app) taskIndexToolbar(p palette, state *taskIndexBrowsingState, view *taskIndexView) {
	shell := s.desktopState()
	compact := s.taskIndexCompactBinding
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(10, 8), style.Gap(7)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(4), style.Align(style.Center),
			style.When(compact, style.Gap(2))).Children(func() {
			input := ui.TextInput(view.search).Placeholder(func() string {
				width := shell.shownListWidth.Get()
				if width > 0 && width < 210 {
					return "搜索"
				}
				if width > 0 && width < 250 {
					return "搜索任务或需求"
				}
				return "搜索任务、需求或编号"
			})
			input.OnSubmit(func() {
				if len(state.visibleRows) > 0 {
					s.openTaskIndex(state.visibleRows[0])
					s.focusTaskIndexRow(state, 0)
				}
			})
			search := input.Key("task-index-search-"+s.page).
				Style(style.Grow(1), style.MinWidth(0), style.Height(34), style.Background(p.surface),
					style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7),
					style.When(compact, style.Padding(0, 4))).
				Label("搜索任务").Tooltip("支持任务名、需求标题、需求编号、服务名和分支名")
			search.Ref(&state.searchInput).FocusBind(view.focus, "search")
			search.OnShortcut(0, ui.KeyEscape, func() { s.clearTaskIndexSearch(state) })
			search.OnShortcut(0, ui.KeyDown, func() { s.focusTaskIndexRow(state, 0) })
			search.OnShortcut(0, ui.KeyUp, func() { s.focusTaskIndexRow(state, len(state.visibleRows)-1) })
			ui.Show(func() bool { return view.search.Get() != "" && !compact() }, func() {
				ui.ButtonBase().Key("task-index-clear-search").Style(style.Width(26), style.Height(28),
					style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center), style.Radius(6),
					style.Hover(style.Background(p.side))).Label("清除任务搜索").Tooltip("清除搜索 (Esc)").
					OnClick(func() { s.clearTaskIndexSearch(state) }).Children(func() { icon("close", 15, p.muted) })
			})
			action := func(key, image, name string) ui.Element {
				return iconButton(key, image, name, p).Style(style.Width(30), style.Height(34), style.NoShrink(true),
					style.When(compact, style.Width(24)), style.Hover(style.Background(p.selected))).FocusRing(true)
			}
			ui.Show(func() bool {
				_ = shell.changes.Get()
				return s.page == "tasks" && s.backend != nil && len(s.taskUnit.state.tasks) > 0
			}, func() {
				refreshing := func() bool {
					_ = shell.changes.Get()
					return s.requirementUnit.state.taskStatusRefresh.manualRefreshRunning()
				}
				refreshText := func() string {
					if refreshing() {
						return "正在刷新需求状态"
					}
					return "刷新全部需求状态"
				}
				action("task-index-refresh-status", "refresh", "刷新全部需求状态").
					Label(refreshText).Tooltip(refreshText).Disabled(refreshing).OnClick(func() {
					s.startTaskRequirementStatusRefresh()
					s.refreshDesktop()
				})
			})
			ui.Show(func() bool {
				_ = shell.changes.Get()
				return s.page == "tasks" && !s.profileNeedsTaskRoot()
			}, func() {
				action("task-index-create", "plus", "新建任务").
					Disabled(func() bool {
						_ = shell.changes.Get()
						return s.busy || s.backend == nil || s.dialogOpen
					}).Tooltip("新建任务，需求和服务都可以不选").OnClick(func() {
					defer s.refreshDesktop()
					s.openTaskCreateForm("新建任务", "", "")
				})
			})
		})
		if view.archived {
			s.taskIndexArchiveBatchToolbar(p, state)
		} else {
			s.renderCompletedTaskArchive(p, state)
		}
		navigationError := ui.NewMemo(func() string {
			_ = shell.changes.Get()
			return s.taskNavigationFor().error
		})
		ui.Show(func() bool { return navigationError.Get() != "" }, func() {
			label("任务导航偏好未保存", 11, p.danger).Style(style.Width(style.Fill), style.SingleLine(true)).
				Tooltip(navigationError)
		})
	})
}

func (s *app) taskIndexArchiveBatchToolbar(p palette, state *taskIndexBrowsingState) {
	shell := s.desktopState()
	selection := func() bool {
		_ = shell.changes.Get()
		return state.archiveBatchSelecting
	}
	ready := func() bool {
		_ = shell.changes.Get()
		return !s.busy
	}
	allVisibleSelected := func() bool {
		_ = shell.changes.Get()
		if len(state.visibleRows) == 0 {
			return false
		}
		for _, index := range state.visibleRows {
			if _, selected := state.archiveBatchSelected[archiveBatchTaskKey(s.taskUnit.state.tasks[index])]; !selected {
				return false
			}
		}
		return true
	}
	ui.Row().Key("archive-batch-toolbar").Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
		ui.Show(selection, func() {
			ui.Text(func() string {
				_ = shell.changes.Get()
				text := fmt.Sprintf("已选 %d 项", len(state.archiveBatchSelected))
				if count := s.archiveBatchSelectedOutsideSearch(state); count > 0 {
					text += fmt.Sprintf(" · 搜索外 %d 项", count)
				}
				return text
			}).Style(style.FontSize(11), style.TextColor(p.muted), style.Grow(1), style.MinWidth(0), style.Wrap(true))
			archiveBatchButton("archive-batch-select-results", func() string {
				if allVisibleSelected() {
					return "取消选择搜索结果"
				}
				return "全选搜索结果"
			}, p, func() bool {
				return ready() && len(state.visibleRows) > 0
			}).OnClick(func() {
				defer s.refreshDesktop()
				s.setArchiveBatchSearchResultsSelected(state.visibleRows, !allVisibleSelected())
			})
			archiveBatchButton("archive-batch-delete", func() string { return "删除所选" }, p, func() bool {
				return ready() && len(state.archiveBatchSelected) > 0 && s.backend != nil
			}).OnClick(func() {
				defer s.refreshDesktop()
				if !s.busy && s.backend != nil {
					if selected := s.orderedArchiveBatchSelection(state); len(selected) > 0 {
						s.openArchiveBatchDelete(selected)
					}
				}
			})
			archiveBatchButton("archive-batch-cancel", func() string { return "取消" }, p, func() bool { return true }).OnClick(func() {
				s.clearArchiveBatchSelection()
				s.refreshDesktop()
			})
		}, func() {
			archiveBatchButton("archive-batch-select", func() string { return "批量选择" }, p, ready).OnClick(func() {
				state.archiveBatchSelecting = true
				state.archiveBatchSelected = make(map[string]task)
				s.refreshDesktop()
			})
		})
	})
}

func archiveBatchButton(key string, text func() string, p palette, enabled func() bool) ui.Element {
	return ui.ButtonBase().Key(key).Label(text).Disabled(func() bool { return !enabled() }).Style(
		style.Direction(style.Horizontal), style.Height(30), style.NoShrink(true), style.Padding(0, 9),
		style.Gap(5), style.Radius(7), style.When(enabled, style.Hover(style.Background(p.side))),
	).Children(func() {
		ui.Text(text).Style(style.FontSize(12), style.TextColor(p.muted),
			style.When(enabled, style.TextColor(p.blue)), style.NoWrap(true))
	})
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

func (s *app) clearTaskIndexSearch(state *taskIndexBrowsingState) {
	state.search = ""
	state.scroll.ScrollTo(0, 0)
	state.searchInput.Focus()
	s.markReadingInteraction()
	s.refreshDesktop()
}

func (s *app) prepareTaskIndexHandles(state *taskIndexBrowsingState, archived bool) {
	catalog := s.taskUnit.taskCatalog()
	if state.handlesValid && state.handlesRevision == s.taskUnit.state.tasksRevision {
		return
	}
	state.handlesValid, state.handlesRevision = true, s.taskUnit.state.tasksRevision
	valid := make(map[string]bool)
	for _, index := range s.taskUnit.activeTasks(archived) {
		valid[catalog.keys[index]] = true
	}
	for key := range state.rowHandles {
		if !valid[key] {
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

func (s *app) focusTaskIndexRow(state *taskIndexBrowsingState, position int) {
	if position < 0 || position >= len(state.visibleRows) {
		return
	}
	key := s.taskUnit.taskCatalog().keys[state.visibleRows[position]]
	state.revealTaskKey, state.pendingFocusKey = key, key
	s.markReadingInteraction()
	if view := state.view; view != nil {
		view.focus.Set(key)
		s.revealTaskIndexRow(state, view)
	}
}

func (s *app) revealTaskIndexRow(state *taskIndexBrowsingState, view *taskIndexView) {
	if state.view != view || view.list == nil || !view.list.Valid() || state.revealTaskKey == "" {
		return
	}
	key := state.revealTaskKey
	if position, ok := state.projection.keyPositions[key]; ok {
		view.list.ScrollTo(position, 0)
		state.revealTaskKey = ""
	}
}

func (s *app) taskIndexEntryTask(entry taskIndexEntry) task {
	catalog := s.taskUnit.taskCatalog()
	index, exists := catalog.byID[entry.id]
	if !exists || catalog.keys[index] != entry.key {
		return task{}
	}
	return s.taskUnit.state.tasks[index]
}

func (s *app) taskIndexTask(p palette, state *taskIndexBrowsingState, view *taskIndexView, entry taskIndexEntry) {
	c := ui.Current()
	shell := s.desktopState()
	key := entry.key
	item := func() task { return s.taskIndexEntryTask(entry) }
	name := ui.NewMemo(func() string {
		_ = shell.changes.Get()
		return item().title
	})
	pendingApproval := ui.NewMemo(func() int {
		_ = shell.changes.Get()
		if state.archiveBatchSelecting {
			return 0
		}
		return len(s.pendingWorktreeRequestsFor(item()))
	})
	availableForWork := func() float32 {
		width := shell.shownListWidth.Get()
		if pendingApproval.Get() > 0 && width > 0 {
			width = max(1, width-26)
		}
		return width
	}
	work := ui.NewMemo(func() taskWorkDisplay {
		_ = shell.changes.Get()
		return view.work.Get()[dashboardTarget(item())].fit(availableForWork())
	})
	priority := ui.NewMemo(func() string {
		_ = shell.changes.Get()
		prefix, _ := splitRequirementCardTitle(s.taskRequirementDetailTitle(item()))
		return requirementCardPriority(prefix)
	})
	selected := func() bool {
		route := shell.route.Get()
		return route.taskID == entry.id && route.taskCreatedAt == item().createdAt
	}
	status := ui.NewMemo(func() string {
		_ = shell.changes.Get()
		if value := s.taskRequirementStatus(item()); value != "" {
			return value
		}
		return "未标记"
	})
	pinned := func() bool {
		_ = shell.changes.Get()
		return s.taskNavigationFor().pinned[key]
	}
	hovered := ui.NewSignal(false)
	chat := s.newTaskCodexShortcut()
	var element ui.Element
	hasChat := func() bool {
		_ = shell.changes.Get()
		return chat != nil && !state.archiveBatchSelecting && item().path != ""
	}
	showChat := func() bool {
		return hasChat() && (hovered.Get() || element.FocusVisible() || chat.trigger.FocusVisible() || chat.busy.Get() || chat.open.Get())
	}
	available := func() float32 {
		return availableForWork() - work.Get().reserved
	}
	chatBelow := func(limit float32) bool {
		width := available()
		// Keep the trailing badges under the pointer when the shortcut appears.
		return width > 0 && width < limit && (showChat() || (work.Get().reserved > 0 && hasChat()))
	}
	hidePriority := func() bool {
		return chatBelow(140) || (work.Get().reserved > 0 && available() < taskListPaneMinWidth)
	}
	compact := func() bool {
		width := available()
		return (width > 0 && width < 160) || (width > 0 && width < taskPriorityCompactWidth && priority.Get() != "") ||
			chatBelow(180) || (pinned() && chatBelow(taskPriorityCompactWidth))
	}
	background := func() style.Color {
		if selected() {
			return p.selected
		}
		if hovered.Get() {
			return p.side
		}
		return style.Transparent
	}
	row := ui.Row().Key("task-row-"+key).Style(style.Width(style.Fill), style.MinWidth(0),
		style.Height(taskIndexRowHeight), style.Radius(8), style.Align(style.Center), style.Background(background)).
		OnHover(hovered.Set)
	row.Children(func() {
		ui.Show(selected, func() {
			ui.Box().Style(style.Width(1), style.Height(style.Fill), style.Background(p.blue))
		})
		openTask := func() {
			if position, ok := state.projection.keyPositions[key]; ok {
				s.openTaskIndex(state.visibleRows[position])
			}
		}
		gap := style.Of(style.Gap(8), style.When(func() bool { return chatBelow(256) }, style.Gap(4)),
			style.When(compact, style.Gap(3)))
		// Expose the task and Codex as sibling buttons. A button's children
		// are presentation-only in the native accessibility tree.
		ui.Row().Role(ui.RoleNone).Label(name).OnClick(openTask).Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill),
			style.Align(style.Center), gap, style.Padding(0, 8), style.When(compact, style.Padding(0, 4))).Children(func() {
			button := ui.ButtonBase().Key("task-"+key).Ref(&element).FocusBind(view.focus, key).
				Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Radius(7), gap).
				OnClick(openTask).Label(name).Description(func() string {
				var description string
				if compact() {
					description = "状态：" + status.Get()
				}
				if hidePriority() && priority.Get() != "" {
					description = priority.Get() + "；" + description
				}
				if pinned() {
					if description == "" {
						return "已置顶"
					}
					return "已置顶；" + description
				}
				return description
			})
			state.rowHandles[key] = &element
			ui.OnCleanup(func() {
				if state.rowHandles[key] == &element {
					delete(state.rowHandles, key)
				}
			})
			button.Children(func() {
				// At the minimum pane width keep the task name readable.
				// The group heading and accessible description retain the pin and priority.
				ui.Show(func() bool { return pinned() && !(chatBelow(160) && showChat()) }, func() {
					ui.Icon(icons["pin"]).Style(style.Width(16), style.Height(16), style.NoShrink(true), style.TextColor(p.blue),
						style.When(compact, style.Width(12), style.Height(12))).
						Role(ui.RoleImage).Label(func() string { return "已置顶：" + name.Get() }).Tooltip("已置顶")
				})
				ui.Text(name).Style(style.FontSize(14), style.TextColor(p.text), style.Grow(1), style.MinWidth(48),
					style.SingleLine(true), style.When(selected, style.FontWeight(600)),
					style.When(compact, style.MinWidth(0)))
			})
			button.OnFocus(func(in bool) {
				if in && state.pendingFocusKey == key {
					state.pendingFocusKey = ""
				}
			})
			// Direction keys move focus only. Normal activation changes selection.
			button.OnShortcut(0, ui.KeyUp, func() {
				if position, ok := state.projection.keyPositions[key]; ok {
					if position == 0 {
						state.searchInput.Focus()
					} else {
						s.focusTaskIndexRow(state, position-1)
					}
				}
			})
			button.OnShortcut(0, ui.KeyDown, func() {
				if position, ok := state.projection.keyPositions[key]; ok {
					s.focusTaskIndexRow(state, position+1)
				}
			})
			button.OnShortcut(0, ui.KeyHome, func() { s.focusTaskIndexRow(state, 0) })
			button.OnShortcut(0, ui.KeyEnd, func() { s.focusTaskIndexRow(state, len(state.visibleRows)-1) })
			button.OnShortcut(0, ui.KeyEscape, func() { state.searchInput.Focus() })
			s.taskCodexButton(chat, p, row, entry, state, compact, showChat)
			ui.DynamicOn(pendingApproval.Get, func(count int) {
				if count == 0 {
					return
				}
				text := worktreeReviewCountText(count)
				ui.ButtonBase().Key("task-worktree-approval-"+key).Label(text).Tooltip(text).
					Style(style.Height(24), style.NoShrink(true), style.Align(style.Center), style.Radius(8),
						style.FocusVisible(style.BorderWidth(1), style.BorderColor(p.blue))).
					OnClick(func() {
						target := item()
						s.openWorktreeNotice(worktreeOwner(target), s.pendingWorktreeRequestsFor(target))
					}).Children(func() { worktreeReviewCountBadge(p, count) })
			})
			ui.DynamicOn(work.Get, func(counts taskWorkDisplay) {
				counts.blockers.render(p.amber, p.amberBg, counts.mode)
				counts.plans.render(p.purple, p.purpleBg, counts.mode)
			})
			ui.DynamicOn(func() string {
				if hidePriority() {
					return ""
				}
				return priority.Get()
			}, func(grade string) { requirementCardPriorityBadge(p, grade) })
			ui.Show(compact, func() {
				ui.Box().Key("task-status-dot").Style(style.Width(8), style.Height(8), style.NoShrink(true),
					style.Radius(4), style.Background(func() style.Color {
						_, fg := workItemStatusColors(status.Get(), p)
						return fg
					})).Label(status).Tooltip(status)
			}, func() {
				taskIndexStatus(status.Get, p)
			})
		})
		ui.Show(func() bool {
			_ = shell.changes.Get()
			return state.archiveBatchSelecting && item().archived
		}, func() {
			selected := func() bool {
				_, found := state.archiveBatchSelected[archiveBatchTaskKey(item())]
				return found
			}
			checked := ui.NewSignal(selected())
			ui.Watch(func() bool {
				_ = shell.changes.Get()
				return selected()
			}, func(value, _ bool) { checked.Set(value) })
			ui.Watch(checked.Get, func(value, _ bool) {
				if value != selected() {
					s.setArchiveBatchTaskSelected(item(), value)
					s.refreshDesktop()
				}
			})
			ui.Checkbox(checked, "").Key("archive-batch-task-" + key).Style(style.NoShrink(true)).
				Label(func() string { return "选择已归档任务：" + name.Get() }).
				Tooltip(func() string { return "选择任务：" + name.Get() }).
				Disabled(func() bool {
					_ = shell.changes.Get()
					return s.busy || archiveBatchTaskKey(item()) == ""
				})
		})
	})
	row.ContextMenu(func(menu *ui.Menu) { s.taskContextMenu(c, item(), menu) })
}

func (s *app) taskIndexCompact() bool {
	width := s.taskListPaneLayout().width
	return width > 0 && width < 160
}

func (s *app) taskIndexCompactBinding() bool {
	width := s.desktopState().shownListWidth.Get()
	return width > 0 && width < 160
}

func taskIndexStatus(text func() string, p palette) {
	ui.Box().Style(style.Shrink(1), style.MinWidth(0), style.MaxWidth(96), style.Padding(2, 7), style.Radius(20),
		style.BorderWidth(1), style.BorderColor(p.line), style.Overflow(style.Clip),
		style.Background(func() style.Color {
			bg, _ := workItemStatusColors(text(), p)
			return bg
		})).Tooltip(text).Children(func() {
		ui.Text(text).Style(style.FontSize(11), style.MinWidth(0), style.SingleLine(true),
			style.TextColor(func() style.Color {
				_, fg := workItemStatusColors(text(), p)
				return fg
			}))
	})
}

func (s *app) taskRequirementStatus(t task) string {
	if strings.TrimSpace(t.requirementURL) != "" {
		state := s.taskRequirementMetadataFor(t)
		switch state.Status {
		case requirementMetadataLoading:
			if state.Metadata.Status != nil {
				return *state.Metadata.Status
			}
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
