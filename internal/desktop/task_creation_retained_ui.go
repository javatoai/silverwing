package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// taskCreationView keeps the input and scroll state attached to the same
// mounted dialog while lookups and validation update its controlled fields.
type taskCreationView struct {
	open, locked                      *ui.Signal[bool]
	name, branch, search, requirement *ui.Signal[string]
	revision                          *ui.Signal[uint64]
}

func newTaskCreationView(state *taskCreationState, requirements *taskCreationRequirementsState) *taskCreationView {
	return &taskCreationView{
		open: ui.NewSignal(true), locked: ui.NewSignal(taskCreationLocked(state)),
		name: ui.NewSignal(state.draft.TaskName), branch: ui.NewSignal(state.draft.Branch),
		search: ui.NewSignal(state.serviceSearch), requirement: ui.NewSignal(requirements.query),
		revision: ui.NewSignal(uint64(0)),
	}
}

func taskCreationLocked(state *taskCreationState) bool {
	return state.phase == "preview" || state.phase == "creating"
}

func (s *app) taskCreationViewChanged() {
	if s.shell == nil {
		s.publishTaskCreationView()
		return
	}
	s.refreshDesktop()
}

func (s *app) publishTaskCreationView() {
	state := s.taskUnit.state.taskCreation
	if state == nil || state.view == nil || !s.dialogOpen || s.form.mode != "task-create" {
		return
	}
	requirements := s.ensureTaskCreationRequirements()
	s.syncTaskCreationDraft()
	s.startTaskCreationDirectoryCheck(false)
	s.ensureTaskCreationAINamingScope()

	view := state.view
	view.name.Set(state.draft.TaskName)
	view.branch.Set(state.draft.Branch)
	view.search.Set(state.serviceSearch)
	view.requirement.Set(requirements.query)
	view.locked.Set(taskCreationLocked(state))
	view.revision.Update(func(value uint64) uint64 { return value + 1 })
}

func taskCreationText(text func() string, size float32, color style.Color) ui.Element {
	return ui.Text(text).Style(style.FontSize(size), style.TextColor(color))
}

func taskCreationDescription(text func() string, size float32, color style.Color) {
	ui.Show(func() bool { return text() != "" }, func() {
		taskCreationText(text, size, color).Style(style.Width(style.Fill), style.Wrap(true))
	})
}

func (s *app) taskCreationVisibleProgress(state *taskCreationState) *taskCreationProgressState {
	_ = state.view.revision.Get()
	progress := state.creationProgress
	if state.phase == "editing" && progress != nil && progress.finished && progress.signature != "" &&
		!taskCreationProgressHasCleanupFailure(progress) && progress.signature != s.taskCreationSignature() {
		return nil
	}
	return progress
}

func taskCreationFocus(view *taskCreationView, el ui.Element, requested func() bool, clear func()) {
	c := ui.Current()
	ui.Watch(view.revision.Get, func(_, _ uint64) {
		if requested() {
			c.Post(func() {
				if requested() && el.Valid() {
					el.Focus()
					el.ScrollIntoView(ui.ScrollIntoViewOptions{})
					clear()
				}
			})
		}
	})
}

