package desktop

import (
	"reflect"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type requirementNamingStatusView struct {
	scope     requirementNamingPreparationScope
	sprintKey string
	open      bool
	scroll    *ui.ScrollState
	content   *ui.Signal[requirementNamingDialogContent]
}

type requirementNamingDetailRow struct {
	key, title  string
	requirement application.Requirement
	item        requirementNamingPreparationItem
}

func (s *app) openRequirementNamingStatus() {
	state := &s.requirementUnit.state
	state.requirementNamingStatus = &requirementNamingStatusView{
		scope: s.currentRequirementNamingPreparationScope(), sprintKey: state.requirementsSelectedSprintKey, open: true,
	}
}

type requirementNamingDialogContent struct {
	message string
	paused  bool
	rows    []requirementNamingDetailRow
}

func (s *app) currentRequirementNamingDialog() *requirementNamingStatusView {
	state := &s.requirementUnit.state
	view := state.requirementNamingStatus
	if view == nil || !view.open || s.page != "requirements" || view.sprintKey != state.requirementsSelectedSprintKey ||
		!s.requirementNamingPrewarmEnabled() || view.scope != s.currentRequirementNamingPreparationScope() {
		return nil
	}
	return view
}

func (s *app) requirementNamingDialogContent(view *requirementNamingStatusView) requirementNamingDialogContent {
	status, message := s.requirementNamingStatusSnapshot(view)
	content := requirementNamingDialogContent{message: message, paused: status.Paused}
	if view.sprintKey != "" {
		content.rows = requirementNamingDetailRows(s.requirementUnit.state.requirements, status.Items)
	}
	return content
}

func (s *app) syncRequirementNamingDialog() {
	state := &s.requirementUnit.state
	view := s.currentRequirementNamingDialog()
	if view == nil {
		state.requirementNamingStatus = nil
	} else if view.content != nil {
		view.content.Set(s.requirementNamingDialogContent(view))
	}
	if state.namingDialog != nil {
		state.namingDialog.Set(view)
	}
}

func (s *app) renderRequirementNamingPreparation(p palette) {
	c := ui.Current()
	state := &s.requirementUnit.state
	if state.namingDialog == nil {
		state.namingDialog = ui.NewSignal(s.currentRequirementNamingDialog())
	}
	ui.DynamicOn(state.namingDialog.Get, func(view *requirementNamingStatusView) {
		if view == nil {
			return
		}
		if view.content == nil {
			view.content = ui.NewSignalFunc(s.requirementNamingDialogContent(view), func(a, b requirementNamingDialogContent) bool {
				return reflect.DeepEqual(a, b)
			})
			view.scroll = ui.NewScrollState()
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(on, _ bool) {
			if !on {
				view.open = false
				c.Post(s.refreshRequirementDesktop)
			}
		})
		panelWidth := func() float32 { return max(1, min(1040, c.Size().Get().Width-32)) }
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(style.RGBA(0, 0, 0, .38)))
			panel.Key("requirement-naming-status-dialog").Label("AI 命名预热状态弹窗").
				Style(style.Width(func() style.Length { return style.Px(panelWidth()) }),
					style.MaxHeight(func() style.Length { return style.Px(max(1, c.Size().Get().Height-32)) }),
					style.Padding(20), style.Gap(12), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16))
			panel.Children(func() {
				ui.Show(func() bool { return view.content.Get().message != "" }, func() {
					requirementText(func() string { return view.content.Get().message }, 13, p.muted).
						Style(style.Width(style.Fill), style.Wrap(true), style.NoShrink(true))
				})
				ui.Show(func() bool { return view.content.Get().paused }, func() {
					label("命名预热已暂停", 12, p.amber).Style(style.Width(style.Fill), style.Wrap(true), style.NoShrink(true))
				})
				ui.Show(func() bool { return len(view.content.Get().rows) > 0 }, func() {
					// Reserve space for panel padding, border and the scrollbar.
					s.renderRequirementNamingDetails(p, view, func() float32 { return panelWidth() - 54 }, func() float32 { return c.Size().Get().Height })
				})
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.NoShrink(true)).Children(func() {
					requirementProgressButton(p, "requirement-naming-status-close", "关闭", false).AutoFocus().OnClick(func() { open.Set(false) })
				})
			})
		})
	})
}

