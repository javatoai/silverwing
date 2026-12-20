package desktop

import (
	"maps"
	"reflect"
	"slices"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type requirementListPresentation struct {
	readerGeneration                                       uint64
	configured, loadingApp, loading, loaded, focusedDetail bool
	namingAvailable, refreshRunning                        bool
	sprintKey, sprintLabel, loadError                      string
	sprintCount, optionCount, completedQueries             int
	failures                                               []string
	cacheTotal, cacheCompleted, cacheFailures              int
	cacheActive                                            bool
}

type requirementPagePresentation struct {
	progress   *ui.Signal[requirementWorkIndex]
	list       *ui.Signal[requirementListPresentation]
	search     *ui.Signal[string]
	filter     *ui.Signal[requirementListFilter]
	linked     *ui.Signal[map[string][]requirementLinkedTask]
	items      *ui.Signal[[]application.Requirement]
	identity   requirementListIdentity
	selected   *ui.Signal[string]
	detail     *ui.Signal[application.Requirement]
	listScroll *ui.ScrollState
	splitWidth *ui.Signal[float32]
}

func (s *app) requirementPagePresentation() *requirementPagePresentation {
	state := &s.requirementUnit.state
	if state.presentation == nil {
		width := state.requirementWidth
		if width <= 0 {
			width = 320
		}
		view := &requirementPagePresentation{
			progress: ui.NewSignalFunc(requirementWorkIndex(nil), nil),
			list: ui.NewSignalFunc(s.requirementListPresentation(), func(a, b requirementListPresentation) bool {
				return reflect.DeepEqual(a, b)
			}),
			search: ui.NewSignal(""),
			filter: ui.NewSignal(requirementListAll),
			linked: ui.NewSignalFunc(linkedRequirements(s.taskUnit.state.tasks), func(a, b map[string][]requirementLinkedTask) bool {
				return reflect.DeepEqual(a, b)
			}),
			items: ui.NewSignalFunc(slices.Clone(state.requirements), func(a, b []application.Requirement) bool {
				return reflect.DeepEqual(a, b)
			}),
			identity: s.currentRequirementListIdentity(),
			selected: ui.NewSignal(requirementKeyForSelection(state)),
			detail: ui.NewSignalFunc(requirementForSelection(state), func(a, b application.Requirement) bool {
				return reflect.DeepEqual(a, b)
			}),
			listScroll: ui.NewScrollState(),
			splitWidth: ui.NewSignal(width),
		}
		state.presentation = view
	}
	return state.presentation
}

func (s *app) requirementListPresentation() requirementListPresentation {
	state := &s.requirementUnit.state
	progress := state.requirementListProgress
	list := requirementListPresentation{
		readerGeneration: state.requirementReaderGeneration,
		configured:       len(s.readConfigArray("meegleProjects")) > 0, loadingApp: s.loading,
		loading: state.requirementsLoading, loaded: state.requirementsLoaded, focusedDetail: state.requirementsFocusedDetail,
		namingAvailable: s.requirementNamingPrewarmEnabled(),
		refreshRunning:  s.requirementListProgressCurrent(progress) && progress.running,
		sprintKey:       state.requirementsSelectedSprintKey, sprintLabel: s.requirementSprintLabel(s.selectedRequirementSprint()),
		loadError: state.requirementsLoadError, sprintCount: len(state.requirementsSprints),
		optionCount: len(s.requirementSprintCatalog()), completedQueries: state.requirementsCompletedQueries,
		failures: slices.Clone(state.requirementsFailures),
	}
	if cache := state.requirementDocumentPreparation; cache != nil && cache.identity == s.currentRequirementListIdentity() {
		list.cacheTotal, list.cacheCompleted, list.cacheFailures, list.cacheActive = cache.snapshot()
	}
	return list
}

func requirementForSelection(state *requirementState) application.Requirement {
	if len(state.requirements) == 0 {
		return application.Requirement{}
	}
	index := state.selectedRequirement
	if index < 0 || index >= len(state.requirements) {
		index = 0
	}
	return state.requirements[index]
}

func requirementKeyForSelection(state *requirementState) string {
	if len(state.requirements) == 0 {
		return ""
	}
	return requirementKey(requirementForSelection(state))
}

// syncRequirementViews publishes domain changes on the window thread. Retained
// list, detail and dialog state only update when their own inputs change.
func (s *app) syncRequirementViews() {
	state := &s.requirementUnit.state
	if view := state.presentation; view != nil {
		list := s.requirementListPresentation()
		if identity := s.currentRequirementListIdentity(); view.identity != identity {
			view.identity = identity
			view.search.Set("")
			view.filter.Set(requirementListAll)
		}
		view.items.Set(slices.Clone(state.requirements))
		view.linked.Set(linkedRequirements(s.taskUnit.state.tasks))
		view.detail.Set(requirementForSelection(state))
		view.selected.Set(requirementKeyForSelection(state))
		view.list.Set(list)
	}
	if state.taskMetadataPresentation != nil {
		state.taskMetadataPresentation.Set(s.taskRequirementMetadataForPresentation())
	}
	s.syncRequirementNamingDialog()
	s.syncRequirementBatchDialog()
	s.syncRequirementListProgressDialog()
	s.syncActiveRequirementReader()
	s.syncRequirementCommentComposer()
}

func requirementText[V ui.StringValue](text V, size float32, color style.Color) ui.Element {
	return ui.Text(text).Style(style.FontSize(size), style.TextColor(color))
}

// Publish the feature when it renders by itself as well as when installed in
// the desktop shell. A shell transaction runs the shared observers first.
func (s *app) refreshRequirementDesktop() {
	if s.shell != nil {
		s.refreshDesktop()
		return
	}
	s.observeRequirementListProgress()
	s.syncRequirementViews()
}

func (s *app) taskRequirementMetadataForPresentation() map[string]taskRequirementMetadataState {
	state := &s.requirementUnit.state
	metadata := maps.Clone(state.taskRequirementMetadata)
	if len(state.taskStatusRefresh.values) == 0 {
		return metadata
	}
	if metadata == nil {
		metadata = make(map[string]taskRequirementMetadataState, len(state.taskStatusRefresh.values))
	}
	for id, status := range state.taskStatusRefresh.values {
		item := s.taskUnit.taskByID(id)
		if taskRequirementStatusTargetFor(item) == status.target {
			metadata[id] = s.taskRequirementMetadataFor(item)
		}
	}
	return metadata
}

func (s *app) requirementMetadataPresentation(item task) func() taskRequirementMetadataState {
	state := &s.requirementUnit.state
	if state.taskMetadataPresentation == nil {
		state.taskMetadataPresentation = ui.NewSignalFunc(s.taskRequirementMetadataForPresentation(), func(a, b map[string]taskRequirementMetadataState) bool {
			return reflect.DeepEqual(a, b)
		})
	}
	view := ui.NewMemoFunc(func() taskRequirementMetadataState {
		if data, ok := state.taskMetadataPresentation.Get()[item.id]; ok && data.URL == item.requirementURL {
			return data
		}
		return taskRequirementMetadataState{URL: item.requirementURL, Status: requirementMetadataNotLoaded}
	}, func(a, b taskRequirementMetadataState) bool { return reflect.DeepEqual(a, b) })
	return view.Get
}