func (s *app) renderTaskCreationDialog(p palette) bool {
	ctx := ui.Current()
	state := s.taskUnit.state.taskCreation
	if state == nil || !s.dialogOpen || s.form.mode != "task-create" {
		return false
	}
	requirements := s.ensureTaskCreationRequirements()
	s.syncTaskCreationDraft()
	s.startTaskCreationDirectoryCheck(false)
	s.ensureTaskCreationAINamingScope()
	view := newTaskCreationView(state, requirements)
	state.view = view
	ui.OnCleanup(func() {
		if state.view == view {
			state.view = nil
			// The generic form may replace this dialog without invoking its
			// Cancel control. Leave the incoming form open and retire only
			// the reads and editor associated with the outgoing creation.
			if s.taskUnit.state.taskCreation == state && (!s.dialogOpen || s.form.mode != "task-create") {
				s.retireTaskCreation(state)
			}
		}
	})
	size := ctx.Size()
	modalWidth := func() float32 { return max(1, min(1120, size.Get().Width-24)) }
	ui.DialogBase(view.open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, .32)))
		panel.Key("task-create-dialog").Label("创建任务表单").Style(
			style.Width(func() style.Length { return style.Px(modalWidth()) }),
			style.Height(func() style.Length { return style.Px(max(1, min(900, size.Get().Height-24))) }),
			style.Padding(16), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(18),
		)
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.MinWidth(0), style.NoShrink(true)).Children(func() {
			label(state.title, 20, p.text).Style(style.FontWeight(600), style.Grow(1), style.SingleLine(true))
			label("名称、分支和模块设置只应用于本次任务。", 11, p.muted).Style(style.SingleLine(true))
		})
		ui.Divider().Style(style.NoShrink(true))
		ui.Row().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Gap(12), style.Align(style.Stretch)).Children(func() {
			ui.Column().Style(style.Width(func() style.Length { return style.Px(max(250, (modalWidth()-44)/2)) }),
				style.MinWidth(250), style.Height(style.Fill), style.MinHeight(0), style.Gap(8),
			).Children(func() { s.renderTaskCreationMainFields(p, state) })
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Gap(8)).
				Label("任务服务与模块").Disabled(func() bool { _ = view.revision.Get(); return s.busy || view.locked.Get() }).
				Children(func() { s.renderTaskCreationSelections(p) })
		})
		s.renderTaskCreationFooter(p, state)
		s.renderTaskCreationBranchReuseDialog(p, state)
		s.renderTaskCreationGeneratedPreview(p, state)
	})
	ui.Watch(view.open.Get, func(open, _ bool) {
		if open || s.taskUnit.state.taskCreation != state {
			return
		}
		if taskCreationLocked(state) {
			view.open.Set(true)
			return
		}
		s.requestTaskCreationDismiss()
		s.taskCreationViewChanged()
	})
	return true
}

func (s *app) renderTaskCreationMainFields(p palette, state *taskCreationState) {
	view := state.view
	progress := func() *taskCreationProgressState { return s.taskCreationVisibleProgress(state) }
	ui.ScrollView().Style(style.Width(style.Fill), style.MinHeight(0), style.Padding(2), style.Gap(11),
		style.Grow(func() float32 {
			if progress() == nil {
				return 1
			}
			return 0
		}),
	).Label("任务基本信息").Focusable().Disabled(func() bool { _ = view.revision.Get(); return s.busy || view.locked.Get() }).Children(func() {
		s.renderTaskCreationRequirements(p)
		ui.Column().Style(style.Gap(6)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				label("任务名称 / 文件夹名", 12, p.muted)
				ui.Show(func() bool {
					_ = view.revision.Get()
					return state.aiEligible && state.config.AIRequirementNamingEnabled
				}, func() {
					iconButton("task-create-ai-name", "refresh", "生成任务名和分支", p).
						Style(style.Width(28), style.Height(28), style.Radius(7)).FocusRing(true).
						Disabled(func() bool { _ = view.revision.Get(); return state.aiPending || s.busy }).OnClick(func() {
						s.requestTaskCreationAINaming(true)
						s.taskCreationViewChanged()
					})
				})
			})
			input := ui.TextInput(view.name).Placeholder("输入任务名称")
			input.Key("task-create-name").Style(style.Width(style.Fill), style.Height(36)).Label("任务名称")
			input.OnChange(func() {
				state.draft.TaskName = view.name.Peek()
				s.taskCreationViewChanged()
			})
			taskCreationFocus(view, input.Element, func() bool { return state.taskFieldFocus == "taskName" }, func() { state.taskFieldFocus = "" })
			ui.Show(func() bool { _ = view.revision.Get(); return state.aiPending }, func() {
				label("正在获取命名建议…", 11, p.muted).Style(style.Width(style.Fill), style.Wrap(true))
			})
			taskCreationDescription(func() string {
				_ = view.revision.Get()
				if state.directoryCheck.signature == s.taskCreationDirectorySignature() {
					return state.directoryCheck.message
				}
				return ""
			}, 11, p.amber)
			taskCreationDescription(func() string { _ = view.revision.Get(); return state.aiError }, 11, p.amber)
		})
		ui.Show(func() bool {
			_ = view.revision.Get()
			return !taskCreationHasSelectedServices(state) || taskCreationHasSelectedWorktreeModules(state)
		}, func() {
			ui.Column().Style(style.Gap(6)).Children(func() {
				label("任务分支", 12, p.muted)
				input := ui.TextInput(view.branch).Placeholder("例如 feature/12345_fix_issue")
				input.Key("task-create-branch").Style(style.Width(style.Fill), style.Height(36)).Label("任务分支输入")
				input.OnChange(func() {
					state.draft.Branch = view.branch.Peek()
					s.taskCreationViewChanged()
				})
				taskCreationFocus(view, input.Element, func() bool { return state.taskFieldFocus == "taskBranch" }, func() { state.taskFieldFocus = "" })
				taskCreationDescription(func() string {
					_ = view.revision.Get()
					if state.draft.MetadataHint != nil {
						return *state.draft.MetadataHint
					}
					return ""
				}, 11, p.amber)
			})
		})
		taskCreationDescription(func() string {
			active := progress()
			if active != nil && (state.phase == "creating" || active.failure != "" && strings.HasSuffix(state.inlineError, active.failure)) {
				return ""
			}
			if target := state.validationTarget; target != nil && (target.serviceID != "" || target.field == "service") {
				return ""
			}
			return state.inlineError
		}, 11, p.amber)
		ui.Show(func() bool { return progress() == nil && state.phase == "editing" }, func() {
			ui.Dynamic(func() {
				_ = view.revision.Get()
				s.renderTaskCreationWorkspacePreview(p, state)
			})
		})
	})
	ui.DynamicOn(progress, func(progress *taskCreationProgressState) {
		if progress != nil {
			s.renderTaskCreationProgress(p, progress)
		}
	})
}

