package desktop

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type workspaceReviewFocusReturn struct {
	Key           string
	TaskID        string
	TaskPath      string
	TaskCreatedAt string
	Page          string
	Tab           int
	ByPointer     bool
}

func (s *app) workspaceReviewPageVisible() bool {
	state := s.workspaceUnit.state.workspaceHistory
	if state == nil || state.Mode != "review" || !state.Open || (s.page != "tasks" && s.page != "archive") {
		return false
	}
	t := s.taskUnit.currentTask()
	if t.id != state.TaskID || t.path == "" || t.path != s.workspaceReviewTaskPath(state.TaskID) || (s.page == "archive") != t.archived {
		return false
	}
	if state.TaskPath != "" && state.TaskPath != t.path || state.TaskCreatedAt != "" && state.TaskCreatedAt != t.createdAt {
		return false
	}
	if state.RepositorySessionKey != "" && state.RepositorySessionKey != workspaceReviewRepositoryKey(s.snapshot.Home, state.Path) {
		return false
	}
	for _, item := range t.workspaces {
		if item.ServiceID == state.ServiceID && item.ModuleID == state.ModuleID &&
			workspaceHealthPathKey(item.Path) == workspaceHealthPathKey(state.Path) {
			return true
		}
	}
	return false
}

func (s *app) workspaceReviewTaskPath(taskID string) string {
	if taskID == "" {
		return ""
	}
	for _, item := range s.taskUnit.state.tasks {
		if item.id == taskID {
			return item.path
		}
	}
	return ""
}

func (s *app) restoreWorkspaceReviewFocus(openerKey string, opener ui.Element) {
	pending := s.workspaceUnit.state.workspaceReviewFocusReturn
	if pending == nil {
		return
	}
	t := s.taskUnit.currentTask()
	if s.page != pending.Page || s.tab != pending.Tab || t.id != pending.TaskID || t.path != pending.TaskPath || t.createdAt != pending.TaskCreatedAt {
		s.workspaceUnit.state.workspaceReviewFocusReturn = nil
		return
	}
	if state := s.workspaceUnit.state.workspaceHistory; state != nil && state.Open {
		return
	}
	if pending.Key == openerKey {
		opener.AutoFocus(ui.FocusOptions{WithoutIndicator: pending.ByPointer, PreventScroll: true})
		s.workspaceUnit.state.workspaceReviewFocusReturn = nil
	}
}

func (s *app) renderWorkspaceReviewPage(p palette) {
	c := ui.Current()
	state := s.workspaceUnit.state.workspaceHistory
	if !s.workspaceReviewPageVisible() {
		return
	}
	t := s.taskUnit.currentTask()
	item, exists := workspaceReviewWorkspace(t, state)
	if !exists {
		return
	}
	serviceName, moduleName := s.workspaceNames(t.groupID, item)
	title := firstNonEmpty(serviceName, item.ServiceID)
	if moduleName != "" && moduleName != serviceName {
		title += " · " + moduleName
	}
	branch := s.workspaceDisplayBranch(item, firstNonEmpty(item.Branch, item.Record.Branch, "未知分支"))
	width := func() float32 { return c.Size().Get().Width }
	key := workspaceReviewKey(state)
	changes := state.historyChanges()

	ui.Shortcut(0, ui.KeyEscape, func() {
		if s.overflowMenus != nil && s.overflowMenus.openKey != "" {
			return
		}
		if state.CommitPickerOpen {
			state.CommitPickerOpen = false
			state.publishHistoryView()
			return
		}
		if state.FileNavigation != nil && state.FileNavigation.Query != "" {
			state.FileNavigation.setQuery(state, "")
			return
		}
		s.backWorkspaceReview(state, false)
	})

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Padding(8), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(44), style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			back := ui.ButtonBase().Key(key+"-back").Style(
				style.Direction(style.Horizontal), style.Height(34), style.Padding(0, 10), style.Gap(6), style.Radius(9),
				style.Hover(style.Background(p.soft)),
			).Label("返回任务").Tooltip("返回任务列表").FocusRing(true)
			back.Children(func() {
				icon("chevron-left", 16, p.text)
				label("返回", 12, p.text).Style(style.NoWrap(true))
			})
			back.OnClick(func() { s.backWorkspaceReview(state, c.PointerInteraction()) })
			ui.Box().Style(style.Width(1), style.Height(22), style.Background(p.line))
			workspaceReviewHeading(p, title, branch, branch)
			ui.Row().Key(key+"-tools").Style(style.NoShrink(true), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Role(ui.RoleToolbar).Label("差异比较工具栏").Children(func() {
				s.renderWorkspaceReviewComparisonControls(p, state, key, width)
				ui.DynamicOn(func() bool {
					changes.Get()
					return state.FilesLoading || state.HistoryLoading || state.PreviewLoading
				}, func(loading bool) {
					iconButtonRunning(key+"-refresh", "refresh", "刷新差异", p, loading, loading).
						OnClick(func() { s.refreshWorkspaceReview(state) })
				})
				s.overflowMenu(p, key+"-more", "更多审阅操作", false, func(menu *overflowMenuBuilder) {
					s.workspaceReviewMenu(menu, state, t, item)
				})
			})
		})
		ui.DynamicOn(func() string { changes.Get(); return state.Error }, func(problem string) {
			if problem == "" {
				return
			}
			ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Padding(8, 10), style.Radius(8), style.Background(p.amberBg), style.Align(style.Center)).Children(func() {
				label(problem, 12, p.danger).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true))
				action(key+"-comparison-retry", "refresh", "重试差异", p, false).Disabled(func() bool {
					changes.Get()
					return state.FilesLoading || state.PreviewLoading || state.CompareMode == workspaceReviewCommits && len(state.CommitHashes) == 0
				}).OnClick(func() { s.retryWorkspaceReviewComparison(state) })
			})
		})
		ui.Show(func() bool {
			changes.Get()
			return state.CompareMode == workspaceReviewCommits && !state.CommitPickerOpen
		}, func() { s.renderWorkspaceHistoryPageError(p, state, key) })
		s.renderWorkspaceReviewFiles(p, state, key, width()-16)
	})
}