func (s *app) requirementNamingStatusSnapshot(view *requirementNamingStatusView) (requirementNamingPreparationSnapshot, string) {
	state := &s.requirementUnit.state
	preparation := state.requirementNaming
	if view.sprintKey != "" && preparation != nil && preparation.sprintKey == view.sprintKey && preparation.scope == view.scope {
		status := preparation.queue.snapshot()
		if status.Total == 0 {
			return status, "暂无可预热的需求"
		}
		return status, ""
	}
	message := "当前 Sprint 的命名预热尚未开始"
	switch {
	case view.sprintKey == "":
		message = "请先选择 Sprint"
	case state.requirementsLoadError != "":
		message = "需求列表读取失败，预热尚未开始"
	case !state.requirementsLoaded || state.requirementsLoading:
		message = "等待当前 Sprint 需求加载"
	}
	return requirementNamingPreparationSnapshot{}, message
}

func requirementNamingDetailRows(items []application.Requirement, results map[string]requirementNamingPreparationItem) []requirementNamingDetailRow {
	rows := make([]requirementNamingDetailRow, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, group := range groupRequirementList(items) {
		for _, item := range group.items {
			key := requirementKey(item)
			if seen[key] {
				continue
			}
			seen[key] = true
			rows = append(rows, requirementNamingDetailRow{
				key: key, title: firstNonEmpty(requirementCardTitle(item.Title), item.ID, "未命名需求"),
				requirement: item, item: results[key],
			})
		}
	}
	return rows
}

func (s *app) renderRequirementNamingDetails(p palette, view *requirementNamingStatusView, width, height func() float32) {
	columnWidth := func(index int) style.Length {
		nameWidth := max(0, width()-104-90)
		widths := [5]float32{nameWidth * .4, 104, nameWidth * .25, nameWidth * .35, 90}
		return style.Px(widths[index])
	}
	wide := func() bool { return width() >= 720 }
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Shrink(1)).Children(func() {
		ui.Show(wide, func() {
			ui.Column().Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(8, 0), style.Background(p.soft), style.Radius(8)).Children(func() {
				requirementNamingTableCells(columnWidth, func(index int) {
					headings := [5]string{"需求标题", "缓存状态", "中文任务名", "英文分支后缀", "操作"}
					label(headings[index], 12, p.muted).Style(style.FontWeight(600), style.NoWrap(true))
				})
			})
		})
		ui.ScrollView().Key("requirement-naming-status-body").TrackScroll(view.scroll).Label("命名预热明细").
			Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Shrink(1),
				style.MaxHeight(func() style.Length { return style.Px(max(1, height()-160)) })).Children(func() {
			ui.ForStore(func() []requirementNamingDetailRow { return view.content.Get().rows },
				func(row requirementNamingDetailRow) string { return row.key }, func(row *ui.Store[requirementNamingDetailRow]) {
					rowBody := func(wide bool) {
						s.renderRequirementNamingDetailRow(p, view, row, wide, columnWidth)
					}
					ui.DynamicOn(wide, rowBody)
				})
		})
	})
}

func requirementNamingTableCells(width func(int) style.Length, cell func(int)) {
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Start)).Children(func() {
		for index := range 5 {
			ui.Column().Style(style.Width(func() style.Length { return width(index) }), style.MinWidth(0), style.NoShrink(true), style.Padding(0, 8), style.Gap(4), style.Align(style.Start)).
				Children(func() { cell(index) })
		}
	})
}

