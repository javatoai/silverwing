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
}

type requirementPagePresentation struct {
	list       *ui.Signal[requirementListPresentation]
	groups     *ui.Signal[[]requirementListGroup]
	selected   *ui.Signal[string]
	detail     *ui.Signal[application.Requirement]
	listScroll *ui.ScrollState
	splitWidth *ui.Signal[float32]
	items      []application.Requirement
}

func (s *app) requirementPagePresentation() *requirementPagePresentation {
	state := &s.requirementUnit.state
	if state.presentation == nil {
		width := state.requirementWidth
		if width <= 0 {
			width = 320
		}
		state.presentation = &requirementPagePresentation{
			list: ui.NewSignalFunc(s.requirementListPresentation(), func(a, b requirementListPresentation) bool {
				return reflect.DeepEqual(a, b)
			}),
			groups:   ui.NewSignalFunc(groupRequirementList(state.requirements), nil),
			selected: ui.NewSignal(requirementKeyForSelection(state)),
			detail: ui.NewSignalFunc(requirementForSelection(state), func(a, b application.Requirement) bool {
				return reflect.DeepEqual(a, b)
			}),
			listScroll: ui.NewScrollState(),
			splitWidth: ui.NewSignal(width),
			items:      slices.Clone(state.requirements),
		}
	}
	return state.presentation
}

func (s *app) requirementListPresentation() requirementListPresentation {
	state := &s.requirementUnit.state
	progress := state.requirementListProgress
	return requirementListPresentation{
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
		if !slices.EqualFunc(view.items, state.requirements, func(a, b application.Requirement) bool {
			return reflect.DeepEqual(a, b)
		}) {
			view.items = slices.Clone(state.requirements)
			view.groups.Set(groupRequirementList(view.items))
		}
		view.detail.Set(requirementForSelection(state))
		view.selected.Set(requirementKeyForSelection(state))
		view.list.Set(list)
	}
	if state.taskMetadataPresentation != nil {
		state.taskMetadataPresentation.Set(maps.Clone(state.taskRequirementMetadata))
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

func (s *app) requirementMetadataPresentation(item task) func() taskRequirementMetadataState {
	state := &s.requirementUnit.state
	if state.taskMetadataPresentation == nil {
		state.taskMetadataPresentation = ui.NewSignalFunc(maps.Clone(state.taskRequirementMetadata), func(a, b map[string]taskRequirementMetadataState) bool {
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