func (s *app) workspaceReviewMenu(menu *overflowMenuBuilder, state *workspaceHistoryState, t task, item application.Workspace) {
	active := func() bool { return s.workspaceUnit.state.workspaceHistory == state && s.workspaceReviewPageVisible() }
	if state.CompareMode == workspaceReviewMainline {
		menu.Item("include-working-tree", "包含本地未提交").Icon("check").Checked(state.IncludeWorkingTree).OnChoose(func() {
			if active() && state.CompareMode == workspaceReviewMainline {
				s.saveWorkspaceReviewSelection(state)
				state.IncludeWorkingTree = !state.IncludeWorkingTree
				s.readWorkspaceReviewFiles(state)
			}
		})
	}
	if state.CompareMode == workspaceReviewCommits && len(state.CommitHashes) > 0 {
		menu.Item("simulate-on-mainline", "模拟应用到主分支").Icon("check").Checked(state.SimulateOnMainline).OnChoose(func() {
			if active() && state.CompareMode == workspaceReviewCommits && len(state.CommitHashes) > 0 {
				s.saveWorkspaceReviewSelection(state)
				state.SimulateOnMainline = !state.SimulateOnMainline
				s.readWorkspaceReviewFiles(state)
			}
		})
	}
	menu.Separator()
	workspaceReviewFileViewMenuItem(menu, state, func() { s.saveWorkspaceReviewSelection(state) })
	menu.Separator()
	menu.Item("open-folder", "打开工作区目录").Icon("folder").OnChoose(func() {
		if active() {
			s.act("system.open", t.id, item.ServiceID, item.ModuleID, item.Path, "", map[string]any{"desktopSystemOpenDirectory": true})
		}
	})
	menu.Item("terminal", "在终端中打开").Icon("terminal").OnChoose(func() {
		if active() {
			s.act("system.terminal", t.id, item.ServiceID, item.ModuleID, item.Path, "", nil)
		}
	})
}

func workspaceReviewHeading(p palette, title, subtitle, subtitleTooltip string) {
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
		label(title, 14, p.text).Style(style.FontWeight(600), style.SingleLine(true)).Tooltip(title)
		label(subtitle, 11, p.muted).Style(style.SingleLine(true)).Tooltip(subtitleTooltip)
	})
}

func workspaceReviewFileViewMenuItem(menu *overflowMenuBuilder, state *workspaceHistoryState, after ...func()) {
	view, key, title := "flat", "file-view-flat", "按相对路径平铺"
	if state.FileView == "flat" {
		view, key, title = "tree", "file-view-tree", "按目录树排列"
	}
	menu.Item(key, title).Icon("folder").OnChoose(func() {
		state.FileView = view
		for _, change := range after {
			change()
		}
		state.publishHistoryView()
	})
}

func (s *app) renderWorkspaceReviewFiles(p palette, state *workspaceHistoryState, key string, width float32) {
	changes := state.historyChanges()
	row := ui.Row().Key(key+"-file-review").Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch))
	rowSize := row.Size()
	currentWidth := func() float32 {
		if measured := rowSize.Get().Width; measured > 0 {
			return measured
		}
		return width
	}
	clamp := func(left float32) float32 { return min(max(185, left), max(185, currentWidth()-424)) }
	leftWidth := func() float32 {
		changes.Get()
		if state.LeftCollapsed {
			return 38
		}
		if state.LeftWidth <= 0 {
			return clamp(260)
		}
		return clamp(state.LeftWidth)
	}
	row.Children(func() {
		ui.Column().Style(style.Width(leftWidth), style.NoShrink(true), style.MinWidth(0), style.MinHeight(0), style.Background(p.side), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12), style.Overflow(style.Clip)).Children(func() {
			s.renderWorkspaceReviewFileList(p, state, key)
		})
		held := ui.NewSignal(false)
		hovered := ui.NewSignal(false)
		var pressX, pressWidth float32
		resize := func(value float32) {
			if !state.LeftCollapsed {
				state.LeftWidth = clamp(value)
				state.publishHistoryView()
			}
		}
		handle := ui.Box().Key(key+"-resize").Style(style.Width(8), style.Height(style.Fill), style.Cursor(style.CursorResizeEW), style.Align(style.Center)).
			Focusable().Role(ui.RoleSplitter).Label("拖动调整文件列表宽度").Tooltip("拖动调整文件列表宽度")
		handle.OnHover(hovered.Set).OnPointer(func(event ui.PointerEvent) {
			switch event.Kind {
			case ui.PointerPress:
				if !state.LeftCollapsed && event.Button == 0 {
					pressX, pressWidth = event.Window.X, leftWidth()
					held.Set(true)
				}
			case ui.PointerMove:
				if held.Peek() {
					resize(pressWidth + event.Window.X - pressX)
				}
			case ui.PointerRelease, ui.PointerCancel:
				held.Set(false)
			}
		}).OnShortcut(0, ui.KeyLeft, func() { resize(leftWidth() - 12) }).
			OnShortcut(0, ui.KeyRight, func() { resize(leftWidth() + 12) })
		handle.Children(func() {
			ui.Box().Style(style.Width(2), style.Height(style.Fill), style.Margin(14, 0), style.Background(p.line),
				style.When(func() bool { return hovered.Get() || held.Get() }, style.Background(p.blue)))
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12), style.Overflow(style.Clip), style.Padding(8), style.Gap(7)).Children(func() {
			s.renderWorkspaceReviewPreview(p, state, key, func() float32 { return currentWidth() - leftWidth() - 8 - 18 })
		})
	})
}

