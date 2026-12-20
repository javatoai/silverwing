package desktop

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/systemtrash"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type taskDeleteDialogState struct {
	TaskID, TaskPath, TaskCreatedAt, FolderName string
	SelectionKey, SelectionPath                 string
	TaskArchived                                bool
	Page                                        string
	RequestID                                   uint64
	Risks                                       []domain.DeleteRisk
	RiskScope                                   *taskDeleteRiskScope
	Force                                       workspace.TaskForceDeletePreview
	DeleteGuard                                 string
	Open, Loading, ExternalWindowsClosed        bool
	DiscardChanges, Submitting, ForceReview     bool
	ForceConfirmed                              bool
	DeleteMaterials                             bool
	Materials                                   workspace.TaskMaterialsDeletePreview
	Error                                       string
}

var taskDeleteRequestSequence atomic.Uint64

func (s *app) openTaskDeleteDialog(t task) {
	if _, valid := s.taskActionScopeFor(t); !valid || s.busy || strings.TrimSpace(t.id) == "" {
		return
	}
	s.lastError = ""
	s.lastResult = ""
	s.cancelTaskDeleteRiskRead()
	s.taskUnit.state.taskDeleteDialog = &taskDeleteDialogState{
		TaskID: t.id, TaskPath: t.path, TaskCreatedAt: t.createdAt,
		FolderName: firstNonEmpty(t.title, t.id), Page: s.page, Open: true,
		SelectionKey: taskNavigationKey(s.taskUnit.currentTask()), SelectionPath: s.taskUnit.currentTask().path, TaskArchived: t.archived,
	}
	s.requestTaskDeleteRisks()
}

func (s *app) requestTaskDeleteRisks() {
	defer s.refreshDesktop()
	state := s.taskUnit.state.taskDeleteDialog
	if state == nil || !state.Open || state.Submitting {
		return
	}
	s.cancelTaskDeleteRiskRead()
	state.Risks = nil
	state.RiskScope = nil
	state.Force = workspace.TaskForceDeletePreview{}
	state.DeleteGuard = ""
	state.Materials = workspace.TaskMaterialsDeletePreview{}
	state.DeleteMaterials = false
	state.DiscardChanges = false
	state.ForceReview = false
	state.ForceConfirmed = false
	state.Error = ""
	state.RequestID = taskDeleteRequestSequence.Add(1)
	if s.backend == nil {
		state.Loading = false
		state.Error = "应用后端不可用。"
		return
	}
	state.Loading = true
	s.act("task.delete-risks", state.TaskID, "", "", state.TaskPath, "", map[string]any{
		"taskDeleteRequestID": fmt.Sprint(state.RequestID),
	})
}

func (s *app) closeTaskDeleteDialog() {
	s.cancelTaskDeleteRiskRead()
	state := s.taskUnit.state.taskDeleteDialog
	if state == nil {
		return
	}
	state.Open = false
	s.taskUnit.state.taskDeleteDialog = nil
	s.refreshDesktop()
}

// closeStaleTaskDeleteSubmission belongs to the action's request ID, so an old
// context result cannot leave its dialog submitting or close a newer dialog.
func (s *app) closeStaleTaskDeleteSubmission(action application.Action) {
	if !s.taskDeleteStateMatches(action) {
		return
	}
	s.closeTaskDeleteDialog()
}

func (s *app) taskDeleteStateMatches(action application.Action) bool {
	state := s.taskUnit.state.taskDeleteDialog
	if state == nil || action.TaskID != state.TaskID {
		return false
	}
	if action.Path != "" && state.TaskPath != "" && action.Path != state.TaskPath {
		return false
	}
	if action.Kind == "task.delete-risks" {
		return payloadString(action.Payload, "taskDeleteRequestID") == fmt.Sprint(state.RequestID)
	}
	return action.Kind == "task.delete" && state.Submitting &&
		payloadString(action.Payload, "taskDeleteRequestID") == fmt.Sprint(state.RequestID)
}

// applyTaskDeleteActionResult consumes the delete-risk result before the
// generic result panel can expose its raw JSON.
func (s *app) applyTaskDeleteActionResult(action application.Action, result application.ActionResult) bool {
	if action.Kind == "task.delete-risks" {
		s.applyTaskDeleteRiskResult(action, result)
		return true
	}
	if action.Kind == "task.delete" && s.taskDeleteStateMatches(action) {
		s.taskUnit.state.taskDeleteDialog = nil
		if strings.TrimSpace(result.Text) != "" {
			s.lastMessage = result.Text
		}
		s.lastResult = ""
		return true
	}
	return false
}

