package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/storage"

	"github.com/egoist/mygo/ui"
)

// desktopReadingSession bridges the renderer-independent reading cache to the
// native UI. It stores browsing position and selection only; document bytes and
// unsaved drafts remain in their existing document services.
type desktopReadingSession struct {
	store                  *ReadingStateStore
	cache                  ReadingSnapshot
	home                   string
	loaded                 bool
	closed                 bool
	restoreLastTask        bool
	restoreAttempted       bool
	userInteracted         bool
	startupIdentity        readingUIIdentity
	lastObserved           []byte
	observation            readingObservation
	dirty                  bool
	restoredMaterials      map[string]bool
	scrollStates           map[string]readingScrollBinding
	pendingMaterials       bool
	pendingTaskPath        string
	pendingRoot            string
	pendingMaterialsUIKey  string
	pendingMaterialsUIPath string
	pendingMaterialsUITabs []string
	errorTimer             *time.Timer
}

type readingUIIdentity struct {
	taskPath    string
	page        string
	tab         int
	document    string
	documentTab string
	dirty       bool
}

type readingScrollBinding struct {
	taskPath        string
	root            string
	document        string
	requirementLink string
	id              string
	state           *ui.ScrollState
	nativePosition  *ui.Signal[float32]
	initialY        float32
}

func (s *app) initializeReadingSession(home string, restoreLastTask bool) {
	if s.desktopPreferences != nil && !s.desktopPreferences.enabled {
		return
	}
	paths := storage.NewPaths(home)
	s.initializeReadingSessionAt(home, filepath.Join(paths.Cache, "reading-state.json"), restoreLastTask)
}

func (s *app) initializeReadingSessionAt(home, statePath string, restoreLastTask bool) {
	if strings.TrimSpace(home) == "" {
		return
	}
	win := s.win
	if win == nil || win.IsDestroyed() {
		return
	}
	cleanHome := filepath.Clean(home)
	if s.readingSession != nil && normalizedReadingPath(s.readingSession.home) == normalizedReadingPath(cleanHome) {
		return
	}
	session := &desktopReadingSession{
		store:             NewReadingStateStore(statePath),
		cache:             EmptyReadingSnapshot(),
		home:              cleanHome,
		restoreLastTask:   restoreLastTask,
		startupIdentity:   s.readingUIIdentity(),
		restoredMaterials: make(map[string]bool),
		scrollStates:      make(map[string]readingScrollBinding),
	}
	session.store.profileHome = cleanHome
	s.readingSession = session

	go func() {
		value, err := session.store.LoadWithError()
		apply := func() {
			if s.readingSession != session || session.closed {
				return
			}
			session.cache = value
			session.dirty = true
			session.loaded = true
			session.lastObserved, _ = json.Marshal(value)
			if err != nil {
				s.lastError = "读取阅读状态失败：" + err.Error()
			}
			s.restoreReadingSessionOnSnapshot()
			if !session.userInteracted {
				s.restoreReadingScrollPointers()
			}
		}
		if win.IsDestroyed() {
			return
		}
		s.postDesktop(win, apply)
	}()
}

// restoreReadingSessionOnSnapshot is idempotent. An explicit page/tab
// selection or any observed interaction wins over this asynchronous load.
func (s *app) restoreReadingSessionOnSnapshot() {
	session := s.readingSession
	if session == nil || !session.loaded || session.closed || session.restoreAttempted || s.loading {
		return
	}
	session.restoreAttempted = true
	if session.restoreLastTask && !session.userInteracted && readingStartupIdentityMatches(session.startupIdentity, s.readingUIIdentity()) {
		if tab, ok := readingTabForView(session.cache.View); ok {
			s.tab = s.restoredTaskContentTab(tab)
		}
		if session.cache.LastTaskPath != "" {
			last := normalizedReadingPath(session.cache.LastTaskPath)
			previousTask := s.taskUnit.currentTask()
			for index, candidate := range s.taskUnit.state.tasks {
				if candidate.path != "" && normalizedReadingPath(candidate.path) == last {
					if previousTask.path != "" && normalizedReadingPath(previousTask.path) != last {
						s.resetReadingMaterialsForTaskRestore()
					}
					s.taskUnit.restoreSelection(index)
					if candidate.archived {
						s.page = "archive"
					} else {
						s.page = "tasks"
					}
					break
				}
			}
		}
	}
	s.completePendingReadingMaterials()
}

func (s *app) beforeReadingTaskSelection() {
	if s.readingSession != nil {
		s.readingSession.pendingMaterials = false
		s.clearPendingReadingMaterialsUI(s.readingSession)
	}
	s.markReadingInteraction()
	s.observeReadingSession()
}

