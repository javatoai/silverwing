package desktop

import (
	"encoding/json"
	"strconv"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/systemtrash"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const workspaceRemovalRequestSequenceInput = "workspace-removal:request-sequence"

type workspaceRemovalState struct {
	TaskID, ServiceID, ModuleID, Path string
	Home, TaskPath, TaskCreatedAt     string
	RequestID                         string
	Preview                           *workspace.WorkspaceModuleRemovalPreview
	Open, Loading, Acknowledge        bool
	Removing                          bool
	Error                             string
}

func (s *app) beginWorkspaceRemoval(task task, item application.Workspace) {
	if s.busy {
		return
	}
	if s.backend == nil {
		s.lastError = "应用后端不可用。"
		return
	}
	if !s.workspaceRemovalTaskMatches(task, item) {
		return
	}
	state := &workspaceRemovalState{
		TaskID: task.id, ServiceID: item.ServiceID, ModuleID: item.ModuleID, Path: item.Path,
		Home: s.snapshot.Home, TaskPath: task.path, TaskCreatedAt: task.createdAt,
		RequestID: s.nextWorkspaceRemovalRequestID(), Open: true, Loading: true,
	}
	s.workspaceUnit.state.workspaceRemoval = state
	s.act("workspace.remove-preview", task.id, item.ServiceID, item.ModuleID, item.Path, "", state.actionPayload(nil))
}

func (s *app) nextWorkspaceRemovalRequestID() string {
	if s.inputs == nil {
		s.inputs = make(map[string]*string)
	}
	sequenceInput := s.input(workspaceRemovalRequestSequenceInput, "0")
	sequence, _ := strconv.Atoi(*sequenceInput)
	sequence++
	if sequence < 1 {
		sequence = 1
	}
	*sequenceInput = strconv.Itoa(sequence)
	return *sequenceInput
}

func (state *workspaceRemovalState) actionPayload(fields map[string]any) map[string]any {
	payload := map[string]any{
		"workspaceRemovalRequestID":     state.RequestID,
		"workspaceRemovalHome":          state.Home,
		"workspaceRemovalTaskPath":      state.TaskPath,
		"workspaceRemovalTaskCreatedAt": state.TaskCreatedAt,
	}
	for key, value := range fields {
		payload[key] = value
	}
	return payload
}

// applyWorkspaceRemovalResult is called by actions.go after a successful
// workspace.remove-preview or workspace.remove dispatch. Preview results
// require the originating dialog to remain open; execution results do not.
func (s *app) applyWorkspaceRemovalResult(action application.Action, result application.ActionResult) {
	if s.win != nil && s.win.IsDestroyed() {
		return
	}
	state := s.workspaceUnit.state.workspaceRemoval
	if state == nil || !state.matches(action) {
		return
	}
	if !s.workspaceRemovalIdentityCurrent(state) {
		s.workspaceUnit.state.workspaceRemoval = nil
		return
	}
	state.Loading = false
	state.Error = ""
	switch action.Kind {
	case "workspace.remove-preview":
		var preview workspace.WorkspaceModuleRemovalPreview
		if err := decodeWorkspaceValue(result.Data, &preview); err != nil {
			state.Error = "移除预览格式错误：" + err.Error()
			return
		}
		if workspaceHealthPathKey(preview.WorkspacePath) != workspaceHealthPathKey(state.Path) ||
			preview.ServiceID != state.ServiceID || preview.ModuleID != state.ModuleID {
			state.Error = "移除预览与当前工作区不匹配，请重新检查。"
			return
		}
		state.Preview = &preview
		state.Acknowledge = false
	case "workspace.remove":
		var removed workspace.WorkspaceModuleRemovalResult
		if err := decodeWorkspaceValue(result.Data, &removed); err != nil {
			state.Removing = false
			state.Error = "移除结果格式错误：" + err.Error()
			s.lastError = state.Error
			s.workspaceUnit.state.workspaceRemoval = nil
			return
		}
		s.workspaceUnit.state.workspaceRemoval = nil
		s.lastMessage = strings.TrimSpace(result.Message)
		if s.lastMessage == "" {
			if removed.DirectoryRecycled {
				s.lastMessage = "模块已移入系统" + systemtrash.Label()
			} else {
				s.lastMessage = "已移除模块记录"
			}
		}
		if cleanupError := strings.TrimSpace(removed.CleanupError); cleanupError != "" {
			s.lastError = cleanupError
		}
	}
}

// applyWorkspaceRemovalFailure reports execution errors even after Escape,
// backdrop dismissal, or the cancel button closes the preview dialog.
func (s *app) applyWorkspaceRemovalFailure(action application.Action, err error) {
	if s.win != nil && s.win.IsDestroyed() {
		return
	}
	state := s.workspaceUnit.state.workspaceRemoval
	if state == nil || !state.matches(action) {
		return
	}
	if !s.workspaceRemovalIdentityCurrent(state) {
		s.workspaceUnit.state.workspaceRemoval = nil
		return
	}
	state.Loading = false
	if err == nil {
		return
	}
	state.Error = err.Error()
	if action.Kind == "workspace.remove" {
		state.Removing = false
		s.lastError = err.Error()
		if !state.Open {
			s.workspaceUnit.state.workspaceRemoval = nil
		}
	}
}

func (state *workspaceRemovalState) matches(action application.Action) bool {
	if state == nil || action.TaskID != state.TaskID || action.ServiceID != state.ServiceID ||
		action.ModuleID != state.ModuleID || !sameWorkspaceRemovalPath(action.Path, state.Path) ||
		!state.payloadMatches(action.Payload) {
		return false
	}
	switch action.Kind {
	case "workspace.remove-preview":
		return state.Open && !state.Removing
	case "workspace.remove":
		return state.Removing
	default:
		return false
	}
}

func (state *workspaceRemovalState) payloadMatches(payload map[string]any) bool {
	return state != nil && state.RequestID != "" &&
		payloadString(payload, "workspaceRemovalRequestID") == state.RequestID &&
		sameWorkspaceRemovalPath(payloadString(payload, "workspaceRemovalHome"), state.Home) &&
		sameWorkspaceRemovalPath(payloadString(payload, "workspaceRemovalTaskPath"), state.TaskPath) &&
		payloadString(payload, "workspaceRemovalTaskCreatedAt") == state.TaskCreatedAt
}

func (s *app) workspaceRemovalTaskMatches(task task, item application.Workspace) bool {
	current := s.taskUnit.currentTask()
	if current.id == "" || current.id != task.id || !sameWorkspaceRemovalPath(current.path, task.path) ||
		current.createdAt != task.createdAt {
		return false
	}
	for _, candidate := range current.workspaces {
		if candidate.ServiceID == item.ServiceID && candidate.ModuleID == item.ModuleID &&
			sameWorkspaceRemovalPath(candidate.Path, item.Path) {
			return true
		}
	}
	return false
}

func (s *app) workspaceRemovalIdentityCurrent(state *workspaceRemovalState) bool {
	if !s.workspaceRemovalTaskIdentityCurrent(state) {
		return false
	}
	if state.Removing {
		return true
	}
	return s.workspaceRemovalWorkspaceCurrent(state)
}

func (s *app) workspaceRemovalTaskIdentityCurrent(state *workspaceRemovalState) bool {
	if state == nil {
		return false
	}
	current := s.taskUnit.currentTask()
	if current.id != state.TaskID || !sameWorkspaceRemovalPath(current.path, state.TaskPath) ||
		current.createdAt != state.TaskCreatedAt || !sameWorkspaceRemovalPath(s.snapshot.Home, state.Home) {
		return false
	}
	return true
}

func (s *app) workspaceRemovalWorkspaceCurrent(state *workspaceRemovalState) bool {
	if state == nil {
		return false
	}
	current := s.taskUnit.currentTask()
	for _, item := range current.workspaces {
		if item.ServiceID == state.ServiceID && item.ModuleID == state.ModuleID &&
			sameWorkspaceRemovalPath(item.Path, state.Path) {
			return true
		}
	}
	return false
}

func sameWorkspaceRemovalPath(left, right string) bool {
	left = strings.TrimSpace(left)
	right = strings.TrimSpace(right)
	if left == "" || right == "" {
		return left == right
	}
	return workspaceHealthPathKey(left) == workspaceHealthPathKey(right)
}

func (s *app) confirmWorkspaceRemoval() {
	defer s.refreshDesktop()
	state := s.workspaceUnit.state.workspaceRemoval
	if state == nil || !state.Open || state.Preview == nil || state.Loading || state.Removing || s.busy ||
		!s.workspaceRemovalIdentityCurrent(state) ||
		(state.Preview.RequiresRiskConfirmation && !state.Acknowledge) {
		return
	}
	if s.backend == nil {
		state.Error = "应用后端不可用。"
		s.lastError = state.Error
		return
	}
	state.Loading = true
	state.Removing = true
	state.Error = ""
	preview := *state.Preview
	s.act("workspace.remove", state.TaskID, state.ServiceID, state.ModuleID, state.Path, "", state.actionPayload(map[string]any{
		"preview": preview,
		"confirmation": map[string]any{
			"fingerprint": preview.Fingerprint, "acknowledgeDataLoss": state.Acknowledge,
		},
	}))
}

func (s *app) closeWorkspaceRemovalDialog(state *workspaceRemovalState) {
	if s.workspaceUnit.state.workspaceRemoval != state {
		return
	}
	state.Open = false
	if !state.Removing || !s.workspaceRemovalIdentityCurrent(state) {
		s.workspaceUnit.state.workspaceRemoval = nil
	}
	s.refreshDesktop()
}

func (s *app) renderWorkspaceRemovalDialog(p palette) {
	state := s.workspaceUnit.state.workspaceRemoval
	if state == nil || !state.Open {
		return
	}
	size := ui.Current().Size()
	changed := s.desktopState().changes
	open := ui.NewSignal(true)
	ack := s.lifecycleCheckboxValue(&state.Acknowledge, changed)
	current := func() bool {
		changed.Get()
		return s.workspaceUnit.state.workspaceRemoval == state && s.workspaceRemovalIdentityCurrent(state)
	}
	preview := func() *workspace.WorkspaceModuleRemovalPreview { changed.Get(); return state.Preview }
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		lifecyclePanel(p, backdrop, panel, "workspace-module-removal-dialog",
			func() style.Length { return style.Px(workspaceRemovalDialogWidth(size.Get().Width)) },
			func() style.Length { return style.Px(workspaceRemovalDialogMaxHeight(size.Get().Height)) },
		)
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			icon("delete", 18, p.amber)
			ui.Text(func() string {
				if value := preview(); value != nil && value.ModuleName != "" {
					return "回收模块 · " + value.ModuleName
				}
				return "回收模块"
			}).Style(style.FontSize(17), style.TextColor(p.text), style.FontWeight(600), style.Grow(1))
		})
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Gap(12)).Children(func() {
			ui.Show(func() bool { changed.Get(); return state.Loading }, func() {
				ui.Text(func() string {
					changed.Get()
					if !state.Removing {
						return "正在离线检查工作区和本地 Git 引用…"
					}
					if state.Preview != nil && state.Preview.PathMissing {
						return "正在移除已缺失的模块记录…"
					}
					return "正在将模块目录移入系统" + systemtrash.Label() + "…"
				}).Style(style.FontSize(12), style.TextColor(p.muted), style.Wrap(true))
			})
			ui.DynamicOn(func() string { changed.Get(); return state.Error }, func(message string) {
				if message != "" {
					ui.Box().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(p.amberBg)).Children(func() {
						label(message, 12, p.amber).Style(style.Wrap(true))
					})
				}
			})
			ui.DynamicOn(preview, func(value *workspace.WorkspaceModuleRemovalPreview) {
				if value != nil {
					s.renderWorkspaceRemovalPreview(p, state, value, ack, changed)
				}
			})
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End), style.NoShrink(true), style.Wrap(true)).Children(func() {
			action("workspace-removal-cancel", "close", "取消", p, false).AutoFocus().
				OnClick(func() { open.Set(false) })
			confirmLabel := func() string {
				if value := preview(); value != nil && value.PathMissing {
					return "移除模块记录"
				}
				return "移入" + systemtrash.Label()
			}
			lifecyclePrimary("workspace-removal-confirm", "delete", confirmLabel, p.amber, p.surface).Disabled(func() bool {
				changed.Get()
				return state.Preview == nil || state.Loading || state.Removing || s.busy || !current() ||
					state.Preview.RequiresRiskConfirmation && !ack.Get()
			}).OnClick(s.confirmWorkspaceRemoval)
		})
	})
	ui.Watch(func() bool { return open.Get() && current() }, func(on, _ bool) {
		if !on {
			s.closeWorkspaceRemovalDialog(state)
		}
	})
}

