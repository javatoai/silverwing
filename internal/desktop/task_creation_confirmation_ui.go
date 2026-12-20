package desktop

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/workspace"
)

func (s *app) renderTaskCreationBranchReuseDialog(p palette, state *taskCreationState) {
	if state == nil {
		return
	}
	size := ui.Current().Size()
	previewFor := func() *taskCreationPreview {
		if state.view != nil {
			_ = state.view.revision.Get()
		}
		if state.phase == "confirm" && state.preview != nil && len(state.preview.conflicts) > 0 {
			return state.preview
		}
		return nil
	}
	ui.DynamicOn(previewFor, func(preview *taskCreationPreview) {
		if preview == nil {
			return
		}
		conflicts, token := preview.conflicts, state.token
		current := func() bool {
			return s.taskUnit.state.taskCreation == state && state.phase == "confirm" && state.preview == preview
		}
		open := ui.NewSignal(true)
		ack := ui.NewSignal(preview.sharedAck)
		locked, occupied := taskCreationBranchReuseGates(conflicts)
		height := func() style.Length { return style.Px(min(720, max(300, size.Get().Height-32))) }
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(style.RGBA(0, 0, 0, .4)))
			panel.Key("task-create-branch-reuse-confirmation-"+token).Label("确认复用已有分支").Style(
				style.Width(func() style.Length { return style.Px(min(760, max(320, size.Get().Width-32))) }),
				style.Height(height), style.MaxHeight(height), style.Padding(18), style.Gap(12), style.Background(p.surface),
				style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16),
			)
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
					label("确认复用已有分支", 17, p.text).Style(style.FontWeight(600))
					label(fmtTaskCreationReuseCount(len(conflicts)), 11, p.muted)
				})
				pill(fmt.Sprintf("%d 项", len(conflicts)), p)
			})
			label("创建后会在新任务工作区中复用这些本地或远程分支；提交时仍会再次校验分支状态。", 11, p.muted).
				Style(style.Width(style.Fill), style.Wrap(true), style.NoShrink(true))
			ui.ScrollView().Key("task-create-branch-reuse-conflicts-"+token).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0),
				style.Gap(7),
			).Label("分支复用冲突列表").Children(func() {
				for index, conflict := range conflicts {
					ui.Row().Key(fmt.Sprintf("task-create-branch-reuse-conflict-%s-%d", token, index)).
						Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() { renderBranchReuseConflictSummary(p, conflict) })
						action(fmt.Sprintf("task-create-conflict-locate-%s-%d", token, index), "search", "定位配置", p, false).OnClick(func() {
							if current() {
								s.returnTaskCreationToEditing(state)
								s.focusTaskCreationConflict(conflict)
								open.Set(false)
								s.taskCreationViewChanged()
							}
						})
					})
				}
			})
			if occupied {
				s.settingsBoundChoice(p, "task-create-shared-ack", "我了解已检出的分支会在多个 Worktree 间共享", ack.Get, func() {
					if current() {
						preview.sharedAck = true
						ack.Set(true)
					}
				})
			}
			if locked {
				label("锁定的 Worktree 不能自动清理或强制复用；请先解锁并重新预检。", 11, p.amber).Style(style.Width(style.Fill), style.Wrap(true), style.NoShrink(true))
			}
			ui.Divider().Style(style.NoShrink(true))
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.NoShrink(true), style.Wrap(true), style.Justify(style.End)).Children(func() {
				action("task-create-reuse-back-"+token, "", "返回修改", p, false).AutoFocus().OnClick(func() { open.Set(false) })
				confirm := "确认复用并创建"
				action("task-create-reuse-confirm-"+token, "", confirm, p, true).Disabled(func() bool {
					if state.view != nil {
						_ = state.view.revision.Get()
					}
					return locked || occupied && !ack.Get() || s.busy
				}).OnClick(func() {
					if !current() || locked || occupied && !ack.Peek() || s.busy {
						return
					}
					keys := make([]workspace.BranchReuseKey, 0, len(conflicts))
					for _, conflict := range conflicts {
						keys = append(keys, conflict.Key)
					}
					s.submitTaskCreation(keys)
					s.taskCreationViewChanged()
				})
			})
		})
		ui.Watch(open.Get, func(show, _ bool) {
			if !show && current() {
				s.returnTaskCreationToEditing(state)
				s.taskCreationViewChanged()
			}
		})
	})
}

func fmtTaskCreationReuseCount(count int) string {
	if count == 1 {
		return "有 1 个模块的目标分支已存在。"
	}
	return fmt.Sprintf("有 %d 个模块的目标分支已存在。", count)
}

func taskCreationBranchReuseGates(conflicts []workspace.BranchReuseConflict) (locked, occupied bool) {
	for _, conflict := range conflicts {
		locked = locked || len(conflict.LockedWorktreePaths) > 0
		occupied = occupied || conflict.RequiresForceAttach
	}
	return locked, occupied
}

func (s *app) returnTaskCreationToEditing(state *taskCreationState) {
	if state == nil || s.taskUnit.state.taskCreation != state || state.phase != "confirm" {
		return
	}
	state.preview = nil
	state.phase = "editing"
	state.inlineError = ""
}
