package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

type completedTaskArchiveRow struct {
	scope   taskArchiveConfirmationScope
	name    string
	checked *ui.Signal[bool]
	result  *ui.Signal[string]
}

type completedTaskArchive struct {
	rows                       []completedTaskArchiveRow
	running, started, stopping *ui.Signal[bool]
}

func (s *app) hasCompletedTasks() bool {
	for _, item := range s.taskUnit.state.tasks {
		if !item.archived && taskIndexStatusGroup(s.taskRequirementStatus(item)) == taskIndexGroupComplete {
			return true
		}
	}
	return false
}

func (s *app) openCompletedTaskArchive(index *taskIndexBrowsingState) {
	if s.page != "tasks" || s.loading || s.busy || s.dialogOpen || s.backend == nil {
		return
	}
	dialog := &completedTaskArchive{running: ui.NewSignal(false), started: ui.NewSignal(false), stopping: ui.NewSignal(false)}
	for _, item := range s.taskUnit.state.tasks {
		if taskIndexStatusGroup(s.taskRequirementStatus(item)) != taskIndexGroupComplete {
			continue
		}
		if scope, current := s.taskArchiveScope(item); current {
			dialog.rows = append(dialog.rows, completedTaskArchiveRow{
				scope: scope, name: firstNonEmpty(item.title, item.id),
				checked: ui.NewSignal(false), result: ui.NewSignal(""),
			})
		}
	}
	if len(dialog.rows) > 0 {
		index.completedArchive = dialog
	}
}

func (s *app) archiveTaskAttention(index *taskIndexBrowsingState, row completedTaskArchiveRow) string {
	task := s.taskUnit.taskByID(row.scope.taskID)
	if task.id == "" || task.createdAt != row.scope.taskCreatedAt || task.path != row.scope.taskPath {
		return "任务已变化"
	}
	var parts []string
	if view := index.view; view != nil {
		work := view.work.Get()
		if counts, ok := work[dashboardTarget(task)]; ok {
			for _, count := range []progressCount{counts.blockers, counts.plans} {
				if count.caption != "" {
					parts = append(parts, count.caption)
				}
			}
		} else if work == nil {
			parts = append(parts, "进展尚未加载")
		}
	}
	if count := len(s.pendingWorktreeRequestsFor(task)); count > 0 {
		parts = append(parts, worktreeReviewCountText(count))
	}
	return strings.Join(parts, " · ")
}