func (s *app) afterReadingTaskSelection() {
	session := s.readingSession
	if session == nil || !session.loaded || session.closed {
		return
	}
	current := s.currentMaterials()
	if current.OwnerPath != "" {
		delete(session.restoredMaterials, readingMaterialsKey(current.OwnerPath, current.Root))
	}
	if s.tab != taskProjectInstructionsTab {
		if tab, ok := readingTabForView(session.cache.View); ok {
			s.tab = s.restoredTaskContentTab(tab)
		}
	}
	s.observeReadingSession()
}

// markReadingInteraction protects manual route/tab changes from a cache load
// that is still in flight. Call it before applying the selection.
func (s *app) markReadingInteraction() {
	if s.readingSession != nil && !s.readingSession.loaded {
		s.readingSession.userInteracted = true
	}
}

func (s *app) observeReadingSession() {
	session := s.readingSession
	if session == nil || session.closed || s.loading {
		return
	}
	s.completePendingReadingMaterials()
	if !session.loaded {
		for _, binding := range session.scrollStates {
			if binding.state != nil && binding.coordinate() != binding.initialY {
				session.userInteracted = true
				break
			}
		}
		return
	}
	if session.store != nil {
		if err := session.store.LastError(); err != nil {
			s.lastError = "保存阅读状态失败：" + err.Error()
		}
	}
	inputs := s.readingObservationInputs()
	s.captureMarkdownViewMemory(s.materialsUnit.state.markdown)
	if !session.dirty && session.observation.unchanged(inputs, s.materialsUnit.state.documentTabs, session.scrollStates) {
		return
	}
	value := s.captureReadingSnapshot(session)
	session.cache = value
	if session.store == nil {
		session.dirty = false
		session.observation.remember(inputs, s.materialsUnit.state.documentTabs, session.scrollStates)
		return
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		s.lastError = "编码阅读状态失败：" + err.Error()
		return
	}
	if !bytes.Equal(encoded, session.lastObserved) {
		if err := session.store.ScheduleSave(value); err != nil {
			s.lastError = "保存阅读状态失败：" + err.Error()
			return
		}
		session.lastObserved = append(session.lastObserved[:0], encoded...)
		s.scheduleReadingErrorCheck(session)
	}
	session.dirty = false
	session.observation.remember(inputs, s.materialsUnit.state.documentTabs, session.scrollStates)
}

func (s *app) captureReadingSnapshot(session *desktopReadingSession) ReadingSnapshot {
	view := readingViewForTab(s.tab)
	current := s.currentMaterials()
	lastTaskPath := ""
	if current.OwnerPath != "" {
		lastTaskPath = normalizedReadingPath(current.OwnerPath)
	}

	trackMaterials := current.OwnerPath != "" && (s.tab == 1 || s.materialsUnit.state.documentsLoaded || s.materialsUnit.state.documentsRequested || s.materialsUnit.state.documentPath != "" || len(s.materialsUnit.state.documentTabs) > 0)
	if trackMaterials {
		material := readingMaterialsFor(session, current.OwnerPath, current.Root, true)
		if material != nil {
			if s.materialsUnit.state.documentsLoaded {
				material.DocumentTabs.Initialized = true
			}
			hasDocumentUI := s.materialsUnit.state.documentsLoaded || s.materialsUnit.state.documentPath != "" || len(s.materialsUnit.state.documentTabs) > 0
			if hasDocumentUI {
				material.DirectoryCollapsed = s.materialsUnit.state.documentsCollapsed
				material.DocumentTabs.Tabs = material.DocumentTabs.Tabs[:0]
				for _, path := range s.materialsUnit.state.documentTabs {
					if relative, ok := readingRelativePathFromRoot(current.Root, path); ok {
						material.DocumentTabs.Tabs = append(material.DocumentTabs.Tabs, MaterialsDocumentTab{Path: relative, IsPinned: true})
					}
				}
				material.SelectedPath = nil
				if relative, ok := readingRelativePathFromRoot(current.Root, s.materialsUnit.state.documentPath); ok {
					material.SelectedPath = &relative
					active := relative
					material.DocumentTabs.ActivePath = &active
				} else {
					material.DocumentTabs.ActivePath = nil
				}
			}
			for _, binding := range session.scrollStates {
				if binding.state == nil || binding.taskPath != normalizedReadingPath(current.OwnerPath) || binding.root != normalizedReadingRoot(current.Root) || binding.requirementLink != "" {
					continue
				}
				scroll := int(math.Round(float64(binding.coordinate())))
				if binding.id == "directory" {
					material.DirectoryPosition.SetScrollPosition(binding.id, scroll)
					continue
				}
				if binding.document != "" {
					position := material.Files[binding.document]
					if position.Mode == "" {
						position = DefaultReadingPositionSnapshot()
					}
					position.SetScrollPosition(binding.id, scroll)
					material.SetFileReading(binding.document, position)
				}
			}
		}
	}
	if s.tab == 2 && current.OwnerPath != "" && strings.TrimSpace(current.RequirementURL) != "" {
		link := strings.TrimSpace(current.RequirementURL)
		position := readingRequirementFor(session, current.OwnerPath, link, true)
		for _, binding := range session.scrollStates {
			if binding.state != nil && binding.taskPath == normalizedReadingPath(current.OwnerPath) && binding.requirementLink == link {
				position.SetScrollPosition(binding.id, int(math.Round(float64(binding.coordinate()))))
			}
		}
	}
	value := session.cache
	value.Schema = 1
	value.View = view
	value.LastTaskPath = lastTaskPath
	value.Materials = append([]MaterialsSnapshot(nil), session.cache.Materials...)
	value.Requirements = append([]RequirementReadingSnapshot(nil), session.cache.Requirements...)
	return value.Bounded()
}

