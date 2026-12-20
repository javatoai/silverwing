package desktop

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type workspaceMergeBatchItemState struct {
	Workspace      application.Workspace
	SourceRef      string
	DisabledReason string
	Selected       bool
}

type workspaceMergeBatchUIState struct {
	scope                           taskActionScope
	configJSON                      string
	TaskID, TaskPath, TaskCreatedAt string
	TaskGroupID, TaskFeatureBranch  string
	Token                           uint64
	Open                            bool
	Loading                         bool
	Error                           string
	Items                           []workspaceMergeBatchItemState
	Results                         *workspace.WorkspaceMainBranchMergeBatchResult
	changes                         *ui.Signal[uint64]
}

func (b *workspaceMergeBatchUIState) viewChanges() *ui.Signal[uint64] {
	if b.changes == nil {
		b.changes = ui.NewSignal(uint64(0))
	}
	return b.changes
}

func (b *workspaceMergeBatchUIState) publish() {
	if b.changes != nil {
		b.changes.Update(func(version uint64) uint64 { return version + 1 })
	}
}

var workspaceMergeBatchToken atomic.Uint64

// taskHasMainBranchMergeBatch keeps the task-level menu available when there
// are workspaces to explain, including rows that are not currently actionable.
func (s *app) taskHasMainBranchMergeBatch(t task) bool {
	return t.id != "" && len(t.workspaces) > 0
}

func (s *app) openWorkspaceMergeBatch(t task) {
	if s.backend == nil || s.busy || t.archived || !s.workspaceMergeBatchTaskMatches(t) {
		return
	}
	state := &workspaceMergeBatchUIState{
		TaskID: t.id, TaskPath: t.path, TaskCreatedAt: t.createdAt, TaskGroupID: t.groupID, TaskFeatureBranch: t.branch, Open: true,
		Items: make([]workspaceMergeBatchItemState, 0, len(t.workspaces)),
	}
	state.scope, _ = s.taskActionScopeFor(t)
	state.configJSON = s.settingsUnit.state.configJSON
	for _, item := range t.workspaces {
		source, reason := s.workspaceMergeBatchEligibility(t, item)
		state.Items = append(state.Items, workspaceMergeBatchItemState{
			Workspace: workspaceMergeBatchSnapshot(item), SourceRef: source, DisabledReason: reason, Selected: reason == "",
		})
	}
	s.workspaceUnit.state.workspaceMergeBatch = state
	s.refreshDesktop()
}

// Confirmation owns its nested data; an in-place task update must not rewrite
// what was confirmed or make a stale async result appear current.
func workspaceMergeBatchSnapshot(item application.Workspace) application.Workspace {
	clone := func(value *string) *string {
		if value == nil {
			return nil
		}
		owned := *value
		return &owned
	}
	item.Warnings = slices.Clone(item.Warnings)
	item.Record.Warnings = slices.Clone(item.Record.Warnings)
	item.Record.OriginURL = clone(item.Record.OriginURL)
	item.Record.BaseRef = clone(item.Record.BaseRef)
	item.Record.TargetBranch = clone(item.Record.TargetBranch)
	item.Record.TagTargetRef = clone(item.Record.TagTargetRef)
	return item
}

func (s *app) workspaceMergeBatchTaskMatches(t task) bool {
	current := s.taskUnit.taskByID(t.id)
	return t.id != "" && current.id == t.id && !current.archived && current.groupID == t.groupID && current.branch == t.branch &&
		(s.page == "tasks" || s.page == "archive") && workspaceMergeTaskIdentityMatches(current, t)
}

func (s *app) workspaceMergeBatchContextCurrent(state *workspaceMergeBatchUIState) bool {
	if state == nil || !s.workspaceMergeBatchTaskMatches(workspaceMergeBatchTaskFromState(state)) {
		return false
	}
	scope, valid := s.taskActionScopeFor(workspaceMergeBatchTaskFromState(state))
	return valid && scope == state.scope && s.settingsUnit.state.configJSON == state.configJSON
}

