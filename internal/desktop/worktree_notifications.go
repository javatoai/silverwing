package desktop

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/ui"
)

type worktreeNotice struct {
	owner     application.WorktreeOwner
	id, title string
	items     []application.WorktreeRequest
	shown     bool
}

type worktreeNotices struct {
	root, profile, config string
	revision              uint64
	stop                  context.CancelFunc
	scanning, rescan      bool
	lastScan              time.Time
	batches               map[string]*worktreeNotice
	order, closeIDs       []string
}

func (s *app) applyWorktreeNotices(n *worktreeNotices, result map[application.WorktreeOwner][]application.WorktreeRequest) {
	if s.workspaceUnit.state.worktreeNotices != n {
		return
	}
	next := make(map[string]*worktreeNotice)
	var order []string
	for _, t := range s.taskUnit.state.tasks {
		if t.archived {
			continue
		}
		owner := worktreeOwner(t)
		items, ok := result[owner]
		if !ok {
			// A transient read failure is not a dismissal or a new request.
			for _, key := range n.order {
				b := n.batches[key]
				if b.owner == owner {
					next[key] = b
					order = append(order, key)
				}
			}
			continue
		}
		if inbox := s.workspaceUnit.state.worktreeInbox; inbox != nil && inbox.owner == owner {
			// Invalidate even a read already queued on the UI thread. A dismissal
			// must finish, and will remove only its own ID from these live rows.
			if inbox.cancel != nil && !inbox.dismissing {
				inbox.cancel()
				inbox = &worktreeInbox{owner: owner, updated: t.updated, config: s.snapshot.ConfigJSON}
				s.workspaceUnit.state.worktreeInbox = inbox
			}
			inbox.items, inbox.loaded = items, true
		}
		for _, p := range items {
			id := "worktree-" + taskNavigationKey(t) + "-" + firstNonEmpty(p.BatchID, p.ID)
			b := next[id]
			if b == nil {
				b = n.batches[id]
				if b == nil || b.owner != owner {
					b = &worktreeNotice{id: id, owner: owner}
				}
				b.title = firstNonEmpty(t.title, t.id)
				b.items = nil
				next[id] = b
				order = append(order, id)
			}
			b.items = append(b.items, p)
		}
	}
	for id, old := range n.batches {
		if old.shown && next[id] != old {
			n.closeIDs = append(n.closeIDs, id)
		}
	}
	n.batches, n.order = next, order
}

func (s *app) renderWorktreeNotifications() {
	n := s.workspaceUnit.state.worktreeNotices
	if n == nil {
		return
	}
	c := ui.Current()
	for _, id := range n.closeIDs {
		c.CloseToast(id)
	}
	n.closeIDs = nil
	for _, id := range n.order {
		b := n.batches[id]
		if b.shown || len(b.items) == 0 {
			continue
		}
		b.shown = true
		first := b.items[0]
		target := first.ServiceID
		if first.ModuleID != "" && first.ModuleID != "default" && first.ModuleID != target {
			target += ":" + first.ModuleID
		}
		if len(b.items) > 1 {
			target += fmt.Sprintf(" 等 %d 个工作区", len(b.items))
		}
		description := b.title + " · " + target
		if first.ReviewReason != "" {
			description += "\n" + first.ReviewReason
		}
		if reason := strings.Join(strings.Fields(first.Reason), " "); reason != "" {
			description += "\n" + reason
		}
		c.AddToast(ui.Toast{ID: b.id, Title: "Codex 申请添加工作区", Description: description, ContentMaxHeight: 140,
			Action: "查看申请", Type: "info", Timeout: 30 * time.Second, OnAction: func() {
				if s.workspaceUnit.state.worktreeNotices == n && n.batches[b.id] == b {
					s.openWorktreeNotice(b.owner, b.items)
				}
			}})
	}
}

func (s *app) openWorktreeNotice(owner application.WorktreeOwner, items []application.WorktreeRequest) {
	defer s.refreshDesktop()
	idx := slices.IndexFunc(s.taskUnit.state.tasks, func(t task) bool { return !t.archived && worktreeOwner(t) == owner })
	if idx < 0 || len(items) == 0 {
		s.lastError = "申请所属任务已变化，请刷新后重试。"
		return
	}
	if s.busy || s.loading || s.dialogOpen || s.workspaceUnit.state.workspaceAppend != nil {
		s.lastMessage = "请先完成当前操作。申请保留在「任务分支」。"
		return
	}
	all := s.pendingWorktreeRequestsFor(s.taskUnit.state.tasks[idx])
	if len(all) == 0 {
		all = items
	}
	if !s.prepareTaskContentTab(0) || s.page == "settings" && !s.leaveSettingsInstructionEditor() {
		return
	}
	if !s.selectTaskIndex(idx) {
		return
	}
	t := s.taskUnit.currentTask()
	if worktreeOwner(t) != owner {
		return
	}
	if s.workspaceUnit.state.workspaceHistory != nil {
		s.dismissWorkspaceHistory()
	}
	s.page, s.initialGenbuRoute, s.taskTabExplicit = "tasks", false, true
	if list := s.taskIndexBrowsingFor(false); list.search != "" && !slices.Contains(s.taskIndexRows(false), idx) {
		s.clearTaskIndexSearch(list)
	}
	s.activateTaskContentTab(0)
	// Keep all pending rows accessible when a batch spans different forms.
	s.workspaceUnit.state.worktreeInbox = &worktreeInbox{owner: owner, updated: t.updated, config: s.snapshot.ConfigJSON, items: all, loaded: true}
	s.reviewWorktreeBatch(t, items)
}
