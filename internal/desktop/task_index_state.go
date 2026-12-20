package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// Active and archived lists retain separate, session-only browsing positions.
type taskIndexBrowsingState struct {
	scroll                *ui.ScrollState
	view                  *taskIndexView
	projection            taskIndexProjection
	handlesRevision       uint64
	handlesValid          bool
	pendingFocusKey       string
	detailScrolls         map[string]*ui.ScrollState
	search                string
	searchInput           ui.Element
	rowHandles            map[string]*ui.Element
	revealTaskKey         string
	lastSelectedTaskKey   string
	visibleRows           []int
	archiveBatchSelecting bool
	archiveBatchSelected  map[string]task
	completedArchive      *completedTaskArchive
}

func (s *app) taskIndexBrowsingFor(archived bool) *taskIndexBrowsingState {
	if s.taskUnit.state.taskIndexes == nil {
		s.taskUnit.state.taskIndexes = make(map[bool]*taskIndexBrowsingState)
	}
	if state := s.taskUnit.state.taskIndexes[archived]; state != nil {
		return state
	}
	state := &taskIndexBrowsingState{scroll: ui.NewScrollState(), rowHandles: make(map[string]*ui.Element)}
	s.taskUnit.state.taskIndexes[archived] = state
	return state
}

func (s *app) taskWorkspaceDetailScroll(t task) *ui.ScrollState {
	state := s.taskIndexBrowsingFor(t.archived)
	if state.detailScrolls == nil {
		state.detailScrolls = make(map[string]*ui.ScrollState)
	}
	key := strings.Join([]string{t.id, t.path, t.createdAt}, "\x00")
	if state.detailScrolls[key] == nil {
		state.detailScrolls[key] = ui.NewScrollState()
	}
	return state.detailScrolls[key]
}
