package desktop

import (
	"strings"

	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) renderTaskRepositoryBranchPicker(
	p palette,
	owner, token, taskID, serviceID, moduleID, repositoryID string,
	draft *taskCreationModuleDraft,
	readOnly bool,
) {
	if draft == nil {
		return
	}
	ctx := ui.Current()
	picker := &draft.repositoryPicker
	picker.ensureMaps()
	prepareTaskRepositoryPickerIdentity(picker, repositoryID, s.repositoryRootPath(repositoryID))
	revision := ui.NewSignal(uint64(0))
	picker.viewRevision = revision
	ui.OnCleanup(func() {
		if picker.viewRevision != revision {
			return
		}
		picker.viewRevision = nil
		cancelTaskRepositoryPickerRequests(picker)
	})
	var creationView *taskCreationView
	if owner == taskRepositoryChoicesCreateOwner {
		if current := s.taskUnit.state.taskCreation; current != nil {
			creationView = current.view
		}
	}
	observe := func() {
		_ = revision.Get()
		if creationView != nil {
			_ = creationView.revision.Get()
		}
	}
	remote := func() string {
		observe()
		return firstNonEmpty(picker.implicitRemote(), strings.TrimSpace(draft.BaseRemote), taskBranchRemote(draft.BaseRef))
	}
	changed := func() {
		picker.publishView()
		if owner == taskRepositoryChoicesCreateOwner {
			s.syncTaskCreationModuleDraft(serviceID, draft)
			s.taskCreationViewChanged()
		} else {
			s.refreshDesktop()
		}
	}
	request := func(remote string, force bool) {
		if readOnly {
			return
		}
		s.requestTaskRepositoryChoices(owner, token, taskID, serviceID, moduleID, repositoryID, remote, force)
		picker.publishView()
	}
	ctx.Post(func() {
		if picker.viewRevision == revision && !picker.remotesLoaded && !picker.remotesLoading && picker.remotesError == "" {
			request("", false)
		}
	})
	ui.Watch(func() string { observe(); return picker.implicitRemote() }, func(only, _ string) {
		if only != "" && !readOnly {
			oldRemote := firstNonEmpty(strings.TrimSpace(draft.BaseRemote), taskBranchRemote(draft.BaseRef))
			next := qualifyGitBranchInput(displayGitBranch(draft.BaseRef, oldRemote), only)
			if draft.BaseRemote != only || draft.BaseRef != next {
				draft.BaseRef, draft.BaseRemote = next, only
				changed()
			}
		}
	})
	key := owner + "-" + token + "-" + serviceID + "-" + moduleID
	ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
		ui.Show(func() bool {
			observe()
			return taskRepositoryRemotePickerVisible(picker)
		}, func() {
			s.renderTaskRepositoryRemotes(p, key, picker, remote, observe, readOnly, request, func(name string) {
				draft.BaseRef = taskRemoteBranchRef(name, draft.BaseRef)
				draft.BaseRemote = name
				if taskRepositoryBranchChoicesExpired(picker, name) && !picker.branchesLoading[name] {
					request(name, false)
				}
				changed()
			})
		})
		s.renderTaskRepositoryBranches(p, key, repositoryID, draft, remote, observe, readOnly, request, changed)
	})
}

