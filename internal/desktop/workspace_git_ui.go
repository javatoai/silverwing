package desktop

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	workspaceGitModeCommit        = "COMMIT"
	workspaceGitModePush          = "PUSH"
	workspaceGitModeCommitAndPush = "COMMIT_AND_PUSH"
)

type workspaceGitFlowState struct {
	TaskID, TaskKey   string
	Scope             string // batch or single
	Mode              string
	Open              bool
	ResultOpen        bool
	Loading           bool
	PreviewLoaded     bool
	PreviewGeneration uint64
	PreviewCancel     context.CancelFunc
	Error             string
	Single            application.Workspace
	Selected          map[string]bool
	Messages          map[string]string
	Previews          map[string]workspace.WorkspaceGitChangePreview
	Result            *workspace.WorkspaceGitBatchResult
	changes           *ui.Signal[uint64]
}

func (f *workspaceGitFlowState) viewChanges() *ui.Signal[uint64] {
	if f.changes == nil {
		f.changes = ui.NewSignal(uint64(0))
	}
	return f.changes
}

func (f *workspaceGitFlowState) publish() {
	if f.changes != nil {
		f.changes.Update(func(version uint64) uint64 { return version + 1 })
	}
}

var (
	workspaceRequirementDetailNumber = regexp.MustCompile(`(?i)/detail/([0-9]{4,})`)
	workspaceRequirementNumber       = regexp.MustCompile(`[0-9]{4,}`)
	workspaceCommitHorizontalSpace   = regexp.MustCompile(`[ \t]+`)
	workspaceCommitNewlineSpace      = regexp.MustCompile(` *\n *`)
)

func (s *app) openWorkspaceGitBatch(task task, mode string, initialSelection []string) {
	if s.busy || task.id == "" || len(taskPhysicalGitWorkspaces(task)) == 0 {
		return
	}
	s.workspaceUnit.cancelWorkspaceGitFlow()
	flow := &workspaceGitFlowState{
		TaskID: task.id, TaskKey: workspaceHealthTaskKey(task), Scope: "batch", Mode: mode,
		Open: true, Selected: make(map[string]bool), Messages: make(map[string]string),
		Previews: make(map[string]workspace.WorkspaceGitChangePreview),
	}
	initial := make(map[string]bool, len(initialSelection))
	for _, path := range initialSelection {
		initial[workspaceHealthPathKey(path)] = true
	}
	for _, item := range taskPhysicalGitWorkspaces(task) {
		key := workspaceGitUIKey(item.Path)
		flow.Messages[key] = s.defaultWorkspaceCommitMessage(task, item)
		if initial[key] {
			flow.Selected[key] = true
		}
	}
	s.ensureWorkspaceGitState().flow = flow
	s.requestWorkspaceGitPreview()
}

func (s *app) openWorkspaceGitSingle(task task, item application.Workspace, mode string) {
	if s.busy || task.id == "" || strings.TrimSpace(item.Path) == "" {
		return
	}
	if mode != workspaceGitModeCommit && mode != workspaceGitModeCommitAndPush {
		return
	}
	s.workspaceUnit.cancelWorkspaceGitFlow()
	key := workspaceGitUIKey(item.Path)
	flow := &workspaceGitFlowState{
		TaskID: task.id, TaskKey: workspaceHealthTaskKey(task), Scope: "single", Mode: mode,
		Open: true, Single: item, Selected: map[string]bool{key: true},
		Messages: map[string]string{key: s.defaultWorkspaceCommitMessage(task, item)},
		Previews: make(map[string]workspace.WorkspaceGitChangePreview),
	}
	s.ensureWorkspaceGitState().flow = flow
	s.requestWorkspaceGitPreview()
}

func (s *workspaceController) cancelWorkspaceGitFlow() {
	if state := s.state.workspaceGit; state != nil && state.flow != nil {
		flow := state.flow
		if flow.PreviewCancel != nil {
			flow.PreviewCancel()
			flow.PreviewCancel = nil
		}
		flow.PreviewGeneration++
		flow.Open, flow.ResultOpen = false, false
		state.flow = nil
		flow.publish()
	}
}

