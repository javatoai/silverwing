package desktop

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) renderTagHistoryDeleteDialog(p palette, state *tagHistoryViewState) {
	changes := s.desktopState().changes
	size := ui.Current().Size()
	open := ui.NewSignal(false)
	ui.Watch(func() bool {
		changes.Get()
		return state.DeleteOpen && s.tagHistoryStateCurrent(state)
	}, func(visible, _ bool) { open.Set(visible) })
	ui.Watch(open.Get, func(visible, _ bool) {
		if !visible && state.DeleteOpen {
			state.DeleteOpen = false
			s.refreshDesktop()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
		panel.Key("tag-history-delete-dialog").Style(
			style.Width(func() float32 { return min(520, max(1, size.Get().Width-32)) }),
			style.Padding(20), style.Gap(14), style.Background(p.surface), style.Radius(14),
		).Children(func() {
			title := fmt.Sprintf("删除 %d 批 Tag 历史", len(state.DeleteGroupIDs))
			if state.DeleteAll {
				title = "清空该任务的本地 Tag 历史"
			}
			label(title, 17, p.text).Style(style.FontWeight(600), style.Wrap(true))
			label("仅删除当前任务所选完整批次的本地构建记录和历史汇总。Git Tag、代码、任务及资料目录会保留。", 12, p.muted).Style(style.Wrap(true))
			ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
				action("tag-history-delete-cancel", "close", "取消", p, false).OnClick(func() { open.Set(false) })
				action("tag-history-delete-confirm", "delete", "确认删除", p, true).Disabled(func() bool {
					changes.Get()
					return s.busy || len(state.DeleteIDs) == 0
				}).OnClick(func() {
					if !state.DeleteOpen || s.busy || len(state.DeleteIDs) == 0 || !s.tagHistoryStateCurrent(state) {
						return
					}
					defer s.refreshDesktop()
					records := s.taskTagHistoryRecords(state.TaskID)
					s.reconcileTagHistorySelection(state, filterTagHistory(records, "", false))
					if !state.DeleteOpen {
						return
					}
					kind := "tag.history.delete"
					if state.DeleteAll {
						kind = "tag.history.clear"
					}
					payload := tagHistoryScopePayload(state)
					payload["operationIds"] = append([]string(nil), state.DeleteIDs...)
					state.DeleteOpen = false
					open.Set(false)
					s.act(kind, state.TaskID, "", "", "", "", payload)
				})
			})
		})
	})
}
