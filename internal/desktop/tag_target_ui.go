package desktop

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type tagTargetViewState struct {
	Open, Saving, FocusPending      bool
	TaskID, TaskPath, TaskCreatedAt string
	Home, TaskRoot                  string
	Workspace                       application.Workspace
	OriginalTarget                  *string
	Draft, Submitted, RequestKey    string
	Error                           string
	Choices                         tagTargetBranchPickerState
}

var tagTargetRequestSequence atomic.Uint64

func (s *app) workspaceTagTargetEnabled(t task, w application.Workspace) bool {
	return s.configBool("allowTaskTagTargetEditing", false) && s.tagWorkspaceCanBuild(t, w) &&
		w.Record.TagMode == domain.TagBuildMergeToTargetBranch
}

func (s *app) beginTagTargetEdit(t task, w application.Workspace) {
	if s.busy || !s.workspaceTagTargetEnabled(t, w) {
		return
	}
	if s.releaseUnit.state.tagTarget != nil {
		cancelTagTargetBranchChoices(&s.releaseUnit.state.tagTarget.Choices)
	}
	var original *string
	if w.Record.TagTargetRef != nil {
		copy := *w.Record.TagTargetRef
		original = &copy
	}
	draft := ""
	if original != nil {
		draft = *original
	}
	state := &tagTargetViewState{
		Open: true, FocusPending: true, TaskID: t.id, TaskPath: t.path, TaskCreatedAt: t.createdAt,
		Home: s.snapshot.Home, TaskRoot: s.configString("taskRoot"), Workspace: w,
		OriginalTarget: original, Draft: draft,
	}
	s.releaseUnit.state.tagTarget = state
	s.requestTagTargetBranchChoices(state, "", true)
	s.refreshDesktop()
}

func (s *app) tagTargetIdentityCurrent(state *tagTargetViewState) bool {
	if state == nil || state.Home != s.snapshot.Home || state.TaskRoot != s.configString("taskRoot") {
		return false
	}
	t := s.taskUnit.currentTask()
	return t.id == state.TaskID && t.path == state.TaskPath && t.createdAt == state.TaskCreatedAt &&
		s.workspaceTagTargetEnabled(t, state.Workspace) && tagBuildWorkspaceCurrent(t, state.Workspace)
}

func (s *app) tagTargetDraftRef(state *tagTargetViewState) (domain.RemoteBranchRef, error) {
	ref := strings.TrimSpace(state.Draft)
	remote := s.tagTargetSoleRemote(state)
	if remote != "" {
		ref = qualifyGitBranchInput(strings.TrimSpace(displayGitRemoteRef(ref, remote)), remote)
	}
	return domain.ParseRemoteBranchRef(ref)
}

func (s *app) submitTagTargetEdit() {
	defer s.refreshDesktop()
	state := s.releaseUnit.state.tagTarget
	if state == nil || !state.Open || state.Saving || s.busy || state.Choices.readingRemotes() {
		return
	}
	if !s.tagTargetIdentityCurrent(state) {
		state.Error = "任务工作区或测试目标已变化，请关闭后重新打开设置。"
		return
	}
	target, err := s.tagTargetDraftRef(state)
	if err != nil || strings.HasPrefix(target.Remote, "-") {
		if s.tagTargetSoleRemote(state) != "" {
			state.Error = "请输入有效的分支名，例如 release/test。"
		} else {
			state.Error = "请输入完整的 remote/branch，例如 origin/release/test。"
		}
		return
	}
	if s.backend == nil {
		state.Error = "应用后端不可用。"
		return
	}
	state.Submitted = target.String()
	cancelTagTargetBranchChoices(&state.Choices)
	state.RequestKey = strconv.FormatUint(tagTargetRequestSequence.Add(1), 10)
	state.Saving, state.Error = true, ""
	var expected any
	if state.OriginalTarget != nil {
		expected = *state.OriginalTarget
	}
	w := state.Workspace
	s.act("tag.target.update", state.TaskID, w.ServiceID, w.ModuleID, w.Path, "", map[string]any{
		"expectedTargetRef": expected, "targetRef": state.Submitted, "requestKey": state.RequestKey,
	})
}

func (s *app) tagTargetActionCurrent(action application.Action) bool {
	state := s.releaseUnit.state.tagTarget
	return action.Kind == "tag.target.update" && state != nil && state.Open && state.Saving &&
		action.TaskID == state.TaskID && action.ServiceID == state.Workspace.ServiceID &&
		action.ModuleID == state.Workspace.ModuleID && action.Path == state.Workspace.Path &&
		payloadString(action.Payload, "requestKey") == state.RequestKey && s.tagTargetIdentityCurrent(state)
}

