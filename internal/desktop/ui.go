package desktop

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) view() {
	c := ui.Current()
	c.SetMenuPresentation(ui.PopoverMenus)
	shell := s.desktopState()
	s.bindDesktopTheme(c, shell, func() *mygo.Window { return s.win })
	c.Post(s.refreshDesktop)

	ui.DynamicOn(shell.usesClassicWhite, func(classicWhite bool) {
		s.renderDesktopContent(desktopPaletteFor(classicWhite), shell)
	})
	ui.Watch(shell.productionProgress.Get, func(_, _ uint64) {
		s.renderProductionProgressNotifications()
	})
	ui.Watch(shell.changes.Get, func(_, _ uint64) {
		s.renderOperationNotifications()
		s.renderSettingsAutosaveNotification()
	})
}

func (s *app) renderDesktopContent(p palette, shell *desktopShell) {
	ui.Show(func() bool { return shell.page.Get().page == "welcome" }, func() {
		s.renderFirstRunPage(p, shell)
	}, func() {
		s.renderWorkspaceShell(p, shell)
	})
	s.renderDesktopLayers(p, shell)
}

func (s *app) renderWorkspaceShell(p palette, shell *desktopShell) {
	c := ui.Current()
	size := c.Size()
	compact := ui.NewMemo(func() bool {
		return size.Get().Width < 1180 || shell.navigation.Get().collapsed
	})
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch), style.Background(p.bg)).Children(func() {
		s.renderSidebar(p, compact.Get)
		content := ui.Column().Style(style.Grow(1), style.MinWidth(0))
		// The content area already has a width when switching pages. A newly
		// mounted panel's Size is zero until its first frame has been painted.
		contentSize := content.Size()
		content.Children(func() {
			s.renderFirstRunReturn(p, shell)
			ui.DynamicOn(shell.page.Get, func(k desktopPageKey) {
				if k.awaitingGenbu {
					label("正在读取 Genbu 连接设置…", 14, p.muted).Style(style.Padding(24))
					return
				}
				switch k.page {
				case "production":
					s.renderProductionPage(p)
				case "tasks", "archive", "materials":
					s.taskWorkspace(p)
				case "progress":
					s.renderProgressOverview(p, contentSize)
				case "requirements":
					s.replicaRequirements(p)
				case "repositories", "services":
					s.replicaRepositories(p)
				case "tools":
					s.renderDeveloperTools()
				case "settings":
					s.replicaSettings(p)
				}
			})
		})
	})
}

