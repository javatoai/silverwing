package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (state *serviceEditorState) selectedModuleIndex() int {
	for i, module := range state.modules {
		if module.id == state.selectedModuleID {
			return i
		}
	}
	if len(state.modules) > 0 {
		return 0
	}
	return -1
}

func (state *serviceEditorState) selectModule(id string) {
	if state.selectedModuleID != id {
		state.selectedModuleID = id
		state.revealSelectedModule = true
		state.modulePopup = nil
	}
}

func (s *app) renderServiceModuleTabs(p palette, state *serviceEditorState, index int) {
	changed := s.desktopState().changes
	selected := ui.NewSignal(index)
	labels := ui.NewMemoFunc(func() []string {
		_ = state.draftRevision().Get()
		return s.serviceModuleTabLabels(state.modules)
	}, slices.Equal)
	ui.Watch(selected.Get, func(index, _ int) {
		if index >= 0 && index < len(state.modules) && state.modules[index].id != state.selectedModuleID {
			state.selectModule(state.modules[index].id)
			s.refreshDesktop()
		}
	})
	ui.Watch(changed.Get, func(_, _ uint64) { selected.Set(state.selectedModuleIndex()) })
	ui.ScrollView().Key("service-editor-module-tab-scroll-"+state.session).Style(
		style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.MinWidth(0),
		style.Height(44), style.NoShrink(true), style.Padding(2, 2, 8),
	).Children(func() {
		tabs := ui.TabsBase(selected)
		tabs.List.Key("service-editor-module-tabs-" + state.session).Style(style.Gap(4)).Label("模块页签").Children(func() {
			for i, module := range state.modules {
				title := func() string {
					names := labels.Get()
					if i < len(names) {
						return names[i]
					}
					return module.name
				}
				active := func() bool { return selected.Get() == i }
				tab := tabs.Tab().Key("service-editor-module-tab-"+module.id).
					Style(style.Height(34), style.MaxWidth(220), style.Padding(0, 12), style.Radius(8),
						style.When(active, style.Background(p.selected)), style.Hover(style.Background(p.soft))).
					Label(title).Tooltip(title).FocusRing(true)
				tab.Children(func() {
					ui.Text(title).Style(style.FontSize(12), style.TextColor(p.muted), style.FontWeight(500),
						style.MinWidth(0), style.SingleLine(true),
						style.When(active, style.TextColor(style.LightDark(p.blue, p.text)), style.FontWeight(600)))
				})
				ui.Watch(active, func(on, _ bool) {
					if on && state.revealSelectedModule {
						tab.ScrollIntoView(ui.ScrollIntoViewOptions{})
						state.revealSelectedModule = false
					}
				})
			}
		})
	})
}

func (s *app) serviceModuleTabLabels(modules []serviceModuleDraft) []string {
	labels := make([]string, len(modules))
	counts := make(map[string]int, len(modules))
	for i := range modules {
		module := &modules[i]
		name := strings.TrimSpace(*s.serviceEditorModuleText(module, "name", module.name))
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