func (s *app) restoreReadingMaterials() bool {
	session := s.readingSession
	if session == nil || session.closed || !s.materialsUnit.state.documentsLoaded {
		return false
	}
	current := s.currentMaterials()
	if current.OwnerPath == "" {
		return false
	}
	if !session.loaded {
		session.pendingMaterials = true
		session.pendingTaskPath = normalizedReadingPath(current.OwnerPath)
		session.pendingRoot = normalizedReadingRoot(current.Root)
		return true
	}
	material := readingMaterialsFor(session, current.OwnerPath, current.Root, false)
	if material == nil {
		return false
	}
	key := readingMaterialsKey(current.OwnerPath, current.Root)
	if session.pendingMaterialsUIKey != "" && session.pendingMaterialsUIKey != key {
		s.clearPendingReadingMaterialsUI(session)
	}
	if session.restoredMaterials[key] {
		session.pendingMaterials = false
		s.clearPendingReadingMaterialsUI(session)
		return true
	}
	// A selection made while document.list was pending is already current UI
	// state and must not be replaced by the saved tab set. A retry after a busy
	// read may see the tabs this method itself installed; preserve those as a
	// pending restore rather than mistaking them for a user selection.
	pendingUI := session.pendingMaterialsUIKey == key &&
		session.pendingMaterialsUIPath == s.materialsUnit.state.documentPath &&
		equalReadingPaths(session.pendingMaterialsUITabs, s.materialsUnit.state.documentTabs)
	if (s.materialsUnit.state.documentPath != "" || len(s.materialsUnit.state.documentTabs) > 0 || s.materialsUnit.state.documentDirty) && !pendingUI {
		session.restoredMaterials[key] = true
		session.pendingMaterials = false
		s.clearPendingReadingMaterialsUI(session)
		return true
	}

	s.materialsUnit.state.documentsCollapsed = material.DirectoryCollapsed
	s.currentReadingMaterialsSortDocuments()
	documents := flattenReadingDocuments(s.materialsUnit.state.documents)
	currentRoot := current.Root
	currentRootPath := &currentRoot
	tabs := make([]string, 0, len(material.DocumentTabs.Tabs))
	for _, saved := range material.DocumentTabs.Tabs {
		if path, ok := resolveReadingDocument(currentRootPath, saved.Path); ok {
			if _, exists := documents[normalizedReadingPath(path)]; exists && !readingContainsPath(tabs, path) {
				tabs = append(tabs, path)
			}
		}
	}
	active := ""
	activeCandidate := ""
	if material.DocumentTabs.ActivePath != nil {
		activeCandidate, _ = resolveReadingDocument(currentRootPath, *material.DocumentTabs.ActivePath)
	}
	if activeCandidate == "" && material.SelectedPath != nil {
		activeCandidate, _ = resolveReadingDocument(currentRootPath, *material.SelectedPath)
	}
	active = activeCandidate
	if activeCandidate != "" {
		if _, exists := documents[normalizedReadingPath(activeCandidate)]; !exists {
			active = nextReadingDocumentAfterMissingTab(material.DocumentTabs.Tabs, activeCandidate, currentRootPath, documents)
			if active == "" {
				active = firstDocument(s.materialsUnit.state.documents)
			}
		}
	}
	if active != "" && !readingContainsPath(tabs, active) {
		tabs = append(tabs, active)
	}
	s.materialsUnit.state.documentTabs = tabs
	if active != "" {
		if s.busy {
			session.pendingMaterials = true
			session.pendingTaskPath = normalizedReadingPath(current.OwnerPath)
			session.pendingRoot = normalizedReadingRoot(current.Root)
			s.rememberPendingReadingMaterialsUI(session, key)
			return true
		}
		// Restoring an active tab must preserve the user's saved folder state.
		// Explicitly opening or locating a document still reveals its parents.
		s.selectDocumentWithReveal(active, false)
		if s.materialsUnit.state.documentPath != active {
			session.pendingMaterials = true
			session.pendingTaskPath = normalizedReadingPath(current.OwnerPath)
			session.pendingRoot = normalizedReadingRoot(current.Root)
			s.rememberPendingReadingMaterialsUI(session, key)
			return true
		}
		session.restoredMaterials[key] = true
		session.pendingMaterials = false
		s.clearPendingReadingMaterialsUI(session)
		return true
	}
	if material.DocumentTabs.Initialized {
		session.restoredMaterials[key] = true
		session.pendingMaterials = false
		s.clearPendingReadingMaterialsUI(session)
		s.materialsUnit.state.documentPath, s.materialsUnit.state.documentContent, s.materialsUnit.state.documentHash = "", "", ""
		s.materialsUnit.state.documentKind, s.materialsUnit.state.documentReadOnly = "", false
		s.materialsUnit.state.documentDirty, s.materialsUnit.state.documentEditing = false, false
		return true
	}
	if len(tabs) > 0 {
		session.restoredMaterials[key] = true
		session.pendingMaterials = false
		s.clearPendingReadingMaterialsUI(session)
		return true
	}
	return false
}