func (s *app) renderCompletedTaskArchive(p palette, index *taskIndexBrowsingState) {
	shell := s.desktopState()
	c := ui.Current()
	size := c.Size()
	ui.DynamicOn(func() *completedTaskArchive {
		_ = shell.changes.Get()
		if s.page != "tasks" {
			return nil
		}
		return index.completedArchive
	}, func(dialog *completedTaskArchive) {
		if dialog == nil {
			return
		}
		selected := ui.NewMemo(func() int {
			total := 0
			for _, row := range dialog.rows {
				if row.checked.Get() {
					total++
				}
			}
			return total
		})
		open := ui.NewSignal(true)
		close := func() {
			if dialog.running.Peek() {
				dialog.stopping.Set(true)
				return
			}
			if index.completedArchive == dialog {
				index.completedArchive = nil
				s.refreshDesktop()
			}
		}
		ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
			lifecyclePanel(p, backdrop, panel, "completed-task-archive-dialog",
				func() style.Length { return style.Px(max(1, min(550, size.Get().Width-28))) },
				func() style.Length { return style.Px(max(1, min(660, size.Get().Height-28))) })
			panel.Label("批量归档已结束任务")
			label("批量归档已结束任务", 18, p.text).Style(style.FontWeight(600), style.Wrap(true))
			label("请核对未完成事项。归档会结束待审申请。任务可恢复，资料、代码和工作区保留在原处。", 12, p.muted).Style(style.Wrap(true))
			ui.Show(func() bool { return !dialog.started.Get() && len(dialog.rows) > 1 }, func() {
				requirementProgressButton(p, "completed-task-archive-select-all", func() string {
					if selected.Get() == len(dialog.rows) {
						return "取消全选"
					}
					return "选择全部已结束任务"
				}, false).OnClick(func() {
					checked := selected.Peek() != len(dialog.rows)
					for _, row := range dialog.rows {
						row.checked.Set(checked)
					}
				})
			})
			ui.ScrollView().Key("completed-task-archive-list").Style(style.Width(style.Fill), style.MinHeight(0),
				style.MaxHeight(func() style.Length { return style.Px(max(64, min(440, size.Get().Height-185))) })).Children(func() {
				for i, row := range dialog.rows {
					ui.Column().Style(style.Width(style.Fill), style.Padding(8, 4), style.Gap(2), style.NoShrink(true)).Children(func() {
						ui.Checkbox(row.checked, row.name).Key("completed-task-archive-item-" + row.scope.taskID).
							Label("选择归档 " + row.name).Disabled(dialog.started.Get)
						attention := func() string {
							_ = shell.changes.Get()
							return s.archiveTaskAttention(index, dialog.rows[i])
						}
						ui.Show(func() bool { return !dialog.started.Get() && attention() != "" }, func() {
							requirementText(attention, 11, p.amber).Style(style.Width(style.Fill), style.Wrap(true))
						})
						ui.Show(func() bool { return row.result.Get() != "" }, func() {
							requirementText(row.result.Get, 12, p.muted).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
						})
					})
				}
			})
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Show(dialog.running.Get, func() {
					action("completed-task-archive-stop", "close", "停止后续归档", p, false).Disabled(dialog.stopping.Get).
						OnClick(func() { dialog.stopping.Set(true) })
				}, func() {
					action("completed-task-archive-close", "close", "关闭", p, false).OnClick(close)
				})
				ui.Show(func() bool { return !dialog.started.Get() }, func() {
					requirementProgressButton(p, "completed-task-archive-confirm", func() string {
						return fmt.Sprintf("归档所选（%d）", selected.Get())
					}, true).Disabled(func() bool {
						_ = shell.changes.Get()
						return selected.Get() == 0 || s.busy
					}).OnClick(func() {
						if s.busy || selected.Peek() == 0 {
							return
						}
						dialog.started.Set(true)
						dialog.running.Set(true)
						for _, row := range dialog.rows {
							if row.checked.Peek() {
								row.result.Set("等待归档")
							}
						}
						s.advanceCompletedTaskArchive(index, dialog, 0)
					})
				})
			})
		}, close)
	})
}

func (s *app) advanceCompletedTaskArchive(index *taskIndexBrowsingState, dialog *completedTaskArchive, start int) {
	if index.completedArchive != dialog || !dialog.running.Peek() {
		return
	}
	for i := start; i < len(dialog.rows); i++ {
		row := dialog.rows[i]
		if !row.checked.Peek() {
			continue
		}
		if dialog.stopping.Peek() || s.page != "tasks" {
			row.result.Set("未执行")
			continue
		}
		action, current := s.taskArchiveConfirmationAction(row.scope)
		if !current || taskIndexStatusGroup(s.taskRequirementStatus(s.taskUnit.taskByID(row.scope.taskID))) != taskIndexGroupComplete {
			row.result.Set("已跳过，任务状态已变化")
			continue
		}
		row.result.Set("正在归档…")
		s.dispatchTaskContextActionWithCompletion(action, &row.scope, func(result application.ActionResult, actionErr, refreshErr error) {
			switch {
			case refreshErr != nil:
				dialog.stopping.Set(true)
				row.result.Set("归档结果待核对，刷新失败：" + refreshErr.Error())
			case actionErr != nil:
				row.result.Set("归档失败：" + actionErr.Error())
			default:
				task := s.taskUnit.taskByID(row.scope.taskID)
				if task.path != row.scope.taskPath || task.createdAt != row.scope.taskCreatedAt || !task.archived {
					dialog.stopping.Set(true)
					row.result.Set("归档结果待核对")
				} else {
					row.result.Set(firstNonEmpty(result.Message, "已归档"))
				}
			}
			if s.win != nil && !s.win.IsDestroyed() {
				s.postDesktop(s.win, func() { s.advanceCompletedTaskArchive(index, dialog, i+1) })
			} else {
				s.advanceCompletedTaskArchive(index, dialog, i+1)
			}
		})
		return
	}
	dialog.running.Set(false)
	s.refreshDesktop()
}
