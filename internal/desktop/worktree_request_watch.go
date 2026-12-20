package desktop

import (
	"context"
	"slices"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"
)

type worktreeRequestSource interface {
	application.WorktreeReview
	WorktreeRequestDirectory() string
}

type worktreeAdditionSource interface {
	WorktreeAdditions(context.Context, []application.WorktreeOwner, time.Time) (map[application.WorktreeOwner]application.Task, error)
}

// One watcher per profile, not per open page or task. Tasks without a queue
// are a single file-existence check. A focus event is also a full rescan,
// including when the native watcher could not start.
func (s *app) observeWorktreeNotices(force bool) {
	source, ok := s.backend.(worktreeRequestSource)
	if !ok {
		return
	}
	root := source.WorktreeRequestDirectory()
	if root == "" {
		return
	}
	n := s.workspaceUnit.state.worktreeNotices
	if n == nil || n.root != root || n.profile != s.snapshot.ProfileID {
		previous := n
		n = &worktreeNotices{root: root, profile: s.snapshot.ProfileID}
		if previous != nil {
			if previous.stop != nil {
				previous.stop()
			}
			n.closeIDs = append(n.closeIDs, previous.closeIDs...)
			for id, batch := range previous.batches {
				if batch.shown {
					n.closeIDs = append(n.closeIDs, id)
				}
			}
		}
		s.workspaceUnit.state.worktreeNotices = n
		s.startWorktreeWatch(n)
		force = true
	}
	if !force && !n.rescan && n.revision == s.taskUnit.state.tasksRevision && n.config == s.snapshot.ConfigJSON {
		return
	}
	n.revision, n.config = s.taskUnit.state.tasksRevision, s.snapshot.ConfigJSON
	if n.scanning {
		n.rescan = true
		return
	}
	n.rescan = false
	s.scanWorktreeNotices(source, n)
}

func (s *app) startWorktreeWatch(n *worktreeNotices) {
	jobs, window := s.foregroundGroup(), s.win
	lease, err := jobs.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return
	}
	n.stop = lease.Cancel
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		notify := func() {
			jobs.Post(func(apply func()) bool {
				if window.IsDestroyed() {
					return false
				}
				window.Update(apply)
				return true
			}, func() {
				if s.win == window && s.workspaceUnit.state.worktreeNotices == n {
					if s.loading {
						n.rescan = true
						return
					}
					s.observeWorktreeNotices(true)
				}
			})
		}
		// Atomic writes can produce several native events. Coalesce them
		// without blocking the native callback or scheduling periodic scans.
		wake := make(chan struct{}, 1)
		changed := func(string) {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = watchMaterialsDirectory(lease.Context(), n.root, changed, func() { changed("") })
		}()
		defer func() { <-done }()
		for {
			select {
			case <-lease.Context().Done():
				return
			case <-done:
				notify()
				return
			case <-wake:
				select {
				case <-lease.Context().Done():
					return
				case <-time.After(100 * time.Millisecond):
					select {
					case <-wake:
					default:
					}
					notify()
				}
			}
		}
	}()
}

func (s *app) scanWorktreeNotices(source worktreeRequestSource, n *worktreeNotices) {
	jobs, window := s.foregroundGroup(), s.win
	lease, err := jobs.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return
	}
	var owners []application.WorktreeOwner
	for _, row := range s.taskUnit.state.tasks {
		if row.id != "" && !row.archived {
			owners = append(owners, worktreeOwner(row))
		}
	}
	reader, canRefresh := source.(worktreeAdditionSource)
	automatic := s.configBool("worktreeAutoApprove", false)
	since, started := n.lastScan, time.Now()
	n.scanning = true
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		if comments, ok := source.(interface{ NotifyWorktreeCommentChanges() }); ok {
			comments.NotifyWorktreeCommentChanges()
		}
		ctx, cancel := context.WithTimeout(lease.Context(), 15*time.Second)
		defer cancel()
		result := make(map[application.WorktreeOwner][]application.WorktreeRequest, len(owners))
		for _, owner := range owners {
			if ctx.Err() != nil {
				break
			}
			if items, err := source.PendingWorktrees(ctx, owner); err == nil {
				result[owner] = items
			}
		}
		var updates map[application.WorktreeOwner]application.Task
		if canRefresh && (automatic || !since.IsZero()) {
			updates, _ = reader.WorktreeAdditions(ctx, owners, since)
		}
		jobs.Post(func(apply func()) bool {
			if window.IsDestroyed() {
				return false
			}
			window.Update(apply)
			return true
		}, func() {
			if s.win != window || s.workspaceUnit.state.worktreeNotices != n {
				return
			}
			n.scanning = false
			if s.loading {
				n.rescan = true
				return
			}
			if n.rescan {
				s.observeWorktreeNotices(true)
				return
			}
			if updates != nil {
				if automatic {
					n.lastScan = started
				} else {
					n.lastScan = time.Time{}
				}
				s.applyWorktreeAdditions(updates)
			}
			s.applyWorktreeNotices(n, result)
			s.refreshDesktop()
		})
	}()
}

// Keep the sidebar order, current task, editor drafts and open forms intact.
// Ignore stale results and removals. Those belong to normal task refreshes.
func (s *app) applyWorktreeAdditions(updates map[application.WorktreeOwner]application.Task) {
	changed := false
	for i := range s.taskUnit.state.tasks {
		row := &s.taskUnit.state.tasks[i]
		next, found := updates[worktreeOwner(*row)]
		if !found || row.archived || len(next.Workspaces) <= len(row.workspaces) {
			continue
		}
		if slices.ContainsFunc(row.workspaces, func(old application.Workspace) bool {
			return !slices.ContainsFunc(next.Workspaces, func(w application.Workspace) bool {
				return old.ServiceID == w.ServiceID && old.ModuleID == w.ModuleID && old.Path == w.Path && old.Branch == w.Branch
			})
		}) {
			continue
		}
		projected := projectTasksWithCatalog(application.Snapshot{Tasks: []application.Task{next}}, s.serviceCatalog())[0]
		row.workspaces, row.updated = projected.workspaces, projected.updated
		row.serviceIDs, row.services = projected.serviceIDs, projected.services
		for j := range s.snapshot.Tasks {
			current := &s.snapshot.Tasks[j]
			if current.ID == row.id && current.CreatedAt == row.createdAt && current.Path == row.path {
				current.Services, current.Workspaces, current.Updated = next.Services, next.Workspaces, next.Updated
				break
			}
		}
		changed = true
	}
	if changed {
		s.taskUnit.invalidateTaskIndex()
		if s.reconcileWorkspaceGitDisplayCache() && s.taskTabNeedsWorkspaceGit() {
			s.requestWorkspaceGitStatus(true)
		}
	}
}
