package desktop

import (
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/taskmenu"
)

func (s *app) taskMenuState(t task) taskmenu.State {
	_, picker := s.backend.(application.TaskCodexSessionReader)
	return taskmenu.State{
		HasChatPicker: picker, CurrentTask: s.taskUnit.currentTask().id == t.id,
		HasBackend: s.backend != nil, Busy: s.busy, HasPath: t.path != "",
		Codex:    containsString(stringArray(s.configArray("defaultWorkspaceToolIds")), "codex"),
		Archived: t.archived, Pinned: s.taskIsPinned(t), Linked: t.requirementURL != "",
		Refreshing:      s.requirementUnit.state.taskStatusRefresh.manualRefreshRunning(),
		CanSyncComments: s.canRetryTaskRequirementCommentSync(t),
		CanMerge:        s.taskHasMainBranchMergeBatch(t),
		MaterialsReady:  t.materialsReady(), MaterialsFailed: t.materialsFailed(),
		MaterialsConfigured: strings.TrimSpace(s.configString("requirementMaterialsRoot")) != "" && strings.TrimSpace(s.configString("requirementMaterialsSubdirectory")) != "",
	}
}

func (s *app) runTaskMenuCommand(clipboard textClipboard, scope taskMenuScope, command taskmenu.Command) {
	if !s.taskMenuScopeCurrent(scope) {
		return
	}
	t := s.taskUnit.taskByID(scope.taskID)
	if !s.taskMenuState(t).Allows(command) {
		return
	}
	s.markReadingInteraction()
	defer s.refreshDesktop()
	openDirectory := func(path string) {
		s.dispatchScopedSystemOpen(application.Action{
			Kind: "system.open", TaskID: t.id, Path: path, Payload: map[string]any{"desktopSystemOpenDirectory": true},
		}, &scope)
	}
	dispatch := func(kind string) {
		s.dispatchTaskContextAction(application.Action{Kind: kind, TaskID: t.id, Path: t.path}, &scope)
	}
	switch command {
	case taskmenu.OpenCodex:
		dispatch("codex.run")
	case taskmenu.NewCodex:
		s.newTaskCodexChatFromMenu(t, scope)
	case taskmenu.CodexRules:
		s.openCodexAI(t.path, codexAITabGuides)
	case taskmenu.LinkRequirement:
		s.openTaskRequirementForm(t)
	case taskmenu.RefreshStatuses:
		s.startTaskRequirementStatusRefresh()
	case taskmenu.SyncComments:
		s.retryTaskRequirementCommentSync(t)
	case taskmenu.MergeMain:
		s.openWorkspaceMergeBatch(t)
	case taskmenu.OpenDirectory:
		openDirectory(t.path)
	case taskmenu.CopyDirectory:
		s.copyTextToClipboard(clipboard, t.path, "已复制任务目录")
	case taskmenu.RegenerateInstructions:
		s.regenerateTaskInstructions(scope)
	case taskmenu.OpenMaterials:
		openDirectory(t.materialsPath)
	case taskmenu.CopyMaterials:
		s.copyTextToClipboard(clipboard, t.materialsPath, "已复制任务资料路径")
	case taskmenu.PrepareMaterials, taskmenu.RetryMaterials, taskmenu.AssociateMaterials:
		s.dispatchTaskContextAction(application.Action{Kind: "task.materials-retry", TaskID: t.id}, &scope)
	case taskmenu.ConfigureMaterials:
		s.page, s.settingsUnit.state.settingsTab, s.settingsUnit.state.settingsPage, s.settingsUnit.state.settingsLoaded = "settings", "资料与说明", "paths", ""
	case taskmenu.Pin, taskmenu.Unpin:
		s.setTaskPinned(t, command == taskmenu.Pin)
	case taskmenu.Restore:
		dispatch("task.restore")
	case taskmenu.Archive:
		s.openTaskArchiveDialog(t)
	case taskmenu.RestoreWorkspaces:
		dispatch("task.restore-recycled-workspaces")
	case taskmenu.Delete:
		s.openTaskDeleteDialog(t)
	}
}
