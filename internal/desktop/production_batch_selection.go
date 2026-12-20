package desktop

import (
	"fmt"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type productionBatchSelectionRow struct {
	batch    production.Batch
	tag      production.Tag
	name     string
	record   production.BatchEndSelection
	selected *ui.Signal[bool]
	blocker  string
	result   string
}

type productionBatchSelection struct {
	end     bool
	scope   productionReadScope
	rows    []*productionBatchSelectionRow
	open    *ui.Signal[bool]
	request *productionWorker
	message string
}

func (s *app) renderActiveProductionActions(p palette, state *productionUIState, entries func() []productionActiveService) {
	changed := s.productionPresentationState().changed
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Gap(5)).Children(func() {
			iconButton("production-active-refresh", "refresh", "刷新发布状态", p).Disabled(func() bool {
				changed.Get()
				return state.activeStatusRead != nil
			}).OnClick(s.productionAction(func() { s.refreshActiveProductionStatuses(state, entries()) }))
			iconButton("production-active-copy", "copy", "复制发版清单", p).
				OnClick(s.productionAction(func() { s.openProductionBatchSelection(state, entries(), false) }))
			iconButton("production-active-end", "check", "批量结束发布", p).
				OnClick(s.productionAction(func() { s.openProductionBatchSelection(state, entries(), true) }))
		})
		ui.Dynamic(func() {
			changed.Get()
			if state.activeStatusRead != nil {
				label("正在刷新发布状态…", 11, p.muted).Style(style.Wrap(true))
			} else if state.activeStatusMessage != "" {
				head, _, _ := strings.Cut(state.activeStatusMessage, "\n")
				if head != state.activeStatusMessage {
					head += " · 有项目需核对"
				}
				label(head, 11, p.muted).Style(style.Width(style.Fill), style.Wrap(true)).Tooltip(state.activeStatusMessage)
			}
		})
	})
}

func (s *app) openProductionBatchSelection(state *productionUIState, entries []productionActiveService, end bool) {
	scope := s.productionReadScope()
	if s.confirmationDialog != nil || state.batchSelection != nil || !scope.current(s, state) {
		return
	}
	d := &productionBatchSelection{end: end, scope: scope, open: ui.NewSignal(true)}
	counts := productionServiceNameCounts(state.choices)
	for _, entry := range entries {
		b := state.findBatch(entry.Selection, entry.BatchID)
		if b == nil || b.Ended {
			continue
		}
		tag, pushed := latestPushedProductionTag(*b)
		row := &productionBatchSelectionRow{batch: *b, tag: tag, name: firstNonEmpty(b.Target.ServiceName, entry.Choice.Name, b.Target.ServiceID)}
		if counts[entry.Choice.Name] > 1 {
			row.name += "（" + firstNonEmpty(entry.Choice.RepositoryName, b.Target.RepositoryID, b.Target.ServiceID) + "）"
		}
		if end {
			row.blocker = s.productionBatchEndBlocker(state, *b)
			if token, err := production.BatchRecordToken(*b); err == nil {
				row.record = production.BatchEndSelection{BatchID: b.ID, ServiceID: b.Target.ServiceID, RecordToken: token}
			} else {
				row.blocker = "无法核对批次记录"
			}
		} else if !pushed {
			row.blocker = "暂无可复制的已推送 Tag"
		}
		row.selected = ui.NewSignal(!end && pushed)
		d.rows = append(d.rows, row)
	}
	if len(d.rows) > 0 {
		state.batchSelection = d
	}
}

func (s *app) productionBatchEndBlocker(state *productionUIState, b production.Batch) string {
	if view := state.views[productionKey(b.Target.Selection)]; view != nil && view.Busy {
		return "当前批次正在操作"
	}
	return production.BatchEndBlocker(b)
}