func (s *app) workspaceMergeBatchEligibility(t task, item application.Workspace) (string, string) {
	if t.archived {
		return "", "归档任务不能合并"
	}
	if item.Record.Health != domain.WorkspaceReady && item.Record.Health != domain.WorkspaceReadyWithWarnings {
		return "", "工作区尚未就绪"
	}
	if item.Record.TargetBranch == nil || strings.TrimSpace(*item.Record.TargetBranch) == "" || *item.Record.TargetBranch != item.Record.Branch {
		return "", "没有与当前分支匹配的任务目标分支"
	}
	if strings.TrimSpace(item.Record.Branch) == "" {
		return "", "当前功能分支为空"
	}
	config, ok := s.workspaceMergeConfig()
	if !ok {
		return "", "无法读取主分支配置"
	}
	manifest := domain.TaskManifest{GroupID: t.groupID}
	main, found, err := workspace.ResolveWorkspaceMainBranch(config, manifest, item.Record)
	if err != nil {
		return "", "主分支配置无效：" + err.Error()
	}
	if !found {
		return "", "未配置主分支"
	}
	local, err := main.Local()
	if err != nil {
		return "", "主分支配置无效：" + err.Error()
	}
	if local.Branch == item.Record.Branch {
		return main.DisplayRef, "当前分支就是主分支"
	}
	if domain.NewGitWritePolicy(config.BlockedGitWriteBranches).IsBlocked(item.Record.Branch) {
		return main.DisplayRef, "当前功能分支受 Git 写入保护"
	}
	if state := s.workspaceUnit.state.workspaceMerge; state != nil && state.running {
		return main.DisplayRef, "另一个主分支合并正在执行"
	}
	if health, exists := s.workspaceHealth(item.Path); exists {
		if health.State == domain.WorkspaceGitChecking || health.Issue == domain.WorkspaceGitIssueOperationInProgress {
			return main.DisplayRef, "工作区 Git 操作正在执行"
		}
		if health.State != domain.WorkspaceGitReady || health.ActualBranch == nil || *health.ActualBranch != item.Record.Branch {
			return main.DisplayRef, "Git 状态未确认当前功能分支"
		}
	}
	return main.DisplayRef, ""
}

func (s *app) renderWorkspaceMergeBatchDialog(p palette) {
	c := ui.Current()
	state := s.workspaceUnit.state.workspaceMergeBatch
	if state == nil {
		return
	}
	changes := state.viewChanges()
	open := ui.NewSignal(false)
	ui.Watch(func() bool {
		changes.Get()
		if s.shell != nil {
			s.shell.changes.Get()
		}
		return (state.Loading || state.Open) && s.workspaceMergeBatchContextCurrent(state)
	}, func(visible, _ bool) { open.Set(visible) })
	ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
		panel.Key("workspace-merge-batch-dialog").Style(
			style.Width(func() style.Length { return style.Px(max(360, min(900, c.Size().Get().Width-40))) }),
			style.MaxHeight(func() style.Length { return style.Px(max(320, min(760, c.Size().Get().Height-40))) }),
			style.Padding(18), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16),
		).Children(func() {
			label("批量合并主分支", 17, p.text).Style(style.FontWeight(600), style.NoShrink(true))
			target := s.taskUnit.taskByID(state.TaskID)
			label(firstNonEmpty(target.title, state.TaskID), 13, p.muted).
				Style(style.NoShrink(true), style.Width(style.Fill), style.SingleLine(true)).Tooltip(target.title)
			ui.DynamicOn(func() *workspace.WorkspaceMainBranchMergeBatchResult {
				changes.Get()
				return state.Results
			}, func(result *workspace.WorkspaceMainBranchMergeBatchResult) {
				if result == nil {
					s.renderWorkspaceMergeBatchSelection(p, state)
				} else {
					s.renderWorkspaceMergeBatchResults(p, state)
				}
			})
		})
	}, func() { s.dismissWorkspaceMergeBatch(state) })
}

func (s *app) dismissWorkspaceMergeBatch(state *workspaceMergeBatchUIState) {
	if state != s.workspaceUnit.state.workspaceMergeBatch || state.Loading {
		return
	}
	state.Open = false
	s.workspaceUnit.state.workspaceMergeBatch = nil
	state.publish()
	s.refreshDesktop()
}

func workspaceMergeBatchSelectionCount(items []workspaceMergeBatchItemState) (selected, eligible int) {
	for _, item := range items {
		if item.DisabledReason == "" {
			eligible++
			if item.Selected {
				selected++
			}
		}
	}
	return selected, eligible
}

