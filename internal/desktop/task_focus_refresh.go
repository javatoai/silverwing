package desktop

import (
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

const (
	taskRequirementRefreshInterval = 5 * time.Minute
	taskFocusReadInterval          = 3 * time.Second
	codexFocusReadInterval         = 10 * time.Second
)

// Focus reads share the existing cancellable, scoped jobs. Do not force any
// remote Genbu probes, enter a hidden tab, or replace the task/editor state.
func (s *app) refreshVisibleTaskOnFocus(now time.Time) {
	if s.backend == nil || s.loading {
		return
	}
	if d := s.codexDesktop; d != nil && now.Sub(d.lastRead) >= codexFocusReadInterval {
		s.readCodexDesktopStatus(d, codexDesktopReadPeriodic)
	}
	if s.busy || (s.page != "tasks" && s.page != "archive") || s.workspaceReviewPageVisible() {
		return
	}
	switch s.tab {
	case 0:
		t := s.taskUnit.currentTask()
		if len(t.workspaces) == 0 {
			return
		}
		g := s.workspaceUnit.state.workspaceGit
		if g == nil || (g.current == nil && (g.taskKey != workspaceHealthTaskKey(t) || now.Sub(g.lastRead) >= taskFocusReadInterval)) {
			s.requestWorkspaceGitStatus(true)
		}
	case taskTagTab:
		identity := s.taskTagGenbuIdentity()
		if identity == "" {
			return
		}
		state := s.ensureTagGenbuAutoProbeState()
		if active := state.current; active != nil && active.identity == identity &&
			(active.request != nil || now.Sub(active.lastHistoryRead) < taskFocusReadInterval) {
			return
		}
		state.refreshPending = true
		s.observeTagGenbuAutoProbe()
	}
}

// Only an authenticated identity probe may trigger the remote read. A transient
// identity failure leaves the last successful values and their account intact.
func (s *app) taskStatusReadDue(now time.Time) bool {
	state := &s.requirementUnit.state.taskStatusRefresh
	account := s.requirementUnit.state.requirementIdentityJobs
	if s.loading || s.backend == nil || !state.startupAttempted || state.current != nil ||
		account == nil || !account.confirmed || account.state != application.RequirementIdentityAuthenticated || account.identity == "" ||
		now.Sub(state.lastRemoteRead) < taskRequirementRefreshInterval {
		return false
	}
	for _, t := range s.taskUnit.state.tasks {
		if !t.archived && t.id != "" && t.requirementURL != "" {
			return true
		}
	}
	return false
}

func (s *app) watchTaskStatusFreshness(c *ui.Context) {
	var tick func()
	var cancel func()
	tick = func() {
		if s.win == nil || s.win.IsDestroyed() {
			return
		}
		if (s.page == "tasks" || s.page == "requirements") && s.win.IsFocused() && s.taskStatusReadDue(time.Now()) {
			s.onRequirementWindowFocused()
		}
		cancel = c.After(time.Minute, tick)
	}
	cancel = c.After(time.Minute, tick)
	ui.OnCleanup(func() { cancel() })
}
