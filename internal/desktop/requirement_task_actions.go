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
	batchDisabled             bool
}

func (s *app) renderRequirementTaskActions(p palette, read func() application.Requirement) {
	changes := s.desktopState().changes
	presentation := ui.NewMemoFunc(func() requirementTaskActionsPresentation {
		changes.Get()
		item := read()
		needsRoot := s.profileNeedsTaskRoot()
		_, batchAvailable := s.backend.(application.TaskBatchCreator)
		createDisabled := s.busy || s.loading || s.backend == nil || needsRoot && s.settingsUnit.state.settingsPickerBusy
		view := requirementTaskActionsPresentation{
			needsRoot: needsRoot, createDisabled: createDisabled,
			batchDisabled: createDisabled || !batchAvailable || s.requirementUnit.state.requirementsLoading || len(s.requirementUnit.state.requirements) == 0,
		}
		if strings.TrimSpace(item.URL) != "" {
			for _, candidate := range s.taskUnit.state.tasks {
				if candidate.id != "" && sameRequirementReaderLink(candidate.requirementURL, item.URL) {
					view.linked = append(view.linked, requirementLinkedTask{
						key: taskNavigationKey(candidate), name: firstNonEmpty(candidate.title, candidate.id), archived: candidate.archived,
					})
				}
			}
		}
		return view
	}, func(a, b requirementTaskActionsPresentation) bool { return reflect.DeepEqual(a, b) })
	s.mountRequirementTaskActions(p, read, presentation.Get)
}

func (s *app) mountRequirementTaskActions(p palette, read func() application.Requirement, view func() requirementTaskActionsPresentation) {
	const buttonWidth, buttonGap = 102, 6
	buttonSize := style.Of(style.Width(buttonWidth), style.MaxWidth(style.Percent(100)), style.NoShrink(true), style.Justify(style.Center))
	openTask := func(taskKey, sourceKey string) {
		item := read()
		if requirementKey(item) != sourceKey {
			return
		}
		for index, candidate := range s.taskUnit.state.tasks {
			if taskNavigationKey(candidate) == taskKey && sameRequirementReaderLink(candidate.requirementURL, item.URL) {
				s.openRequirementTask(index)
				return
			}
		}
	}
	ui.Row().Key("requirement-task-actions").
		Style(style.Width(2*buttonWidth+buttonGap), style.MaxWidth(style.Percent(100)), style.NoShrink(true),
			style.Gap(buttonGap), style.Wrap(true), style.Align(style.Center), style.Justify(style.End)).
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
						sourceKey := requirementKey(read())
						for _, candidate := range view().linked {
							name, image := candidate.name, "tasks"
							if candidate.archived {
								name += " · 已归档"
								image = "archive"
							}
							menu.Item(name).ID(candidate.key).Icon(menuIcon(image)).
								OnClick(func() { openTask(candidate.key, sourceKey) })
						}
					})
					return
				}
				open.Tooltip("打开任务").OnClick(func() {
					if linked := view().linked; len(linked) == 1 {
						openTask(linked[0].key, requirementKey(read()))
					}
				})
			})

			action("requirement-batch-open", "tasks", "批量创建", p, false).
				Style(buttonSize, style.Padding(0, 10), style.FocusVisible(style.BorderWidth(2), style.BorderColor(p.blue)), style.Disabled(style.Opacity(0.55))).
				Disabled(func() bool { return view().batchDisabled }).
				OnClick(s.openRequirementBatch)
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