func (s *app) renderWorkspaceMergeBatchSelection(p palette, state *workspaceMergeBatchUIState) {
	changes := state.viewChanges()
	ui.Text(func() string {
		changes.Get()
		selected, eligible := workspaceMergeBatchSelectionCount(state.Items)
		return fmt.Sprintf("选择要合并的工作区 · %d / %d 个可操作", selected, eligible)
	}).Style(style.FontSize(11), style.TextColor(p.muted), style.NoShrink(true))
	ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(180), style.Gap(7)).Children(func() {
		for index := range state.Items {
			s.renderWorkspaceMergeBatchSelectionRow(p, state, index)
		}
	})
	errorText := func() string {
		changes.Get()
		return state.Error
	}
	ui.Show(func() bool { return errorText() != "" }, func() {
		ui.Text(errorText).Style(style.FontSize(11), style.TextColor(p.amber), style.Width(style.Fill), style.Wrap(true), style.NoShrink(true))
	})
	ui.Row().Style(style.NoShrink(true), style.Gap(8), style.Justify(style.End)).Children(func() {
		ui.Show(func() bool {
			changes.Get()
			return state.Loading
		}, func() {
			s.renderWorkspaceMergeBatchCancel(p, state)
		}, func() {
			action("workspace-merge-batch-cancel", "close", "取消", p, false).
				OnClick(func() { s.dismissWorkspaceMergeBatch(state) })
		})
		submitLabel := func() string {
			changes.Get()
			if state.Loading {
				return "正在合并…"
			}
			return "开始合并"
		}
		ui.ButtonBase().Key("workspace-merge-batch-submit").
			Style(style.Direction(style.Horizontal), style.Gap(7), style.Height(34), style.Padding(0, 16), style.Radius(20), style.Background(p.blue)).
			Label("开始合并").Tooltip("开始合并").
			Disabled(func() bool {
				s.observeWorkspaceMergeBatchControls(state)
				selected, _ := workspaceMergeBatchSelectionCount(state.Items)
				return state.Loading || s.busy || selected == 0
			}).
			OnClick(func() { s.submitWorkspaceMergeBatch(state) }).
			Children(func() { ui.Text(submitLabel).Style(style.FontSize(13), style.TextColor(p.surface), style.NoWrap(true)) })
	})
}

func (s *app) observeWorkspaceMergeBatchControls(state *workspaceMergeBatchUIState) {
	state.viewChanges().Get()
	if s.shell != nil {
		s.shell.changes.Get()
	}
}

func (s *app) renderWorkspaceMergeBatchCancel(p palette, state *workspaceMergeBatchUIState) {
	cancelPending := func() bool {
		s.observeWorkspaceMergeBatchControls(state)
		return s.workspaceMergeBatchOwnsActiveOperation(state) && s.operationCancelling
	}
	cancelLabel := func() string {
		switch {
		case cancelPending():
			return "正在取消…"
		case !s.workspaceMergeBatchOwnsActiveOperation(state):
			return "等待当前操作…"
		default:
			return "取消合并"
		}
	}
	ui.ButtonBase().Key("workspace-merge-batch-cancel").
		Style(style.Direction(style.Horizontal), style.Gap(7), style.Height(34), style.Padding(0, 16), style.Radius(20), style.BorderWidth(1), style.BorderColor(p.line), style.Background(p.surface)).
		Label(cancelLabel).Tooltip(cancelLabel).
		Disabled(func() bool {
			s.observeWorkspaceMergeBatchControls(state)
			return !s.workspaceMergeBatchCanRequestCancellation(state)
		}).
		OnClick(func() {
			if s.workspaceMergeBatchCanRequestCancellation(state) {
				s.cancelAction()
				state.publish()
				s.refreshDesktop()
			}
		}).
		Children(func() {
			ui.Show(cancelPending, func() {
				ui.Spinner().Style(style.Width(16), style.Height(16), style.TextColor(p.muted)).Label("正在取消…")
			}, func() { icon("close", 16, p.text) })
			ui.Text(cancelLabel).Style(style.FontSize(13), style.TextColor(p.text), style.NoWrap(true))
		})
}

func (s *app) workspaceMergeBatchOwnsActiveOperation(state *workspaceMergeBatchUIState) bool {
	return state != nil && state == s.workspaceUnit.state.workspaceMergeBatch && state.Loading && s.busy &&
		s.operationKind == "workspace.merge-batch" && s.workspaceMergeBatchContextCurrent(state)
}