func (s *app) requestWorkspaceGitPreview() {
	state := s.ensureWorkspaceGitState()
	flow := state.flow
	if flow == nil {
		return
	}
	defer s.refreshDesktop()
	defer flow.publish()
	if s.backend == nil || s.win == nil {
		flow.Error = "应用后端不可用，无法读取 Git 预览。"
		return
	}
	if flow.PreviewCancel != nil {
		flow.PreviewCancel()
	}
	flow.PreviewGeneration++
	generation := flow.PreviewGeneration
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	flow.PreviewCancel = cancel
	flow.Loading = true
	flow.PreviewLoaded = false
	flow.Error = ""
	flow.Previews = make(map[string]workspace.WorkspaceGitChangePreview)
	action := application.Action{TaskID: flow.TaskID}
	if flow.Scope == "single" {
		action.Kind = "workspace.preview"
		action.ServiceID = flow.Single.ServiceID
		action.ModuleID = flow.Single.ModuleID
		action.Path = flow.Single.Path
		action.Payload = map[string]any{"selectionKeys": []string{flow.Single.Path}}
	} else {
		action.Kind = "workspace.previews"
	}
	win := s.win
	taskKey := flow.TaskKey
	go func() {
		defer cancel()
		err := s.acquireBackend(ctx)
		var result application.ActionResult
		if err == nil {
			result, err = s.backend.Dispatch(ctx, action)
			s.releaseBackend()
		}
		if win.IsDestroyed() {
			return
		}
		s.postDesktop(win, func() {
			current := s.workspaceUnit.state.workspaceGit
			if current == nil || current.flow != flow || flow.PreviewGeneration != generation ||
				flow.TaskID != s.taskUnit.currentTask().id || flow.TaskKey != taskKey || workspaceHealthTaskKey(s.taskUnit.currentTask()) != taskKey {
				return
			}
			defer flow.publish()
			flow.PreviewCancel = nil
			flow.Loading = false
			if err != nil {
				flow.Error = err.Error()
				return
			}
			if flow.Scope == "single" {
				var preview workspace.WorkspaceGitChangePreview
				if decodeWorkspaceValue(result.Data, &preview) != nil || workspaceGitUIKey(preview.WorkspacePath) != workspaceGitUIKey(flow.Single.Path) {
					flow.Error = "提交预览与当前工作区不匹配，请重新读取。"
				} else {
					flow.Previews[workspaceGitUIKey(preview.WorkspacePath)] = preview
					flow.PreviewLoaded = true
				}
			} else {
				var previews map[string]workspace.WorkspaceGitChangePreview
				if err := decodeWorkspaceValue(result.Data, &previews); err != nil {
					flow.Error = "Git 预览格式错误：" + err.Error()
				} else {
					for _, preview := range previews {
						flow.Previews[workspaceGitUIKey(preview.WorkspacePath)] = preview
					}
					flow.PreviewLoaded = true
				}
			}
		})
	}()
}

func (s *app) submitWorkspaceGitFlow() {
	flow := s.currentWorkspaceGitFlow()
	if flow == nil || s.busy || flow.Loading || !flow.PreviewLoaded {
		return
	}
	defer flow.publish()
	if flow.Scope == "single" {
		key := workspaceGitUIKey(flow.Single.Path)
		preview, ok := flow.Previews[key]
		if !ok || strings.TrimSpace(flow.Messages[key]) == "" {
			flow.Error = "请先读取预览并填写提交信息。"
			return
		}
		kind := "workspace.commit"
		if flow.Mode == workspaceGitModeCommitAndPush {
			kind = "workspace.commit-push"
		}
		flow.Loading = true
		flow.Error = ""
		s.act(kind, flow.TaskID, flow.Single.ServiceID, flow.Single.ModuleID, flow.Single.Path, "", map[string]any{
			"selectionKeys":       []string{flow.Single.Path},
			"message":             flow.Messages[key],
			"fingerprint":         preview.Fingerprint,
			"expectedFingerprint": preview.Fingerprint,
		})
		return
	}
	selectionKeys := make([]string, 0, len(flow.Selected))
	messages := make(map[string]string)
	fingerprints := make(map[string]string)
	for _, item := range taskPhysicalGitWorkspaces(s.taskUnit.currentTask()) {
		key := workspaceGitUIKey(item.Path)
		if !flow.Selected[key] {
			continue
		}
		preview, ok := flow.Previews[key]
		if !ok {
			flow.Error = "所选工作区的预览尚未读取完成，请重新读取后重试。"
			return
		}
		if flow.Mode != workspaceGitModePush && len(preview.Files) > 0 && strings.TrimSpace(flow.Messages[key]) == "" {
			flow.Error = "存在本地变更的工作区必须填写提交信息。"
			return
		}
		selectionKeys = append(selectionKeys, item.Path)
		payloadKey := workspaceGitPayloadKey(item.Path)
		messages[payloadKey] = flow.Messages[key]
		fingerprints[payloadKey] = preview.Fingerprint
	}
	if len(selectionKeys) == 0 {
		flow.Error = "请至少选择一个工作区。"
		return
	}
	flow.Loading = true
	flow.Error = ""
	s.act("workspace.batch", flow.TaskID, "", "", "", "", map[string]any{
		"mode": flow.Mode, "selectionKeys": selectionKeys, "messages": messages, "fingerprints": fingerprints,
	})
}