func (s *app) renderProductionBatchSelection(p palette, state *productionUIState) {
	c := ui.Current()
	changed := s.productionPresentationState().changed
	ui.DynamicOn(func() *productionBatchSelection {
		changed.Get()
		if d := state.batchSelection; d != nil && d.scope.current(s, state) {
			return d
		}
		return nil
	}, func(d *productionBatchSelection) {
		if d == nil {
			return
		}
		closeDialog := s.productionAction(func() {
			if d.request == nil && state.batchSelection == d {
				state.batchSelection = nil
			}
		})
		ui.Watch(d.open.Get, func(open, wasOpen bool) {
			if !open && wasOpen {
				if d.request != nil {
					d.open.Set(true)
				} else {
					closeDialog()
				}
			}
		})
		title, about, button := "发版清单", "每个服务复制最近一次已确认推送的 Tag。", "复制所选"
		if d.end {
			title, about, button = "批量结束发布", "请选择要结束的批次。历史、远端分支、Tag 和工作区都会保留。", "核对所选"
		}
		ui.DialogBase(d.open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Direction(style.Vertical), style.Align(style.Center), style.Justify(style.Center),
				style.Padding(12), style.Background(style.RGBA(0, 0, 0, .16)))
			panel.Key("production-batch-selection").Label(title).Style(style.Width(560), style.MaxWidth(style.Percent(100)),
				style.MaxHeight(style.Percent(88)), style.MinWidth(0), style.MinHeight(0), style.Padding(16), style.Gap(10),
				style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(14)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(8)).Children(func() {
					label(title, 16, p.text).Style(style.Grow(1), style.FontWeight(600))
					iconButton("production-batch-selection-close", "close", "关闭", p).AutoFocus().Disabled(func() bool {
						changed.Get()
						return d.request != nil || s.productionConfirmationVisible()
					}).OnClick(closeDialog)
				})
				label(about, 12, p.muted).Style(style.Wrap(true))
				ui.ScrollView().Style(style.Width(style.Fill), style.MinHeight(0), style.MaxHeight(style.Percent(66)), style.Shrink(1), style.Gap(4)).Children(func() {
					for _, row := range d.rows {
						ui.Column().Key("production-batch-select-"+row.batch.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(8), style.Gap(4),
							style.Background(p.soft), style.Radius(7)).Children(func() {
							ui.Checkbox(row.selected, row.name).Disabled(func() bool {
								changed.Get()
								return d.request != nil || row.blocker != "" || s.productionConfirmationVisible()
							})
							more := row.batch.ReleaseBranch
							if row.tag.Name != "" {
								more = strings.TrimSpace(more + "  " + row.tag.Name + " · " + productionTagBuildLabel(row.tag.Status.Build))
							}
							if more != "" {
								label(more, 12, p.muted).Style(style.Wrap(true))
							}
							ui.Dynamic(func() {
								changed.Get()
								if note := firstNonEmpty(row.result, row.blocker); note != "" {
									label(note, 12, p.muted).Style(style.Wrap(true)).Selectable()
								}
							})
						})
					}
				})
				ui.Dynamic(func() {
					changed.Get()
					if d.request != nil {
						label("正在结束所选批次…", 12, p.muted)
					} else if d.message != "" {
						label(d.message, 12, p.muted).Style(style.Wrap(true)).Selectable()
					}
				})
				ui.Button(button).Key("production-batch-selection-continue").Style(style.AlignSelf(style.End)).Disabled(func() bool {
					changed.Get()
					return d.request != nil || s.productionConfirmationVisible() || len(d.selectedRows()) == 0
				}).OnClick(s.productionAction(func() {
					if d.end {
						s.confirmProductionBatchSelection(state, d)
					} else {
						s.copyProductionBatchSelection(c, state, d)
					}
				}))
			})
		})
	})
}

func (d *productionBatchSelection) selectedRows() []*productionBatchSelectionRow {
	var rows []*productionBatchSelectionRow
	for _, row := range d.rows {
		if row.selected.Get() && row.blocker == "" {
			rows = append(rows, row)
		}
	}
	return rows
}

