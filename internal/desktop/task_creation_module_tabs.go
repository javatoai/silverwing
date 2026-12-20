package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) setActiveTaskCreationService(serviceID string) {
	state := s.taskUnit.state.taskCreation
	if state.activeServiceID == serviceID {
		return
	}
	state.closeTaskCreationModulePicker(state.activeServiceID, state.selectedModuleIDs[state.activeServiceID])
	state.activeServiceID = serviceID
	state.revealModuleTab = true
}

func (s *app) selectTaskCreationModule(serviceID, moduleID string) {
	state := s.taskUnit.state.taskCreation
	previous := state.selectedModuleIDs[serviceID]
	if previous == moduleID || state.moduleData[serviceID][moduleID] == nil {
		return
	}
	state.closeTaskCreationModulePicker(serviceID, previous)
	if state.selectedModuleIDs == nil {
		state.selectedModuleIDs = make(map[string]string)
	}
	state.selectedModuleIDs[serviceID] = moduleID
	if state.activeServiceID == serviceID {
		state.revealModuleTab = true
	}
}

func (state *taskCreationState) closeTaskCreationModulePicker(serviceID, moduleID string) {
	if draft := state.moduleData[serviceID][moduleID]; draft != nil {
		picker := &draft.repositoryPicker
		if picker.branchOpen {
			cancelTaskRepositoryBranchRead(picker, firstNonEmpty(strings.TrimSpace(draft.BaseRemote), taskBranchRemote(draft.BaseRef)))
		}
		if picker.remoteOpen {
			cancelTaskRepositoryRemoteRead(picker)
		}
		picker.branchOpen = false
		picker.remoteOpen = false
		picker.branchFocusPending = false
	}
}

func (s *app) renderTaskCreationModuleTabs(p palette, serviceID string) {
	ctx := ui.Current()
	state := s.taskUnit.state.taskCreation
	view := state.view
	ui.DynamicOn(func() string {
		_ = view.revision.Get()
		return strings.Join(state.moduleOrder[serviceID], "\x00")
	}, func(_ string) {
		ids, drafts := state.moduleOrder[serviceID], state.moduleData[serviceID]
		if len(ids) == 0 {
			return
		}
		index := func() int {
			return max(0, slices.Index(ids, state.selectedModuleIDs[serviceID]))
		}
		selected := ui.NewSignal(index())
		ui.Watch(func() int { _ = view.revision.Get(); return index() }, func(next, _ int) { selected.Set(next) })
		ui.ScrollView().Key("task-create-module-tab-scroll").Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX),
			style.Width(style.Fill), style.MinWidth(0), style.Height(44), style.NoShrink(true), style.Padding(2, 2, 8),
		).Children(func() {
			tabs := ui.TabsBase(selected)
			tabs.List.Key("task-create-module-tabs").Style(style.Direction(style.Horizontal), style.Gap(4)).Label("模块页签").
				OnChange(func() {
					next := selected.Peek()
					if next >= 0 && next < len(ids) && next != index() {
						s.syncTaskCreationModuleDraft(serviceID, drafts[ids[index()]])
						s.selectTaskCreationModule(serviceID, ids[next])
						s.taskCreationViewChanged()
					}
				}).Children(func() {
				for i, id := range ids {
					title := func() string {
						_ = view.revision.Get()
						return taskCreationModuleTabLabels(ids, drafts)[i]
					}
					foreground := func() style.Color {
						if selected.Get() != i {
							return p.muted
						}
						return style.LightDark(p.blue, p.text)
					}
					tab := tabs.Tab().Key("task-create-module-tab-"+id).Style(style.Height(34), style.MaxWidth(220),
						style.Padding(0, 12), style.Radius(8), style.Hover(style.Background(p.soft)),
						style.Checked(style.Background(p.selected)),
					).Label(title).Tooltip(title).FocusRing(true).Children(func() {
						ui.Text(title).Style(style.FontSize(12), style.TextColor(foreground), style.MinWidth(0), style.SingleLine(true),
							style.FontWeight(func() style.Weight {
								if selected.Get() == i {
									return 600
								}
								return 500
							}),
						)
					})
					ui.Watch(func() bool {
						_ = view.revision.Get()
						return state.revealModuleTab && index() == i
					}, func(reveal, _ bool) {
						if reveal {
							ctx.Post(func() {
								if tab.Valid() && state.revealModuleTab && index() == i {
									tab.ScrollIntoView(ui.ScrollIntoViewOptions{})
									state.revealModuleTab = false
								}
							})
						}
					})
				}
			})
		})
	})
}

func taskCreationModuleTabLabels(ids []string, drafts map[string]*taskCreationModuleDraft) []string {
	labels := make([]string, len(ids))
	counts := make(map[string]int, len(ids))
	for i, id := range ids {
		name := id
		if draft := drafts[id]; draft != nil {
			name = strings.TrimSpace(draft.Name)
		}
		labels[i] = firstNonEmpty(name, "default")
		counts[strings.ToLower(labels[i])]++
	}
	occurrences := make(map[string]int)
	for i, name := range labels {
		key := strings.ToLower(name)
		if counts[key] > 1 {
			occurrences[key]++
			labels[i] = fmt.Sprintf("%s · %d", name, occurrences[key])
		}
	}
	return labels
}