func (s *app) applyWorkspaceGitFlowResult(action application.Action, result application.ActionResult) {
	flow := s.currentWorkspaceGitFlow()
	if action.Kind == "workspace.push" && flow == nil {
		message := result.Message
		if message == "" {
			var operation workspace.WorkspaceGitOperationResult
			if decodeWorkspaceValue(result.Data, &operation) == nil {
				message = operation.Message
			}
		}
		s.lastMessage = firstNonEmpty(message, "工作区推送已完成")
		return
	}
	if !workspaceGitFlowMatches(flow, action) {
		return
	}
	defer flow.publish()
	flow.Loading = false
	flow.Error = ""
	switch action.Kind {
	case "workspace.batch":
		var batch workspace.WorkspaceGitBatchResult
		if err := decodeWorkspaceValue(result.Data, &batch); err != nil {
			flow.Error = "批量 Git 结果格式错误：" + err.Error()
			flow.Open = true
			return
		}
		if batch.Items == nil {
			batch.Items = []workspace.WorkspaceGitBatchItemResult{}
		}
		flow.Result = &batch
		flow.Open = false
		flow.ResultOpen = true
	case "workspace.commit", "workspace.commit-push":
		var operation workspace.WorkspaceGitOperationResult
		if err := decodeWorkspaceValue(result.Data, &operation); err != nil {
			flow.Error = "Git 操作结果格式错误：" + err.Error()
			flow.Open = true
			return
		}
		s.lastMessage = firstNonEmpty(operation.Message, result.Message, "Git 操作已完成")
		s.workspaceUnit.cancelWorkspaceGitFlow()
	case "workspace.push":
		message := result.Message
		var operation workspace.WorkspaceGitOperationResult
		if decodeWorkspaceValue(result.Data, &operation) == nil {
			message = firstNonEmpty(operation.Message, message)
		}
		s.lastMessage = firstNonEmpty(message, "工作区推送已完成")
	}
}

func (s *app) applyWorkspaceGitFlowFailure(action application.Action, err error) {
	if err == nil {
		return
	}
	flow := s.currentWorkspaceGitFlow()
	if !workspaceGitFlowMatches(flow, action) {
		if action.Kind == "workspace.push" {
			s.lastError = err.Error()
		}
		return
	}
	defer flow.publish()
	flow.Loading = false
	flow.Error = err.Error()
	flow.Open = true
	flow.ResultOpen = false
}

func workspaceGitFlowMatches(flow *workspaceGitFlowState, action application.Action) bool {
	if flow == nil || action.TaskID != flow.TaskID {
		return false
	}
	if flow.Scope == "batch" {
		return action.Kind == "workspace.batch"
	}
	if flow.Scope != "single" || action.ServiceID != flow.Single.ServiceID || action.ModuleID != flow.Single.ModuleID ||
		workspaceGitUIKey(action.Path) != workspaceGitUIKey(flow.Single.Path) {
		return false
	}
	return action.Kind == "workspace.commit" && flow.Mode == workspaceGitModeCommit ||
		action.Kind == "workspace.commit-push" && flow.Mode == workspaceGitModeCommitAndPush
}

