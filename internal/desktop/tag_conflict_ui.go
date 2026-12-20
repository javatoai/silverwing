package desktop

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type tagWorkspaceCheckState struct {
	OperationID string                         `json:"operationId"`
	TaskID      string                         `json:"taskId"`
	ServiceID   string                         `json:"serviceId"`
	ModuleID    string                         `json:"moduleId"`
	Path        string                         `json:"path"`
	RequestKey  string                         `json:"requestKey"`
	Loading     bool                           `json:"loading"`
	Check       *application.TagWorkspaceCheck `json:"check,omitempty"`
	Error       string                         `json:"error,omitempty"`
}

func tagWorkspaceCheckEligible(record application.TagRecord) bool {
	state := strings.ToUpper(strings.TrimSpace(record.State))
	if state == "CONFLICT" || record.Conflict != nil && state != "SUCCESS" {
		return true
	}
	return state == "FAILED" && strings.Contains(record.Detail, "特性工作区存在未提交改动")
}

func tagWorkspaceCheckStateKey(operationID string) string {
	return "tag-workspace-check:" + operationID
}

func (s *app) tagWorkspaceCheckState(operationID string) tagWorkspaceCheckState {
	var state tagWorkspaceCheckState
	_ = json.Unmarshal([]byte(*s.input(tagWorkspaceCheckStateKey(operationID), "")), &state)
	return state
}

func (s *app) saveTagWorkspaceCheckState(state tagWorkspaceCheckState) {
	data, err := json.Marshal(state)
	if err != nil {
		return
	}
	*s.input(tagWorkspaceCheckStateKey(state.OperationID), "") = string(data)
}

func (s *app) tagConflictWorkspace(record application.TagRecord) (task, application.Workspace, string) {
	t := s.taskUnit.taskByID(record.TaskID)
	if t.id == "" || record.ServiceID == "" || record.ModuleID == "" {
		return task{}, application.Workspace{}, "未找到此 Tag 记录对应的任务或服务模块，已禁用工作区操作。"
	}
	var match application.Workspace
	count := 0
	for _, candidate := range t.workspaces {
		if candidate.ServiceID == record.ServiceID && candidate.ModuleID == record.ModuleID {
			match = candidate
			count++
		}
	}
	if count != 1 {
		return t, application.Workspace{}, "未找到唯一匹配的任务工作区，已禁用工作区操作。"
	}
	if record.Conflict != nil {
		match.Path = record.Conflict.Worktree
	}
	if strings.TrimSpace(match.Path) == "" {
		return t, application.Workspace{}, "任务工作区没有可用路径，已禁用工作区操作。"
	}
	info, err := os.Stat(match.Path)
	if err != nil || !info.IsDir() {
		return t, match, "工作区目录不存在或不可用：" + match.Path
	}
	return t, match, ""
}