func nextReadingDocumentAfterMissingTab(tabs []MaterialsDocumentTab, missingPath string, root *string, available map[string]application.Document) string {
	paths := make([]string, len(tabs))
	activeIndex := -1
	for index, tab := range tabs {
		path, ok := resolveReadingDocument(root, tab.Path)
		if !ok {
			continue
		}
		paths[index] = path
		if normalizedReadingPath(path) == normalizedReadingPath(missingPath) {
			activeIndex = index
		}
	}
	isAvailable := func(path string) bool {
		if path == "" {
			return false
		}
		_, exists := available[normalizedReadingPath(path)]
		return exists
	}
	if activeIndex >= 0 {
		for index := activeIndex + 1; index < len(paths); index++ {
			if isAvailable(paths[index]) {
				return paths[index]
			}
		}
		for index := activeIndex - 1; index >= 0; index-- {
			if isAvailable(paths[index]) {
				return paths[index]
			}
		}
	}
	for _, path := range paths {
		if isAvailable(path) {
			return path
		}
	}
	return ""
}

func (s *app) closeReadingSession() error {
	session := s.readingSession
	if session == nil || session.closed {
		return nil
	}
	s.captureMarkdownViewMemory(s.materialsUnit.state.markdown)
	if session.store == nil {
		session.closed = true
		return nil
	}
	if !session.loaded {
		session.closed = true
		session.store.CancelPending()
		return nil
	}
	if session.errorTimer != nil {
		session.errorTimer.Stop()
		session.errorTimer = nil
	}
	final := s.captureReadingSnapshot(session)
	session.cache = final
	session.closed = true
	if err := session.store.Close(final); err != nil {
		return fmt.Errorf("保存阅读状态失败：%w", err)
	}
	return nil
}

func (s *app) completePendingReadingMaterials() {
	session := s.readingSession
	if session == nil || !session.loaded || session.closed || !session.pendingMaterials || !s.materialsUnit.state.documentsLoaded {
		return
	}
	if s.busy {
		return
	}
	current := s.currentMaterials()
	if current.OwnerPath == "" || normalizedReadingPath(current.OwnerPath) != session.pendingTaskPath || normalizedReadingRoot(current.Root) != session.pendingRoot {
		session.pendingMaterials = false
		s.clearPendingReadingMaterialsUI(session)
		return
	}
	if s.restoreReadingMaterials() {
		return
	}
	session.pendingMaterials = false
	if s.materialsUnit.state.documentPath == "" {
		if first := firstDocument(s.materialsUnit.state.documents); first != "" {
			s.selectDocument(first)
		}
	}
}

func (s *app) rememberPendingReadingMaterialsUI(session *desktopReadingSession, key string) {
	if session == nil {
		return
	}
	session.pendingMaterialsUIKey = key
	session.pendingMaterialsUIPath = s.materialsUnit.state.documentPath
	session.pendingMaterialsUITabs = append(session.pendingMaterialsUITabs[:0], s.materialsUnit.state.documentTabs...)
}

func (s *app) clearPendingReadingMaterialsUI(session *desktopReadingSession) {
	if session == nil {
		return
	}
	session.pendingMaterialsUIKey = ""
	session.pendingMaterialsUIPath = ""
	session.pendingMaterialsUITabs = nil
}