func (s *app) currentWorkspaceGitFlow() *workspaceGitFlowState {
	if s.workspaceUnit.state.workspaceGit == nil {
		return nil
	}
	return s.workspaceUnit.state.workspaceGit.flow
}

func (s *app) renderWorkspaceGitDialogs(p palette) {
	c := ui.Current()
	flow := s.currentWorkspaceGitFlow()
	if flow == nil {
		return
	}
	changes := flow.viewChanges()
	open, results := ui.NewSignal(false), ui.NewSignal(false)
	type dialogs struct{ open, results bool }
	ui.Watch(func() dialogs {
		changes.Get()
		return dialogs{flow.Open, flow.ResultOpen}
	}, func(state, _ dialogs) {
		open.Set(state.open)
		results.Set(state.results)
	})
	dismiss := func() { s.dismissWorkspaceGitFlow(flow) }
	ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
		panel.Key("workspace-git-flow-dialog").Style(
			style.Width(func() style.Length { return style.Px(max(360, min(820, c.Size().Get().Width-48))) }),
			style.MaxHeight(func() style.Length { return style.Px(max(320, min(700, c.Size().Get().Height-48))) }),
			style.Padding(18), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16),
		).Children(func() {
			if flow.Scope == "single" {
				s.renderSingleWorkspaceGitDialog(p, flow)
			} else {
				s.renderBatchWorkspaceGitDialog(p, flow)
			}
		})
	}, dismiss)
	ui.DialogBaseDismiss(results, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
		panel.Key("workspace-git-result-dialog").Style(
			style.Width(func() style.Length { return style.Px(max(360, min(820, c.Size().Get().Width-48))) }),
			style.MaxHeight(func() style.Length { return style.Px(max(320, min(680, c.Size().Get().Height-48))) }),
			style.Padding(18), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16),
		).Children(func() { s.renderBatchWorkspaceGitResult(p, flow) })
	}, dismiss)
}

func (s *app) dismissWorkspaceGitFlow(flow *workspaceGitFlowState) {
	if s.currentWorkspaceGitFlow() != flow {
		return
	}
	s.workspaceUnit.cancelWorkspaceGitFlow()
	s.refreshDesktop()
}

func (s *app) workspaceGitDialogBusy(flow *workspaceGitFlowState) bool {
	flow.viewChanges().Get()
	if s.shell != nil {
		s.shell.changes.Get()
	}
	return s.busy || flow.Loading
}

func (s *app) renderSingleWorkspaceGitDialog(p palette, flow *workspaceGitFlowState) {
	title := "提交"
	if flow.Mode == workspaceGitModeCommitAndPush {
		title = "提交并推送"
	}
	label(title, 17, p.text).Style(style.FontWeight(600))
	label(flow.Single.Name+" · "+s.workspaceDisplayBranch(flow.Single, flow.Single.Branch), 12, p.muted).Style(style.SingleLine(true)).Tooltip(flow.Single.Path)
	key := workspaceGitUIKey(flow.Single.Path)
	message := ui.NewSignal(flow.Messages[key])
	ui.TextArea(message).Key("workspace-git-single-message").Label("提交信息 "+flow.Single.Name).
		OnChange(func() { flow.Messages[key] = message.Peek() }).
		Style(style.Width(style.Fill), style.Height(86), style.Padding(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8))
	s.renderWorkspaceGitPreviewState(p, flow, key)
	ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
		action("workspace-git-preview-retry", "refresh", "重新读取预览", p, false).
			Disabled(func() bool { return s.workspaceGitDialogBusy(flow) }).
			OnClick(s.requestWorkspaceGitPreview)
		action("workspace-git-single-cancel", "close", "取消", p, false).
			OnClick(func() { s.dismissWorkspaceGitFlow(flow) })
		ui.ButtonBase().Key("workspace-git-single-submit").
			Style(style.Direction(style.Horizontal), style.Gap(7), style.Height(34), style.Padding(0, 16), style.Radius(20), style.Background(p.blue)).
			Label("确认").Tooltip("确认").
			Disabled(func() bool {
				if s.workspaceGitDialogBusy(flow) {
					return true
				}
				return !flow.PreviewLoaded || flow.Error != "" || strings.TrimSpace(message.Get()) == "" || !hasWorkspaceGitPreview(flow, key)
			}).
			OnClick(s.submitWorkspaceGitFlow).
			Children(func() { label(title, 13, p.surface).Style(style.NoWrap(true)) })
	})
}