func (s *app) renderDesktopLayers(p palette, shell *desktopShell) {
	t := &s.taskUnit.state
	w := &s.workspaceUnit.state
	r := &s.releaseUnit.state
	m := &s.materialsUnit.state
	services := &s.taskServicesUnit

	type actionOwner struct {
		open       bool
		kind, mode string
		form       *actionFormMarkdownState
		task       *taskCreationState
		append     *taskAppendUIState
		service    *serviceEditorState
	}
	desktopLayer(shell, func() actionOwner {
		var f *actionFormMarkdownState
		if s.dialogOpen {
			f = s.form.markdown
		}
		return actionOwner{s.dialogOpen, s.form.kind, s.form.mode, f, t.taskCreation, w.workspaceAppend, w.serviceEditor}
	}, func() { s.actionDialog(p) })
	desktopLayer(shell, func() *taskDeleteDialogState { return t.taskDeleteDialog }, func() { s.renderTaskDeleteDialog(p) })
	desktopLayer(shell, func() *archiveBatchDeleteState { return t.archiveBatchDelete }, func() { s.renderArchiveBatchDelete(p) })
	type materialsDialogs struct {
		state                   *materialsFileManagementState
		conflict, trash, result bool
	}
	desktopLayer(shell, func() materialsDialogs {
		if m.materialsFileManagement == nil {
			return materialsDialogs{}
		}
		state := m.materialsFileManagement
		return materialsDialogs{state, state.conflict != nil, state.trashPreviewOpen, state.resultOpen}
	}, func() { s.renderMaterialsFileManagementDialogs(p) })
	desktopLayer(shell, func() bool { return w.repositoryBatchOpen }, func() { s.repositoryBatchDialog(p) })
	desktopLayer(shell, func() bool { return w.repositoryBatchResultOpen }, func() { s.repositoryBatchResultDialog(p) })
	desktopLayer(shell, func() *workspaceRemovalState { return w.workspaceRemoval }, func() { s.renderWorkspaceRemovalDialog(p) })
	desktopLayer(shell, func() *workspaceRepairState { return w.workspaceRepair }, func() { s.renderWorkspaceRepairDialog(p) })
	desktopLayer(shell, s.currentWorkspaceGitFlow, func() { s.renderWorkspaceGitDialogs(p) })
	desktopLayer(shell, func() *workspaceMergeBatchUIState { return w.workspaceMergeBatch }, func() { s.renderWorkspaceMergeBatchDialog(p) })
	desktopLayer(shell, func() *workspaceHistoryState { return w.workspaceHistory }, func() { s.renderWorkspaceHistoryDialog(p) })
	desktopLayer(shell, func() *tagBuildViewState { return r.tagBuild }, func() { s.renderTagBuildDialog(p) })
	desktopLayer(shell, func() *dragonQAViewState { return t.dragonQA }, func() { s.renderDragonQADialog(p) })
	desktopLayer(shell, func() *tagTargetViewState { return r.tagTarget }, func() { s.renderTagTargetDialog(p) })
	s.renderProductionDiffDialog(p)
	s.renderProductionWorktreesDialog(p)
	s.renderProductionHistoryDialog(p)
	desktopLayer(shell, func() *taskBranchInfoState { return t.taskBranchInfo }, func() { s.renderTaskBranchInfoDialog(p) })
	desktopLayer(shell, func() *taskServiceDialog {
		for _, v := range []*taskServicesView{services.linked, services.catalog, services.current} {
			if v != nil && v.dialog != nil {
				return v.dialog
			}
		}
		return nil
	}, func() { s.renderTaskServiceDialog(p) })
	type genbuDialogs struct {
		buildLog  *genbuBuildLogDialogState
		approvals *genbuApprovalsDialogState
	}
	desktopLayer(shell, func() genbuDialogs { return genbuDialogs{s.genbuBuildLog, s.genbuApprovals} }, func() { s.renderGenbuReadDialogs(p) })
	desktopLayer(shell, func() *uatPodActionDialog { return services.uatDialog }, func() { s.renderUATPodActionDialog(p) })
	desktopLayer(shell, func() *uatBatchReleaseDialog { return services.uatBatchDialog }, func() { s.renderUATBatchDialog(p) })
	desktopLayer(shell, func() *workspaceCommandUIState {
		if workspaceCommandDialogVisible(s.page, s.tab) {
			return w.workspaceCommand
		}
		return nil
	}, func() {
		if workspaceCommandDialogVisible(s.page, s.tab) {
			s.renderWorkspaceCommandDialog(p)
		}
	})
	type codexLayer struct {
		state            *codexAIState
		identityRevision uint64
	}
	desktopLayer(shell, func() codexLayer {
		state := s.toolsUnit.state.codexAI
		if state == nil || !state.Open {
			return codexLayer{}
		}
		return codexLayer{state, state.identityRevision}
	}, func() { s.renderCodexAI(p) })
	desktopLayer(shell, func() *markdownRichLinkDialogState {
		if state := s.activeMarkdownEditorForDialog(); state != nil {
			return state.richLink
		}
		return nil
	}, func() { s.renderMarkdownRichLinkDialog(p) })
	desktopLayer(shell, func() *markdownBitmapViewerState { return m.markdownBitmapViewer }, func() { s.renderMarkdownBitmapViewer(p) })
	desktopLayer(shell, func() *markdownLinkFilePreview { return m.markdownLinkFile }, func() { s.renderMarkdownLinkFile(p) })
	s.renderRequirementListProgressDialog(p)
	s.renderRequirementNamingPreparation(p)
	s.renderRequirementBatchDialog(p)
	s.renderRequirementCommentComposer(p)
	desktopLayer(shell, func() *markdownLinkFilePreview { return m.markdownLinkFile }, func() { s.renderCommentDraftMarkdownLinkFile(p) })
	desktopLayer(shell, func() *markdownBitmapViewerState { return m.markdownBitmapViewer }, func() { s.renderCommentDraftBitmapViewer(p) })
	s.renderConfirmationDialog(p)
	desktopLayer(shell, s.visibleProjectMaterials, func() { s.renderProjectMaterialsLayers(p) })
}

func workspaceCommandDialogVisible(page string, tab int) bool {
	return (page == "tasks" || page == "archive") && tab == 0
}