func (s *app) renderTagConflictCard(p palette, history *tagHistoryViewState, record application.TagRecord) {
	c := ui.Current()
	changes := s.desktopState().changes
	if history.detailsOpen == nil {
		history.detailsOpen = make(map[string]bool)
	}
	open := ui.NewSignal(history.detailsOpen[record.ID])
	ui.Watch(open.Get, func(visible, _ bool) {
		if visible {
			history.detailsOpen[record.ID] = true
		} else {
			delete(history.detailsOpen, record.ID)
		}
	})
	check := ui.NewMemoFunc(func() tagWorkspaceCheckState {
		changes.Get()
		return s.tagWorkspaceCheckState(record.ID)
	}, func(a, b tagWorkspaceCheckState) bool { return reflect.DeepEqual(a, b) })
	workspaceError := ui.NewMemo(func() string {
		changes.Get()
		_, _, problem := s.tagConflictWorkspace(record)
		if problem == "" && s.backend == nil {
			return "应用后端不可用，无法执行工作区操作。"
		}
		return problem
	})
	disabled := func() bool {
		changes.Get()
		return s.tagRecordBusy(record) || check.Get().Loading || workspaceError.Get() != ""
	}
	withWorkspace := func(action func(task, application.Workspace)) func() {
		return func() {
			if !s.tagHistoryStateCurrent(history) || disabled() {
				return
			}
			t, workspace, problem := s.tagConflictWorkspace(record)
			if problem == "" {
				action(t, workspace)
				s.refreshDesktop()
			}
		}
	}
	conflict := record.Conflict != nil || strings.EqualFold(strings.TrimSpace(record.State), "CONFLICT")
	retryLabel, _ := tagHistoryRetryPresentation(record)
	if conflict {
		retryLabel = "重试冲突操作"
	}
	root := ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6)).Label("Tag 恢复操作 · " + record.ID)
	root.Children(func() {
		ui.Text(func() string {
			changes.Get()
			summary := tagFailureSummary(record)
			if item, ok := s.tagRecordJobItem(record); ok && item.Kind != "tag.workspace-check" && (item.Busy || item.Queued) {
				return "上次操作：" + summary
			}
			return summary
		}).Style(style.FontSize(12), style.TextColor(func() style.Color { changes.Get(); return tagStatusErrorColor(s.dark) }), style.Wrap(true), style.LineHeight(1.4))
		var details *ui.CollapsibleParts
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Label("Tag 恢复动作 · " + record.ID).Children(func() {
			reactiveTagAction(p, "tag-conflict-check-"+record.ID, "refresh", "检查工作区", false, disabled).Label("检查工作区 · " + record.ID).
				OnClick(withWorkspace(func(t task, workspace application.Workspace) { s.beginTagWorkspaceCheck(t, workspace, record) }))
			if tagHistoryRetryable(record) {
				reactiveTagAction(p, "tag-conflict-retry-"+record.ID, "refresh", retryLabel, false, disabled).Label("重试 Tag · " + record.ID).
					OnClick(withWorkspace(func(t task, workspace application.Workspace) {
						s.queueTagAction(application.Action{Kind: "tag.retry", TaskID: t.id, ServiceID: workspace.ServiceID,
							ModuleID: workspace.ModuleID, Path: workspace.Path, Payload: s.tagHistoryRecordPayload(record)})
					}))
			}
			details = ui.CollapsibleBase(open)
			details.Trigger.Key("failure-details").Style(style.Height(28), style.NoShrink(true), style.Padding(0, 8), style.Gap(5), style.Align(style.Center), style.Radius(8)).
				Label("Tag 失败详情 · " + record.ID).Tooltip("展开处理提示与工作区详情").Children(func() {
				ui.Show(open, func() { icon("chevron", 13, p.muted) }, func() { icon("chevron-right", 13, p.muted) })
				label("详情", 11, p.text).Style(style.NoWrap(true))
			})
			if conflict {
				reactiveTagAction(p, "tag-conflict-ide-"+record.ID, "code", "打开工作区", false, disabled).Label("打开工作区 · " + record.ID).
					OnClick(withWorkspace(func(t task, workspace application.Workspace) {
						s.act("system.ide", t.id, workspace.ServiceID, workspace.ModuleID, workspace.Path, "", map[string]any{
							"tool": string(workspace.Record.DevelopmentTool), "operationId": record.ID,
						})
					}))
				tagRecordAction(p, "tag-conflict-copy-"+record.ID, "copy", "复制冲突信息", false).Label("复制冲突信息 · " + record.ID).OnClick(func() {
					if s.tagHistoryStateCurrent(history) {
						s.copyTextToClipboard(c, tagConflictCopyText(record), "冲突信息已复制")
					}
				})
			}
		})
		ui.Show(func() bool { return check.Get().Loading }, func() { label("正在检查工作区…", 11, p.muted) })
		type checkResult struct {
			hasResult, clean bool
			message          string
		}
		ui.DynamicOn(func() checkResult {
			state := check.Get()
			var value checkResult
			if state.Check != nil {
				value.hasResult, value.clean = true, state.Check.Clean
			}
			if state.Error != "" && state.Error != workspaceError.Get() {
				value.message = "工作区检查失败，请展开详情查看。"
			} else if workspaceError.Get() != "" {
				value.message = "工作区不可用，请展开详情查看。"
			}
			return value
		}, func(result checkResult) {
			if result.hasResult {
				clean, dirty := "工作区干净，可以重试。", "工作区仍有未提交改动，请处理后重试。"
				if record.Conflict != nil {
					clean, dirty = "工作区已就绪，可以重试。", "请处理工作区中的冲突或未暂存改动，再重试。"
				}
				if result.clean {
					label(clean, 11, p.green).Style(style.Wrap(true), style.LineHeight(1.4))
				} else {
					label(dirty, 11, p.amber).Style(style.Wrap(true), style.LineHeight(1.4))
				}
			}
			if result.message != "" {
				label(result.message, 11, tagStatusErrorColor(s.dark)).Style(style.Wrap(true))
			}
		})
		details.Panel(func(panel ui.Element) {
			panel.Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.Padding(4, 0))
			ui.Dynamic(func() { s.renderTagFailureDetails(p, record, check.Get(), workspaceError.Get()) })
		})
	})
}