func (s *app) renderBatchWorkspaceGitDialog(p palette, flow *workspaceGitFlowState) {
	title := workspaceGitModeTitle(flow.Mode)
	workspaces := taskPhysicalGitWorkspaces(s.taskUnit.currentTask())
	changes := flow.viewChanges()
	label(title, 17, p.text).Style(style.FontWeight(600))
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		label("确认后仅预检并操作所选物理工作区。", 11, p.muted).Style(style.Grow(1), style.Wrap(true))
		action("workspace-git-select-all", "check", "全选", p, false).OnClick(func() {
			for _, item := range workspaces {
				flow.Selected[workspaceGitUIKey(item.Path)] = true
			}
			flow.publish()
		})
		action("workspace-git-select-none", "close", "全不选", p, false).OnClick(func() {
			clear(flow.Selected)
			flow.publish()
		})
	})
	ui.ScrollView().Style(style.Grow(1), style.MinHeight(150), style.Padding(2), style.Gap(8)).Children(func() {
		for index, item := range workspaces {
			s.renderWorkspaceGitBatchItem(p, flow, index, item)
		}
	})
	s.renderWorkspaceGitPreviewState(p, flow, "")
	if flow.Mode == workspaceGitModeCommitAndPush {
		ui.Show(func() bool {
			changes.Get()
			return s.workspaceGitBatchOnlyPushes(flow)
		}, func() {
			ui.Box().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(p.selected)).Children(func() {
				label("所选工作区都没有未提交文件；本次不会创建新提交，只会推送已有的未推送提交。", 11, p.blue).Style(style.Wrap(true))
			})
		})
	}
	ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
		action("workspace-git-batch-preview-retry", "refresh", "重新读取预览", p, false).
			Disabled(func() bool { return s.workspaceGitDialogBusy(flow) }).
			OnClick(s.requestWorkspaceGitPreview)
		action("workspace-git-batch-cancel", "close", "取消", p, false).
			OnClick(func() { s.dismissWorkspaceGitFlow(flow) })
		ui.ButtonBase().Key("workspace-git-batch-submit").
			Style(style.Direction(style.Horizontal), style.Gap(7), style.Height(34), style.Padding(0, 16), style.Radius(20), style.Background(p.blue)).
			Label("确认执行").Tooltip("确认执行").
			Disabled(func() bool {
				return s.workspaceGitDialogBusy(flow) || !flow.PreviewLoaded || !s.workspaceGitBatchCanSubmit(flow, workspaces)
			}).
			OnClick(s.submitWorkspaceGitFlow).
			Children(func() { label("确认执行", 13, p.surface).Style(style.NoWrap(true)) })
	})
}