func (s *app) renderWorkspaceReviewComparisonControls(p palette, state *workspaceHistoryState, key string, width func() float32) {
	c := ui.Current()
	changes := state.historyChanges()
	title := func() string {
		changes.Get()
		switch state.CompareMode {
		case workspaceReviewUncommitted:
			return "本地未提交"
		case workspaceReviewCommits:
			return "提交范围"
		default:
			return "整体差异"
		}
	}
	ui.Show(func() bool { return width() >= 1050 }, func() {
		ui.Row().Style(style.Gap(3), style.Align(style.Center)).Children(func() {
			for _, mode := range []struct{ key, title, value string }{
				{"mainline", "整体差异", workspaceReviewMainline},
				{"uncommitted", "本地未提交", workspaceReviewUncommitted},
				{"commits", "提交范围", workspaceReviewCommits},
			} {
				workspaceReviewModeChoice(key+"-mode-"+mode.key, mode.title, func() bool {
					changes.Get()
					return state.CompareMode == mode.value
				}, p, func() { s.setWorkspaceReviewMode(state, mode.value) })
			}
		})
	}, func() {
		selection := ui.NewSignal(title())
		ui.Watch(title, func(next, _ string) { selection.Set(next) })
		var comparisonSelector ui.Element
		ui.Select(selection, []string{"整体差异", "本地未提交", "提交范围"}).Key(key+"-compare-mode").Ref(&comparisonSelector).
			Style(style.Width(112), style.Height(32), style.FontSize(12)).Label("比较模式").Tooltip("选择差异比较模式").
			OnChange(func() {
				mode := map[string]string{"整体差异": workspaceReviewMainline, "本地未提交": workspaceReviewUncommitted, "提交范围": workspaceReviewCommits}[selection.Peek()]
				if mode == workspaceReviewCommits && state.CompareMode != mode && len(state.CommitHashes) == 0 {
					// The selector is handing focus directly from its options to a second popup.
					comparisonSelector.Focus(ui.FocusOptions{WithoutIndicator: c.PointerInteraction(), PreventScroll: true})
				}
				s.setWorkspaceReviewMode(state, mode)
			})
	})
	ui.Show(func() bool { changes.Get(); return state.CompareMode == workspaceReviewCommits }, func() {
		s.renderWorkspaceReviewCommitPicker(p, state, key)
	})
	scopeWidth := func() float32 {
		switch value := width(); {
		case value < 800:
			return 88
		case value < 1050:
			return 150
		default:
			return 200
		}
	}
	summary := func() string { changes.Get(); display, _ := workspaceReviewComparisonSummary(state); return display }
	tooltip := func() string { changes.Get(); _, help := workspaceReviewComparisonSummary(state); return help }
	ui.Box().Key(key+"-comparison-scope").Style(style.Width(scopeWidth), style.Height(32), style.MinWidth(0), style.Align(style.Center), style.Justify(style.Center)).
		Label("比较范围").Description(tooltip).Tooltip(tooltip).Children(func() {
		ui.Text(summary).Style(style.TextColor(p.muted), style.FontSize(11), style.Width(style.Fill), style.MinWidth(0), style.SingleLine(true)).Tooltip(tooltip)
	})
}

func workspaceReviewWorkspace(t task, state *workspaceHistoryState) (application.Workspace, bool) {
	if state == nil {
		return application.Workspace{}, false
	}
	for _, item := range t.workspaces {
		if item.ServiceID == state.ServiceID && item.ModuleID == state.ModuleID &&
			workspaceHealthPathKey(item.Path) == workspaceHealthPathKey(state.Path) {
			return item, true
		}
	}
	return application.Workspace{}, false
}

func workspaceReviewKey(state *workspaceHistoryState) string {
	if state == nil {
		return "workspace-review"
	}
	return strings.NewReplacer("/", "-", "\\", "-", ":", "-").Replace(state.TaskID + "-" + state.ServiceID + "-" + state.ModuleID)
}

func (s *app) refreshWorkspaceReview(state *workspaceHistoryState) {
	if state == nil || state != s.workspaceUnit.state.workspaceHistory || !s.workspaceReviewPageVisible() {
		return
	}
	s.cancelWorkspaceHistoryRead()
	if state.CompareMode == workspaceReviewCommits {
		state.CommitsLoaded = false
		s.readWorkspaceReviewCommits(state)
		return
	}
	s.readWorkspaceReviewFiles(state)
}

func workspaceReviewModeButton(key, text string, selected bool, p palette, click func()) {
	workspaceReviewModeChoice(key, text, func() bool { return selected }, p, click)
}