// Both recoverable failures share an actionable prompt; conflict files and
// workspace check results remain available on demand.
func (s *app) renderTagFailureDetails(p palette, record application.TagRecord, state tagWorkspaceCheckState, workspaceError string) {
	c := ui.Current()
	changes := s.desktopState().changes
	changes.Get()
	item, _ := s.tagRecordJobItem(record)
	if prompt := tagFailureAssistanceText(record, item.FailureKind); strings.TrimSpace(prompt) != "" {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Children(func() {
			label(prompt, 11, p.text).Style(style.Shrink(1), style.MinWidth(0), style.Wrap(true), style.LineHeight(1.5)).Selectable()
			tagRecordAction(p, "tag-failure-prompt-copy-"+record.ID, "copy", "复制", false).
				Label("复制处理提示 · " + record.ID).Tooltip("复制给 AI 的完整处理提示").OnClick(func() {
				s.copyTextToClipboard(c, prompt, "已复制")
			})
		})
	}
	if strings.EqualFold(strings.TrimSpace(record.State), "CONFLICT") {
		label("冲突文件", 11, p.text).Style(style.FontWeight(600))
		if len(record.ConflictFiles) == 0 {
			label("未返回具体冲突文件。", 11, p.muted).Style(style.Wrap(true))
		}
		for _, file := range record.ConflictFiles {
			label("• "+file, 11, p.text).Style(style.Wrap(true)).Selectable()
		}
	}
	if _, explanation := tagHistoryRetryPresentation(record); explanation != "" && tagHistoryRetryable(record) {
		label(explanation, 11, p.muted).Style(style.Wrap(true), style.LineHeight(1.5))
	}
	for _, message := range []string{workspaceError, state.Error} {
		if message != "" {
			label(message, 11, p.danger).Style(style.Wrap(true), style.LineHeight(1.5))
		}
	}
	if state.Check != nil && len(state.Check.Changes) > 0 {
		label("工作区检查结果", 11, p.text).Style(style.FontWeight(600))
		for _, change := range state.Check.Changes {
			label(change, 11, p.text).Style(style.Wrap(true)).Selectable()
		}
	}
}

func tagRecordAction(p palette, key, image, text string, disabled bool) ui.Element {
	return tagActionButton(p, key, image, text, false, disabled)
}

func tagPublishAction(p palette, key, text string, disabled bool) ui.Element {
	return tagActionButton(p, key, "", text, true, disabled).FocusRing(true)
}

func tagActionButton(p palette, key, image, text string, accent, disabled bool) ui.Element {
	return reactiveTagAction(p, key, image, text, accent, func() bool { return disabled })
}

func reactiveTagAction(p palette, key, image, text string, accent bool, disabled func() bool) ui.Element {
	b := ui.ButtonBase().Key(key).Style(
		style.Direction(style.Horizontal), style.NoShrink(true), style.Height(28), style.Padding(0, 8),
		style.Gap(5), style.Align(style.Center), style.Radius(8), style.BorderWidth(1), style.BorderColor(p.line),
	).Label(text).Tooltip(text).Disabled(disabled)
	if accent {
		b.Style(style.When(func() bool { return !disabled() }, style.Background(p.selected)), style.Hover(style.BorderColor(p.blue)))
	} else {
		b.Style(style.Hover(style.Background(p.soft)))
	}
	color := func() style.Color {
		if disabled() {
			return p.muted
		}
		if accent {
			return p.blue
		}
		return p.text
	}
	b.Children(func() {
		if image != "" {
			ui.DynamicOn(color, func(tint style.Color) { icon(image, 13, tint) })
		}
		ui.Text(text).Style(style.FontSize(11), style.TextColor(color), style.NoWrap(true))
	})
	return b
}

