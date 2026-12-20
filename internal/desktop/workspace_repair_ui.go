package desktop

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"

	"silverwing-go/internal/application"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type workspaceRepairState struct {
	TaskID, ServiceID, ModuleID, Path string
	TaskPath, TaskCreatedAt           string
	ServiceName, WorkspaceLabel       string
	RequestKey, RequestKind           string
	Open, Loading                     bool
	ReuseRemoteBranch                 bool
	ShareCheckedOutBranch             bool
	Preview                           *workspace.WorkspaceRepairPreview
	Result                            *workspace.WorkspaceRepairResult
	Error                             string
}

var workspaceRepairRequestSequence atomic.Uint64

func workspaceRepairAction(kind string) bool {
	return kind == "workspace.repair-preview" || kind == "workspace.repair"
}

func (s *app) beginWorkspaceRepair(t task, item application.Workspace) {
	defer s.refreshDesktop()
	if s.busy || t.id == "" || item.ServiceID == "" || item.Path == "" {
		return
	}
	state := &workspaceRepairState{
		TaskID: t.id, ServiceID: item.ServiceID, ModuleID: item.ModuleID, Path: item.Path,
		TaskPath: t.path, TaskCreatedAt: t.createdAt, ServiceName: item.Record.ServiceName,
		WorkspaceLabel: firstNonEmpty(item.Record.ModuleName, item.Record.ServiceName),
		Open:           true,
	}
	s.workspaceUnit.state.workspaceRepair = state
	s.requestWorkspaceRepairPreview(state)
}

func (s *app) requestWorkspaceRepairPreview(state *workspaceRepairState) {
	defer s.refreshDesktop()
	if state == nil || s.workspaceUnit.state.workspaceRepair != state || state.Loading || s.busy || !s.workspaceRepairIdentityCurrent(state) {
		return
	}
	state.Preview = nil
	state.Result = nil
	state.Error = ""
	state.ReuseRemoteBranch = false
	state.ShareCheckedOutBranch = false
	s.startWorkspaceRepairRequest(state, "workspace.repair-preview", map[string]any{
		"selectionKeys": []string{state.Path},
	})
}

func (s *app) startWorkspaceRepairRequest(state *workspaceRepairState, kind string, payload map[string]any) {
	if state == nil || s.workspaceUnit.state.workspaceRepair != state || !state.Open || s.busy || !s.workspaceRepairIdentityCurrent(state) {
		return
	}
	if s.backend == nil {
		state.Loading = false
		state.Error = "应用后端不可用。"
		return
	}
	sequence := workspaceRepairRequestSequence.Add(1)
	if sequence == 0 {
		sequence = workspaceRepairRequestSequence.Add(1)
	}
	state.RequestKey = strconv.FormatUint(sequence, 10)
	state.RequestKind = kind
	state.Loading = true
	state.Error = ""
	if payload == nil {
		payload = make(map[string]any)
	}
	payload["requestKey"] = state.RequestKey
	payload["selectionKeys"] = []string{state.Path}
	s.act(kind, state.TaskID, state.ServiceID, state.ModuleID, state.Path, "", payload)
}