func equalReadingPaths(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func (s *app) scheduleReadingErrorCheck(session *desktopReadingSession) {
	if session == nil || session.store == nil || s.win == nil {
		return
	}
	if session.errorTimer != nil {
		session.errorTimer.Stop()
	}
	win := s.win
	session.errorTimer = time.AfterFunc(700*time.Millisecond, func() {
		if win.IsDestroyed() {
			return
		}
		s.postDesktop(win, func() {
			if s.readingSession != session || session.closed {
				return
			}
			session.errorTimer = nil
			if err := session.store.LastError(); err != nil {
				s.lastError = "保存阅读状态失败：" + err.Error()
			}
		})
	})
}

// readingScrollState supplies the state of a MyGo TrackScroll container.
func (s *app) readingScrollState(id string) *ui.ScrollState {
	return s.readingScrollBindingFor(id, false).state
}

// nativeReadingScroll supplies the reading coordinate of an editor with its own
// viewport. The reading snapshot uses the same position when a file alternates
// between native editor and ordinary scroll container.
func (s *app) nativeReadingScroll(id string) readingScrollBinding {
	return s.readingScrollBindingFor(id, true)
}

func (s *app) readingScrollBindingFor(id string, native bool) readingScrollBinding {
	session := s.readingSession
	if session == nil || session.closed || strings.TrimSpace(id) == "" {
		return readingScrollBinding{}
	}
	current := s.currentMaterials()
	if current.OwnerPath == "" {
		return readingScrollBinding{}
	}
	taskPath := normalizedReadingPath(current.OwnerPath)
	root := normalizedReadingRoot(current.Root)
	binding := readingScrollBinding{taskPath: taskPath, root: root, id: id}
	if s.tab == 2 && strings.TrimSpace(current.RequirementURL) != "" {
		binding.requirementLink = strings.TrimSpace(current.RequirementURL)
	} else if id != "directory" {
		binding.document, _ = readingRelativePathFromRoot(current.Root, s.materialsUnit.state.documentPath)
	}
	key := readingScrollBindingKey(binding)
	if found, ok := session.scrollStates[key]; ok {
		if (found.nativePosition != nil) == native {
			return found
		}
		position := found.coordinate()
		if native {
			found.nativePosition = ui.NewSignal(position)
		} else {
			found.nativePosition = nil
			found.restore(position)
		}
		session.scrollStates[key] = found
		return found
	}
	binding.state = ui.NewScrollState()
	if position, _ := readingPositionForBinding(session, binding, false); position.Mode != "" {
		binding.initialY = float32(position.Scrolls[id])
	}
	if native {
		binding.nativePosition = ui.NewSignal(binding.initialY)
	} else if binding.initialY != 0 {
		binding.restore(binding.initialY)
	}
	session.scrollStates[key] = binding
	return binding
}

// watchReadingScroll observes a mounted TrackScroll container whose scrolling
// is handled by the framework without an application event.
func (s *app) watchReadingScroll(state *ui.ScrollState) {
	session := s.readingSession
	if state == nil || session == nil {
		return
	}
	c := ui.Current()
	var ready bool
	ui.Watch(func() ui.Point { return ui.Point{X: state.X(), Y: state.Y()} }, func(_, _ ui.Point) {
		if !ready {
			ready = true
			return
		}
		c.Post(func() {
			if s.readingSession == session && !session.closed {
				s.observeReadingSession()
			}
		})
	})
}

func (s *app) readingMode() string {
	if position, _ := s.currentReadingPosition(false); position.Mode == "SOURCE" || position.Mode == "RENDERED" {
		return position.Mode
	}
	return "RENDERED"
}

func (s *app) setReadingMode(mode string) {
	if mode != "SOURCE" && mode != "RENDERED" {
		return
	}
	if position, save := s.currentReadingPosition(true); save != nil {
		position.Mode = mode
		save(position)
		s.observeReadingSession()
	}
}

func (s *app) readingZoom() int {
	if position, _ := s.currentReadingPosition(false); position.Zoom >= 25 && position.Zoom <= 200 {
		return position.Zoom
	}
	return 100
}

func (s *app) setReadingZoom(zoom int) {
	if position, save := s.currentReadingPosition(true); save != nil {
		position.Zoom = clampInt(zoom, 25, 200)
		save(position)
		s.observeReadingSession()
	}
}

func (s *app) nativeMarkdownReadingState() NativeMarkdownReadingState {
	if position, _ := s.currentReadingPosition(false); position.Mode != "" {
		return position.Chromium.bounded()
	}
	return DefaultNativeMarkdownReadingState()
}

func (s *app) readingMarkdownZoom() float64 {
	return s.nativeMarkdownReadingState().Zoom
}

func (s *app) setReadingMarkdownZoom(zoom float64) {
	state := s.nativeMarkdownReadingState()
	state.Zoom = zoom
	s.setNativeMarkdownReadingState(state)
}

func (s *app) setNativeMarkdownReadingState(value NativeMarkdownReadingState) {
	if position, save := s.currentReadingPosition(true); save != nil {
		position.Chromium = value.bounded()
		save(position)
		s.observeReadingSession()
	}
}

func (s *app) readingExpandedDirectories() map[string]bool {
	result := make(map[string]bool)
	if material := s.currentReadingMaterials(false); material != nil {
		for _, path := range material.ExpandedDirectories {
			result[path] = true
		}
	}
	return result
}

func (s *app) readingExpansionInitialized() bool {
	material := s.currentReadingMaterials(false)
	return material != nil && material.ExpansionInitialized && material.ExpansionRevision == s.materialsExpansionRevision()
}

func (s *app) setReadingDirectoryExpanded(path string, expanded bool) {
	material := s.currentReadingMaterials(true)
	if material == nil {
		return
	}
	relative, ok := validReadingRelativePath(path)
	if !ok {
		relative, ok = readingRelativePath(material.Root, path)
	}
	if !ok {
		return
	}
	index := -1
	for i, candidate := range material.ExpandedDirectories {
		if candidate == relative {
			index = i
			break
		}
	}
	if expanded && index < 0 {
		material.ExpandedDirectories = append(material.ExpandedDirectories, relative)
	} else if !expanded && index >= 0 {
		material.ExpandedDirectories = append(material.ExpandedDirectories[:index], material.ExpandedDirectories[index+1:]...)
	}
	material.ExpansionInitialized = true
	s.observeReadingSession()
}

func (s *app) markReadingExpansionInitialized() {
	if material := s.currentReadingMaterials(true); material != nil {
		material.ExpansionInitialized = true
		material.ExpansionRevision = s.materialsExpansionRevision()
		s.observeReadingSession()
	}
}

func (s *app) readingMaterialsSortOrder() string {
	if material := s.currentReadingMaterials(false); material != nil && material.SortOrder == "MODIFIED_DESC" {
		return "MODIFIED_DESC"
	}
	return "NAME"
}

func (s *app) setReadingMaterialsSortOrder(order string) {
	if order != "NAME" && order != "MODIFIED_DESC" {
		return
	}
	if material := s.currentReadingMaterials(true); material != nil {
		material.SortOrder = order
		s.currentReadingMaterialsSortDocuments()
		s.observeReadingSession()
	}
}

// The current Go document tree is a native Scroll rather than a virtual List.
// These helpers preserve Source's row anchor if a future native list exposes it.
func (s *app) readingDirectoryPosition() (int, int) {
	material := s.currentReadingMaterials(false)
	if material == nil {
		return 0, 0
	}
	return readingPair(material.DirectoryPosition.Lists["directory"])
}

func (s *app) setReadingDirectoryPosition(index, offset int) {
	if material := s.currentReadingMaterials(true); material != nil {
		material.DirectoryPosition.SetListPosition("directory", index, offset)
		s.observeReadingSession()
	}
}

func (s *app) currentReadingPosition(create bool) (ReadingPositionSnapshot, func(ReadingPositionSnapshot)) {
	session := s.readingSession
	if session == nil || !session.loaded || session.closed {
		return ReadingPositionSnapshot{}, nil
	}
	current := s.currentMaterials()
	if current.OwnerPath == "" {
		return ReadingPositionSnapshot{}, nil
	}
	if s.tab == 2 && strings.TrimSpace(current.RequirementURL) != "" {
		position := readingRequirementFor(session, current.OwnerPath, strings.TrimSpace(current.RequirementURL), create)
		if position == nil {
			return ReadingPositionSnapshot{}, nil
		}
		return *position, func(value ReadingPositionSnapshot) {
			*position = value
			session.dirty = true
		}
	}
	material := readingMaterialsFor(session, current.OwnerPath, current.Root, create)
	if material == nil {
		return ReadingPositionSnapshot{}, nil
	}
	relative, ok := readingRelativePath(material.Root, s.materialsUnit.state.documentPath)
	if !ok {
		return ReadingPositionSnapshot{}, nil
	}
	position, exists := material.Files[relative]
	if !exists && !create {
		return ReadingPositionSnapshot{}, nil
	}
	if !exists || position.Mode == "" {
		position = DefaultReadingPositionSnapshot()
	}
	if create {
		material.SetFileReading(relative, position)
		session.dirty = true
	}
	return position, func(value ReadingPositionSnapshot) {
		material.SetFileReading(relative, value)
		session.dirty = true
	}
}

func (s *app) currentReadingMaterials(create bool) *MaterialsSnapshot {
	session := s.readingSession
	if session == nil || !session.loaded || session.closed {
		return nil
	}
	current := s.currentMaterials()
	if current.OwnerPath == "" {
		return nil
	}
	if create {
		session.dirty = true
	}
	return readingMaterialsFor(session, current.OwnerPath, current.Root, create)
}

func (s *app) readingUIIdentity() readingUIIdentity {
	current := s.currentMaterials()
	path := ""
	if current.OwnerPath != "" {
		path = normalizedReadingPath(current.OwnerPath)
	}
	document := ""
	if s.materialsUnit.state.documentPath != "" {
		document = normalizedReadingPath(s.materialsUnit.state.documentPath)
	}
	return readingUIIdentity{
		taskPath: path, page: s.page, tab: s.tab,
		document: document, documentTab: strings.Join(s.materialsUnit.state.documentTabs, "\x00"), dirty: s.materialsUnit.state.documentDirty,
	}
}

func (s *app) resetReadingMaterialsForTaskRestore() {
	s.materialsUnit.resetTaskPresentation(TaskTransition{origin: taskTransitionSnapshot}, s)
}

func readingStartupIdentityMatches(before, after readingUIIdentity) bool {
	// Run initializes this bridge before the first task snapshot. The app's
	// normal default task selection is a snapshot result, not user input.
	if before.taskPath == "" && before.document == "" && before.documentTab == "" {
		before.taskPath = after.taskPath
	}
	return before == after
}

func (s *app) restoreReadingScrollPointers() {
	session := s.readingSession
	if session == nil || !session.loaded {
		return
	}
	for _, binding := range session.scrollStates {
		if binding.state == nil {
			continue
		}
		if position, _ := readingPositionForBinding(session, binding, false); position.Mode != "" {
			if value, exists := position.Scrolls[binding.id]; exists {
				binding.restore(float32(value))
			}
		}
	}
}

func (s *app) currentReadingMaterialsSortDocuments() {
	// Reading order is a value projection. Sorting the published snapshot in
	// place would also change quick-open's raw DFS order and bypass generation.
	s.materialsDocumentProjection().treeRows(s.readingMaterialsSortOrder())
}

func readingMaterialsFor(session *desktopReadingSession, taskPath, root string, create bool) *MaterialsSnapshot {
	if session == nil || taskPath == "" {
		return nil
	}
	taskKey, rootKey := normalizedReadingPath(taskPath), normalizedReadingRoot(root)
	index := -1
	// Bounded snapshots and captures keep the active task at the end. Prefer
	// recent records, and reuse canonical keys before normalizing legacy input.
	for i := len(session.cache.Materials) - 1; i >= 0; i-- {
		candidate := &session.cache.Materials[i]
		if candidate.TaskPath != taskKey && normalizedReadingPath(candidate.TaskPath) != taskKey {
			continue
		}
		candidateRoot := readingRootValue(candidate.Root)
		if candidateRoot == rootKey || normalizedReadingRoot(candidateRoot) == rootKey {
			index = i
			break
		}
	}
	if index >= 0 {
		if create && index != len(session.cache.Materials)-1 {
			record := session.cache.Materials[index]
			session.cache.Materials = append(session.cache.Materials[:index], session.cache.Materials[index+1:]...)
			session.cache.Materials = append(session.cache.Materials, record)
			session.dirty = true
			index = len(session.cache.Materials) - 1
		}
		return &session.cache.Materials[index]
	}
	if !create {
		return nil
	}
	// Source discards an old materials record when the same task is associated
	// with a different root.
	kept := session.cache.Materials[:0]
	for _, record := range session.cache.Materials {
		if normalizedReadingPath(record.TaskPath) != taskKey {
			kept = append(kept, record)
		}
	}
	session.cache.Materials = kept
	record := DefaultMaterialsSnapshot()
	record.TaskPath = taskKey
	if rootKey != "" {
		record.Root = &rootKey
	}
	session.cache.Materials = append(session.cache.Materials, record)
	session.dirty = true
	return &session.cache.Materials[len(session.cache.Materials)-1]
}

func readingRequirementFor(session *desktopReadingSession, taskPath, link string, create bool) *ReadingPositionSnapshot {
	if session == nil || taskPath == "" || strings.TrimSpace(link) == "" {
		return nil
	}
	taskKey := normalizedReadingPath(taskPath)
	for i := len(session.cache.Requirements) - 1; i >= 0; i-- {
		record := &session.cache.Requirements[i]
		if record.Link == link && (record.TaskPath == taskKey || normalizedReadingPath(record.TaskPath) == taskKey) {
			return &record.Reading
		}
	}
	if !create {
		return nil
	}
	position := DefaultReadingPositionSnapshot()
	session.cache.Requirements = append(session.cache.Requirements, RequirementReadingSnapshot{TaskPath: taskKey, Link: link, Reading: position})
	session.dirty = true
	return &session.cache.Requirements[len(session.cache.Requirements)-1].Reading
}

func readingPositionForBinding(session *desktopReadingSession, binding readingScrollBinding, create bool) (ReadingPositionSnapshot, func(ReadingPositionSnapshot)) {
	if binding.requirementLink != "" {
		position := readingRequirementFor(session, binding.taskPath, binding.requirementLink, create)
		if position == nil {
			return ReadingPositionSnapshot{}, nil
		}
		return *position, func(value ReadingPositionSnapshot) {
			*position = value
			session.dirty = true
		}
	}
	material := readingMaterialsFor(session, binding.taskPath, binding.root, create)
	if material == nil {
		return ReadingPositionSnapshot{}, nil
	}
	if binding.id == "directory" {
		return material.DirectoryPosition, func(value ReadingPositionSnapshot) {
			material.DirectoryPosition = value
			session.dirty = true
		}
	}
	if binding.document == "" {
		return ReadingPositionSnapshot{}, nil
	}
	position, exists := material.Files[binding.document]
	if !exists && !create {
		return ReadingPositionSnapshot{}, nil
	}
	if !exists || position.Mode == "" {
		position = DefaultReadingPositionSnapshot()
	}
	if create {
		material.SetFileReading(binding.document, position)
		session.dirty = true
	}
	return position, func(value ReadingPositionSnapshot) {
		material.SetFileReading(binding.document, value)
		session.dirty = true
	}
}

func readingScrollBindingKey(binding readingScrollBinding) string {
	return strings.Join([]string{binding.taskPath, binding.root, binding.document, binding.requirementLink, binding.id}, "\x00")
}

func readingScrollIsHorizontal(id string) bool {
	return strings.HasSuffix(id, "-horizontal")
}

func (b readingScrollBinding) coordinate() float32 {
	if b.nativePosition != nil {
		return b.nativePosition.Peek()
	}
	if b.state == nil {
		return 0
	}
	horizontal := readingScrollIsHorizontal(b.id)
	if x, y, pending := b.state.PendingScroll(); pending {
		value := y
		if horizontal {
			value = x
		}
		// ScrollTo(maxFloat32) means the end. Persist the measured position
		// after the container consumes that request.
		if value < math.MaxFloat32 {
			return value
		}
	}
	if horizontal {
		return ui.Untrack(b.state.X)
	}
	return ui.Untrack(b.state.Y)
}

func (b readingScrollBinding) restore(value float32) {
	if b.nativePosition != nil {
		b.nativePosition.Set(value)
		return
	}
	x, y, pending := b.state.PendingScroll()
	if !pending {
		x, y = ui.Untrack(b.state.X), ui.Untrack(b.state.Y)
	}
	if readingScrollIsHorizontal(b.id) {
		x = value
	} else {
		y = value
	}
	b.state.ScrollTo(x, y)
}

func readingMaterialsKey(taskPath, root string) string {
	return normalizedReadingPath(taskPath) + "\x00" + normalizedReadingRoot(root)
}

func normalizedReadingRoot(root string) string {
	if strings.TrimSpace(root) == "" {
		return ""
	}
	return normalizedReadingPath(root)
}

func readingRootValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func readingRelativePath(root *string, path string) (string, bool) {
	if root == nil || strings.TrimSpace(*root) == "" {
		return "", false
	}
	return readingRelativePathFromRoot(*root, path)
}

func readingRelativePathFromRoot(root, path string) (string, bool) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(path) == "" {
		return "", false
	}
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil || relative == "." || filepath.IsAbs(relative) {
		return "", false
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", false
	}
	return validReadingRelativePath(filepath.ToSlash(relative))
}