func (s *app) copyProductionBatchSelection(c *ui.Context, state *productionUIState, d *productionBatchSelection) {
	if state.batchSelection != d || !d.scope.current(s, state) {
		return
	}
	var lines []string
	for _, row := range d.selectedRows() {
		b := state.findBatch(row.batch.Target.Selection, row.batch.ID)
		if b == nil || b.Ended || b.Target != row.batch.Target {
			d.message = "发布批次已变化，请关闭后重新选择。"
			return
		}
		tag, ok := latestPushedProductionTag(*b)
		if !ok || tag.Name != row.tag.Name || tag.Commit != row.tag.Commit || tag.PushedAt != row.tag.PushedAt {
			d.message = "已推送 Tag 已变化，请关闭后重新选择。"
			return
		}
		lines = append(lines, row.name+"："+tag.Name)
	}
	if len(lines) > 0 && s.copyTextToClipboard(c, strings.Join(lines, "\n"), "发版清单已复制") {
		state.batchSelection = nil
	}
}

func (s *app) confirmProductionBatchSelection(state *productionUIState, d *productionBatchSelection) {
	if state.batchSelection != d || !d.scope.current(s, state) || d.request != nil {
		return
	}
	rows := d.selectedRows()
	if len(rows) == 0 {
		return
	}
	title := fmt.Sprintf("结束所选 %d 个生产批次？", len(rows))
	if !s.showConfirmationDialog(title, "", "", []confirmationDialogButton{{label: "确认结束", primary: true}, {label: "取消"}}, 1, 1, func(button int) {
		if button == 0 {
			s.endProductionBatchSelection(state, d, rows)
		}
	}) {
		return
	}
	dialog := s.confirmationDialog
	dialog.Current = func() bool { return state.batchSelection == d && d.scope.current(s, state) && d.request == nil }
	for _, row := range rows {
		dialog.Summary = append(dialog.Summary, confirmationDialogField{Label: row.name, Value: row.batch.ReleaseBranch})
	}
	dialog.Notices = []string{"本次操作只结束所选本地批次，保留历史、远端分支、Tag 和工作区。"}
}

func (s *app) endProductionBatchSelection(state *productionUIState, d *productionBatchSelection, rows []*productionBatchSelectionRow) {
	if state.batchSelection != d || !d.scope.current(s, state) || d.request != nil {
		return
	}
	var selected []production.BatchEndSelection
	for _, row := range rows {
		current := state.findBatch(row.batch.Target.Selection, row.batch.ID)
		token := ""
		if current != nil {
			token, _ = production.BatchRecordToken(*current)
		}
		if current == nil || token != row.record.RecordToken {
			row.result = "批次已变化，请重新打开后核对。"
			continue
		}
		if reason := s.productionBatchEndBlocker(state, *current); reason != "" {
			row.result = reason
			continue
		}
		selected = append(selected, row.record)
	}
	if len(selected) == 0 {
		d.message = "所选批次已变化或仍有操作待处理。"
		return
	}
	d.message = ""
	action := application.Action{Kind: "production.end-selected", Payload: map[string]any{
		"selection": selected, "confirmed": true, "expectedHome": d.scope.home,
	}}
	s.dispatchProductionBackground(state, d.scope.connection, &d.request, action, func(reply application.ActionResult, err error) {
		if !d.scope.current(s, state) {
			return
		}
		read, err := genbuReadData[[]production.BatchEndResult](reply, err)
		if err != nil {
			d.message = err.Error()
			return
		}
		ended := 0
		for i, expected := range selected {
			for _, row := range rows {
				if row.record != expected {
					continue
				}
				if i >= len(read) || read[i].BatchID != expected.BatchID || read[i].ServiceID != expected.ServiceID {
					row.result = "回执与原批次不一致，请重新读取。"
					continue
				}
				result := read[i]
				if result.Error != "" {
					row.result = result.Error
					continue
				}
				if b := result.Batch; b != nil && b.ID == expected.BatchID && b.Target == row.batch.Target && b.Ended {
					state.mergeBatch(*b)
					state.stopProductionProbe(b.ID)
					row.blocker, row.result = "批次已结束", "批次已结束"
					row.selected.Set(false)
					ended++
				} else {
					row.result = "无法核对批次已结束，请重新读取。"
				}
			}
		}
		d.message = fmt.Sprintf("已结束 %d 个批次", ended)
		if remaining := len(rows) - ended; remaining != 0 {
			d.message += fmt.Sprintf(" · %d 个未结束", remaining)
		}
		state.detachEndedProductionBatches()
	})
}