func (s *app) applyWorkspaceRepairResult(action application.Action, result application.ActionResult) {
	state := s.workspaceUnit.state.workspaceRepair
	if state == nil || !state.matches(action) {
		return
	}
	if !state.Open || !s.workspaceRepairIdentityCurrent(state) {
		s.workspaceUnit.state.workspaceRepair = nil
		return
	}
	state.Loading = false
	state.Error = ""
	switch action.Kind {
	case "workspace.repair-preview":
		var preview workspace.WorkspaceRepairPreview
		if err := decodeWorkspaceValue(result.Data, &preview); err != nil {
			state.Error = "修复预览格式错误：" + err.Error()
			return
		}
		if workspaceHealthPathKey(preview.WorkspacePath) != workspaceHealthPathKey(state.Path) ||
			state.WorkspaceLabel != "" && preview.ServiceName != state.WorkspaceLabel {
			state.Error = "修复预览与当前工作区身份不匹配，请重新检查。"
			return
		}
		state.Preview = &preview
		state.ReuseRemoteBranch = false
		state.ShareCheckedOutBranch = false
	case "workspace.repair":
		var repaired workspace.WorkspaceRepairResult
		if err := decodeWorkspaceValue(result.Data, &repaired); err != nil {
			state.Error = "修复结果格式错误：" + err.Error()
			return
		}
		if workspaceHealthPathKey(repaired.WorkspacePath) != workspaceHealthPathKey(state.Path) ||
			state.WorkspaceLabel != "" && repaired.ServiceName != state.WorkspaceLabel {
			state.Error = "修复结果与当前工作区身份不匹配，已丢弃结果。"
			return
		}
		if strings.TrimSpace(repaired.Message) == "" {
			repaired.Message = result.Message
		}
		state.Preview = nil
		state.Result = &repaired
	}
}

func (s *app) applyWorkspaceRepairFailure(action application.Action, err error) {
	state := s.workspaceUnit.state.workspaceRepair
	if state == nil || !state.matches(action) {
		return
	}
	if !state.Open || !s.workspaceRepairIdentityCurrent(state) {
		s.workspaceUnit.state.workspaceRepair = nil
		return
	}
	state.Loading = false
	if err != nil {
		state.Error = err.Error()
	}
}

func (state *workspaceRepairState) matches(action application.Action) bool {
	return state != nil && state.Open && action.Kind == state.RequestKind &&
		action.TaskID == state.TaskID && action.ServiceID == state.ServiceID && action.ModuleID == state.ModuleID &&
		workspaceHealthPathKey(action.Path) == workspaceHealthPathKey(state.Path) &&
		payloadString(action.Payload, "requestKey") == state.RequestKey
}

func (s *app) workspaceRepairIdentityCurrent(state *workspaceRepairState) bool {
	if state == nil {
		return false
	}
	current := s.taskUnit.currentTask()
	if current.id != state.TaskID || current.path != state.TaskPath || current.createdAt != state.TaskCreatedAt {
		return false
	}
	for _, item := range current.workspaces {
		if item.ServiceID == state.ServiceID && item.ModuleID == state.ModuleID &&
			workspaceHealthPathKey(item.Path) == workspaceHealthPathKey(state.Path) &&
			(state.ServiceName == "" || item.Record.ServiceName == state.ServiceName) &&
			(state.WorkspaceLabel == "" || firstNonEmpty(item.Record.ModuleName, item.Record.ServiceName) == state.WorkspaceLabel) {
			return true
		}
	}
	return false
}

func (s *app) confirmWorkspaceRepair() {
	defer s.refreshDesktop()
	state := s.workspaceUnit.state.workspaceRepair
	if state == nil || state.Preview == nil || !state.Preview.CanRepair || state.Loading || s.busy || state.Error != "" ||
		(state.Preview.RequiresRemoteReuseConfirmation && !state.ReuseRemoteBranch) ||
		(state.Preview.RequiresSharedBranchConfirmation && !state.ShareCheckedOutBranch) ||
		!s.workspaceRepairIdentityCurrent(state) {
		return
	}
	preview := *state.Preview
	confirmation := workspace.WorkspaceRepairConfirmation{
		ReuseRemoteBranch: state.ReuseRemoteBranch, ShareCheckedOutBranch: state.ShareCheckedOutBranch,
	}
	state.Result = nil
	s.startWorkspaceRepairRequest(state, "workspace.repair", map[string]any{
		"preview": preview, "confirmation": confirmation,
	})
}

func (s *app) dismissWorkspaceRepair() {
	s.workspaceUnit.state.workspaceRepair = nil
	s.refreshDesktop()
}