func (s *app) workspaceMergeBatchCanRequestCancellation(state *workspaceMergeBatchUIState) bool {
	return s.workspaceMergeBatchOwnsActiveOperation(state) && s.canCancelOperation()
}

func (s *app) renderWorkspaceMergeBatchSelectionRow(p palette, state *workspaceMergeBatchUIState, index int) {
	item := &state.Items[index]
	workspace := item.Workspace
	selected := ui.NewSignal(item.Selected)
	rowBackground := func() style.Color {
		if selected.Get() {
			return p.selected
		}
		return p.soft
	}
	ui.Column().Key("workspace-merge-batch-item-"+workspaceMergeBatchItemKey(workspace)).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(9, 11), style.Gap(5), style.Background(rowBackground), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Checkbox(selected, "").Key("workspace-merge-batch-check-" + workspaceMergeBatchItemKey(workspace)).Label("选择工作区 " + workspace.Name).
				Disabled(func() bool {
					s.observeWorkspaceMergeBatchControls(state)
					return state.Loading || s.busy || item.DisabledReason != ""
				}).
				OnChange(func() {
					item.Selected = selected.Peek()
					state.publish()
				}).
				Style(style.NoShrink(true))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				name := workspace.Name
				if module := strings.TrimSpace(workspace.Record.ModuleName); module != "" && module != name {
					name += " · " + module
				}
				label(name, 12, p.text).Style(style.FontWeight(600), style.Width(style.Fill), style.Wrap(true))
				remote := s.workspaceSoleRemote(workspace)
				branches := displayGitBranch(item.SourceRef, remote) + " → " + displayGitBranch(workspace.Record.Branch, remote)
				label(branches, 11, p.muted).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
				label(workspace.Path, 10, p.muted).Style(style.SingleLine(true)).Tooltip(workspace.Path)
			})
		})
		reason := func() string {
			state.viewChanges().Get()
			return item.DisabledReason
		}
		ui.Show(func() bool { return reason() != "" }, func() {
			ui.Text(reason).Style(style.FontSize(11), style.TextColor(p.amber), style.Width(style.Fill), style.Wrap(true))
		})
	})
}

func (s *app) renderWorkspaceMergeBatchResults(p palette, state *workspaceMergeBatchUIState) {
	results := state.Results.Items
	succeeded, conflicts, failed := 0, 0, 0
	for _, item := range results {
		switch item.Outcome {
		case workspace.MainBranchConflict:
			conflicts++
		case workspace.MainBranchFailed:
			failed++
		default:
			succeeded++
		}
	}
	label(fmt.Sprintf("处理 %d 个工作区 · 成功 %d · 冲突 %d · 失败 %d", len(results), succeeded, conflicts, failed), 11, p.muted).Style(style.NoShrink(true))
	ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(180), style.Gap(7)).Children(func() {
		for index, result := range results {
			s.renderWorkspaceMergeBatchResultRow(p, index, result)
		}
	})
	ui.Row().Style(style.NoShrink(true), style.Justify(style.End)).Children(func() {
		action("workspace-merge-batch-results-close", "close", "关闭", p, false).
			OnClick(func() { s.dismissWorkspaceMergeBatch(state) })
	})
}

func (s *app) renderWorkspaceMergeBatchResultRow(p palette, index int, result workspace.WorkspaceMainBranchMergeResult) {
	c := ui.Current()
	color, status := workspaceMergeBatchOutcomeStyle(p, result.Outcome)
	ui.Column().Key(fmt.Sprintf("workspace-merge-batch-result-%d", index)).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(10, 11), style.Gap(5), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				name := result.ServiceName
				if result.ModuleName != "" && result.ModuleName != result.ServiceName {
					name += " · " + result.ModuleName
				}
				label(name, 12, p.text).Style(style.FontWeight(600), style.Width(style.Fill), style.Wrap(true))
				label(result.SourceRef+" → "+result.TargetBranch, 11, p.muted).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
				label(result.WorkspacePath, 10, p.muted).Style(style.SingleLine(true)).Tooltip(result.WorkspacePath)
			})
			label(status, 11, color).Style(style.NoShrink(true))
			if result.Outcome == workspace.MainBranchConflict {
				iconButton(fmt.Sprintf("workspace-merge-batch-copy-%d", index), "copy", "复制冲突信息", p).OnClick(func() {
					s.copyTextToClipboard(c, workspaceMergeBatchCopyText(result), "冲突信息已复制")
				})
			}
		})
		label(result.Message, 11, color).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
		if result.Outcome == workspace.MainBranchConflict && len(result.ConflictFiles) > 0 {
			label("冲突文件："+strings.Join(result.ConflictFiles, "、"), 11, color).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
		}
	})
}

