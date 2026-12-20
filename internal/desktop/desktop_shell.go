package desktop

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

type desktopRoute struct {
	page, settingsPage, taskID, taskPath, taskCreatedAt string
	tab                                                 int
}

type desktopPageKey struct {
	page            string
	awaitingGenbu   bool
	workspaceReview *workspaceHistoryState
}

type desktopReadiness struct {
	home    string
	loading bool
}

type desktopNavigationState struct {
	collapsed    bool
	codex        bool
	tasks        string
	requirements string
	services     string
	hasTasks     bool
	hasServices  bool
}

// Only the window thread accesses the shell. Controllers continue to own their
// jobs and draft state. The shell projects their state at event boundaries.
type desktopShell struct {
	route              *ui.Signal[desktopRoute]
	page               *ui.Signal[desktopPageKey]
	navigation         *ui.Signal[desktopNavigationState]
	navItems           *ui.Signal[[]sidebarNavigationItem]
	appearance         *ui.Signal[string]
	readiness          *ui.Signal[desktopReadiness]
	listWidth          *ui.Signal[float32]
	shownListWidth     *ui.Signal[float32]
	changes            *ui.Signal[uint64]
	productionProgress *ui.Signal[uint64]
	refreshing         bool
}

func (s *app) desktopState() *desktopShell {
	if s.shell == nil {
		s.shell = &desktopShell{
			route:              ui.NewSignal(s.currentDesktopRoute()),
			page:               ui.NewSignal(s.currentDesktopPage()),
			navigation:         ui.NewSignal(s.currentDesktopNavigation()),
			navItems:           ui.NewSignalFunc(s.sidebarNavigationItems(), slices.Equal),
			appearance:         ui.NewSignal(s.snapshot.Theme),
			readiness:          ui.NewSignal(desktopReadiness{s.snapshot.Home, s.loading}),
			listWidth:          ui.NewSignal(s.listWidth),
			shownListWidth:     ui.NewSignal(s.listWidth),
			changes:            ui.NewSignal(uint64(0)),
			productionProgress: ui.NewSignal(uint64(0)),
		}
	}
	return s.shell
}

func (s *app) currentDesktopRoute() desktopRoute {
	task := s.taskUnit.currentTask()
	return desktopRoute{
		page:          s.page,
		settingsPage:  s.settingsUnit.state.settingsPage,
		taskID:        task.id,
		taskPath:      task.path,
		taskCreatedAt: task.createdAt,
		tab:           s.tab,
	}
}

func (s *app) currentDesktopPage() desktopPageKey {
	var review *workspaceHistoryState
	if s.workspaceReviewPageVisible() {
		review = s.workspaceUnit.state.workspaceHistory
	}
	return desktopPageKey{page: s.page, awaitingGenbu: s.initialGenbuRouteWaiting(), workspaceReview: review}
}

func (s *app) currentDesktopNavigation() desktopNavigationState {
	tasks, hasTasks := s.sidebarBadge("tasks", true)
	services, hasServices := s.sidebarBadge("services", true)
	requirements, _ := s.sidebarBadge("requirements", true)
	return desktopNavigationState{
		collapsed:    s.navigationCollapsed,
		codex:        s.configNestedBool("sidebarVisibility", "codexDesktop", true),
		tasks:        tasks,
		requirements: requirements,
		services:     services,
		hasTasks:     hasTasks,
		hasServices:  hasServices,
	}
}

// postDesktop publishes a completed UI-thread transaction. Async jobs keep
// checking their existing ownership and generation before applying results.
func (s *app) postDesktop(window interface{ Update(func()) }, apply func()) {
	window.Update(func() {
		defer s.refreshDesktop()
		apply()
	})
}