func workspaceReviewModeChoice(key, text string, selected func() bool, p palette, click func()) ui.Element {
	button := ui.ButtonBase().Key(key).Style(
		style.Direction(style.Horizontal), style.Height(32), style.Padding(0, 11), style.Radius(8),
		style.Hover(style.Background(p.soft)), style.When(selected, style.Background(p.selected)),
	).Label(text).FocusRing(true)
	button.Children(func() {
		label(text, 12, p.text).Style(style.NoWrap(true), style.When(selected, style.TextColor(p.blue)))
	})
	return button.OnClick(click)
}

const workspaceReviewCommitRowHeight float32 = 60

func workspaceReviewCommitPickerHeight(windowHeight float32, count int, hasError bool) float32 {
	// Header, footer, two dividers, gaps, padding and borders take 120 DIP.
	// Reserve the actual collapsed row minimum instead of List's initial
	// estimate, and cap the body at six rows before it becomes scrollable.
	body := float32(min(max(count, 0), 6))*(workspaceReviewCommitRowHeight+3) + 3
	if count == 0 {
		body = 100
	}
	chrome := float32(120)
	if hasError {
		chrome += workspaceHistoryPageErrorHeight + 8 // bounded diagnostic and its gap
	}
	return min(chrome+body, min(float32(510), max(float32(1), windowHeight-24)))
}

func (s *app) renderWorkspaceReviewCommitPicker(p palette, state *workspaceHistoryState, key string) {
	c := ui.Current()
	changes := state.historyChanges()
	open := ui.NewSignal(state.CommitPickerOpen)
	setOpen := func(value bool) {
		state.CommitPickerOpen = value
		open.Set(value)
		state.publishHistoryView()
	}
	ui.Watch(func() bool { changes.Get(); return state.CommitPickerOpen }, func(value, _ bool) { open.Set(value) })

	labelText := func() string {
		changes.Get()
		switch len(state.CommitHashes) {
		case 0:
			return "选择提交"
		case 1:
			return "提交 " + shortCommitID(state.CommitHashes[0])
		default:
			return fmt.Sprintf("%s → %s · %d 次", shortCommitID(state.StartCommit), shortCommitID(state.EndCommit), len(state.CommitHashes))
		}
	}
	tooltip := func() string {
		changes.Get()
		switch len(state.CommitHashes) {
		case 0:
			return "选择要比较的提交范围"
		case 1:
			return state.CommitHashes[0]
		default:
			return state.StartCommit + " → " + state.EndCommit
		}
	}
	triggerWidth := func() float32 {
		if c.Size().Get().Width < 800 {
			return 108
		}
		return 190
	}
	trigger := ui.ButtonBase().Key(key+"-range-picker").Style(
		style.Direction(style.Horizontal), style.Height(32), style.Padding(0, 10), style.Gap(6), style.Radius(8),
		style.MinWidth(0), style.MaxWidth(triggerWidth), style.Hover(style.Background(p.soft)),
		style.FocusVisible(style.Background(p.selected)), style.When(open, style.Background(p.selected)),
	).Role(ui.RoleButton).Label(func() string { return "提交范围：" + labelText() }).Tooltip(tooltip).FocusRing(true)
	trigger.Children(func() {
		icon("commit", 14, p.blue)
		ui.Text(labelText).Style(style.TextColor(p.text), style.FontSize(11), style.MinWidth(0), style.SingleLine(true)).Tooltip(tooltip)
		icon("chevron", 13, p.muted)
	})
	trigger.OnClick(func() { setOpen(!open.Peek()) })
	ui.Watch(open.Get, func(value, _ bool) {
		if state.CommitPickerOpen != value {
			state.CommitPickerOpen = value
			state.publishHistoryView()
		}
	})
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Style(
			style.Width(func() float32 { return min(560, max(1, c.Size().Get().Width-20)) }),
			style.Height(func() float32 {
				changes.Get()
				return workspaceReviewCommitPickerHeight(c.Size().Get().Height, len(state.Commits), state.HistoryPageError != "")
			}),
			style.Padding(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12),
			style.Overflow(style.Clip), style.Shadow(style.BoxShadow{Y: 6, Blur: 20, Color: style.RGBA(0, 0, 0, 0.18)}),
		).Label("提交范围选择器")
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.Gap(8)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Height(30), style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
					label("选择提交范围", 12, p.text).Style(style.FontWeight(600))
					label("单选查看该次提交；选择两端会自动包含中间提交。", 10, p.muted).Style(style.SingleLine(true))
				})
				ui.Show(func() bool { changes.Get(); return len(state.CommitHashes) > 0 }, func() {
					ui.Text(func() string { changes.Get(); return fmt.Sprintf("%d 次", len(state.CommitHashes)) }).
						Style(style.TextColor(p.blue), style.FontSize(10), style.NoWrap(true))
				})
			})
			ui.Divider()
			s.renderWorkspaceHistoryPageError(p, state, key+"-commit-picker")
			s.renderWorkspaceReviewCommitPickerList(p, state, key)
			ui.Divider()
			ui.Row().Style(style.Width(style.Fill), style.Height(34), style.NoShrink(true), style.Gap(7), style.Align(style.Center)).Children(func() {
				ui.Show(func() bool { changes.Get(); return state.HistorySummaries }, func() {
					s.renderWorkspaceHistoryPagingControls(p, state, key+"-commit-picker")
				}, func() { ui.Spacer() })
				done := ui.ButtonBase().Key(key+"-commit-picker-done").Style(
					style.Height(30), style.Padding(0, 13), style.Radius(8), style.Hover(style.Background(p.soft)),
				).Label("完成").FocusRing(true)
				done.Children(func() { label("完成", 11, p.blue).Style(style.NoWrap(true)) })
				done.OnClick(func() { setOpen(false) })
			})
		})
	}, ui.Placement{Side: ui.SideBottom, Offset: 4, EdgeMargin: 10})
}

