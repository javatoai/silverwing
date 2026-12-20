package desktop

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type worktreeInbox struct {
	owner              application.WorktreeOwner
	updated, config    string
	items              []application.WorktreeRequest
	cancel             context.CancelFunc
	dismissing, loaded bool
}

func worktreeOwner(t task) application.WorktreeOwner {
	return application.WorktreeOwner{TaskID: t.id, Path: t.path, CreatedAt: t.createdAt, Branch: t.branch, Requirement: t.requirementURL}
}

func (s *app) worktreeRequestsFor(t task) []application.WorktreeRequest {
	inbox := s.workspaceUnit.state.worktreeInbox
	if t.archived || inbox == nil || inbox.owner != worktreeOwner(t) {
		return nil
	}
	return inbox.items
}

func (s *app) pendingWorktreeRequestsFor(t task) []application.WorktreeRequest {
	if t.archived || t.id == "" {
		return nil
	}
	owner := worktreeOwner(t)
	inbox := s.workspaceUnit.state.worktreeInbox
	if inbox != nil && inbox.owner == owner && inbox.config == s.snapshot.ConfigJSON && inbox.updated == t.updated && (inbox.loaded || len(inbox.items) != 0) {
		return inbox.items
	}
	notices := s.workspaceUnit.state.worktreeNotices
	if notices == nil || notices.profile != s.snapshot.ProfileID {
		return nil
	}
	var items []application.WorktreeRequest
	for _, id := range notices.order {
		if batch := notices.batches[id]; batch != nil && batch.owner == owner {
			items = append(items, batch.items...)
		}
	}
	return items
}

func (s *app) renderWorktreeInbox(p palette, t task, items []application.WorktreeRequest) {
	if len(items) == 0 {
		return
	}
	ui.Row().Key("task-worktree-inbox-header").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
		label(fmt.Sprintf("待审核 · %d 项", len(items)), 13, p.blue).Style(style.Grow(1), style.MinWidth(0))
		if len(items) > 1 {
			action("worktree-review-next-group", "plus", "审核下一组", p, false).Disabled(s.busy).OnClick(func() {
				s.reviewWorktreeBatch(t, s.worktreeRequestsFor(t))
			})
		}
	})
	for _, r := range items {
		s.renderWorktreeRequest(p, t, r)
	}
}

func worktreeReviewCountText(count int) string {
	return fmt.Sprintf("%d 项 Worktree 申请待审核", count)
}

func worktreeReviewCountBadge(p palette, count int) {
	number := fmt.Sprint(count)
	if count > 99 {
		number = "99+"
	}
	label(number, 11, p.blue).Style(
		style.NoShrink(true), style.Padding(1, 5), style.Radius(8), style.Background(p.selected), style.NoWrap(true),
	)
}

// The global watcher stays active outside the task page. The focused inbox
// also works for backends without a native request directory.
func (s *app) refreshWorktreeRequests(force bool) {
	if s.win == nil || s.loading {
		return
	}
	s.observeWorktreeNotices(force)
	t := s.taskUnit.currentTask()
	inbox := s.workspaceUnit.state.worktreeInbox
	if s.page != "tasks" || s.tab != 0 || t.id == "" || t.archived {
		if inbox != nil && inbox.cancel != nil && !inbox.dismissing {
			inbox.cancel()
		}
		s.workspaceUnit.state.worktreeInbox = nil
		return
	}
	if inbox != nil && inbox.owner == worktreeOwner(t) && inbox.updated == t.updated && inbox.config == s.snapshot.ConfigJSON && (!force || inbox.dismissing) {
		return
	}
	s.startWorktreeReview(t, "")
}

func (s *app) startWorktreeReview(t task, dismiss string) {
	review, ok := s.backend.(application.WorktreeReview)
	update := taskContextUpdater(s.win, s.taskUnit.state.taskContextUpdate)
	if !ok || update == nil || t.archived || worktreeOwner(t) != worktreeOwner(s.taskUnit.currentTask()) {
		return
	}
	old := s.workspaceUnit.state.worktreeInbox
	if old != nil && old.dismissing && old.owner == worktreeOwner(t) {
		return
	}
	jobs, window := s.foregroundGroup(), s.win
	lease, err := jobs.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return
	}
	if old != nil && old.cancel != nil && !old.dismissing {
		old.cancel()
	}
	request := &worktreeInbox{owner: worktreeOwner(t), updated: t.updated, config: s.snapshot.ConfigJSON, cancel: lease.Cancel, dismissing: dismiss != ""}
	if old != nil && old.owner == request.owner && old.updated == t.updated && old.config == request.config {
		request.items = old.items
		request.loaded = old.loaded
	}
	s.workspaceUnit.state.worktreeInbox = request
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		ctx, cancel := context.WithTimeout(lease.Context(), 10*time.Second)
		defer cancel()
		var items []application.WorktreeRequest
		var err error
		if dismiss != "" {
			err = review.DismissWorktreeRequest(ctx, request.owner, dismiss)
		} else {
			items, err = review.PendingWorktrees(ctx, request.owner)
		}
		jobs.Post(func(apply func()) bool {
			if window != nil && window.IsDestroyed() {
				return false
			}
			update(apply)
			return true
		}, func() {
			if s.workspaceUnit.state.worktreeInbox != request || s.win != window {
				return
			}
			request.cancel = nil
			request.dismissing = false
			defer s.refreshDesktop()
			if err != nil {
				if dismiss != "" {
					s.lastError = err.Error()
				}
				return
			}
			if dismiss != "" {
				// Only remove the acknowledged request. Other proposals may
				// have arrived during the write.
				items = slices.DeleteFunc(slices.Clone(request.items), func(r application.WorktreeRequest) bool {
					return r.ID == dismiss
				})
			}
			request.items, request.loaded = items, true
			if n := s.workspaceUnit.state.worktreeNotices; n != nil && n.profile == s.snapshot.ProfileID {
				s.applyWorktreeNotices(n, map[application.WorktreeOwner][]application.WorktreeRequest{request.owner: items})
			}
			if dismiss != "" {
				// The follow-up read has its own identity and can be superseded.
				s.refreshWorktreeRequests(true)
			}
		})
	}()
}