func (s *app) renderRequirementNamingDetailRow(p palette, view *requirementNamingStatusView, row *ui.Store[requirementNamingDetailRow], wide bool, columnWidth func(int) style.Length) {
	ui.Column().Key("requirement-naming-detail-"+row.Peek().key).Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Padding(10, 0), style.Gap(7)).Children(func() {
		title := func() {
			requirementText(func() string { return row.Get().title }, 13, p.text).Style(style.FontWeight(600), style.Width(style.Fill), style.Wrap(true))
		}
		message := func() string { return row.Get().item.Message }
		failure := func() {
			ui.Show(func() bool { return message() != "" }, func() {
				requirementText(message, 12, p.danger).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
			})
		}
		status := func() {
			ui.DynamicOn(func() requirementNamingPreparationItemStatus { return row.Get().item.Status },
				func(status requirementNamingPreparationItemStatus) { renderRequirementNamingItemStatus(p, status) })
		}
		folderName := func() {
			ui.DynamicOn(func() string { return row.Get().item.Suggestion.FolderName }, func(name string) { renderRequirementNamingValue(p, name) })
		}
		branchSuffix := func() {
			ui.DynamicOn(func() string { return row.Get().item.Suggestion.BranchSuffix }, func(suffix string) { renderRequirementNamingValue(p, suffix) })
		}
		if wide {
			requirementNamingTableCells(columnWidth, func(index int) {
				switch index {
				case 0:
					title()
					failure()
				case 1:
					status()
				case 2:
					folderName()
				case 3:
					branchSuffix()
				case 4:
					s.renderRequirementNamingRetry(p, view, row)
				}
			})
			return
		}
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Start)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(title)
			status()
		})
		failure()
		ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8)).Children(func() {
			label("中文任务名", 11, p.muted).Style(style.Width(style.Fill), style.Wrap(true))
			folderName()
			label("英文分支后缀", 11, p.muted).Style(style.Width(style.Fill), style.Wrap(true))
			branchSuffix()
		})
		ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() { s.renderRequirementNamingRetry(p, view, row) })
	})
	ui.Box().Style(style.Width(style.Fill), style.Height(1), style.NoShrink(true), style.Background(p.line))
}

func (s *app) renderRequirementNamingRetry(p palette, view *requirementNamingStatusView, row *ui.Store[requirementNamingDetailRow]) {
	state := ui.NewMemo(func() struct {
		text, tip string
		disabled  bool
	} {
		item := row.Get()
		text, tip := "重试", "重新生成，成功后覆盖旧名称"
		disabled := s.backend == nil || item.item.Status == requirementNamingItemRunning || item.item.Retrying
		switch {
		case item.item.Retrying && item.item.Status == requirementNamingItemRunning:
			text, tip = "重试中", "正在重新生成名称"
		case item.item.Retrying:
			text, tip = "等待重试", "正在等待生成"
		case item.item.Status == requirementNamingItemRunning:
			tip = "正在预热"
		case domain.ParseFeishuWorkItemLink(item.requirement.URL) == nil:
			disabled, tip = true, "缺少有效的需求链接"
		}
		return struct {
			text, tip string
			disabled  bool
		}{text, tip, disabled}
	})
	ui.ButtonBase().Key("requirement-naming-retry-"+row.Peek().key).
		Style(style.Height(28), style.Padding(0, 8), style.Align(style.Center), style.Justify(style.Center), style.Radius(8), style.BorderWidth(1), style.BorderColor(p.line),
			style.Hover(style.Background(p.soft)), style.FocusVisible(style.BorderWidth(2), style.BorderColor(p.blue))).
		Label(func() string { return "重试 " + row.Get().title }).
		Tooltip(func() string { return state.Get().tip }).Disabled(func() bool { return state.Get().disabled }).
		OnClick(func() {
			s.retryRequirementNamingPreparation(view, row.Peek().requirement)
			s.refreshRequirementDesktop()
		}).Children(func() {
		requirementText(func() string { return state.Get().text }, 12, p.blue).
			Style(style.NoWrap(true), style.TextColor(func() style.Color {
				if state.Get().disabled {
					return p.muted
				}
				return p.blue
			}))
	})
}

func renderRequirementNamingValue(p palette, value string) {
	if value == "" {
		label("—", 12, p.muted)
		return
	}
	label(value, 12, p.text).Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true)).Selectable()
}

func renderRequirementNamingItemStatus(p palette, status requirementNamingPreparationItemStatus) {
	text, background, foreground := "未参与本次", p.soft, p.muted
	switch status {
	case requirementNamingItemQueued:
		text = "排队中"
	case requirementNamingItemRunning:
		text, background, foreground = "预热中", p.selected, p.blue
	case requirementNamingItemReady:
		text, background, foreground = "已准备", p.greenBg, p.green
	case requirementNamingItemFailed:
		text, foreground = "失败", p.danger
	}
	ui.Box().Style(style.MaxWidth(96), style.MinWidth(0), style.Height(22), style.Padding(0, 8), style.Radius(11), style.Align(style.Center), style.Justify(style.Center), style.Background(background)).
		Tooltip(text).Children(func() { label(text, 12, foreground).Style(style.MinWidth(0), style.SingleLine(true)) })
}
