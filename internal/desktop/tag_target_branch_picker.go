package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type tagTargetBranchPickerState struct {
	Open, Loading                                    bool
	Remote, Query, Error, RequestKey, RepositoryRoot string
	Remotes                                          []string
	Branches                                         []string
	Cancel                                           context.CancelFunc
}

func cancelTagTargetBranchChoices(picker *tagTargetBranchPickerState) {
	if picker.Cancel != nil {
		picker.Cancel()
	}
	picker.Cancel, picker.Loading, picker.RequestKey = nil, false, ""
}

func (picker *tagTargetBranchPickerState) readingRemotes() bool {
	return picker.Loading && picker.Remote == ""
}

func (s *app) tagTargetSoleRemote(state *tagTargetViewState) string {
	picker := &state.Choices
	if !sameTaskRepositoryPath(picker.RepositoryRoot, s.tagTargetRepositoryRoot(state)) {
		return ""
	}
	return soleGitRemote(picker.Remotes)
}

func (s *app) tagTargetRepositoryRoot(state *tagTargetViewState) string {
	if state.Workspace.Record.Strategy == domain.WorkspaceIndependentClone {
		return state.Workspace.Path
	}
	return s.repositoryRootPath(state.Workspace.Record.RepositoryID)
}

func (s *app) requestTagTargetBranchChoices(state *tagTargetViewState, remote string, force bool) {
	window := s.win
	if window == nil || window.IsDestroyed() || s.releaseUnit.state.tagTarget != state || state.Saving ||
		!state.Open || !s.tagTargetIdentityCurrent(state) || s.backend == nil {
		return
	}
	picker := &state.Choices
	cancelTagTargetBranchChoices(picker)
	picker.Remote, picker.Loading, picker.Error = remote, true, ""
	picker.Branches = nil
	root := s.tagTargetRepositoryRoot(state)
	if !sameTaskRepositoryPath(picker.RepositoryRoot, root) {
		picker.Remotes = nil
	}
	picker.RepositoryRoot = root
	picker.RequestKey = newDesktopEditorID("tag-target-choices")
	payload := map[string]any{"repositoryId": state.Workspace.Record.RepositoryID, "force": force, "requestKey": picker.RequestKey}
	if remote != "" {
		payload["remote"] = remote
	}
	action := application.Action{Kind: "repository.choices", TaskID: state.TaskID, ServiceID: state.Workspace.ServiceID, ModuleID: state.Workspace.ModuleID, Payload: payload}
	if state.Workspace.Record.Strategy == domain.WorkspaceIndependentClone {
		action.Path = root
		payload["taskCreatedAt"] = state.TaskCreatedAt
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	picker.Cancel = cancel
	backend := s.backend
	go func() {
		defer cancel()
		result, err := backend.Dispatch(ctx, action)
		if window.IsDestroyed() {
			return
		}
		s.postDesktop(window, func() { s.applyTagTargetBranchChoices(action, result, err) })
	}()
}

func (s *app) applyTagTargetBranchChoices(action application.Action, result application.ActionResult, readErr error) {
	state := s.releaseUnit.state.tagTarget
	if state == nil || !state.Open || state.Saving || !s.tagTargetIdentityCurrent(state) || action.Kind != "repository.choices" ||
		action.TaskID != state.TaskID || action.ServiceID != state.Workspace.ServiceID || action.ModuleID != state.Workspace.ModuleID {
		return
	}
	if state.Workspace.Record.Strategy == domain.WorkspaceIndependentClone &&
		(!sameTaskRepositoryPath(action.Path, state.Workspace.Path) || payloadString(action.Payload, "taskCreatedAt") != state.TaskCreatedAt) {
		return
	}
	picker := &state.Choices
	if picker.RequestKey == "" || payloadString(action.Payload, "requestKey") != picker.RequestKey ||
		payloadString(action.Payload, "repositoryId") != state.Workspace.Record.RepositoryID || payloadString(action.Payload, "remote") != picker.Remote {
		return
	}
	picker.Loading, picker.Cancel = false, nil
	if result.Data != nil {
		raw, err := json.Marshal(result.Data)
		var choices application.RepositoryChoices
		if err == nil {
			err = json.Unmarshal(raw, &choices)
		}
		responseRemote := ""
		if choices.Remote != nil {
			responseRemote = *choices.Remote
		}
		if err != nil || choices.RepositoryID != state.Workspace.Record.RepositoryID || responseRemote != picker.Remote ||
			!sameTaskRepositoryPath(choices.RootPath, picker.RepositoryRoot) || !sameTaskRepositoryPath(picker.RepositoryRoot, s.tagTargetRepositoryRoot(state)) {
			picker.Remotes = nil
			picker.Error = "分支候选与当前仓库或远程不一致，请重新读取。"
			return
		}
		picker.Remotes = append([]string(nil), choices.Remotes...)
		picker.Branches = nil
		for _, branch := range choices.Branches {
			if strings.HasPrefix(branch, picker.Remote+"/") && len(branch) > len(picker.Remote)+1 {
				picker.Branches = append(picker.Branches, branch)
			}
		}
	} else {
		picker.Remotes = nil
	}
	if readErr != nil {
		if !errors.Is(readErr, context.Canceled) {
			picker.Error = readErr.Error()
		}
		return
	}
	if result.Data == nil {
		picker.Error = "分支候选为空，请重试。"
		return
	}
	picker.Error = ""
	if picker.Remote == "" && len(picker.Remotes) > 0 && picker.Open {
		force, _ := action.Payload["force"].(bool)
		s.requestTagTargetBranchChoices(state, tagTargetPreferredRemote(state), force)
	}
}

func tagTargetPreferredRemote(state *tagTargetViewState) string {
	remotes := state.Choices.Remotes
	if len(remotes) == 0 {
		return ""
	}
	if remote, _, qualified := strings.Cut(strings.TrimSpace(state.Draft), "/"); qualified && containsString(remotes, remote) {
		return remote
	}
	if remote := state.Workspace.Record.PushRemote; containsString(remotes, remote) {
		return remote
	}
	return remotes[0]
}

func (s *app) renderTagTargetBranchPicker(p palette, state *tagTargetViewState) {
	picker := &state.Choices
	changes := s.desktopState().changes
	open := func() bool {
		changes.Get()
		return picker.Open
	}
	loading := func() bool {
		changes.Get()
		return picker.Loading
	}
	saving := func() bool {
		changes.Get()
		return state.Saving
	}
	ui.Row().Style(style.Gap(8)).Children(func() {
		reactiveToolButton("tag-target-branches", "选择远端分支", p, false, func() bool {
			return !saving() && !s.busy
		}).OnClick(func() {
			picker.Open = !picker.Open
			if picker.Open {
				if !picker.Loading {
					remote := tagTargetPreferredRemote(state)
					if !sameTaskRepositoryPath(picker.RepositoryRoot, s.tagTargetRepositoryRoot(state)) {
						remote = ""
					}
					s.requestTagTargetBranchChoices(state, remote, false)
				}
			} else if !picker.readingRemotes() {
				cancelTagTargetBranchChoices(picker)
			}
			s.refreshDesktop()
		})
		ui.Show(open, func() {
			reactiveToolButton("tag-target-branches-refresh", "刷新分支", p, false, func() bool {
				return !saving() && !loading()
			}).OnClick(func() {
				s.requestTagTargetBranchChoices(state, "", true)
				s.refreshDesktop()
			})
		})
	})
	ui.Show(open, func() {
		// Keep the input mounted when the background request or match list changes.
		query := ui.NewSignal(picker.Query)
		type branchChoice struct {
			index      int
			ref, title string
		}
		filtered := ui.NewMemoFunc(func() []branchChoice {
			changes.Get()
			value := strings.ToLower(strings.TrimSpace(query.Get()))
			soleRemote := s.tagTargetSoleRemote(state)
			var choices []branchChoice
			for index, branch := range picker.Branches {
				title := displayGitBranch(branch, soleRemote)
				if value == "" || strings.Contains(strings.ToLower(title), value) {
					choices = append(choices, branchChoice{index: index, ref: branch, title: title})
				}
			}
			return choices
		}, slices.Equal)
		ui.Column().Style(style.Width(style.Fill), style.Gap(6), style.Padding(8), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).Children(func() {
			ui.Show(func() bool { changes.Get(); return len(picker.Remotes) > 1 }, func() {
				ui.Row().Style(style.Gap(5), style.Wrap(true)).Children(func() {
					ui.For(func() []string { changes.Get(); return picker.Remotes }, func(remote string) string { return remote }, func(remote string) {
						ui.DynamicOn(func() bool { changes.Get(); return picker.Remote == remote }, func(active bool) {
							reactiveToolButton("tag-target-remote-"+remote, remote, p, active, func() bool { return !saving() }).OnClick(func() {
								state.Draft = taskRemoteBranchRef(remote, state.Draft)
								s.requestTagTargetBranchChoices(state, remote, false)
								s.refreshDesktop()
							})
						})
					})
				})
			})
			ui.TextInput(query).Placeholder("搜索远端分支").OnChange(func() { picker.Query = query.Peek() }).
				Key("tag-target-branch-query").Style(style.Width(style.Fill), style.Height(32)).Label("筛选测试目标分支").Disabled(saving)
			ui.Show(loading, func() { label("正在读取远端分支…", 11, p.muted) })
			ui.Show(func() bool { changes.Get(); return picker.Error != "" }, func() {
				ui.Text(func() string { changes.Get(); return picker.Error }).Style(style.FontSize(12), style.TextColor(p.danger), style.Wrap(true))
			})
			ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(150), style.Gap(3)).Children(func() {
				ui.For(filtered, func(choice branchChoice) string { return choice.ref }, func(choice branchChoice) {
					ui.DynamicOn(func() bool { changes.Get(); return state.Draft == choice.ref }, func(active bool) {
						reactiveToolButton(fmt.Sprintf("tag-target-branch-%d", choice.index), choice.title, p, active, func() bool {
							return !saving() && !loading()
						}).OnClick(func() {
							state.Draft, state.Error, picker.Open = choice.ref, "", false
							cancelTagTargetBranchChoices(picker)
							s.refreshDesktop()
						})
					})
				})
				ui.Show(func() bool {
					return !loading() && picker.Error == "" && len(filtered.Get()) == 0
				}, func() {
					ui.Text(func() string {
						changes.Get()
						if s.tagTargetSoleRemote(state) != "" {
							return "没有匹配的远端分支，可直接输入分支名。"
						}
						return "没有匹配的远端分支，可直接输入完整 remote/branch。"
					}).Style(style.FontSize(11), style.TextColor(p.muted), style.Wrap(true))
				})
			})
		})
	})
}