func (s *app) renderWorkspaceGitBatchItem(p palette, flow *workspaceGitFlowState, index int, item application.Workspace) {
	key := workspaceGitUIKey(item.Path)
	changes := flow.viewChanges()
	selected := ui.NewSignal(flow.Selected[key])
	ui.Watch(func() bool {
		changes.Get()
		return flow.Selected[key]
	}, func(value, _ bool) { selected.Set(value) })

	// Rebuild the readonly files and status only when the preview changes.
	type previewView struct {
		generation uint64
		available  bool
	}
	preview := func() previewView {
		changes.Get()
		available := selected.Get() && hasWorkspaceGitPreview(flow, key)
		return previewView{flow.PreviewGeneration, available}
	}
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Padding(9, 10), style.Gap(6), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Checkbox(selected, "").Key(fmt.Sprintf("workspace-git-select-%d", index)).Label("选择工作区 " + item.Name).
				Disabled(func() bool {
					if s.shell != nil {
						s.shell.changes.Get()
					}
					return s.busy
				}).
				OnChange(func() {
					flow.Selected[key] = selected.Peek()
					flow.publish()
				}).Style(style.NoShrink(true))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				name, module := s.workspaceNames(s.taskUnit.taskByID(flow.TaskID).groupID, item)
				if module != "" && module != name {
					name += " · " + module
				}
				label(name, 12, p.text).Style(style.FontWeight(600), style.SingleLine(true))
				ui.Text(func() string {
					if s.shell != nil {
						s.shell.changes.Get()
					}
					branch := item.Branch
					if health, ok := s.workspaceHealth(item.Path); ok && health.ActualBranch != nil && strings.TrimSpace(*health.ActualBranch) != "" {
						branch = *health.ActualBranch
					}
					remote := s.workspaceSoleRemote(item)
					identity := displayGitBranch(branch, remote)
					if strings.TrimSpace(item.PushRemote) != "" && item.PushRemote != remote {
						identity += " · " + item.PushRemote
					}
					return identity + " · " + item.Path
				}).Style(style.FontSize(10), style.TextColor(p.muted), style.SingleLine(true)).Tooltip(item.Path)
			})
			ui.Show(selected, func() {
				ui.DynamicOn(preview, func(view previewView) {
					s.renderWorkspaceGitDisposition(p, flow, view.available, flow.Previews[key])
				})
			})
		})
		if flow.Mode != workspaceGitModePush {
			ui.Show(func() bool { return preview().available && len(flow.Previews[key].Files) > 0 }, func() {
				message := ui.NewSignal(flow.Messages[key])
				ui.TextArea(message).
					Placeholder("提交信息").Key(fmt.Sprintf("workspace-git-message-%d", index)).Label("提交信息 "+item.Name).
					OnChange(func() {
						flow.Messages[key] = message.Peek()
						flow.publish()
					}).Style(style.Width(style.Fill), style.Height(66), style.Padding(8), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7))
			})
		}
		ui.DynamicOn(preview, func(view previewView) {
			if view.available {
				s.renderWorkspaceGitPreviewFiles(p, flow.Previews[key])
			}
		})
	})
}

func (s *app) renderWorkspaceGitPreviewState(p palette, flow *workspaceGitFlowState, key string) {
	type previewStatus struct {
		loading, missing bool
		err              string
	}
	changes := flow.viewChanges()
	ui.DynamicOn(func() previewStatus {
		changes.Get()
		missing := key != "" && flow.PreviewLoaded && !hasWorkspaceGitPreview(flow, key) && flow.Error == ""
		return previewStatus{flow.Loading, missing, flow.Error}
	}, func(state previewStatus) {
		if state.loading {
			message := "正在读取 Git 变更预览…"
			if flow.Scope == "single" {
				message = "正在读取变更预览…"
			}
			label(message, 11, p.muted)
		}
		if state.err != "" {
			ui.Box().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(p.amberBg)).Children(func() {
				label(state.err, 11, p.amber).Style(style.Wrap(true))
			})
		}
		if state.missing {
			label("预览中没有返回当前工作区。", 11, p.amber).Style(style.Wrap(true))
		}
	})
}

func (s *app) renderWorkspaceGitDisposition(p palette, flow *workspaceGitFlowState, hasPreview bool, preview workspace.WorkspaceGitChangePreview) {
	if !hasPreview {
		label("正在确认变更", 10, p.muted).Style(style.SingleLine(true))
		return
	}
	if flow.Mode == workspaceGitModePush {
		return
	}
	if len(preview.Files) > 0 {
		return
	}
	text := "无本地变更，跳过提交"
	if flow.Mode == workspaceGitModeCommitAndPush {
		text = "无本地变更，仅推送已有提交"
	}
	label(text, 10, p.muted).Style(style.SingleLine(true))
}