func workspaceMergeBatchOutcomeStyle(p palette, outcome workspace.WorkspaceMainBranchMergeOutcome) (style.Color, string) {
	switch outcome {
	case workspace.MainBranchUpToDate:
		return p.muted, "已是最新"
	case workspace.MainBranchFastForwarded:
		return p.blue, "快进完成"
	case workspace.MainBranchMerged:
		return p.green, "合并成功"
	case workspace.MainBranchConflict:
		return p.amber, "存在冲突"
	default:
		return p.amber, "合并失败"
	}
}

func workspaceMergeBatchCopyText(result workspace.WorkspaceMainBranchMergeResult) string {
	var text strings.Builder
	text.WriteString(result.Message)
	text.WriteString("\n合并方向：")
	text.WriteString(result.SourceRef)
	text.WriteString(" → ")
	text.WriteString(result.TargetBranch)
	text.WriteString("\n工作区：")
	text.WriteString(result.WorkspacePath)
	if len(result.ConflictFiles) > 0 {
		text.WriteString("\n冲突文件：\n")
		text.WriteString(strings.Join(result.ConflictFiles, "\n"))
	}
	return strings.TrimSpace(text.String())
}

func (s *app) submitWorkspaceMergeBatch(state *workspaceMergeBatchUIState) {
	if state == nil || state != s.workspaceUnit.state.workspaceMergeBatch || state.Loading || s.busy {
		return
	}
	if !s.workspaceMergeBatchStateCurrent(state) {
		s.retireStaleWorkspaceMergeBatch(state)
		return
	}
	defer state.publish()
	t := s.taskUnit.taskByID(state.TaskID)
	keys := make([]string, 0, len(state.Items))
	for index := range state.Items {
		item := &state.Items[index]
		if !item.Selected {
			continue
		}
		source, reason := s.workspaceMergeBatchEligibility(t, item.Workspace)
		item.DisabledReason = reason
		if reason != "" {
			state.Error = "所选工作区状态已变化，请检查后重试"
			return
		}
		if source != item.SourceRef {
			state.Error = "主分支配置已变化，请关闭弹框后重新打开并确认合并方向"
			return
		}
		keys = append(keys, item.Workspace.Path)
	}
	if len(keys) == 0 {
		return
	}
	confirmed := make([]workspace.WorkspaceMainBranchMergeBatchConfirmedWorkspace, 0, len(keys))
	for index := range state.Items {
		item := &state.Items[index]
		if item.Selected {
			confirmed = append(confirmed, workspace.WorkspaceMainBranchMergeBatchConfirmedWorkspace{Record: item.Workspace.Record, SourceRef: item.SourceRef})
		}
	}
	token := workspaceMergeBatchToken.Add(1)
	if token == 0 {
		token = workspaceMergeBatchToken.Add(1)
	}
	state.Token, state.Loading, state.Error, state.Results = token, true, "", nil
	confirmation := workspace.WorkspaceMainBranchMergeBatchConfirmation{
		TaskDirectoryName: t.id,
		CreatedAt:         t.createdAt,
		GroupID:           t.groupID,
		FeatureBranch:     t.branch,
		Workspaces:        confirmed,
	}
	s.act("workspace.merge-batch", t.id, "", "", t.path, "", map[string]any{"selectionKeys": keys, "batchToken": token, "confirmation": confirmation})
}

func (s *app) applyWorkspaceMergeBatchResult(action application.Action, result application.ActionResult) {
	state := s.workspaceUnit.state.workspaceMergeBatch
	if !workspaceMergeBatchActionMatches(state, action) {
		return
	}
	if !s.workspaceMergeBatchStateCurrent(state) {
		s.retireStaleWorkspaceMergeBatch(state)
		return
	}
	defer state.publish()
	var batch workspace.WorkspaceMainBranchMergeBatchResult
	if err := decodeWorkspaceValue(result.Data, &batch); err != nil {
		state.Loading = false
		state.Error = "批量合并结果格式错误：" + err.Error()
		return
	}
	if !workspaceMergeBatchResultsMatch(state, batch.Items) {
		state.Loading = false
		state.Error = "批量合并结果与所选工作区不一致，已丢弃结果"
		return
	}
	state.Loading = false
	state.Results = &batch
}

