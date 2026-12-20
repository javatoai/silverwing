package desktop

import (
	"reflect"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

type requirementLinkedTask struct {
	key, name string
	archived  bool
}

type requirementTaskActionsPresentation struct {
	linked                    []requirementLinkedTask
	needsRoot, createDisabled bool
}

func (s *app) renderRequirementTaskActions(p palette, read func() application.Requirement) {
	changes := s.desktopState().changes
	presentation := ui.NewMemoFunc(func() requirementTaskActionsPresentation {
		changes.Get()
		return s.requirementTaskActionsFor(read())
	}, func(a, b requirementTaskActionsPresentation) bool { return reflect.DeepEqual(a, b) })
	s.mountRequirementTaskActions(p, read, presentation.Get)
}

func (s *app) requirementTaskActionsFor(item application.Requirement) requirementTaskActionsPresentation {
	needsRoot := s.profileNeedsTaskRoot()
	createDisabled := s.busy || s.loading || s.backend == nil || needsRoot && s.settingsUnit.state.settingsPickerBusy
	view := requirementTaskActionsPresentation{
		needsRoot: needsRoot, createDisabled: createDisabled,
	}
	if strings.TrimSpace(item.URL) == "" {
		return view
	}
	for _, candidate := range s.taskUnit.state.tasks {
		if candidate.id != "" && sameRequirementReaderLink(candidate.requirementURL, item.URL) {
			view.linked = append(view.linked, requirementLinkedTask{
				key: taskNavigationKey(candidate), name: firstNonEmpty(candidate.title, candidate.id), archived: candidate.archived,
			})
		}
	}
	return view
}

func (s *app) openLinkedRequirementTask(scope requirementBatchScope, item application.Requirement, taskKey string) {
	if s.page != "requirements" || scope != s.requirementBatchScope() {
		return
	}
	index, found := s.selectedRequirementByKey(requirementKey(item))
	if !found || !sameRequirementReaderLink(s.requirementUnit.state.requirements[index].URL, item.URL) {
		return
	}
	for index, candidate := range s.taskUnit.state.tasks {
		if taskNavigationKey(candidate) == taskKey && sameRequirementReaderLink(candidate.requirementURL, item.URL) {
			s.openRequirementTask(index)
			return
		}
	}
}

func (s *app) requirementLinkedTaskMenu(menu *ui.Menu, item application.Requirement, linked []requirementLinkedTask) {
	scope := s.requirementBatchScope()
	for _, candidate := range linked {
		name, image := candidate.name, "tasks"
		if candidate.archived {
			name += " · 已归档"
			image = "archive"
		}
		menu.Item(name).ID(candidate.key).Icon(menuIcon(image)).OnClick(func() {
			s.openLinkedRequirementTask(scope, item, candidate.key)
		})
	}
}

func (s *app) addRequirementCreateAgainMenuItem(menu *overflowMenuBuilder, item application.Requirement) {
	view := s.requirementTaskActionsFor(item)
	if len(view.linked) == 0 {
		return
	}
	home, profile := s.snapshot.Home, s.snapshot.ProfileID
	sprint := s.requirementUnit.state.requirementsSelectedSprintKey
	menu.Separator()
	menu.Item("create-task-again", "再次创建任务").Icon("plus").Disabled(view.createDisabled).OnChoose(func() {
		state := &s.requirementUnit.state
		if s.page != "requirements" || s.snapshot.Home != home || s.snapshot.ProfileID != profile || state.requirementsSelectedSprintKey != sprint {
			return
		}
		current := requirementForSelection(state)
		if requirementKey(current) != requirementKey(item) || !sameRequirementReaderLink(current.URL, item.URL) {
			return
		}
		view := s.requirementTaskActionsFor(current)
		if view.createDisabled || len(view.linked) == 0 {
			return
		}
		s.openTaskCreateForm("基于需求创建任务", current.Title, current.URL)
		s.refreshRequirementDesktop()
	})
}

func (s *app) mountRequirementTaskActions(p palette, read func() application.Requirement, view func() requirementTaskActionsPresentation) {
	const buttonWidth = 102
	buttonSize := style.Of(style.Width(buttonWidth), style.MaxWidth(style.Percent(100)), style.NoShrink(true), style.Justify(style.Center))
	ui.Row().Key("requirement-task-actions").
		Style(style.Width(buttonWidth), style.MaxWidth(style.Percent(100)), style.NoShrink(true),
			style.Align(style.Center), style.Justify(style.End)).
		Children(func() {
			ui.DynamicOn(func() int { return min(2, len(view().linked)) }, func(linkedCount int) {
				if linkedCount == 0 {
					ui.DynamicOn(func() bool { return view().createDisabled }, func(disabled bool) {
						primaryActionButton("create-task-from-requirement", "plus", "创建任务", p, disabled).
							Style(buttonSize).
							Tooltip(func() string {
								if view().needsRoot {
									return "选择任务目录"
								}
								return "创建任务"
							}).
							OnClick(func() {
								item := read()
								s.openTaskCreateForm("基于需求创建任务", item.Title, item.URL)
								s.refreshRequirementDesktop()
							})
					})
					return
				}
				open := primaryActionButton("open-associated-task", "folder", "打开任务", p, false).Style(buttonSize)
				if linkedCount > 1 {
					open.Tooltip("选择要打开的关联任务").Menu(func(menu *ui.Menu) {
						s.requirementLinkedTaskMenu(menu, read(), view().linked)
					})
					return
				}
				open.Tooltip("打开任务").OnClick(func() {
					if linked := view().linked; len(linked) == 1 {
						s.openLinkedRequirementTask(s.requirementBatchScope(), read(), linked[0].key)
					}
				})
			})
		})
}

func (s *app) openRequirementTask(index int) {
	if !s.selectTaskIndex(index) {
		return
	}
	target := s.taskUnit.currentTask()
	s.page = "tasks"
	if target.archived {
		s.page = "archive"
	}
	s.initialGenbuRoute = false
	s.revealTaskInIndex(target)
	s.refreshRequirementDesktop()
}
