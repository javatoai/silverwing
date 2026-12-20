package desktop

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
	"silverwing-go/internal/materialbrowser"
	"silverwing-go/internal/storage"
)

// This minimal native host owns only the shared editor, dialogs and IO gate.
// It never builds a task catalog or starts the main window's feature jobs.
func (s *app) newProjectMaterialsBrowser(view *projectInstructionsView) *app {
	pane := &app{
		backend: view.port, backendGate: make(chan struct{}, 1),
		win: s.win, mermaidInitializer: s.mermaidInitializer,
		desktopPreferences: s.desktopPreferences, tab: 1, materialsOnly: true,
		inputs: make(map[string]*string),
	}
	pane.snapshot.Home, pane.snapshot.ProfileID = view.scope.Home, s.snapshot.ProfileID
	pane.settingsUnit.state.configJSON = s.settingsUnit.state.configJSON
	pane.operationNotifications.prefix = "project-instructions-"
	root := filepath.Join(view.scope.Root, view.scope.Subdirectory)
	pane.initMaterialsBrowser(materialbrowser.Fixed{Source: materialbrowser.Source{
		ID: application.ProjectInstructionsDocumentTaskID(view.scope), OwnerPath: root,
		Root: root, Status: "READY",
		Permissions: documents.MaterialsDescriptor{
			Kind: documents.MaterialsLocal, ReadRoot: root, OwnedRoot: root, CanWrite: true,
		},
	}}, materialsStore{dispatch: pane.dispatchMaterialsWrite}, nil)
	pane.materialsSync = &materialsSyncControls{
		syncNow: func() { s.syncProjectInstructions(view, true) },
		syncing: func() bool { return view.syncing },
	}
	// Managed paths keep their cache when the profile moves. Explicit clones
	// with the same folder name keep independent tabs and scroll positions.
	if s.win != nil && (s.desktopPreferences == nil || s.desktopPreferences.enabled) {
		identity := filepath.Base(view.scope.Root)
		if view.scope.BindingID != "" {
			identity = normalizeIdentityPath(view.scope.Root) + "\x00" + view.scope.URL
		}
		id := sha256.Sum256([]byte(identity + "\x00" + view.scope.Branch))
		cache := storage.NewPaths(view.scope.Home).Cache
		pane.initializeReadingSessionAt(view.scope.Home, filepath.Join(cache, fmt.Sprintf("project-instructions-reading-%x.json", id[:16])), false)
	}
	if pane.readingSession == nil {
		pane.readingSession = &desktopReadingSession{home: view.scope.Home, loaded: true, cache: EmptyReadingSnapshot(),
			restoredMaterials: make(map[string]bool), scrollStates: make(map[string]readingScrollBinding)}
	}
	return pane
}

func (s *app) visibleProjectMaterials() *app {
	if (s.page != "tasks" && s.page != "archive" && s.page != "materials") ||
		s.tab != taskProjectInstructionsTab || s.workspaceReviewPageVisible() ||
		!s.projectInstructionsCurrent(s.projectInstructions) {
		return nil
	}
	return s.projectInstructions.browser
}

func (s *app) observeProjectMaterials() {
	view := s.projectInstructions
	if view == nil || view.browser == nil {
		return
	}
	pane := view.browser
	if s.visibleProjectMaterials() == nil {
		if pane.materialsBrowserVisible() {
			pane.observeReadingSession()
			pane.page = ""
			pane.materialsUnit.closeMaterialsLiveRefresh()
			pane.materialsUnit.cancelMaterialsSearch()
			pane.closeMarkdownLinkFile()
			pane.dismissMarkdownBitmapViewer()
			pane.cancelConfirmationDialog()
			pane.dialogOpen = false
		}
		return
	}
	pane.page, pane.dark = "materials", s.dark
	pane.observeMaterialTextInput()
	pane.observeSystemOpenJobs()
	if pane.materialsUnit.state.documentsLoaded {
		pane.observeMaterialsLiveRefresh()
	}
	if pane.shell != nil {
		pane.shell.changes.Update(func(revision uint64) uint64 { return revision + 1 })
	}
}

func (s *app) renderProjectMaterialsLayers(p palette) {
	pane := s.visibleProjectMaterials()
	if pane == nil {
		return
	}
	shell := pane.desktopState()
	materials := &pane.materialsUnit.state
	type actionOwner struct {
		open             bool
		kind, mode, path string
	}
	desktopLayer(shell, func() actionOwner {
		return actionOwner{pane.dialogOpen, pane.form.kind, pane.form.mode, pane.form.path}
	}, func() { pane.actionDialog(p) })
	pane.renderMaterialsFileManagementDialogs(p)
	desktopLayer(shell, func() *markdownRichLinkDialogState {
		if state := pane.activeMarkdownEditorForDialog(); state != nil {
			return state.richLink
		}
		return nil
	}, func() { pane.renderMarkdownRichLinkDialog(p) })
	desktopLayer(shell, func() *markdownLinkFilePreview { return materials.markdownLinkFile }, func() { pane.renderMarkdownLinkFile(p) })
	desktopLayer(shell, func() *markdownBitmapViewerState { return materials.markdownBitmapViewer }, func() { pane.renderMarkdownBitmapViewer(p) })
	pane.renderConfirmationDialog(p)
	ui.Watch(shell.changes.Get, func(_, _ uint64) { pane.renderOperationNotifications() })
}

func (v *projectInstructionsView) stop() {
	v.cancel()
	v.stopSyncTimer()
	if pane := v.browser; pane != nil {
		pane.page = ""
		pane.closeMarkdownLinkFile()
		pane.dismissMarkdownBitmapViewer()
		pane.materialsUnit.cancelMaterialsSearch()
		pane.materialsUnit.stopFeature()
		pane.stopSystemOpenJobs()
		pane.cancelConfirmationDialog()
		pane.foregroundGroup().Close()
		if pane.cancelOperation != nil {
			pane.cancelOperation()
		}
		pane.closeMarkdownEditor()
	}
}

func (v *projectInstructionsView) drain() error {
	if v == nil || v.browser == nil {
		return nil
	}
	pane := v.browser
	return runFeatureClosers(
		pane.drainForegroundOperations,
		pane.materialsUnit.drainFeature,
		pane.closeReadingSession,
		func() error { return pane.materialsUnit.finishFeature(pane) },
		func() error {
			return runFeatureCleanup(featureCleanupStep{"打开项目资料", 10 * time.Second, pane.closeSystemOpenJobs})
		},
	)
}
