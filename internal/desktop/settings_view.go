package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type settingsView struct {
	loading   *ui.Signal[bool]
	section   *ui.Signal[string]
	content   *ui.Signal[string]
	published *ui.Signal[uint64]
	reveal    *ui.Signal[settingsRevealTarget]
	handled   *settingsRevealTarget
	owner     *app
}

// Settings cards also render outside the settings screen. Reveal only uses
// the state registered for the current window, and its owner cleans it up.
var settingsViews = map[*ui.Context]*settingsView{}

type settingsRevealTarget struct {
	title          string
	epoch          uint64
	pending, ready bool
}

type settingsPageReadKey struct {
	home, content, loaded string
	busy, loading, ready  bool
}

func (s *app) mountSettingsView() *settingsView {
	c := ui.Current()
	section := s.currentSettingsSection()
	view := &settingsView{
		loading: ui.NewSignal(s.loading), section: ui.NewSignal(section.key),
		content: ui.NewSignal(s.settingsContentKey()), published: ui.NewSignal(uint64(0)),
		reveal: ui.NewSignal(s.settingsRevealTarget()), owner: s,
	}
	s.settingsUnit.state.view = view
	settingsViews[c] = view
	ui.OnCleanup(func() {
		if settingsViews[c] == view {
			delete(settingsViews, c)
		}
		if s.settingsUnit.state.view == view {
			s.settingsUnit.state.view = nil
		}
	})
	ui.Watch(func() settingsPageReadKey {
		view.published.Get()
		return settingsPageReadKey{s.snapshot.Home, s.settingsContentKey(), s.settingsUnit.state.settingsLoaded,
			s.busy, s.loading, s.pageLocalReadReady()}
	}, func(key, _ settingsPageReadKey) {
		if key.loading || s.page != "settings" {
			return
		}
		s.observePageLocalRead()
		s.ensureSettingsPageData()
		if s.localSkillsViewActive() && s.pageLocalReadReady() {
			s.observeSkillsBrowserNavigation()
		}
	})
	return view
}

// publishSettingsView runs on the UI thread after results from the settings
// controllers have been accepted. Properties and native signal bindings
// update in place while a page's content key is stable.
func (s *app) publishSettingsView() {
	view := s.settingsUnit.state.view
	if view == nil || s.page != "settings" {
		return
	}
	view.loading.Set(s.loading)
	section := s.currentSettingsSection()
	view.section.Set(section.key)
	view.content.Set(s.settingsContentKey())
	view.reveal.Set(s.settingsRevealTarget())
	view.published.Update(func(v uint64) uint64 { return v + 1 })
}

func (s *app) observeSettingsView() {
	if view := s.settingsUnit.state.view; view != nil {
		view.published.Get()
	}
}

func (s *app) settingsRevealTarget() settingsRevealTarget {
	state := &s.settingsUnit.state
	ready := !s.busy && s.pageLocalReadReady()
	if state.settingsPage == "cli-tools" {
		if jobs := s.toolsUnit.state.cliJobs; jobs != nil && jobs.requests["status:"+s.currentSettingsCLITool()] != nil {
			ready = false
		}
	}
	return settingsRevealTarget{state.settingsSearchTarget, state.settingsSearchEpoch, state.settingsSearchPending, ready}
}

func (v *settingsView) revealHandled(target settingsRevealTarget) bool {
	return v.handled != nil && v.handled.title == target.title && v.handled.epoch == target.epoch
}

func (v *settingsView) markRevealHandled(target settingsRevealTarget) {
	v.handled = &target
	state := &v.owner.settingsUnit.state
	if state.settingsSearchEpoch == target.epoch && state.settingsSearchTarget == target.title {
		state.settingsSearchPending = false
	}
}

func (s *app) renderSettingsDialogs(p palette, view *settingsView) {
	ui.Show(func() bool {
		view.published.Get()
		state := s.settingsUnit.state.settingsConfigRecovery
		return state != nil && state.preview != nil && state.previewOpen
	}, func() { s.settingsImportDialog(p) })
	ui.Show(func() bool {
		view.published.Get()
		return s.settingsUnit.state.settingsSkillPreviewOpen
	}, func() { s.settingsSkillPreviewDialog(p) })
}

func settingsReveal(e ui.Element, p palette, title string) ui.Element {
	view := settingsViews[ui.Current()]
	if view == nil || title == "" {
		return e
	}
	e.Style(style.When(func() bool { return view.reveal.Get().title == title }, style.Background(p.selected), style.Radius(4)))
	ui.Watch(view.reveal.Get, func(target, _ settingsRevealTarget) {
		if target.title != title || !target.pending || !target.ready || view.revealHandled(target) {
			return
		}
		e.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Start})
		view.markRevealHandled(target)
	})
	return e
}
