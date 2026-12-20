package desktop

import (
	"slices"

	"silverwing-go/internal/materialbrowser"
)

// Only the task adapter needs the workspace selection and task catalog.
// The project adapter supplies a fixed source for the checkout lifetime.
type taskMaterialsSource struct{ tasks *taskController }

func (src taskMaterialsSource) Current() materialbrowser.Source {
	return taskMaterials(src.tasks.currentTask())
}

func (src taskMaterialsSource) Lookup(id string) materialbrowser.Source {
	return taskMaterials(src.tasks.taskByID(id))
}

func taskMaterials(t task) materialbrowser.Source {
	return materialbrowser.Source{
		ID: t.id, OwnerPath: t.path, CreatedAt: t.createdAt, Root: t.materialsPath,
		Status: t.materialsStatus, FailureReason: t.materialsFailureReason,
		RequirementURL: t.requirementURL, Permissions: t.materials,
	}
}

// Each mount owns its own tabs, draft journal, file jobs and editor bindings.
// Sources are read only on the UI thread. Workers use the captured identity.
func (s *app) initMaterialsBrowser(sources materialbrowser.Sources, store materialbrowser.Store, saveInstruction instructionWriter) {
	s.materialsUnit.initBrowser(sources, store, saveInstruction)
	s.bindAutosaveNotifications()
}

func (s *materialsController) initBrowser(sources materialbrowser.Sources, store materialbrowser.Store, saveInstruction instructionWriter) {
	s.sources = sources
	state := &s.state
	state.documentDrafts = make(map[string]string)
	state.documentDirtyMap = make(map[string]bool)
	state.documentSaveRefs = make(map[string]documentSaveRef)
	s.initAutosave(store, saveInstruction)
}

func (s *app) materialsSources() materialbrowser.Sources {
	if src := s.materialsUnit.sources; src != nil {
		return src
	}
	// Keep zero-value desktop fixtures usable without a mounted window.
	return taskMaterialsSource{tasks: &s.taskUnit}
}

func (s *app) currentMaterials() materialbrowser.Source {
	return s.materialsSources().Current()
}

type materialsSyncControls struct {
	syncNow func()
	syncing func() bool
}

// The native bridge supplies only the transient editor operations needed to
// change tabs. The controller never retains this port or dispatches an action.
type materialsNavigationView interface {
	captureMaterialTextInput() error
	captureMarkdownEditorInput(*markdownEditorState) error
	closeMarkdownEditor()
	revealMaterialsPath(string)
}

func (s *materialsController) openDocument(view materialsNavigationView, path, key string, reveal bool) error {
	if err := view.captureMaterialTextInput(); err != nil {
		return err
	}
	state := &s.state
	if err := view.captureMarkdownEditorInput(state.markdown); err != nil {
		return err
	}
	if state.documentDirty && state.documentPath != "" {
		state.documentDrafts[state.documentPath] = state.documentContent
		state.documentDirtyMap[state.documentPath] = true
	}
	s.closeNativeMedia()
	view.closeMarkdownEditor()
	state.documentPath = path
	if reveal {
		view.revealMaterialsPath(path)
	}
	state.documentKind = documentKindForPath(path)
	state.documentReadOnly = markdownReadingOnly && state.documentKind == "markdown"
	state.documentHash, state.documentContent = "", ""
	state.documentDirty, state.documentEditing = state.documentDirtyMap[path], false
	if !slices.Contains(state.documentTabs, path) {
		state.documentTabs = append(state.documentTabs, path)
	}
	s.restoreMaterialsDraftForOpening(path, key)
	state.documentReadPending = true
	return nil
}

// Removing an inactive tab never disturbs the active editor. When the active
// tab closes, read the last remaining tab using the same path as single-click.
func (s *materialsController) closeTab(view materialsNavigationView, path string) (string, error) {
	state := &s.state
	if path == state.documentPath {
		if err := view.captureMarkdownEditorInput(state.markdown); err != nil {
			return "", err
		}
		if err := view.captureMaterialTextInput(); err != nil {
			return "", err
		}
	}
	if i := slices.Index(state.documentTabs, path); i >= 0 {
		state.documentTabs = slices.Delete(state.documentTabs, i, i+1)
	}
	if state.documentPath != path {
		return "", nil
	}
	s.closeNativeMedia()
	view.closeMarkdownEditor()
	if n := len(state.documentTabs); n > 0 {
		return state.documentTabs[n-1], nil
	}
	state.documentPath, state.documentContent, state.documentHash = "", "", ""
	state.documentKind, state.documentReadOnly = "", false
	state.documentDirty, state.documentEditing, state.documentReadPending = false, false, false
	return "", nil
}

func (s *app) selectDocument(path string) {
	s.selectDocumentWithReveal(path, true)
}

func (s *app) selectDocumentWithReveal(path string, reveal bool) {
	s.materialsUnit.state.documentLinkFragment = ""
	path = normalizeActionPath(path)
	if path == "" || path == s.materialsUnit.state.documentPath || s.materialsFileReadBlocked() {
		return
	}
	src := s.currentMaterials()
	key := s.documentAutosaveKeyForIdentity(src.ID, src.OwnerPath, src.Root, path)
	if err := s.materialsUnit.openDocument(s, path, key, reveal); err != nil {
		s.lastError = err.Error()
		return
	}
	s.act("document.read", src.ID, "", "", path, "", nil)
}

func (s *app) closeDocumentTab(path string) {
	next, err := s.materialsUnit.closeTab(s, path)
	if err != nil {
		s.lastError = err.Error()
		return
	}
	if next != "" {
		s.selectDocument(next)
	}
}

func (s *app) loadDocuments() {
	if s.materialsFileReadBlocked() || s.backend == nil {
		return
	}
	src := s.currentMaterials()
	if src.ID != "" && !s.materialsUnit.state.documentsRequested {
		s.materialsUnit.state.documentsRequested = true
		s.act("document.list", src.ID, "", "", src.Root, "", nil)
	}
}