// applyTaskDeleteActionFailure keeps inspection failures in the dialog and
// lets task.delete failures continue through the generic error path.
func (s *app) applyTaskDeleteActionFailure(action application.Action, cause error) bool {
	if action.Kind == "task.delete-risks" {
		s.applyTaskDeleteRiskFailure(action, cause)
		return true
	}
	if action.Kind != "task.delete" || !s.taskDeleteStateMatches(action) {
		return false
	}
	state := s.taskUnit.state.taskDeleteDialog
	state.Loading = false
	state.Submitting = false
	if strings.TrimSpace(payloadString(action.Payload, "forceGuard")) != "" {
		state.Force = workspace.TaskForceDeletePreview{}
		state.ForceReview = false
		state.ForceConfirmed = false
		state.Risks = nil
		state.RiskScope = nil
		if s.taskUnit.taskByID(state.TaskID).id == "" {
			s.taskUnit.state.taskDeleteDialog = nil
			return true
		}
		if cause != nil {
			state.Error = cause.Error()
		} else {
			state.Error = "强制删除结果无法确认，请重新检查。"
		}
		return true
	}
	// A cleanup error can arrive after the task itself was removed. The root
	// dispatcher has already applied the refreshed snapshot in that case.
	if s.taskUnit.taskByID(state.TaskID).id == "" {
		s.taskUnit.state.taskDeleteDialog = nil
	}
	return false
}

func (s *app) applyTaskDeleteRiskResult(action application.Action, result application.ActionResult) {
	if !s.taskDeleteStateMatches(action) {
		return
	}
	state := s.taskUnit.state.taskDeleteDialog
	state.Loading = false
	state.Error = ""
	data, err := json.Marshal(result.Data)
	var preview workspace.TaskDeletePreview
	if err == nil {
		err = json.Unmarshal(data, &preview)
	}
	if err != nil {
		// Optional test/older read adapters may still return the risk array.
		risks, legacyErr := decodeData[domain.DeleteRisk](result.Data)
		if legacyErr != nil {
			state.Risks = nil
			state.RiskScope = nil
			state.Error = "删除检查结果格式错误"
			return
		}
		preview.Risks = risks
	}
	state.Materials = preview.Materials
	state.Force = preview.Force
	state.DeleteGuard = preview.Guard
	state.ForceReview = false
	state.ForceConfirmed = false
	if !state.Materials.CanDelete {
		state.DeleteMaterials = false
	}
	risks := preview.Risks
	state.Risks = risks
}

func (s *app) applyTaskDeleteRiskFailure(action application.Action, cause error) {
	if !s.taskDeleteStateMatches(action) {
		return
	}
	state := s.taskUnit.state.taskDeleteDialog
	state.Loading = false
	state.Risks = nil
	state.RiskScope = nil
	state.Error = "删除风险检查失败，请重新检查。"
	if cause != nil {
		state.Error = cause.Error()
	}
}

func (s *app) taskDeleteHasStatusCheckFailure() bool {
	state := s.taskUnit.state.taskDeleteDialog
	if state == nil {
		return false
	}
	for _, risk := range state.Risks {
		if risk.StatusCheckError != nil {
			return true
		}
	}
	return false
}

func (s *app) taskDeleteNeedsDiscardAck() bool {
	state := s.taskUnit.state.taskDeleteDialog
	if state == nil {
		return false
	}
	for _, risk := range state.Risks {
		if risk.StatusCheckError == nil {
			return true
		}
	}
	return false
}

func (state *taskDeleteDialogState) taskDeleteForceIsConfirmed() bool {
	return state != nil && state.ForceReview && state.ForceConfirmed && state.Force.CanForce && strings.TrimSpace(state.Force.Guard) != ""
}