func (s *app) renderTaskCreationFooter(p palette, state *taskCreationState) {
	view := state.view
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.NoShrink(true), style.Wrap(true), style.Justify(style.End)).Children(func() {
		ui.Show(view.locked, func() {
			canceling := func() bool {
				_ = view.revision.Get()
				return state.phase == "preview" && state.preflight != nil && state.preflight.cancelRequested ||
					state.phase == "creating" && s.operationCancelling
			}
			name := func() string {
				if canceling() {
					return "中断中…"
				}
				return "中断创建"
			}
			ui.ButtonBase().Key("task-create-interrupt").Style(style.Direction(style.Horizontal), style.Height(34), style.Padding(0, 16),
				style.Radius(18), style.BorderWidth(1), style.BorderColor(p.line),
			).Label(name).Disabled(func() bool {
				return canceling() || state.phase == "preview" && state.preflight == nil ||
					state.phase == "creating" && !s.canCancelOperation()
			}).Children(func() { taskCreationText(name, 12, p.text) }).OnClick(func() {
				if state.phase == "preview" {
					s.interruptTaskCreationPreflight(state)
				} else if s.canCancelOperation() {
					s.cancelAction()
				}
				s.taskCreationViewChanged()
			})
		}, func() {
			action("task-create-generated-preview", "", "查看生成说明", p, false).
				Disabled(func() bool { _ = view.revision.Get(); return s.busy }).OnClick(func() {
				s.openTaskCreationGeneratedPreview(state)
				s.taskCreationViewChanged()
			})
			action("task-create-cancel", "close", "取消", p, false).OnClick(func() {
				view.open.Set(false)
			})
			ui.Show(func() bool {
				_ = view.revision.Get()
				return state.phase == "confirm" && state.preview != nil && len(state.preview.conflicts) > 0
			}, func() {
				label("请在分支复用确认框中完成检查。", 11, p.muted).Style(style.NoShrink(true))
			}, func() {
				createLabel := func() string {
					_ = view.revision.Get()
					if taskCreationHasSelectedServices(state) {
						return "检查并创建任务"
					}
					return "创建任务"
				}
				ui.ButtonBase().Key("task-create-preflight").Label(createLabel).Style(style.Height(34), style.Padding(0, 16),
					style.Radius(18), style.Background(p.blue),
				).Disabled(func() bool { _ = view.revision.Get(); return s.busy || state.pendingPreflight || view.locked.Get() }).
					Children(func() { taskCreationText(createLabel, 12, style.Hex("#FFFFFF")) }).OnClick(func() {
					if !taskCreationLocked(state) {
						s.beginTaskCreationPreflight()
						s.taskCreationViewChanged()
					}
				})
			})
		})
	})
}

func taskCreationSelectedCount(state *taskCreationState) string {
	count := 0
	for _, selected := range state.services {
		if selected {
			count++
		}
	}
	return fmt.Sprintf("%d 已选", count)
}