// refreshDesktop is the publication boundary for mutations from handlers and
// jobs. It never invokes a view. Stable identities retain their mounted state.
func (s *app) refreshDesktop() {
	shell := s.shell
	if shell == nil || shell.refreshing {
		return
	}
	shell.refreshing = true
	defer func() { shell.refreshing = false }()

	if s.materialsOnly {
		// This browser shares only the parent window and preferences. It owns
		// editor and file operations, without the parent controller jobs.
		s.observeMaterialTextInput()
		s.observeSystemOpenJobs()
		s.observeMaterialsLiveRefresh()
		s.observeReadingSession()
		s.syncConfirmationDialogOwner()
		shell.changes.Update(func(v uint64) uint64 { return v + 1 })
		return
	}

	s.resolveInitialGenbuRoute()
	s.reconcileTaskContentTabs()
	s.reconcileSidebarNavigation()
	s.reconcileArchiveBatchSelection()
	s.observeProjectInstructions()
	s.observeProjectMaterials()
	if !s.taskTerminalPageActive() {
		s.taskTerminalUnit.current = nil
	}
	if !s.taskServicesPageActive() {
		s.leaveTaskServices()
	}
	s.syncTaskFilesView()
	s.observeCatalogRuntime()
	s.syncLinkedTaskServices()
	s.observeMaterialTextInput()
	s.observeMaterialsGitSync()
	s.observeMaterialsGitBranches()
	s.observePageLocalRead()
	s.observeMeegleProjectPicker()
	s.observeSystemOpenJobs()
	s.observeTaskCreationPreflight()
	s.observeTaskDeleteRiskJobs()
	s.observeArchiveBatchDelete()
	s.observeRequirementIdentityJobs()
	s.observeTaskRequirementStatuses()
	s.observeRequirementNamingPreparation()
	s.observeTagJobs()
	if !s.localSkillsViewActive() || s.pageLocalReadReady() {
		s.observeSkillsBrowserNavigation()
	}
	s.observeMaterialsLiveRefresh()
	s.observeTaskRootMigrationNavigation()
	s.observeSettingsExtensionRequests()
	s.observeSettingsConfigRecovery()
	s.observeTagGenbuAutoProbe()
	s.observeRequirementContentJobs()
	s.observeRequirementRefreshJobs()
	s.refreshWorktreeRequests(false)
	s.observeWorkspaceHistoryJobs()
	s.syncDeveloperToolJobVisibility()
	s.observeWorkspaceCommandJobIdentity()
	s.observeRequirementListIdentity()
	s.observeRequirementDocumentPreparation()
	s.observeRequirementCommentComposers()
	s.observeRequirementListProgress()
	if (s.page == "tasks" || s.page == "archive" || s.page == "materials") && !s.workspaceReviewPageVisible() {
		needsGit := s.taskTabNeedsWorkspaceGit()
		if needsGit || strings.TrimSpace(s.taskIndexBrowsingFor(s.page == "archive").search) != "" {
			s.ensureTaskRequirementMetadata()
		}
		if needsGit {
			s.requestWorkspaceGitStatus(false)
		}
	}
	s.observeProductionBuildNavigation()
	s.observeDesktopPreferences()
	s.observeReadingSession()
	s.syncConfirmationDialogOwner()

	shell.route.Set(s.currentDesktopRoute())
	shell.page.Set(s.currentDesktopPage())
	shell.navigation.Set(s.currentDesktopNavigation())
	shell.navItems.Set(s.sidebarNavigationItems())
	shell.appearance.Set(s.snapshot.Theme)
	shell.readiness.Set(desktopReadiness{s.snapshot.Home, s.loading})
	shell.listWidth.Set(s.listWidth)
	s.publishSettingsView()
	s.publishCodexDesktopSidebar()
	s.publishTaskCreationView()
	s.publishDeveloperToolsView()
	s.publishTaskIndex()
	s.syncRequirementViews()
	shell.changes.Update(func(v uint64) uint64 { return v + 1 })
}

// Observes ownership changes while retaining the layer across ordinary state
// publications. Changes inside a layer belong to the layer's own bindings.
func desktopLayer[K comparable](shell *desktopShell, owner func() K, render func()) {
	ui.DynamicOn(func() K {
		_ = shell.changes.Get()
		return owner()
	}, func(K) {
		render()
	})
}