func (s *app) taskDeleteConfirmationAction() (application.Action, bool) {
	state := s.taskUnit.state.taskDeleteDialog
	forceConfirmed := state.taskDeleteForceIsConfirmed()
	forceInspectionBlocksNormalDelete := state != nil && (state.Force.CanForce || strings.TrimSpace(state.Force.Reason) != "")
	if state == nil || !state.Open || state.Loading || state.Submitting || state.Error != "" || s.busy ||
		!state.ExternalWindowsClosed || forceInspectionBlocksNormalDelete && !forceConfirmed ||
		(s.taskDeleteHasStatusCheckFailure() && !forceConfirmed) || (state.DeleteMaterials && !state.Materials.CanDelete) ||
		(s.taskDeleteNeedsDiscardAck() && !state.DiscardChanges && !forceConfirmed) {
		return application.Action{}, false
	}
	current := s.taskUnit.taskByID(state.TaskID)
	if current.id == "" || (state.TaskPath != "" && current.path != state.TaskPath) ||
		(state.TaskCreatedAt != "" && current.createdAt != state.TaskCreatedAt) {
		return application.Action{}, false
	}
	if state.RiskScope != nil {
		scope, ok := s.taskDeleteRiskCurrentScope(state)
		if !ok || scope != *state.RiskScope {
			return application.Action{}, false
		}
	}
	forceDiscard := !forceConfirmed && len(state.Risks) > 0 && state.DiscardChanges
	return application.Action{
		Kind: "task.delete", TaskID: state.TaskID, Path: state.TaskPath,
		Payload: map[string]any{
			"forceDiscard": forceDiscard, "taskDeleteRequestID": fmt.Sprint(state.RequestID),
			"deleteMaterials": state.DeleteMaterials, "materialsGuard": state.Materials.Guard,
			"forceGuard":          forceGuard(state, forceConfirmed),
			"deleteGuard":         state.DeleteGuard,
			"taskDeleteCreatedAt": state.TaskCreatedAt,
		},
	}, true
}

func forceGuard(state *taskDeleteDialogState, confirmed bool) string {
	if state == nil || !confirmed {
		return ""
	}
	return state.Force.Guard
}

func (s *app) confirmTaskDelete() {
	defer s.refreshDesktop()
	action, ok := s.taskDeleteConfirmationAction()
	if !ok {
		return
	}
	state := s.taskUnit.state.taskDeleteDialog
	scope, valid := s.taskMenuScopeFor(s.taskUnit.taskByID(state.TaskID))
	if !valid || scope.taskPath != state.TaskPath || scope.taskCreatedAt != state.TaskCreatedAt ||
		scope.page != state.Page || scope.archived != state.TaskArchived {
		state.Error = errTaskContextChanged.Error()
		state.Loading = false
		state.Submitting = false
		return
	}
	state.Loading = true
	state.Submitting = true
	state.Error = ""
	s.dispatchTaskContextActionWithCompletion(action, &scope, func(_ application.ActionResult, err, _ error) {
		if err != nil && s.taskUnit.state.taskDeleteDialog == state && state.Submitting {
			state.Loading = false
			state.Submitting = false
			state.Error = err.Error()
		}
	})
}