func (s *app) renderTaskRepositoryRemotes(
	p palette, key string, picker *taskRepositoryPickerState, remote func() string,
	observe func(), readOnly bool, request func(string, bool), selectRemote func(string),
) {
	query := ui.NewSignal(ui.Untrack(remote))
	ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
		label("基础远程", 10, p.muted)
		var combo *ui.ComboboxParts
		ui.Row().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
			combo = ui.ComboboxBase(query).HighlightFirstOnType()
			combo.Input.Placeholder("选择或输入远程").ReadOnly(readOnly)
			combo.Input.Key("task-repository-remotes-"+key).Style(taskComboboxInputStyle(p, 34), style.Radius(7)).Label("基础远程选择器")
			drawTaskComboboxChevron(combo.Input.Element, p)
			taskRepositoryChoicesRefreshButton("task-repository-remotes-refresh-button-"+key, "刷新远程", p, readOnly).
				OnClick(func() { request("", true) })
		})
		ui.Watch(remote, func(name, _ string) {
			if !picker.remoteOpen {
				query.Set(name)
			}
		})
		ui.Watch(combo.Open, func(open, previous bool) {
			picker.remoteOpen = open
			if previous && !open {
				cancelTaskRepositoryRemoteRead(picker)
				query.Set(remote())
				picker.publishView()
			}
			if open && !picker.remotesLoaded && !picker.remotesLoading {
				request("", false)
			}
		})
		combo.Popup(func(panel ui.Element) {
			panel.Style(taskComboboxPopupStyle(p, 220))
			ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(212), style.Gap(2)).Children(func() {
				ui.For(func() []string {
					observe()
					return filterTaskRepositoryChoices(picker.remotes, combo.Filter())
				}, func(name string) string { return name }, func(name string) {
					combo.Item(name).Style(taskComboboxOptionStyle(p)).Disabled(readOnly).OnClick(func() {
						cancelTaskRepositoryRemoteRead(picker)
						query.Set(name)
						selectRemote(name)
					}).Children(func() { label(name, 11, p.text).Style(style.SingleLine(true)) })
				})
			})
		})
		s.renderTaskRepositoryChoiceStatus(p, "task-repository-remotes-refresh-"+key, observe, func() bool { return picker.remotesLoading },
			func() string { return picker.remotesError }, func() string { return "正在读取远程…" }, "远程读取失败：", readOnly, func() { request("", true) })
	})
}