func (s *app) renderWorkspaceGitPreviewFiles(p palette, preview workspace.WorkspaceGitChangePreview) {
	label(fmt.Sprintf("变更文件 %d 个", len(preview.Files)), 10, p.muted)
	ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
		limit := min(20, len(preview.Files))
		for _, file := range preview.Files[:limit] {
			label(file, 10, p.muted).Style(style.SingleLine(true)).Tooltip(file).Selectable()
		}
		if len(preview.Files) > limit {
			label(fmt.Sprintf("…还有 %d 个", len(preview.Files)-limit), 10, p.muted)
		}
	})
	if strings.TrimSpace(preview.DiffStat) != "" {
		ui.TextArea(ui.NewSignal(preview.DiffStat)).Key("workspace-git-diffstat-"+workspaceGitUIKey(preview.WorkspacePath)).
			Style(style.Width(style.Fill), style.Height(48), style.Padding(6), style.Font("Consolas, monospace"), style.FontSize(10), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7)).ReadOnly(true)
	}
}

func (s *app) renderBatchWorkspaceGitResult(p palette, flow *workspaceGitFlowState) {
	c := ui.Current()
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		icon("git", 18, p.blue)
		label("批量 Git 操作结果", 17, p.text).Style(style.FontWeight(600), style.Grow(1))
		iconButton("workspace-git-result-close", "close", "关闭", p).OnClick(func() {
			s.dismissWorkspaceGitFlow(flow)
		})
	})
	if flow.Result == nil || len(flow.Result.Items) == 0 {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Background(p.soft), style.Radius(9)).Children(func() {
			label("没有返回工作区结果。", 12, p.muted)
		})
	} else {
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(160), style.Padding(8), style.Gap(8), style.Background(p.soft), style.Radius(9)).Children(func() {
			for index, item := range flow.Result.Items {
				failed := item.CommitState == workspace.WorkspaceGitFailed || item.PushState == workspace.WorkspaceGitFailed
				skipped := item.CommitState == workspace.WorkspaceGitSkipped && item.PushState == workspace.WorkspaceGitNotRun
				stateText, color := "成功", p.green
				if failed {
					stateText, color = "失败", p.amber
				} else if skipped {
					stateText, color = "已跳过", p.muted
				}
				ui.Column().Style(style.Width(style.Fill), style.Padding(9, 10), style.Gap(4), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						label(firstNonEmpty(item.ServiceName, filepath.Base(item.WorkspacePath)), 12, p.text).Style(style.FontWeight(600), style.Grow(1), style.SingleLine(true))
						label(stateText, 10, color).Style(style.NoWrap(true))
					})
					label(item.Branch, 10, p.muted).Style(style.SingleLine(true))
					if item.Message != "" {
						label(item.Message, 11, color).Style(style.Wrap(true)).Selectable()
					}
					if failed {
						action(fmt.Sprintf("workspace-git-open-failed-%d", index), "folder", "打开失败工作区", p, false).
							OnClick(func() { s.act("system.reveal", flow.TaskID, "", "", item.WorkspacePath, "", nil) })
					}
				})
			}
		})
	}
	ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
		action("workspace-git-copy-results", "copy", "复制全部结果", p, false).OnClick(func() {
			s.copyTextToClipboard(c, workspaceGitBatchResultText(flow.Result), "Git 操作结果已复制")
		})
		if len(workspaceGitFailedPaths(flow.Result)) > 0 {
			action("workspace-git-retry-failed", "refresh", "仅重试失败项", p, false).OnClick(func() {
				failed := workspaceGitFailedPaths(flow.Result)
				task := s.taskUnit.currentTask()
				s.openWorkspaceGitBatch(task, flow.Mode, failed)
				if retry := s.currentWorkspaceGitFlow(); retry != nil && retry != flow {
					for key, value := range flow.Messages {
						if _, exists := retry.Messages[key]; exists {
							retry.Messages[key] = value
						}
					}
				}
			})
		}
		action("workspace-git-result-dismiss", "close", "关闭", p, true).
			OnClick(func() { s.dismissWorkspaceGitFlow(flow) })
	})
}

func (s *app) workspaceGitBatchCanSubmit(flow *workspaceGitFlowState, workspaces []application.Workspace) bool {
	selected := 0
	for _, item := range workspaces {
		key := workspaceGitUIKey(item.Path)
		if !flow.Selected[key] {
			continue
		}
		selected++
		preview, ok := flow.Previews[key]
		if !ok {
			return false
		}
		if flow.Mode != workspaceGitModePush && len(preview.Files) > 0 && strings.TrimSpace(flow.Messages[key]) == "" {
			return false
		}
	}
	return selected > 0
}