func (s *app) applyTagTargetResult(action application.Action, result application.ActionResult) {
	if !s.tagTargetActionCurrent(action) {
		return
	}
	state := s.releaseUnit.state.tagTarget
	state.Saving = false
	raw, err := json.Marshal(result.Data)
	var manifest domain.TaskManifest
	if err == nil {
		err = json.Unmarshal(raw, &manifest)
	}
	if err != nil || manifest.TaskDirectoryName != state.TaskID {
		state.Error = "保存测试目标分支的返回结果不完整，请刷新任务后检查。"
		return
	}
	var updated *domain.ServiceWorkspace
	for index := range manifest.Services {
		w := &manifest.Services[index]
		if w.GroupServiceID == state.Workspace.ServiceID && w.ModuleID == state.Workspace.ModuleID && w.WorktreePath == state.Workspace.Path {
			updated = w
			break
		}
	}
	if updated == nil || updated.TagTargetRef == nil || *updated.TagTargetRef != state.Submitted {
		state.Error = "保存结果与当前模块或目标不一致，请刷新任务后检查。"
		return
	}
	for taskIndex := range s.taskUnit.state.tasks {
		if s.taskUnit.state.tasks[taskIndex].id != state.TaskID {
			continue
		}
		for workspaceIndex := range s.taskUnit.state.tasks[taskIndex].workspaces {
			w := &s.taskUnit.state.tasks[taskIndex].workspaces[workspaceIndex]
			if w.ServiceID == updated.GroupServiceID && w.ModuleID == updated.ModuleID && w.Path == updated.WorktreePath {
				w.Record = *updated
			}
		}
	}
	state.Open = false
	cancelTagTargetBranchChoices(&state.Choices)
	s.releaseUnit.state.tagTarget = nil
}

func (s *app) applyTagTargetFailure(action application.Action, err error) bool {
	if action.Kind != "tag.target.update" {
		return false
	}
	if s.tagTargetActionCurrent(action) {
		s.releaseUnit.state.tagTarget.Saving = false
		if err != nil {
			s.releaseUnit.state.tagTarget.Error = err.Error()
		}
	}
	return true
}

func (s *app) renderTagTargetDialog(p palette) {
	c := ui.Current()
	state := s.releaseUnit.state.tagTarget
	if state == nil || !state.Open {
		return
	}
	changes := s.desktopState().changes
	size := c.Size()
	open := ui.NewSignal(true)
	close := func() {
		if s.releaseUnit.state.tagTarget != state || state.Saving {
			return
		}
		state.Open = false
		cancelTagTargetBranchChoices(&state.Choices)
		s.releaseUnit.state.tagTarget = nil
		open.Set(false)
		s.refreshDesktop()
	}
	soleRemote := func() string {
		changes.Get()
		return s.tagTargetSoleRemote(state)
	}
	readingRemotes := func() bool {
		changes.Get()
		return state.Choices.readingRemotes()
	}
	saving := func() bool {
		changes.Get()
		return state.Saving
	}
	message := func() string {
		changes.Get()
		if !s.tagTargetIdentityCurrent(state) {
			return "任务工作区或测试目标已变化，请关闭后重新打开设置。"
		}
		return state.Error
	}
	displayedBranch := func() string { return displayGitRemoteRef(state.Draft, soleRemote()) }
	branch := ui.NewSignal(displayGitRemoteRef(state.Draft, s.tagTargetSoleRemote(state)))
	ui.Watch(displayedBranch, func(value, _ string) { branch.Set(value) })

	ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
		panel.Key("tag-target-dialog").OnShortcut(ui.Cmd, ui.KeyEnter, s.submitTagTargetEdit).Style(
			style.Width(func() float32 { return max(320, min(620, size.Get().Width-48)) }),
			style.MaxHeight(func() float32 { return max(260, min(520, size.Get().Height-48)) }),
			style.Padding(20), style.Gap(12), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(14),
		).Children(func() {
			label("设置测试目标分支", 18, p.text).Style(style.FontWeight(600))
			label(firstNonEmpty(state.Workspace.Record.ServiceName, state.Workspace.Name)+" / "+state.Workspace.Record.ModuleName, 13, p.text).Style(style.Wrap(true))
			ui.Text(func() string {
				current := "未设置"
				if state.OriginalTarget != nil {
					current = displayGitRemoteRef(*state.OriginalTarget, soleRemote())
				}
				return "当前目标：" + current
			}).Style(style.FontSize(12), style.TextColor(p.muted), style.Wrap(true)).Selectable()
			field := ui.TextInput(branch).Placeholder(func() string {
				if soleRemote() != "" {
					return "release/test"
				}
				return "origin/release/test"
			}).OnChange(func() {
				state.Draft = qualifyGitBranchInput(branch.Peek(), s.tagTargetSoleRemote(state))
				state.Error = ""
				s.refreshDesktop()
			}).Key("tag-target-ref").Style(style.Width(style.Fill), style.Height(40)).
				Label("测试目标分支输入").Disabled(func() bool { return saving() || readingRemotes() })
			ui.Watch(readingRemotes, func(reading, _ bool) {
				if !reading && state.FocusPending {
					state.FocusPending = false
					c.Post(func() { field.Focus() })
				}
			})
			s.renderTagTargetBranchPicker(p, state)
			label("仅影响当前任务此模块之后创建的测试Tag。历史操作重试沿用原目标。", 12, p.muted).Style(style.Wrap(true))
			ui.Show(func() bool { return message() != "" }, func() {
				ui.Text(message).Style(style.FontSize(12), style.TextColor(p.danger), style.Wrap(true))
			})
			ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
				reactiveToolButton("tag-target-cancel", "取消", p, false, func() bool { return !saving() }).
					OnClick(close)
				ui.DynamicOn(saving, func(isSaving bool) {
					text := "保存"
					if isSaving {
						text = "正在验证并保存…"
					}
					reactiveToolButton("tag-target-save", text, p, true, func() bool {
						ref, err := s.tagTargetDraftRef(state)
						return err == nil && !strings.HasPrefix(ref.Remote, "-") && !saving() &&
							!readingRemotes() && !s.busy && s.tagTargetIdentityCurrent(state)
					}).OnClick(s.submitTagTargetEdit)
				})
			})
		})
	}, close)
}