func (s *app) renderTaskRepositoryBranches(
	p palette, key, repositoryID string, draft *taskCreationModuleDraft, remote func() string,
	observe func(), readOnly bool, request func(string, bool), changed func(),
) {
	picker := &draft.repositoryPicker
	display := func() string {
		observe()
		return displayGitBranch(draft.BaseRef, picker.implicitRemote())
	}
	query := ui.NewSignal(ui.Untrack(display))
	refresh := func() {
		name := remote()
		if picker.implicitRemote() != "" {
			name = ""
		}
		request(name, true)
	}
	branchLabel := func() string {
		observe()
		if draft.Strategy == domain.WorkspaceIndependentClone {
			return "克隆分支"
		}
		return "基础分支引用"
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
		taskCreationText(branchLabel, 10, p.muted)
		var combo *ui.ComboboxParts
		ui.Row().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
			combo = ui.ComboboxBase(query).HighlightFirstOnType()
			input := combo.Input
			input.Placeholder(func() string {
				observe()
				if picker.implicitRemote() != "" {
					return "main"
				}
				return "origin/main"
			}).ReadOnly(func() bool { observe(); return readOnly || picker.remotesLoading && !picker.remotesLoaded })
			input.Key("task-repository-ref-"+key).Style(taskComboboxInputStyle(p, 34), style.Radius(7)).
				Label(func() string { return branchLabel() + "选择器" })
			input.OnChange(func() {
				implicit := picker.implicitRemote()
				draft.BaseRef = qualifyGitBranchInput(query.Peek(), implicit)
				draft.BaseRemote = firstNonEmpty(implicit, taskBranchRemote(draft.BaseRef))
				changed()
			})
			ctx := ui.Current()
			ui.Watch(func() bool { observe(); return picker.branchFocusPending }, func(focus, _ bool) {
				if focus {
					ctx.Post(func() {
						if picker.branchFocusPending && input.Valid() {
							input.Focus()
							input.ScrollIntoView(ui.ScrollIntoViewOptions{})
							picker.branchFocusPending = false
						}
					})
				}
			})
			drawTaskComboboxChevron(input.Element, p)
			taskRepositoryChoicesRefreshButton("task-repository-branches-refresh-button-"+key, "刷新分支", p, readOnly).OnClick(refresh)
		})
		ui.Watch(display, func(value, _ string) { query.Set(value) })
		openRemote := ""
		ui.Watch(func() string {
			if !combo.Open() {
				return ""
			}
			return remote()
		}, func(name, _ string) {
			if openRemote != "" && openRemote != name {
				cancelTaskRepositoryBranchRead(picker, openRemote)
			}
			picker.branchOpen = combo.Open()
			openRemote = name
			if name != "" && taskRepositoryBranchChoicesExpired(picker, name) && !picker.branchesLoading[name] && picker.branchesError[name] == "" {
				request(name, false)
			}
			picker.publishView()
		})
		combo.Popup(func(panel ui.Element) {
			panel.Style(taskComboboxPopupStyle(p, 260))
			ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(252), style.Gap(2)).Children(func() {
				ui.For(func() []string {
					name := remote()
					branches := mergeRecentTaskBranches(s.recentTaskBranches(repositoryID, name), picker.branches[name])
					implicit := picker.implicitRemote()
					for i := range branches {
						branches[i] = displayGitBranch(branches[i], implicit)
					}
					return filterTaskRepositoryChoices(branches, combo.Filter())
				}, func(name string) string { return name }, func(name string) {
					combo.Item(name).Style(taskComboboxOptionStyle(p)).Disabled(readOnly).OnClick(func() {
						currentRemote := remote()
						branch := qualifyGitBranchInput(name, picker.implicitRemote())
						s.recordRecentTaskBranch(repositoryID, currentRemote, branch)
						draft.BaseRef = branch
						draft.BaseRemote = firstNonEmpty(picker.implicitRemote(), taskBranchRemote(branch))
						picker.branchFocusPending = false
						cancelTaskRepositoryBranchRead(picker, currentRemote)
						changed()
					}).Children(func() { label(name, 11, p.text).Style(style.SingleLine(true)) })
				})
			})
		})
		s.renderTaskRepositoryChoiceStatus(p, "task-repository-branches-refresh-"+key, observe,
			func() bool { return picker.branchesLoading[remote()] }, func() string { return picker.branchesError[remote()] },
			func() string {
				if len(picker.branches[remote()]) > 0 {
					return "正在刷新，候选仍可使用。"
				}
				return "正在读取远程分支…"
			}, "分支读取失败：", readOnly, func() { request(remote(), true) })
	})
}

func filterTaskRepositoryChoices(values []string, filter string) []string {
	needle := strings.ToLower(strings.TrimSpace(filter))
	if needle == "" {
		return values
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), needle) {
			result = append(result, value)
		}
	}
	return result
}

func (s *app) renderTaskRepositoryChoiceStatus(p palette, key string, observe func(), loading func() bool,
	failure func() string, loadingMessage func() string, prefix string, readOnly bool, retry func(),
) {
	ui.Show(func() bool { observe(); return loading() || failure() != "" }, func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Align(style.Center)).Children(func() {
			message := func() string {
				observe()
				if loading() {
					return loadingMessage()
				}
				return prefix + failure()
			}
			ui.Text(message).Style(style.FontSize(10), style.Grow(1), style.Wrap(true), style.TextColor(func() style.Color {
				observe()
				if failure() != "" {
					return p.amber
				}
				return p.muted
			}))
			ui.Show(func() bool { observe(); return failure() != "" && !readOnly }, func() {
				action(key, "refresh", "重试", p, false).OnClick(retry)
			})
		})
	})
}

func taskRepositoryChoicesRefreshButton(key, title string, p palette, disabled bool) ui.Element {
	return ui.ButtonBase().Key(key).Style(style.Width(34), style.Height(34), style.Padding(0), style.Radius(7),
		style.BorderWidth(1), style.BorderColor(p.line), style.Background(p.surface), style.Hover(style.Background(p.soft)),
	).Label(title).Tooltip(title).Disabled(disabled).Children(func() { icon("refresh", 14, p.blue) })
}
