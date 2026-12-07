package desktop

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/domain"
)

func (s *app) renderTaskCreationWorkspacePreview(p palette, state *taskCreationState) {
	selections := s.taskCreationWorkspaceSelections(state)
	if len(selections) == 0 {
		return
	}
	total := 0
	for _, selection := range selections {
		total += len(selection.Modules)
	}
	ui.Column().Key("task-create-workspace-preview").Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Padding(8, 10), style.Gap(5), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9)).Label("待创建工作区").Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			label("待创建工作区", 12, p.text).Style(style.FontWeight(600), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			label(fmt.Sprintf("%d 个工作区", total), 10, p.muted).Style(style.NoShrink(true), style.SingleLine(true))
		})
		for _, selection := range selections {
			service, _ := state.config.Service(selection.ServiceID)
			name := taskServiceDisplayName(s, service)
			remote := s.taskCreationPreviewSoleRemote(state, service)
			ui.Column().Key("task-create-workspace-preview-"+selection.ServiceID).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(5, 7), style.Gap(2), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7)).Children(func() {
				label(name, 11, p.text).Style(style.FontWeight(600), style.Width(style.Fill), style.SingleLine(true)).Tooltip(name)
				for _, module := range selection.Modules {
					strategy, branch := "Worktree", displayGitBranch(module.TargetBranch, remote)
					if module.Strategy == domain.WorkspaceIndependentClone {
						strategy, branch = "独立克隆", displayGitRemoteRef(module.BaseRef, remote)
					}
					moduleLabel := firstNonEmpty(module.Name, module.ID) + " · " + strategy
					branch = firstNonEmpty(branch, "待填写分支")
					locate := ui.ButtonBase().Key(module.ID).Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(24), style.Padding(2, 4), style.Gap(8), style.Align(style.Center), style.Radius(5)).FocusRing(true).
						Label("定位模块：" + name + " · " + firstNonEmpty(module.Name, module.ID)).
						Disabled(state.pendingPreflight)
					locate.Style(style.Hover(style.Background(p.soft)))
					locate.Children(func() {
						label(moduleLabel, 11, p.text).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(moduleLabel)
						label(branch, 10, p.muted).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(branch)
						icon("chevron-right", 12, p.muted)
					})
					locate.OnClick(func() {
						s.focusTaskCreationWorkspaceModule(state, selection.ServiceID, module.ID)
						s.taskCreationViewChanged()
					})
				}
			})
		}
	})
}

func (s *app) taskCreationPreviewSoleRemote(state *taskCreationState, service domain.GroupServiceConfig) string {
	drafts := state.moduleData[service.ID]
	order := state.moduleOrder[service.ID]
	remote := s.taskModuleSoleRemote(service.RepositoryID, order, drafts)
	if state.activeServiceID == service.ID || state.pendingPreflight || remote != "" || s.backend == nil || s.win == nil {
		return remote
	}
	for _, moduleID := range order {
		draft := drafts[moduleID]
		if draft == nil || draft.Strategy != domain.WorkspaceIndependentClone {
			continue
		}
		picker := &draft.repositoryPicker
		prepareTaskRepositoryPickerIdentity(picker, service.RepositoryID, s.repositoryRootPath(service.RepositoryID))
		if !picker.remotesLoaded && !picker.remotesLoading && picker.remotesError == "" {
			s.requestTaskRepositoryChoices(taskRepositoryChoicesCreateOwner, state.token, "", service.ID, moduleID, service.RepositoryID, "", false)
		}
		break
	}
	return remote
}