func (s *app) renderWorkspaceRepairDialog(p palette) {
	state := s.workspaceUnit.state.workspaceRepair
	if state == nil || !state.Open {
		return
	}
	size := ui.Current().Size()
	changed := s.desktopState().changes
	open := ui.NewSignal(true)
	reuseRemote := s.lifecycleCheckboxValue(&state.ReuseRemoteBranch, changed)
	shareBranch := s.lifecycleCheckboxValue(&state.ShareCheckedOutBranch, changed)
	busy := func() bool { changed.Get(); return state.Loading || s.busy }
	current := func() bool {
		changed.Get()
		return s.workspaceUnit.state.workspaceRepair == state && s.workspaceRepairIdentityCurrent(state)
	}
	preview := func() *workspace.WorkspaceRepairPreview { changed.Get(); return state.Preview }
	result := func() *workspace.WorkspaceRepairResult { changed.Get(); return state.Result }
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		lifecyclePanel(p, backdrop, panel, "workspace-repair-dialog",
			func() style.Length { return style.Px(max(1, min(760, size.Get().Width-48))) },
			func() style.Length { return style.Px(max(1, min(740, size.Get().Height-48))) },
		)
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			icon("build", 18, p.amber)
			ui.Text(func() string {
				if value := preview(); value != nil && !value.CanRepair {
					return "工作区无法自动修复"
				}
				if result() != nil {
					return "工作区修复完成"
				}
				return "修复工作区"
			}).Style(style.FontSize(17), style.TextColor(p.text), style.FontWeight(600), style.Grow(1))
		})
		ui.ScrollView().Style(style.Width(style.Fill), style.MinHeight(0), style.Gap(12)).Children(func() {
			ui.Show(func() bool { changed.Get(); return state.Loading }, func() {
				ui.Text(func() string {
					changed.Get()
					if state.RequestKind == "workspace.repair" {
						return "正在修复工作区并刷新任务快照…"
					}
					return "正在检查修复方案…"
				}).Style(style.FontSize(12), style.TextColor(p.muted), style.Wrap(true))
			})
			ui.DynamicOn(func() string { changed.Get(); return state.Error }, func(message string) {
				if message != "" {
					ui.Box().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(p.amberBg)).Children(func() {
						label(message, 12, p.amber).Style(style.Wrap(true)).Selectable()
					})
				}
			})
			ui.DynamicOn(result, func(value *workspace.WorkspaceRepairResult) {
				if value != nil {
					renderWorkspaceRepairResult(p, value)
				}
			})
			ui.DynamicOn(preview, func(value *workspace.WorkspaceRepairPreview) {
				if value != nil {
					renderWorkspaceRepairPreview(p, value, reuseRemote, shareBranch, busy)
				}
			})
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End), style.NoShrink(true), style.Wrap(true)).Children(func() {
			awaitResult := func() bool { return result() == nil }
			ui.Show(awaitResult, func() {
				action("workspace-repair-recheck", "refresh", "重新检查", p, false).
					Disabled(busy).OnClick(func() { s.requestWorkspaceRepairPreview(state) })
			})
			action("workspace-repair-cancel", "close", "关闭", p, false).Disabled(busy).AutoFocus().
				OnClick(func() { open.Set(false) })
			ui.Show(awaitResult, func() {
				lifecyclePrimary("workspace-repair-confirm", "build", "确认修复", p.blue, p.surface).Disabled(func() bool {
					value := preview()
					return value == nil || !value.CanRepair || busy() || state.Error != "" || !current() ||
						value.RequiresRemoteReuseConfirmation && !reuseRemote.Get() ||
						value.RequiresSharedBranchConfirmation && !shareBranch.Get()
				}).OnClick(s.confirmWorkspaceRepair)
			})
		})
	})
	ui.Watch(func() bool { return open.Get() && current() }, func(on, _ bool) {
		if !on && s.workspaceUnit.state.workspaceRepair == state {
			s.dismissWorkspaceRepair()
		}
	})
}