func (s *app) renderWorktreeRequest(p palette, t task, r application.WorktreeRequest) {
	title := r.Service
	if r.Module != "" && r.Module != title {
		title += " / " + r.Module
	}
	ui.Row().Key("worktree-request-"+r.ID).Style(style.Width(style.Fill), style.Padding(10, 14), style.Gap(8), style.Align(style.Center), style.Background(p.surface), style.BorderColor(p.line), style.BorderWidth(1), style.Radius(10)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			label("待添加 · "+title, 13, p.text).Style(style.FontWeight(600), style.Wrap(true))
			if r.ReviewReason != "" {
				label(r.ReviewReason, 12, p.text).Style(style.Wrap(true))
			}
			if reason := strings.TrimSpace(r.Reason); reason != "" {
				label(reason, 12, p.muted).Style(style.Wrap(true))
			}
		})
		iconButtonDisabled("worktree-ignore-"+r.ID, "close", "忽略申请", p, s.busy).OnClick(func() { s.startWorktreeReview(t, r.ID) })
		action("worktree-review-"+r.ID, "plus", "查看申请", p, false).Disabled(s.busy).OnClick(func() { s.reviewWorktreeRequest(t, r) })
	})
}

func (s *app) reviewWorktreeRequest(t task, r application.WorktreeRequest) {
	s.reviewWorktreeBatch(t, []application.WorktreeRequest{r})
}

// New services share the normal multi-service form. The existing single
// module form handles one addition to an already attached service at a time.
func (s *app) reviewWorktreeBatch(t task, items []application.WorktreeRequest) {
	if s.busy || len(items) == 0 || worktreeOwner(t) != worktreeOwner(s.taskUnit.currentTask()) {
		return
	}
	for _, r := range items {
		if !slices.Contains(s.worktreeRequestsFor(t), r) {
			return
		}
	}
	defer s.refreshDesktop()
	used := taskUsedServiceIDs(t)
	first := items[0]
	if used[first.ServiceID] {
		s.openTaskAppendModules(t, first.ServiceID)
		state := s.workspaceUnit.state.workspaceAppend
		if state == nil || state.mode != "modules" || state.serviceID != first.ServiceID {
			return
		}
		for _, module := range state.moduleOptions {
			if module.ID == first.ModuleID {
				s.selectTaskAppendConfiguredModule(state, module)
				state.requestIDs = []string{first.ID}
				state.requestsRemaining = len(s.worktreeRequestsFor(t)) - len(state.requestIDs)
				return
			}
		}
	} else {
		s.openTaskAppendServices(t)
		state := s.workspaceUnit.state.workspaceAppend
		if state == nil || state.mode != "services" {
			return
		}
		wanted := make(map[[2]string]bool)
		valid := true
		for _, r := range items {
			if used[r.ServiceID] {
				continue
			}
			if !state.selectedServices[r.ServiceID] {
				s.toggleTaskAppendService(r.ServiceID)
			}
			if state.moduleData[r.ServiceID][r.ModuleID] == nil {
				valid = false
				break
			}
			wanted[[2]string{r.ServiceID, r.ModuleID}] = true
			state.requestIDs = append(state.requestIDs, r.ID)
		}
		if valid && len(state.requestIDs) > 0 {
			for service := range state.selectedServices {
				for _, id := range slices.Clone(state.moduleOrder[service]) {
					if !wanted[[2]string{service, id}] {
						s.removeTaskAppendModule(service, id)
					}
				}
			}
			state.activeServiceID = first.ServiceID
			state.requestsRemaining = len(s.worktreeRequestsFor(t)) - len(state.requestIDs)
			return
		}
	}
	s.workspaceUnit.state.workspaceAppend = nil
	s.lastError = "服务或模块已变化，请刷新后重试。"
}