func (s *app) renderTaskDeleteDialog(p palette) {
	state := s.taskUnit.state.taskDeleteDialog
	if state == nil || !state.Open {
		return
	}
	size := ui.Current().Size()
	changed := s.desktopState().changes
	open := ui.NewSignal(true)
	externalClosed := s.lifecycleCheckboxValue(&state.ExternalWindowsClosed, changed)
	deleteMaterials := s.lifecycleCheckboxValue(&state.DeleteMaterials, changed)
	discardChanges := s.lifecycleCheckboxValue(&state.DiscardChanges, changed)
	forceConfirmed := s.lifecycleCheckboxValue(&state.ForceConfirmed, changed)
	working := func() bool { changed.Get(); return state.Loading || state.Submitting }
	forceReview := func() bool { changed.Get(); return state.ForceReview }
	setForceReview := func(on bool) {
		if s.taskUnit.state.taskDeleteDialog == state && !working() {
			state.ForceReview = on
			state.ForceConfirmed = false
			s.refreshDesktop()
		}
	}
	height := func() float32 { return max(1, min(640, size.Get().Height-32)) }
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		lifecyclePanel(p, backdrop, panel, "task-delete-dialog",
			func() style.Length { return style.Px(max(1, min(620, size.Get().Width-48))) },
			func() style.Length { return style.Px(height()) },
		)
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			icon("delete", 18, p.danger)
			label("删除任务", 17, p.text).Style(style.FontWeight(600), style.Grow(1))
		})
		ui.ScrollView().Style(
			style.Width(style.Fill), style.MinHeight(0),
			style.MaxHeight(func() style.Length { return style.Px(max(1, height()-106)) }),
			style.Gap(12),
		).Children(func() {
			label(fmt.Sprintf("“%s”的任务目录和工作区文件将移入系统%s。独立资料按下方选项处理，本地和远程分支保留。", state.FolderName, systemtrash.Label()), 12, p.text).Style(style.Wrap(true))
			ui.Box().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(9), style.Background(p.amberBg), style.BorderWidth(1), style.BorderColor(p.line)).Children(func() {
				label("删除前请确认已关闭：Codex 中关联的项目或任务、IDE 中打开的此任务或工作区窗口，以及文件管理器中打开的任务目录。它们可能占用文件，导致删除失败。silverwing 不会自动关闭这些外部窗口。", 11, p.danger).Style(style.Wrap(true))
			})
			ui.Checkbox(externalClosed, "我已关闭上述 Codex 项目、IDE 窗口和文件夹").Key("task-delete-external-windows").Style(style.Width(style.Fill))
			ui.Checkbox(deleteMaterials, "删除任务资料目录").Key("task-delete-materials").Style(style.Width(style.Fill)).Disabled(func() bool {
				changed.Get()
				return state.Loading || !state.Materials.CanDelete
			})
			ui.DynamicOn(func() string { changed.Get(); return state.Materials.Root }, func(root string) {
				if root != "" {
					label(root, 11, p.muted).Style(style.Wrap(true)).Selectable()
				}
			})
			ui.DynamicOn(func() string { changed.Get(); return state.Materials.Reason }, func(reason string) {
				if reason != "" {
					label(reason, 11, p.muted).Style(style.Wrap(true))
				}
			})
			ui.DynamicOn(func() string { changed.Get(); return state.Force.Reason }, func(reason string) {
				if reason != "" {
					label(reason, 11, p.danger).Style(style.Wrap(true)).Selectable()
				}
			})
			ui.Show(func() bool { changed.Get(); return state.Force.CanForce }, func() {
				ui.Show(forceReview, func() {
					renderTaskForceReview(p, state, forceConfirmed, working)
				}, func() {
					action("task-delete-force-open", "delete", "强制删除…", p, false).
						Disabled(working).OnClick(func() { setForceReview(true) })
				})
			})
			ui.Show(func() bool { changed.Get(); return state.Loading }, func() {
				ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
					ui.Spinner().Style(style.Width(15), style.Height(15), style.TextColor(p.blue)).Label("检查中")
					ui.Text(func() string {
						changed.Get()
						if state.Submitting {
							return "正在移入" + systemtrash.Label() + "…"
						}
						return "正在检查 Git 状态…"
					}).Style(style.FontSize(12), style.TextColor(p.muted))
				})
			})
			ui.DynamicOn(func() string { changed.Get(); return state.Error }, func(message string) {
				if message != "" {
					ui.Column().Style(style.Width(style.Fill), style.Padding(9, 10), style.Gap(6), style.Radius(8), style.Background(p.amberBg)).Children(func() {
						label("删除检查失败："+message, 12, p.danger).Style(style.Wrap(true)).Selectable()
						action("task-delete-risk-retry", "refresh", "重新检查", p, false).Disabled(working).OnClick(s.requestTaskDeleteRisks)
					})
				}
			})
			ui.Show(func() bool { changed.Get(); return len(state.Risks) > 0 && !state.ForceReview }, func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(9), style.Gap(5), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).Children(func() {
					for index, risk := range state.Risks {
						label("• "+taskDeleteRiskSummary(risk, index), 11, p.danger).Style(style.Wrap(true)).Selectable()
					}
				})
			})
			ui.Show(func() bool { changed.Get(); return s.taskDeleteNeedsDiscardAck() && !state.ForceReview }, func() {
				ui.Checkbox(discardChanges, "确认将包含未提交改动的工作区移入"+systemtrash.Label()).Key("task-delete-discard-risk").Style(style.Width(style.Fill))
			})
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End), style.NoShrink(true), style.Wrap(true)).Children(func() {
			ui.Show(forceReview, func() {
				action("task-delete-force-cancel", "close", "返回普通删除", p, false).
					Disabled(working).OnClick(func() { setForceReview(false) })
			})
			action("task-delete-cancel", "close", "取消", p, false).AutoFocus().OnClick(func() { open.Set(false) })
			confirmLabel := func() string {
				if forceReview() {
					return "确认强制删除"
				}
				return "移入" + systemtrash.Label()
			}
			lifecyclePrimary("task-delete-confirm", "delete", confirmLabel, p.danger, style.Hex("#FFFFFF")).Disabled(func() bool {
				changed.Get()
				_, ok := s.taskDeleteConfirmationAction()
				return !ok
			}).OnClick(s.confirmTaskDelete)
		})
	})
	ui.Watch(open.Get, func(on, _ bool) {
		if !on && s.taskUnit.state.taskDeleteDialog == state {
			s.closeTaskDeleteDialog()
		}
	})
}