func (s *app) renderWorkspaceReviewCommitPickerList(p palette, state *workspaceHistoryState, key string) {
	changes := state.historyChanges()
	ui.Show(func() bool { changes.Get(); return len(state.Commits) > 0 }, func() {
		if state.CommitPickerScroll == nil {
			state.CommitPickerScroll = ui.NewScrollState()
		}
		list := ui.List(func() []domain.WorkspaceGitCommit {
			changes.Get()
			return state.Commits
		}, workspaceHistoryCommitKey, func(commit domain.WorkspaceGitCommit, _ ui.ListRow) {
			s.renderWorkspaceReviewCommitOption(p, state, key, commit)
		})
		list.Element.Key(key+"-commit-picker-list").
			Style(style.Grow(1), style.MinHeight(0), style.Padding(3), style.Gap(3)).
			TrackScroll(state.CommitPickerScroll).
			FocusGroup(ui.Vertical).Role(ui.RoleMenu).Label("提交范围列表")
		state.CommitPickerList = list
	}, func() {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.MinHeight(0), style.Padding(0, 12), style.Overflow(style.Clip)).Children(func() {
			ui.Text(func() string {
				changes.Get()
				switch {
				case state.HistoryLoading:
					return "正在读取提交…"
				case state.HistoryPageError != "":
					return "提交历史未完整读取。"
				default:
					return "主分支之后没有可选提交。"
				}
			}).Style(style.TextColor(p.muted), style.FontSize(11), style.Wrap(true))
		})
	})
}

func (s *app) renderWorkspaceReviewCommitOption(p palette, state *workspaceHistoryState, key string, commit domain.WorkspaceGitCommit) {
	changes := state.historyChanges()
	selected := func() bool { changes.Get(); return containsString(state.CommitHashes, commit.FullHash) }
	expanded := func() bool { changes.Get(); return state.ExpandedCommits[commit.FullHash] }
	message := func() string {
		changes.Get()
		text, _ := state.historyCommitText(commit)
		return strings.TrimSpace(text)
	}
	notice := func() string { changes.Get(); _, text := state.historyCommitText(commit); return text }
	displayMessage := func() string {
		if expanded() {
			return message()
		}
		return strings.TrimSpace(strings.SplitN(message(), "\n", 2)[0])
	}
	rowMinHeight := func() float32 {
		if expanded() {
			return 72
		}
		return workspaceReviewCommitRowHeight
	}
	rowKey := key + "-commit-" + commit.FullHash
	ui.Row().Style(style.Width(style.Fill), style.MinHeight(rowMinHeight), style.NoShrink(true), style.Gap(5), style.Align(style.Center)).Children(func() {
		button := ui.ButtonBase().Key(rowKey).Style(
			style.Grow(1), style.MinWidth(0), style.MinHeight(rowMinHeight), style.Direction(style.Horizontal), style.Align(style.Center),
			style.Padding(6, 8), style.Gap(8), style.Radius(8), style.Hover(style.Background(p.soft)),
			style.When(selected, style.Background(p.selected)),
		).Role(ui.RoleMenuItemCheckBox).Label(func() string { return commit.ShortHash + " " + message() }).Checked(selected).FocusRing(true)
		button.Children(func() {
			ui.Show(selected, func() { icon("check", 15, p.blue) }, func() {
				ui.Box().Style(style.Width(14), style.Height(14), style.NoShrink(true), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(3))
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					label(firstNonEmpty(commit.ShortHash, shortCommitID(commit.FullHash)), 10, p.blue).Style(style.FontWeight(600), style.NoWrap(true)).Tooltip(commit.FullHash)
					if !commit.CommittedAt.IsZero() {
						label(commit.CommittedAt.Local().Format("2006-01-02 15:04"), 9, p.muted).Style(style.NoWrap(true))
					}
				})
				ui.Text(displayMessage).Style(style.Width(style.Fill), style.TextColor(p.text), style.FontSize(10),
					style.Wrap(expanded), style.SingleLine(func() bool { return !expanded() })).Tooltip(message)
				ui.Show(func() bool { return notice() != "" }, func() {
					ui.Text(notice).Style(style.FontSize(10), style.TextColor(p.amber), style.Wrap(true))
				})
			})
		})
		button.OnClick(func() { s.selectWorkspaceReviewCommit(state, commit.FullHash) })
		ui.Show(func() bool { return strings.Contains(message(), "\n") || len(message()) > 96 || state.HistorySummaries }, func() {
			expandText := func() string {
				if expanded() {
					return "收起"
				}
				return "展开"
			}
			more := ui.ButtonBase().Key(rowKey+"-expand").
				Style(style.Width(44), style.Height(28), style.Radius(7), style.Hover(style.Background(p.soft))).
				Label(expandText).Tooltip(expandText)
			more.Children(func() { ui.Text(expandText).Style(style.FontSize(9), style.TextColor(p.blue), style.NoWrap(true)) })
			more.OnClick(func() { s.toggleWorkspaceCommitMessage(state, commit.FullHash) })
		})
	})
}