func (s *app) applyWorkspaceMergeBatchFailure(action application.Action, err error) {
	state := s.workspaceUnit.state.workspaceMergeBatch
	if !workspaceMergeBatchActionMatches(state, action) {
		return
	}
	if !s.workspaceMergeBatchStateCurrent(state) {
		s.retireStaleWorkspaceMergeBatch(state)
		return
	}
	defer state.publish()
	state.Loading = false
	state.Error = err.Error()
}

func (s *app) retireStaleWorkspaceMergeBatch(state *workspaceMergeBatchUIState) {
	if state == nil || s.workspaceUnit.state.workspaceMergeBatch != state {
		return
	}
	defer state.publish()
	state.Loading = false
	state.Results = nil
	if s.workspaceMergeBatchContextCurrent(state) {
		state.Open = true
		state.Error = "工作区信息已变化，本次合并结果已忽略。请关闭弹框后重新打开。"
		return
	}
	state.Open = false
	s.workspaceUnit.state.workspaceMergeBatch = nil
}

func (s *app) reconcileWorkspaceMergeBatchAfterSnapshot() {
	state := s.workspaceUnit.state.workspaceMergeBatch
	if state != nil && !state.Loading && state.Results != nil && !s.workspaceMergeBatchStateCurrent(state) {
		s.retireStaleWorkspaceMergeBatch(state)
	}
}

func (s *app) workspaceMergeBatchStateCurrent(state *workspaceMergeBatchUIState) bool {
	if !s.workspaceMergeBatchContextCurrent(state) {
		return false
	}
	current := s.taskUnit.taskByID(state.TaskID)
	for _, expected := range state.Items {
		if !expected.Selected {
			continue
		}
		found := false
		for _, item := range current.workspaces {
			if item.ServiceID == expected.Workspace.ServiceID && item.ModuleID == expected.Workspace.ModuleID &&
				workspaceHealthPathKey(item.Path) == workspaceHealthPathKey(expected.Workspace.Path) && reflect.DeepEqual(item.Record, expected.Workspace.Record) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func workspaceMergeBatchTaskFromState(state *workspaceMergeBatchUIState) task {
	if state == nil {
		return task{}
	}
	return task{
		id: state.TaskID, path: state.TaskPath, createdAt: state.TaskCreatedAt,
		groupID: state.TaskGroupID, branch: state.TaskFeatureBranch,
	}
}

func workspaceMergeBatchResultsMatch(state *workspaceMergeBatchUIState, results []workspace.WorkspaceMainBranchMergeResult) bool {
	if state == nil {
		return false
	}
	expected := make(map[string]application.Workspace, len(state.Items))
	for _, item := range state.Items {
		if item.Selected {
			expected[workspaceHealthPathKey(item.Workspace.Path)] = item.Workspace
		}
	}
	if len(expected) != len(results) {
		return false
	}
	seen := make(map[string]bool, len(results))
	for _, result := range results {
		key := workspaceHealthPathKey(result.WorkspacePath)
		item, ok := expected[key]
		if !ok || seen[key] || result.ServiceName != item.Record.ServiceName || result.ModuleName != item.Record.ModuleName || result.TargetBranch != item.Record.Branch {
			return false
		}
		seen[key] = true
	}
	return true
}

func workspaceMergeBatchActionMatches(state *workspaceMergeBatchUIState, action application.Action) bool {
	if state == nil || !state.Loading || action.Kind != "workspace.merge-batch" || action.TaskID != state.TaskID ||
		workspaceHealthPathKey(action.Path) != workspaceHealthPathKey(state.TaskPath) {
		return false
	}
	token, ok := action.Payload["batchToken"].(uint64)
	if !ok {
		if value, numeric := action.Payload["batchToken"].(float64); numeric {
			token, ok = uint64(value), value >= 0 && value == float64(uint64(value))
		}
	}
	return ok && token == state.Token
}

func workspaceMergeBatchItemKey(item application.Workspace) string {
	return item.ServiceID + "-" + item.ModuleID
}