func (s *app) renderWorkspaceRemovalPreview(p palette, state *workspaceRemovalState, preview *workspace.WorkspaceModuleRemovalPreview, ack *ui.Signal[bool], changed ui.Reader[uint64]) {
	message := "工作区及目录内的文件将移入系统" + systemtrash.Label() + "。"
	if preview.PathMissing {
		message = "工作区目录已缺失，将只清理任务记录。"
	}
	label(message, 12, p.text).Style(style.Wrap(true))
	ui.Show(func() bool { changed.Get(); return len(s.taskUnit.taskByID(state.TaskID).workspaces) == 1 }, func() {
		label("这是最后一个工作区。移除后任务、需求资料和笔记仍会保留，可随时重新添加服务。", 12, p.muted).Style(style.Wrap(true))
	})
	ui.Column().Style(style.Width(style.Fill), style.Padding(10), style.Gap(4), style.Background(p.soft), style.Radius(8)).Children(func() {
		label("路径："+preview.WorkspacePath, 11, p.muted).Style(style.Wrap(true)).Selectable()
		label("分支："+preview.Branch, 11, p.muted).Style(style.Wrap(true))
		if !preview.PathMissing {
			label("提交状态依据本地缓存引用。", 11, p.muted).Style(style.Wrap(true))
			base := "主分支：未配置"
			if preview.BaseRef != nil && strings.TrimSpace(*preview.BaseRef) != "" {
				base = "主分支：" + *preview.BaseRef
			}
			label(base, 11, p.muted).Style(style.Wrap(true))
			baseComparison := "相对主分支：未知（缺少可比较的缓存引用）"
			if preview.BaseComparisonKnown {
				baseComparison = "相对主分支：领先 " + fmtInt(preview.CommitsAheadOfBase) + " / 落后 " + fmtInt(preview.CommitsBehindBase)
			}
			label(baseComparison, 11, p.muted).Style(style.Wrap(true))
			upstreamComparison := "未推送提交：未知（缺少可比较的上游缓存引用）"
			if preview.UpstreamComparisonKnown {
				upstreamComparison = "未推送提交：" + fmtInt(preview.UnpushedCommits)
			}
			label(upstreamComparison, 11, p.muted).Style(style.Wrap(true))
		}
		if len(preview.ChangedFiles) > 0 {
			label("未提交文件：", 11, p.muted).Style(style.Wrap(true))
			for _, file := range preview.ChangedFiles {
				label("· "+file, 11, p.muted).Style(style.Wrap(true)).Selectable()
			}
		}
	})
	if preview.RequiresRiskConfirmation {
		ui.Row().Style(style.Width(style.Fill), style.Padding(7, 8), style.Gap(8), style.Align(style.Center), style.Background(p.amberBg), style.Radius(8)).Children(func() {
			caption := "我已查看工作区风险，确认将模块目录移入系统" + systemtrash.Label() + "。"
			ui.Checkbox(ack, "").Key("workspace-removal-risk").Label(caption).Style(style.NoShrink(true)).Disabled(func() bool {
				changed.Get()
				return state.Loading || state.Removing
			})
			label(caption, 11, p.amber).Style(style.Wrap(true), style.Grow(1))
		})
	}
}

func workspaceRemovalDialogWidth(windowWidth float32) float32 {
	return max(float32(0), min(float32(700), windowWidth-32))
}

func workspaceRemovalDialogMaxHeight(windowHeight float32) float32 {
	return max(float32(0), min(float32(660), windowHeight-32))
}

func decodeWorkspaceValue(value any, target any) error {
	content, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(content, target)
}

func fmtInt(value int) string {
	return strconv.Itoa(value)
}
