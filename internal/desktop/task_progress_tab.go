package desktop

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"
	"silverwing-go/internal/taskprogress"

	"github.com/egoist/mygo/ui"
)

type taskProgressSource interface {
	ReadTaskProgress(context.Context, application.TaskProgressTarget) (application.TaskProgressResult, error)
}

type progressScope struct {
	target        application.TaskProgressTarget
	home, profile string
}

func (s *app) progressScope() progressScope {
	t := s.taskUnit.currentTask()
	return progressScope{
		target: application.TaskProgressTarget{TaskID: t.id, Path: t.path, CreatedAt: t.createdAt, Requirement: t.requirementURL},
		home:   s.snapshot.Home, profile: s.snapshot.ProfileID,
	}
}

// Each mounted tab owns a read-only projection, separate from the document
// selection, editor buffer and navigation state of the materials browser.
type taskProgressPage struct {
	app      *app
	scope    progressScope
	post     func(func()) bool
	view     *ui.Signal[*taskprogress.View]
	message  *ui.Signal[string]
	failure  *ui.Signal[string]
	busy     *ui.Signal[bool]
	request  *asyncjob.Lease
	pending  bool
	watches  []*materialsLiveRefreshState
	revealID string
}

func (s *app) renderTaskProgressTab(p palette) {
	changes := s.desktopState().changes
	ui.DynamicOn(func() progressScope { changes.Get(); return s.progressScope() }, func(scope progressScope) {
		c := ui.Current()
		page := &taskProgressPage{
			app: s, scope: scope,
			post: func(fn func()) bool { c.Post(fn); return true },
			// A focus change normally reads the same journal. Do not rebuild
			// the cards or lose the reader's place when nothing changed.
			view: ui.NewSignalFunc(nil, func(a, b *taskprogress.View) bool {
				return a == b || a != nil && b != nil && slices.Equal(a.History, b.History) && maps.Equal(a.Topics, b.Topics)
			}),
			message: ui.NewSignal(""),
			failure: ui.NewSignal(""), busy: ui.NewSignal(false),
		}
		if scope == s.progressBrowsing.revealScope {
			page.revealID = s.progressBrowsing.revealID
		}
		s.progressBrowsing.revealID = ""
		s.progressTab = page
		ui.OnCleanup(func() {
			page.stop()
			if s.progressTab == page {
				s.progressTab = nil
			}
		})
		page.refresh()
		page.render(p)
	})
}

func (v *taskProgressPage) current() bool {
	s := v.app
	return s.progressTab == v && s.tab == taskProgressTab && (s.page == "tasks" || s.page == "archive") &&
		!s.workspaceReviewPageVisible() && s.progressScope() == v.scope
}

func (v *taskProgressPage) settled() bool {
	return v.current() && v.request == nil && (v.view.Peek() != nil || v.failure.Peek() != "")
}

func (v *taskProgressPage) stop() {
	if v.request != nil {
		v.request.Cancel()
		v.request = nil
	}
	v.pending = false
	for _, live := range v.watches {
		live.cancel()
	}
	v.watches = nil
}

// Watch just the task root, including the first atomic CLI write.
// Use the same native handle barrier as materials for deletion and migration.
func (s *app) watchJournal(root string, post func(func()) bool, refresh func()) *materialsLiveRefreshState {
	if !filepath.IsAbs(root) {
		return nil
	}
	live := newProgressLiveRefresh()
	s.materialsUnit.ensureMaterialsLiveRefreshLifecycle().remember(live)
	jobs := s.foregroundGroup()
	go live.run(root, func() {
		live.mu.Lock()
		touched := live.touched && !live.failed
		live.touched, live.pending = false, false
		live.mu.Unlock()
		if touched {
			jobs.Post(post, func() {
				if live.ctx.Err() == nil {
					refresh()
				}
			})
		}
	})
	return live
}

func (v *taskProgressPage) refresh() {
	if !v.current() {
		return
	}
	if owner := v.app.materialsUnit.state.materialsLiveRefreshLifecycle; owner != nil && (owner.closed || owner.barrier != nil) {
		return
	}
	if v.request != nil {
		v.pending = true
		return
	}
	reader, ok := v.app.backend.(taskProgressSource)
	if !ok {
		v.failure.Set("当前无法读取任务进展")
		return
	}
	jobs := v.app.foregroundGroup()
	lease, err := jobs.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return
	}
	v.request = lease
	v.busy.Set(true)
	watches := v.watches
	if len(watches) == 0 {
		if dash := v.app.progressOverview; dash != nil && dash.current() && dash.watches[v.scope.target] != nil {
			watches = []*materialsLiveRefreshState{dash.watches[v.scope.target]}
		} else if live := v.app.watchJournal(v.scope.target.Path, v.post, v.refresh); live != nil {
			v.watches = []*materialsLiveRefreshState{live}
			watches = v.watches
		}
	}
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		ctx, cancel := context.WithTimeout(lease.Context(), 15*time.Second)
		defer cancel()
		// Close the gap between opening the tab and installing the watchers.
		for _, live := range watches {
			select {
			case <-live.ready:
			case <-ctx.Done():
			}
		}
		result, err := reader.ReadTaskProgress(ctx, v.scope.target)
		jobs.Post(v.post, func() {
			if !v.current() || v.request != lease {
				return
			}
			v.request = nil
			if err != nil || result.View == nil {
				reason := "当前无法读取任务进展"
				if err != nil {
					reason = err.Error()
				}
				v.failure.Set(reason)
				v.message.Set("")
				v.view.Set(nil)
			} else {
				v.failure.Set("")
				v.message.Set(result.Notice)
				v.view.Set(result.View)
			}
			if overview := v.app.progressOverview; overview != nil {
				row := result.OverviewItem(v.scope.target)
				row.Failure = v.failure.Peek()
				overview.receiveTab(row)
			}
			// A burst of writes should not block the first paint. Coalesce
			// any events during the read into a single follow-up.
			if v.pending {
				v.pending = false
				v.refresh()
				return
			}
			v.busy.Set(false)
		})
	}()
}