func (s *app) workspaceGitBatchOnlyPushes(flow *workspaceGitFlowState) bool {
	selected := 0
	for key, isSelected := range flow.Selected {
		if !isSelected {
			continue
		}
		selected++
		preview, ok := flow.Previews[key]
		if !ok || len(preview.Files) > 0 {
			return false
		}
	}
	return selected > 0
}

func hasWorkspaceGitPreview(flow *workspaceGitFlowState, key string) bool {
	_, ok := flow.Previews[key]
	return ok
}

func taskPhysicalGitWorkspaces(task task) []application.Workspace {
	seen := make(map[string]bool, len(task.workspaces))
	workspaces := make([]application.Workspace, 0, len(task.workspaces))
	for _, item := range task.workspaces {
		if strings.TrimSpace(item.Path) == "" {
			continue
		}
		key := workspaceGitUIKey(item.Path)
		if seen[key] {
			continue
		}
		seen[key] = true
		workspaces = append(workspaces, item)
	}
	return workspaces
}

func workspaceGitPayloadKey(path string) string {
	if absolute, err := filepath.Abs(path); err == nil {
		return filepath.Clean(absolute)
	}
	return filepath.Clean(path)
}

func workspaceGitUIKey(path string) string {
	return workspaceHealthPathKey(path)
}

func workspaceGitModeTitle(mode string) string {
	switch mode {
	case workspaceGitModeCommit:
		return "选择要提交的工作区"
	case workspaceGitModePush:
		return "选择要推送的工作区"
	case workspaceGitModeCommitAndPush:
		return "选择要提交并推送的工作区"
	default:
		return "Git 操作"
	}
}

func workspaceGitFailedPaths(result *workspace.WorkspaceGitBatchResult) []string {
	if result == nil {
		return nil
	}
	paths := make([]string, 0)
	for _, item := range result.Items {
		if item.CommitState == workspace.WorkspaceGitFailed || item.PushState == workspace.WorkspaceGitFailed {
			paths = append(paths, item.WorkspacePath)
		}
	}
	return paths
}

func workspaceGitBatchResultText(result *workspace.WorkspaceGitBatchResult) string {
	if result == nil {
		return ""
	}
	lines := make([]string, 0, len(result.Items))
	for _, item := range result.Items {
		lines = append(lines, fmt.Sprintf("%s [%s] %s", item.ServiceName, item.Branch, item.Message))
	}
	return strings.Join(lines, "\n")
}

func workspaceGitWritesBlocked(s *app, item application.Workspace) bool {
	branch := strings.TrimSpace(item.Branch)
	if health, ok := s.workspaceHealth(item.Path); ok && health.ActualBranch != nil && strings.TrimSpace(*health.ActualBranch) != "" {
		branch = strings.TrimSpace(*health.ActualBranch)
	}
	if branch == "" {
		return false
	}
	for _, value := range s.readConfigArray("blockedGitWriteBranches") {
		if configured, ok := value.(string); ok && strings.EqualFold(strings.TrimSpace(configured), branch) {
			return true
		}
	}
	return false
}

func (s *app) defaultWorkspaceCommitMessage(task task, item application.Workspace) string {
	template := mapString(s.readServiceConfig(item.ServiceID), "commitMessageTemplate")
	requirementNumber := ""
	if match := workspaceRequirementDetailNumber.FindStringSubmatchIndex(task.requirementURL); len(match) >= 4 {
		end := match[1]
		if end == len(task.requirementURL) || strings.ContainsRune("/?#", rune(task.requirementURL[end])) {
			requirementNumber = task.requirementURL[match[2]:match[3]]
		}
	}
	if requirementNumber == "" {
		matches := workspaceRequirementNumber.FindAllString(task.requirementURL, -1)
		if len(matches) > 0 {
			requirementNumber = matches[len(matches)-1]
		}
	}
	message := strings.ReplaceAll(template, "{num}", requirementNumber)
	message = workspaceCommitHorizontalSpace.ReplaceAllString(message, " ")
	message = workspaceCommitNewlineSpace.ReplaceAllString(message, "\n")
	return strings.TrimSpace(message)
}