func (s *app) renderWorkspaceReviewFileList(p palette, state *workspaceHistoryState, key string) {
	changes := state.historyChanges()
	ui.Show(func() bool { changes.Get(); return state.LeftCollapsed }, func() {
		ui.Column().Style(style.Width(style.Fill), style.MinHeight(0), style.Align(style.Center), style.Padding(3)).Children(func() {
			iconButton(key+"-expand-left", "arrow", "展开文件列表", p).OnClick(func() {
				state.LeftCollapsed = false
				state.publishHistoryView()
			})
		})
	}, func() {
		navigation := workspaceReviewNavigation(state)
		filter := navigation.query()
		ui.Watch(filter.Get, func(query, _ string) { navigation.setQuery(state, query) })
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Height(38), style.NoShrink(true), style.Padding(0, 9), style.Gap(5), style.Align(style.Center)).Children(func() {
				label("变更文件", 12, p.text).Style(style.FontWeight(600), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				ui.Text(func() string {
					changes.Get()
					navigation := workspaceReviewNavigation(state)
					return fmt.Sprintf("%d / %d", len(navigation.filteredFiles), len(navigation.files))
				}).Style(style.FontSize(10), style.TextColor(p.muted), style.NoWrap(true)).Tooltip("匹配文件数 / 全部变更文件数")
				ui.Text(func() string {
					changes.Get()
					if state.FileView == "flat" {
						return "路径"
					}
					return "目录"
				}).Style(style.FontSize(10), style.TextColor(p.muted), style.NoWrap(true))
				iconButton(key+"-collapse-left", "chevron-left", "收起文件列表", p).OnClick(func() {
					state.LeftCollapsed = true
					state.publishHistoryView()
				})
			})
			ui.Divider()
			ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Height(42), style.NoShrink(true), style.Padding(5, 7), style.Gap(3), style.Align(style.Center)).Children(func() {
				ui.TextInput(filter).Placeholder("筛选文件或路径").Key(key+"-file-filter").
					Style(style.Grow(1), style.MinWidth(0), style.Height(30)).
					Label("筛选文件").Tooltip("按文件名或相对路径筛选；空格分隔关键词，可匹配重命名前的路径")
				ui.Show(func() bool { return filter.Get() != "" }, func() {
					iconButton(key+"-clear-file-filter", "close", "清除文件筛选", p).OnClick(func() { navigation.setQuery(state, "") })
				})
			})
			s.renderWorkspaceReviewNavigationRows(p, state, key)
		})
	})
}

func (s *app) renderWorkspaceReviewNavigationRows(p palette, state *workspaceHistoryState, key string) {
	c := ui.Current()
	changes := state.historyChanges()
	type projection struct {
		scroll *ui.ScrollState
		suffix string
		status string
	}
	ui.DynamicOn(func() projection {
		changes.Get()
		navigation := workspaceReviewNavigation(state)
		switch {
		case state.FilesLoading && len(state.Files) == 0:
			return projection{status: "正在读取文件…"}
		case state.CompareMode == workspaceReviewCommits && len(state.CommitHashes) == 0:
			return projection{status: "选择提交范围后查看变更。"}
		case len(state.Files) == 0:
			return projection{status: "没有差异文件。"}
		case len(navigation.filteredFiles) == 0:
			return projection{status: "没有匹配的文件。"}
		default:
			scroll, suffix := navigation.scrollState(state)
			return projection{scroll: scroll, suffix: suffix}
		}
	}, func(view projection) {
		if view.status != "" {
			state.PrefetchFrameVisible = nil
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(16)).Children(func() {
				label(view.status, 11, p.muted).Style(style.Wrap(true))
				if view.status == "没有匹配的文件。" {
					label("清除筛选后查看全部变更。", 10, p.muted).Style(style.Wrap(true))
				}
			})
			return
		}
		rows := func() []workspaceReviewNavigationRow {
			changes.Get()
			return workspaceReviewNavigation(state).rows(state)
		}
		list := ui.List(rows, func(row workspaceReviewNavigationRow) string { return row.Key }, func(row workspaceReviewNavigationRow, _ ui.ListRow) {
			navigation := workspaceReviewNavigation(state)
			if row.Directory != nil {
				s.renderWorkspaceReviewDirectoryRow(p, state, key, navigation, row)
			} else {
				s.renderWorkspaceReviewFileRow(p, state, key, row.File, row.Depth)
			}
		})
		list.Element.Key(key+"-files-"+view.suffix).
			Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(5), style.Gap(2)).
			TrackScroll(view.scroll).Label("变更文件列表").DrawOver(func(_ *ui.Painter, viewport ui.Rect) {
			if viewport.W <= 0 || viewport.H <= 0 {
				return
			}
			state.PrefetchViewport = viewport
			first, last := list.Visible()
			var visible [16]workspace.CompareChange
			rowData, count := rows(), 0
			for index := max(0, first); index <= last && index < len(rowData) && count < len(visible); index++ {
				if rowData[index].Directory == nil {
					visible[count] = rowData[index].File
					count++
				}
			}
			if slices.Equal(state.PrefetchFrameVisible, visible[:count]) {
				return
			}
			state.PrefetchFrameVisible = append(state.PrefetchFrameVisible[:0], visible[:count]...)
			if state.FileSelected == nil {
				c.Post(func() { s.updateWorkspaceReviewPrefetch(state, state.PrefetchFrameVisible) })
			}
		})
		if state.Mode == "review" {
			list.Element.Focusable().FocusRing(true).OnKey(func(event ui.KeyEvent) bool {
				if event.Mods != 0 || state.FilesLoading {
					return false
				}
				if event.Key == ui.KeyEnter && list.Element.Focused() {
					if !event.Repeat {
						s.requestWorkspaceReviewDiff(state, workspaceReviewCurrentFile(state), -1, list.Element)
					}
					return true
				}
				if event.Key != ui.KeyUp && event.Key != ui.KeyDown {
					return false
				}
				visibleRows := rows()
				if index, ok := workspaceReviewNextFileRow(visibleRows, workspaceReviewCurrentFile(state), event.Key == ui.KeyDown); ok {
					row := visibleRows[index]
					s.selectWorkspaceReviewFile(state, row.File)
					height := float32(30)
					if state.FileView == "flat" {
						height = 44
					}
					list.Reveal(index, 0, height)
					list.Element.Focus(ui.FocusOptions{PreventScroll: true})
				}
				return true
			})
		}
	})
}

