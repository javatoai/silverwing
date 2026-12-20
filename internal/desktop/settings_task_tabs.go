package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) settingsTaskTabs(p palette) {
	settingsCard(p, "", "", func() {
		for _, index := range taskContentTabOrder {
			ui.Show(func() bool {
				s.observeSettingsView()
				return s.taskContentTabAvailable(index)
			}, func() {
				name := tabs[index]
				if index > 0 {
					ui.Divider()
				}
				enabled := s.taskContentTabEnabled(index)
				lastEnabled := func() bool {
					s.observeSettingsView()
					return s.taskContentTabEnabled(index) && s.enabledTaskContentTabCount() == 1
				}
				ui.Row().Key("task-tab-visibility-"+readingViewForTab(index)).Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(38), style.Gap(16), style.Align(style.Center)).Children(func() {
					label(name, 13, p.text).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true))
					value := ui.NewSignal(enabled)
					control := ui.Switch(value, "").Key("task-tab-toggle").Label("显示" + name + "页签").Disabled(lastEnabled)
					control.Tooltip(func() string {
						if lastEnabled() {
							return "至少保留一个任务页签"
						}
						return ""
					})
					if view := s.settingsUnit.state.view; view != nil {
						ui.Watch(view.published.Get, func(_, _ uint64) { value.Set(s.taskContentTabEnabled(index)) })
					}
					control.OnChange(func() {
						s.setTaskContentTabEnabled(index, value.Peek())
						s.refreshDesktop()
					})
				})
			})
		}
	})
}