func (s *app) beginTagWorkspaceCheck(t task, workspace application.Workspace, record application.TagRecord) {
	if s.tagRecordBusy(record) || !tagWorkspaceCheckEligible(record) || t.id != record.TaskID ||
		workspace.ServiceID != record.ServiceID || workspace.ModuleID != record.ModuleID || workspace.Path == "" {
		return
	}
	if s.backend == nil {
		s.saveTagWorkspaceCheckState(tagWorkspaceCheckState{
			OperationID: record.ID, TaskID: t.id, ServiceID: workspace.ServiceID, ModuleID: workspace.ModuleID,
			Path: workspace.Path, Error: "应用后端不可用，无法执行工作区操作。",
		})
		return
	}
	counter := s.input("tag-workspace-check:request-sequence", "0")
	sequence, _ := strconv.ParseUint(*counter, 10, 64)
	sequence++
	*counter = strconv.FormatUint(sequence, 10)
	requestKey := fmt.Sprintf("tag-check-%d", sequence)
	state := tagWorkspaceCheckState{
		OperationID: record.ID, TaskID: t.id, ServiceID: workspace.ServiceID, ModuleID: workspace.ModuleID,
		Path: workspace.Path, RequestKey: requestKey, Loading: true,
	}
	s.saveTagWorkspaceCheckState(state)
	payload := s.tagHistoryRecordPayload(record)
	payload["requestKey"] = requestKey
	if !s.queueTagAction(application.Action{Kind: "tag.workspace-check", TaskID: t.id, ServiceID: workspace.ServiceID, ModuleID: workspace.ModuleID, Path: workspace.Path, Payload: payload}) {
		state.Loading = false
		state.Error = s.lastError
		s.saveTagWorkspaceCheckState(state)
	}
}

func (s *app) tagWorkspaceCheckActionCurrent(action application.Action) (tagWorkspaceCheckState, bool) {
	if action.Kind != "tag.workspace-check" {
		return tagWorkspaceCheckState{}, false
	}
	if _, scopedRequest := action.Payload["tagHistoryTaskPath"]; scopedRequest && !s.tagHistoryResultRelevant(action) {
		return tagWorkspaceCheckState{}, false
	}
	opID := payloadString(action.Payload, "operationId")
	requestKey := payloadString(action.Payload, "requestKey")
	state := s.tagWorkspaceCheckState(opID)
	if opID == "" || requestKey == "" || !state.Loading || state.RequestKey != requestKey ||
		state.OperationID != opID || state.TaskID != action.TaskID || state.ServiceID != action.ServiceID ||
		state.ModuleID != action.ModuleID || workspaceHealthPathKey(state.Path) != workspaceHealthPathKey(action.Path) {
		return state, false
	}
	var current application.TagRecord
	found := false
	for _, candidate := range s.snapshot.TagHistory {
		if candidate.ID == opID && candidate.TaskID == action.TaskID && candidate.ServiceID == action.ServiceID && candidate.ModuleID == action.ModuleID {
			current, found = candidate, true
			break
		}
	}
	if !found || !tagWorkspaceCheckEligible(current) {
		state.Loading = false
		state.RequestKey = ""
		state.Check = nil
		state.Error = ""
		s.saveTagWorkspaceCheckState(state)
		return state, false
	}
	t, workspace, workspaceError := s.tagConflictWorkspace(current)
	if t.id != action.TaskID || workspace.ServiceID != action.ServiceID || workspace.ModuleID != action.ModuleID ||
		workspaceHealthPathKey(workspace.Path) != workspaceHealthPathKey(action.Path) {
		state.Loading = false
		state.Check = nil
		state.Error = "当前任务工作区已变化，未应用过期的检查结果；请重新检查。"
		s.saveTagWorkspaceCheckState(state)
		return state, false
	}
	if workspaceError != "" {
		state.Loading = false
		state.Check = nil
		state.Error = workspaceError
		s.saveTagWorkspaceCheckState(state)
		return state, false
	}
	return state, true
}

func (s *app) applyTagWorkspaceCheckResult(action application.Action, result application.ActionResult) {
	state, current := s.tagWorkspaceCheckActionCurrent(action)
	if !current {
		return
	}
	var check application.TagWorkspaceCheck
	data, err := json.Marshal(result.Data)
	if err == nil && result.Data != nil {
		err = json.Unmarshal(data, &check)
	} else if err == nil {
		err = fmt.Errorf("没有返回工作区检查结果")
	}
	if err != nil {
		state.Loading = false
		state.Error = "工作区检查结果格式错误：" + err.Error()
		state.Check = nil
		s.saveTagWorkspaceCheckState(state)
		return
	}
	state.Loading = false
	state.Error = ""
	state.Check = &check
	s.saveTagWorkspaceCheckState(state)
}

func (s *app) applyTagWorkspaceCheckFailure(action application.Action, err error) bool {
	if action.Kind != "tag.workspace-check" {
		return false
	}
	state, current := s.tagWorkspaceCheckActionCurrent(action)
	if !current {
		return true
	}
	state.Loading = false
	state.Check = nil
	state.Error = "工作区检查失败"
	if err != nil {
		state.Error = err.Error()
	}
	s.saveTagWorkspaceCheckState(state)
	return true
}