func (s *app) renderWorkspaceReviewDirectoryRow(p palette, state *workspaceHistoryState, key string, navigation *workspaceReviewFileNavigation, row workspaceReviewNavigationRow) {
	button := ui.ButtonBase().Key(key+"-dir-"+row.Directory.Path).Style(
		style.Width(style.Fill), style.MinWidth(0), style.Direction(style.Horizontal), style.Height(28),
		style.Padding(3, 7+float32(row.Depth)*12), style.Gap(7), style.Radius(6), style.Hover(style.Background(p.surface)),
	).Label(row.Name).Tooltip(row.Directory.Path).FocusRing(true)
	button.Children(func() {
		iconName := "arrow"
		if row.Expanded {
			iconName = "chevron"
		}
		icon(iconName, 12, p.muted)
		icon("folder", 15, p.blue)
		label(row.Name, 10, p.text).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(row.Directory.Path)
	})
	button.OnClick(func() {
		navigation.toggleDirectory(state, row)
		state.publishHistoryView()
	})
}

func (s *app) renderWorkspaceReviewFileRow(p palette, state *workspaceHistoryState, key string, file workspace.CompareChange, depth int) {
	c := ui.Current()
	changes := state.historyChanges()
	selected := func() bool {
		changes.Get()
		return file.Path == state.SelectedPath && file.OldPath == state.SelectedOldPath && file.Kind == string(state.SelectedKind)
	}
	display := workspaceReviewBaseName(file.Path)
	tooltip := file.Path
	if file.OldPath != "" && file.OldPath != file.Path {
		display = workspaceReviewBaseName(file.OldPath) + " → " + display
		tooltip = file.OldPath + " → " + file.Path
	}
	kind := workspaceGitChangeKind(file.Kind)
	tooltip = workspaceChangeKindLabel(kind) + "：" + tooltip
	image, color := workspaceReviewFileStyle(kind, p)
	height := float32(30)
	if state.FileView == "flat" {
		height = 44
	}
	button := ui.ButtonBase().Key(key+"-file-"+file.Kind+"-"+file.OldPath+"-"+file.Path).Style(
		style.Width(style.Fill), style.MinWidth(0), style.Direction(style.Horizontal), style.Height(height),
		style.Padding(5, 7+float32(depth)*12), style.Gap(7), style.Radius(7),
		style.Hover(style.Background(p.surface)), style.When(selected, style.Background(p.selected)),
	).Label(tooltip).Tooltip(tooltip).FocusRing(true)
	button.Children(func() {
		icon(image, 13, color)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			label(display, 10, color).Style(style.Width(style.Fill), style.MinWidth(0), style.SingleLine(true)).Tooltip(tooltip)
			if state.FileView == "flat" {
				parent := workspaceReviewParentPath(file.Path)
				if file.OldPath != "" && file.OldPath != file.Path {
					parent = workspaceReviewParentPath(file.OldPath) + " → " + parent
				}
				label(parent, 9, p.muted).Style(style.Width(style.Fill), style.MinWidth(0), style.SingleLine(true)).Tooltip(tooltip)
			}
		})
	})
	clicks := 1
	if state.Mode == "review" {
		button.OnPointer(func(event ui.PointerEvent) {
			if event.Kind == ui.PointerRelease && event.Button == 0 {
				clicks = max(1, event.Clicks)
				c.Post(func() { clicks = 1 })
			}
		}).OnKey(func(event ui.KeyEvent) bool {
			if event.Mods != 0 || event.Key != ui.KeyEnter {
				return false
			}
			if !event.Repeat {
				s.requestWorkspaceReviewDiff(state, file, -1, button)
			}
			return true
		})
	}
	button.OnClick(func() {
		count := clicks
		clicks = 1
		if count >= 2 {
			s.requestWorkspaceReviewDiff(state, file, -1, button)
			return
		}
		if selected() {
			return
		}
		if state.FileSelected != nil {
			state.FileSelected(file)
		} else {
			s.selectWorkspaceReviewFile(state, file)
		}
	})
}

func workspaceReviewFileStyle(kind domain.WorkspaceGitFileChangeKind, p palette) (string, style.Color) {
	switch kind {
	case domain.WorkspaceGitAdded, domain.WorkspaceGitUntracked:
		return "file", p.green
	case domain.WorkspaceGitModified:
		return "file", p.blue
	case domain.WorkspaceGitDeleted:
		return "file", p.danger
	case domain.WorkspaceGitRenamed, domain.WorkspaceGitCopied:
		return "file", p.purple
	case domain.WorkspaceGitTypeChanged:
		return "file", p.amber
	case domain.WorkspaceGitConflicted:
		return "close", p.danger
	default:
		return "file", p.text
	}
}

func workspaceGitChangeKind(kind string) domain.WorkspaceGitFileChangeKind {
	return domain.WorkspaceGitFileChangeKind(kind)
}