func resolveReadingDocument(root *string, relative string) (string, bool) {
	if root == nil || strings.TrimSpace(*root) == "" {
		return "", false
	}
	cleanRelative, ok := validReadingRelativePath(relative)
	if !ok {
		return "", false
	}
	path := filepath.Join(*root, filepath.FromSlash(cleanRelative))
	if _, ok := readingRelativePath(root, path); !ok {
		return "", false
	}
	return path, true
}

func flattenReadingDocuments(items []application.Document) map[string]application.Document {
	result := make(map[string]application.Document)
	var walk func([]application.Document)
	walk = func(documents []application.Document) {
		for _, document := range documents {
			result[normalizedReadingPath(document.Path)] = document
			walk(document.Children)
		}
	}
	walk(items)
	return result
}

func readingViewForTab(tab int) string {
	switch tab {
	case 1:
		return "MATERIALS"
	case taskProgressTab:
		return "TASK_PROGRESS"
	case 2:
		return "REQUIREMENT"
	case taskTagTab:
		return "TAG"
	case taskFilesTab:
		return "FILES"
	case taskServicesTab:
		return "SERVICES"
	case taskTerminalTab:
		return "TERMINAL"
	case taskProjectInstructionsTab:
		return "PROJECT_INSTRUCTIONS"
	default:
		return "DETAIL"
	}
}

func readingTabForView(view string) (int, bool) {
	switch view {
	case "DETAIL":
		return 0, true
	case "MATERIALS":
		return 1, true
	case "TASK_PROGRESS":
		return taskProgressTab, true
	case "REQUIREMENT":
		return 2, true
	case "TAG":
		return taskTagTab, true
	case "FILES":
		return taskFilesTab, true
	case "SERVICES":
		return taskServicesTab, true
	case "TERMINAL":
		return taskTerminalTab, true
	case "PROJECT_INSTRUCTIONS":
		return taskProjectInstructionsTab, true
	default:
		return 0, false
	}
}

func readingPair(values []int) (int, int) {
	if len(values) == 0 {
		return 0, 0
	}
	if len(values) == 1 {
		return values[0], 0
	}
	return values[0], values[1]
}

func readingContainsPath(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