func renderWorkspaceRepairResult(p palette, repaired *workspace.WorkspaceRepairResult) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(10), style.Gap(6), style.Background(p.soft), style.Radius(8)).Children(func() {
		label(repaired.ServiceName, 13, p.text).Style(style.FontWeight(600), style.Wrap(true))
		label(repaired.Message, 12, p.text).Style(style.Wrap(true)).Selectable()
		if repaired.BackupPath != "" {
			label("原目录备份："+repaired.BackupPath, 11, p.muted).Style(style.Wrap(true)).Selectable()
		}
		if len(repaired.Warnings) > 0 {
			label("警告：\n"+strings.Join(repaired.Warnings, "\n"), 11, p.amber).Style(style.Wrap(true)).Selectable()
		}
	})
}

func renderWorkspaceRepairPreview(p palette, preview *workspace.WorkspaceRepairPreview, reuseRemote, shareBranch *ui.Signal[bool], busy func() bool) {
	actual := "未检测到"
	if preview.ActualBranch != nil && strings.TrimSpace(*preview.ActualBranch) != "" {
		actual = *preview.ActualBranch
	} else if preview.Issue == "DETACHED_HEAD" {
		actual = "Detached HEAD"
	}
	expected := firstNonEmpty(strings.TrimSpace(preview.ExpectedBranch), "未提供")
	ui.Column().Style(style.Width(style.Fill), style.Padding(10), style.Gap(6), style.Background(p.soft), style.Radius(8)).Children(func() {
		label(preview.ServiceName, 13, p.text).Style(style.FontWeight(600), style.Wrap(true))
		label(workspaceHealthIssueLabel(preview.Issue), 11, p.amber).Style(style.Wrap(true))
		label("路径："+preview.WorkspacePath, 11, p.muted).Style(style.Wrap(true)).Selectable()
		label("实际分支："+actual+" · 期望分支："+expected, 11, p.muted).Style(style.Wrap(true)).Selectable()
		if preview.Remote != "" {
			remoteState := "不存在"
			if preview.RemoteBranchExists {
				remoteState = "存在"
			}
			label(fmt.Sprintf("远程分支：%s/%s（%s）", preview.Remote, expected, remoteState), 11, p.muted).Style(style.Wrap(true)).Selectable()
		}
		label(preview.Message, 12, p.text).Style(style.Wrap(true)).Selectable()
		if preview.BackupPath != "" {
			label("原目录会保留为备份："+preview.BackupPath, 11, p.muted).Style(style.Wrap(true)).Selectable()
		}
		if preview.RunsBootstrap {
			label("修复后将执行 Bootstrap。", 11, p.muted).Style(style.Wrap(true))
		}
		if len(preview.Steps) > 0 {
			ui.Divider()
			for index, step := range preview.Steps {
				label(fmt.Sprintf("%d. %s", index+1, step), 11, p.text).Style(style.Wrap(true))
			}
		}
	})
	if preview.RequiresRemoteReuseConfirmation {
		ui.Row().Style(style.Width(style.Fill), style.Padding(7, 8), style.Gap(8), style.Align(style.Center), style.Background(p.amberBg), style.Radius(8)).Children(func() {
			caption := "确认复用远程分支 " + preview.Remote + "/" + preview.ExpectedBranch
			ui.Checkbox(reuseRemote, "").Key("workspace-repair-remote-reuse").Label(caption).Style(style.NoShrink(true)).Disabled(busy)
			label(caption, 11, p.amber).Style(style.Wrap(true), style.Grow(1))
		})
	}
	if preview.RequiresSharedBranchConfirmation {
		ui.Column().Style(style.Width(style.Fill), style.Padding(8), style.Gap(5), style.Background(p.amberBg), style.Radius(8)).Children(func() {
			label("以下 Worktree 已检出同一分支：", 11, p.amber).Style(style.Wrap(true))
			for _, path := range preview.OccupiedWorktreePaths {
				label(path, 11, p.muted).Style(style.Wrap(true)).Selectable()
			}
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				const caption = "我了解多个 Worktree 将共享同一分支"
				ui.Checkbox(shareBranch, "").Key("workspace-repair-shared-branch").Label(caption).Style(style.NoShrink(true)).Disabled(busy)
				label(caption, 11, p.amber).Style(style.Wrap(true), style.Grow(1))
			})
		})
	}
}