func (s *app) renderWorkspaceReviewPreview(p palette, state *workspaceHistoryState, key string, availableWidths ...func() float32) {
	c := ui.Current()
	changes := state.historyChanges()
	panel := ui.Column().Key(key+"-file-preview").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
	measured := panel.Size()
	inline := func() bool {
		if len(availableWidths) > 0 {
			return availableWidths[0]() >= 760
		}
		width := measured.Get().Width
		if width <= 0 {
			width = c.Size().Get().Width
		}
		return width >= 760
	}
	type selection struct {
		path, oldPath string
		kind          domain.WorkspaceGitFileChangeKind
	}
	panel.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(28), style.NoShrink(true), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Label("文件差异信息栏").Children(func() {
			ui.DynamicOn(func() selection {
				changes.Get()
				return selection{state.SelectedPath, state.SelectedOldPath, state.SelectedKind}
			}, func(file selection) {
				if file.path == "" {
					label("选择文件查看变更", 12, p.muted).Style(style.Grow(1))
					return
				}
				path := file.path
				if file.oldPath != "" && file.oldPath != file.path {
					path = file.oldPath + " → " + file.path
				}
				filename := file.path[strings.LastIndexAny(file.path, "/\\")+1:]
				label(path, 12, p.text).Style(style.Grow(1), style.MinWidth(0), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…/"+filename), style.Overflow(style.Clip)).Tooltip(path)
				status := workspaceChangeKindLabel(file.kind)
				if state.Mode == "review" && file.kind == domain.WorkspaceGitDeleted {
					status = "已删除"
				}
				label(status, 10, p.muted).Style(style.NoWrap(true), style.NoShrink(true))
			})
			if state.Mode == "review" {
				ui.Show(func() bool { changes.Get(); return state.SelectedPath != "" }, func() {
					open := actionButton(key+"-show-diff", "", "查看差异", p, false).
						Style(style.Height(26), style.Padding(0, 10), style.NoShrink(true))
					open.Disabled(func() bool { changes.Get(); return state.FilesLoading }).OnClick(func() {
						s.requestWorkspaceReviewDiff(state, workspaceReviewCurrentFile(state), -1, open)
					})
				})
				return
			}
			ui.DynamicOn(func() *workspace.WorkspaceGitFilePreview {
				changes.Get()
				if !inline() || state.PreviewLoading || state.SelectedPath == "" {
					return nil
				}
				return state.Preview
			}, func(preview *workspace.WorkspaceGitFilePreview) {
				if preview != nil {
					s.renderWorkspacePreviewChoices(p, state, preview, true)
				}
			})
		})
		ui.Divider()
		type bodyState struct {
			message string
			preview *workspace.WorkspaceGitFilePreview
		}
		ui.DynamicOn(func() bodyState {
			changes.Get()
			switch {
			case state.PreviewLoading:
				if state.Mode == "review" {
					return bodyState{message: "正在读取文件…"}
				}
				return bodyState{message: "正在读取 Diff…"}
			case state.Preview != nil:
				return bodyState{preview: state.Preview}
			case state.SelectedPath != "" && state.Error == "":
				return bodyState{message: "等待差异结果…"}
			default:
				return bodyState{message: "选择左侧文件查看变更"}
			}
		}, func(body bodyState) {
			if body.preview == nil {
				ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					label(body.message, 12, p.muted)
				})
				return
			}
			preview, started := body.preview, state.PreviewStartedAt
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0)).DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
				if bounds.W > 0 && bounds.H > 0 && !state.PreviewFirstFrame && !started.IsZero() && state.Preview == preview && state.PreviewStartedAt.Equal(started) {
					slog.Default().Debug("workspace git review", "phase", "first_paint", "duration_ms", float64(time.Since(started).Microseconds())/1000)
					state.PreviewFirstFrame = true
				}
			}).Children(func() {
				if state.Mode == "review" {
					s.renderWorkspaceReviewSource(p, state, preview)
					return
				}
				ui.Show(func() bool { return !inline() }, func() { s.renderWorkspacePreviewChoices(p, state, preview, false) })
				s.renderWorkspaceFilePreviewBody(p, state, preview, false)
			})
		})
	})
}

func (s *app) renderWorkspaceReviewSource(p palette, state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview) {
	notice := preview.Notice
	if notice == preview.UnavailableReason {
		notice = ""
	}
	for _, message := range []string{preview.UnavailableReason, notice, workspaceFilePreviewTruncationMessage(preview, workspace.PreviewContent)} {
		if message != "" {
			label(message, 11, p.muted).Style(style.Wrap(true))
		}
	}
	if preview.Content != nil {
		origin := preview.Content.Origin
		if state.SelectedKind != domain.WorkspaceGitDeleted && (origin == workspace.PreviewOriginMainline || origin == workspace.PreviewOriginBaseline ||
			origin == workspace.PreviewOriginHead && state.CompareMode == workspaceReviewUncommitted) {
			label("目标版本无法预览，以下是基线内容。", 11, p.muted).Style(style.Wrap(true))
		}
		if preview.Content.Text == "" {
			label("空文件", 11, p.muted)
		}
		file := workspaceReviewCurrentFile(state)
		renderWorkspaceReviewSourcePreview(p, state, preview, func(hunk int, source ui.Element) {
			if state.Preview == preview {
				s.requestWorkspaceReviewDiff(state, file, hunk, source)
			}
		}).Style(style.Grow(1))
	}
}