func renderTaskForceReview(p palette, state *taskDeleteDialogState, confirmed *ui.Signal[bool], working func() bool) {
	ui.Column().Key("task-delete-force-review").Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(7), style.Radius(9), style.Background(p.amberBg), style.BorderWidth(1), style.BorderColor(p.line)).Children(func() {
		label("确认后会将任务目录及以下工作区移入"+systemtrash.Label()+"。工作区登记会在回收后清理，本地与远程分支保留。", 11, p.danger).Style(style.Wrap(true))
		label("任务目录："+firstNonEmpty(state.Force.TaskPath, state.TaskPath), 11, p.text).Style(style.Wrap(true)).Selectable()
		label("工作区路径", 11, p.text).Style(style.FontWeight(600))
		for _, path := range state.Force.Workspaces {
			label(path, 11, p.text).Style(style.Wrap(true)).Selectable()
		}
		if len(state.Force.Risks) > 0 {
			ui.Column().Key("task-delete-force-risks").Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				label("工作区风险", 11, p.danger).Style(style.FontWeight(600))
				for index, risk := range state.Force.Risks {
					label("• "+taskDeleteRiskSummary(risk, index), 11, p.danger).Style(style.Wrap(true)).Selectable()
				}
			})
		}
		ui.Checkbox(confirmed, "我已核对路径和风险，确认将工作区及本地改动移入"+systemtrash.Label()).Key("task-delete-force-confirmed").Style(style.Width(style.Fill)).Disabled(working)
	})
}

func lifecyclePanel(p palette, backdrop, panel ui.Element, key string, width, height func() style.Length) {
	backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
	panel.Key(key).Style(
		style.Width(width), style.MaxHeight(height), style.Padding(20), style.Gap(12),
		style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16),
	)
}

func lifecyclePrimary[V ui.StringValue](key, name string, text V, background, foreground style.Color) ui.Element {
	return ui.ButtonBase().Key(key).Label(text).Tooltip(text).Style(
		style.Direction(style.Horizontal), style.Gap(7), style.Height(34),
		style.Padding(0, 16), style.Radius(20), style.Align(style.Center), style.Background(background),
	).Children(func() {
		icon(name, 16, foreground)
		ui.Text(text).Style(style.FontSize(12), style.TextColor(foreground), style.NoWrap(true))
	})
}

// The controller keeps the approval alongside its matching preview. Rechecks
// clear that value, so the mounted checkbox follows both user and job updates.
func (s *app) lifecycleCheckboxValue(value *bool, changed ui.Reader[uint64]) *ui.Signal[bool] {
	checked := ui.NewSignal(*value)
	ui.Watch(func() bool { changed.Get(); return *value }, func(current, _ bool) {
		checked.Set(current)
	})
	ui.Watch(checked.Get, func(current, _ bool) {
		if *value != current {
			*value = current
			s.refreshDesktop()
		}
	})
	return checked
}

func taskDeleteRiskSummary(risk domain.DeleteRisk, index int) string {
	name := firstNonEmpty(strings.TrimSpace(risk.ServiceName), fmt.Sprintf("工作区 %d", index+1))
	if risk.StatusCheckError != nil {
		return name + "：" + firstNonEmpty(strings.TrimSpace(*risk.StatusCheckError), "Git 状态检查失败")
	}
	var details []string
	if risk.Staged || risk.Unstaged || risk.Untracked {
		details = append(details, "有未提交改动")
	}
	if risk.OperationInProgress != nil && strings.TrimSpace(*risk.OperationInProgress) != "" {
		details = append(details, "Git 操作进行中："+strings.TrimSpace(*risk.OperationInProgress))
	}
	if risk.UnpushedCommits > 0 {
		details = append(details, fmt.Sprintf("%d 个仅本地提交", risk.UnpushedCommits))
	}
	if len(details) == 0 {
		details = append(details, "需要核对工作区状态")
	}
	return name + "：" + strings.Join(details, "；")
}
