package desktop

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

const taskRequirementCommentSyncSuccessDuration = 4 * time.Second

type taskRequirementCommentSyncView struct {
	cancel           context.CancelFunc
	done             <-chan struct{}
	tasks            map[string]*taskRequirementCommentSyncNotice
	inlineFailureKey string
}

type taskRequirementCommentSyncNotice struct {
	status       application.TaskRequirementCommentSyncStatus
	failure      string
	successUntil time.Time
}

func (s *app) startTaskRequirementCommentSync() {
	backend, ok := s.backend.(application.TaskRequirementCommentSyncBackend)
	if !ok || s.win == nil || s.taskUnit.state.requirementCommentSync != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.taskUnit.state.requirementCommentSync = &taskRequirementCommentSyncView{cancel: cancel, done: done}
	window, changes := s.win, backend.TaskRequirementCommentSyncChanges()
	backend.StartTaskRequirementCommentSync()
	s.observeTaskRequirementCommentSync()
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case _, open := <-changes:
				if !open || window.IsDestroyed() {
					return
				}
				s.postDesktop(window, func() {
					if ctx.Err() == nil && !window.IsDestroyed() {
						s.observeTaskRequirementCommentSync()
					}
				})
			}
		}
	}()
}

func (s *taskController) stopTaskRequirementCommentSync() {
	if view := s.state.requirementCommentSync; view != nil && view.cancel != nil {
		view.cancel()
	}
}

func (s *app) closeTaskRequirementCommentSync(ctx context.Context) error {
	s.taskUnit.stopTaskRequirementCommentSync()
	if backend, ok := s.backend.(application.TaskRequirementCommentSyncBackend); ok {
		if err := backend.CloseTaskRequirementCommentSync(ctx); err != nil {
			return err
		}
	}
	if view := s.taskUnit.state.requirementCommentSync; view != nil && view.done != nil {
		select {
		case <-view.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func taskRequirementCommentStatus(backend application.TaskRequirementCommentSyncBackend, item task) application.TaskRequirementCommentSyncStatus {
	if item.path == "" || item.createdAt == "" {
		return application.TaskRequirementCommentSyncStatus{}
	}
	status := backend.TaskRequirementCommentSyncStatus(item.path, item.createdAt)
	if status.State != "conflict" && !sameRequirementReaderLink(status.RequirementURL, item.requirementURL) {
		return application.TaskRequirementCommentSyncStatus{}
	}
	return status
}

func taskRequirementCommentSyncNeedsAttention(state string) bool {
	switch state {
	case "failed", "uncertain", "conflict", "blocked":
		return true
	default:
		return false
	}
}

func (s *app) canRetryTaskRequirementCommentSync(item task) bool {
	backend, ok := s.backend.(application.TaskRequirementCommentSyncBackend)
	if !ok || item.path == "" || item.createdAt == "" || domain.ParseFeishuWorkItemLink(item.requirementURL) == nil {
		return false
	}
	state := taskRequirementCommentStatus(backend, item).State
	return state != "pending" && state != "syncing"
}

func (s *app) retryTaskRequirementCommentSync(item task) {
	backend, ok := s.backend.(application.TaskRequirementCommentSyncBackend)
	current := s.taskUnit.taskByID(item.id)
	if !ok || current.id == "" || current.path != item.path || current.createdAt != item.createdAt ||
		current.requirementURL != item.requirementURL || !s.canRetryTaskRequirementCommentSync(current) {
		return
	}
	previous := taskRequirementCommentStatus(backend, current)
	if err := backend.RetryTaskRequirementCommentSync(item.path, item.createdAt); err != nil {
		s.lastError = taskRequirementCommentSyncFailure(item, err.Error())
		return
	}
	if view := s.taskUnit.state.requirementCommentSync; view != nil {
		if view.tasks == nil {
			view.tasks = make(map[string]*taskRequirementCommentSyncNotice)
		}
		// The worker may finish a no-op retry before we observe its queued state.
		previous.State, previous.RequirementURL = "pending", item.requirementURL
		view.tasks[taskNavigationKey(item)] = &taskRequirementCommentSyncNotice{status: previous}
	}
	s.observeTaskRequirementCommentSync()
}

func taskRequirementCommentSyncFailure(item task, reason string) string {
	message := "需求评论同步未完成 · " + item.title
	if reason = strings.TrimSpace(reason); reason != "" {
		message += "\n" + reason
	}
	return message
}

// The backend signals changes on a coalescing channel. Sample all current
// tasks, including a task just added to a refreshed snapshot.
func (s *app) observeTaskRequirementCommentSync() {
	view := s.taskUnit.state.requirementCommentSync
	backend, ok := s.backend.(application.TaskRequirementCommentSyncBackend)
	if view == nil || !ok {
		return
	}
	next := make(map[string]*taskRequirementCommentSyncNotice)
	var published []string
	for _, item := range s.taskUnit.state.tasks {
		status := taskRequirementCommentStatus(backend, item)
		if status.State == "" {
			continue
		}
		key := taskNavigationKey(item)
		previous := view.tasks[key]
		if previous != nil && previous.status == status {
			next[key] = previous
			continue
		}
		notice := &taskRequirementCommentSyncNotice{status: status}
		if taskRequirementCommentSyncNeedsAttention(status.State) {
			notice.failure = taskRequirementCommentSyncFailure(item, status.Message)
		} else if status.State == "synced" && previous != nil &&
			sameRequirementReaderLink(previous.status.RequirementURL, status.RequirementURL) &&
			(previous.status.State != status.State || previous.status.Revision != status.Revision) {
			notice.successUntil = time.Now().Add(taskRequirementCommentSyncSuccessDuration)
		}
		next[key] = notice
		if status.Revision != 0 && sameRequirementReaderLink(status.RequirementURL, item.requirementURL) &&
			(previous == nil || previous.status.Revision != status.Revision || previous.status.RequirementURL != status.RequirementURL) {
			published = append(published, status.RequirementURL)
		}
	}
	view.tasks = next
	if len(published) != 0 {
		s.refreshTaskRequirementCommentReaders(published)
	}
}

func (s *app) refreshTaskRequirementCommentReaders(links []string) {
	var visible *requirementReaderState
	jobs := s.requirementUnit.state.requirementContentJobs
	for key, reader := range s.requirementUnit.state.requirementReaders {
		for _, link := range links {
			if sameRequirementReaderLink(reader.url, link) {
				reader.commentsDirty, reader.commentsError = true, ""
				s.retireRequirementReaderRequest(reader, "requirements.comments")
				if jobs != nil && key == jobs.visible {
					visible = reader
				}
				break
			}
		}
	}
	if visible != nil {
		s.requestRequirementContent(visible, true, true)
	}
}

func (s *app) taskRequirementCommentNotice(item task) *taskRequirementCommentSyncNotice {
	view := s.taskUnit.state.requirementCommentSync
	if view == nil {
		return nil
	}
	notice := view.tasks[taskNavigationKey(item)]
	if notice != nil && (notice.status.State == "conflict" || sameRequirementReaderLink(notice.status.RequirementURL, item.requirementURL)) {
		return notice
	}
	return nil
}

type taskRequirementLinkStatus struct {
	state, reason string
	retry         bool
	successUntil  time.Time
}

func (s *app) renderTaskRequirementLinkRow(p palette, item task, copyKey string, headerVisible bool) {
	c := ui.Current()
	changes := s.desktopState().changes
	status := ui.NewMemo(func() taskRequirementLinkStatus {
		changes.Get()
		notice := s.taskRequirementCommentNotice(item)
		if notice == nil {
			return taskRequirementLinkStatus{}
		}
		return taskRequirementLinkStatus{
			state: notice.status.State, reason: strings.TrimSpace(notice.status.Message),
			retry: taskRequirementCommentSyncNeedsAttention(notice.status.State) &&
				sameRequirementReaderLink(notice.status.RequirementURL, item.requirementURL),
			successUntil: notice.successUntil,
		}
	})
	if headerVisible {
		if view := s.taskUnit.state.requirementCommentSync; view != nil {
			key := taskNavigationKey(item)
			if view.inlineFailureKey != key {
				view.inlineFailureKey = key
				c.Post(s.refreshDesktop)
			}
			ui.OnCleanup(func() {
				if view.inlineFailureKey == key {
					view.inlineFailureKey = ""
					c.Post(s.refreshDesktop)
				}
			})
		}
	}

	ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(5), style.Align(style.Center)).Children(func() {
		s.renderRequirementURLLink(p, item.id, item.requirementURL, 12)
		if copyKey != "" {
			iconButton(copyKey, "copy", "复制需求链接", p).Style(style.NoShrink(true)).
				OnClick(func() { s.copyTextToClipboard(c, item.requirementURL, "已复制需求链接") })
		}
		ui.DynamicOn(status.Get, func(current taskRequirementLinkStatus) {
			switch {
			case taskRequirementCommentSyncNeedsAttention(current.state):
				label("评论同步未完成", 11, p.danger).Style(style.NoShrink(true), style.NoWrap(true))
				if current.retry {
					ui.Button("重试同步").Key("retry-task-requirement-comment-sync").Style(style.Height(28), style.NoShrink(true)).
						OnClick(func() { s.retryTaskRequirementCommentSync(item); s.refreshDesktop() })
				}
			case current.state == "pending" || current.state == "syncing":
				label("评论同步中", 11, p.muted).Style(style.NoShrink(true), style.NoWrap(true))
			case current.state == "synced":
				if duration := time.Until(current.successUntil); duration > 0 {
					show := ui.NewSignal(true)
					ui.OnCleanup(c.After(duration, func() { show.Set(false) }))
					ui.Show(show, func() {
						label("评论已同步", 11, p.green).Style(style.NoShrink(true), style.NoWrap(true))
					})
				}
			}
		})
	})
	ui.Show(func() bool {
		current := status.Get()
		return current.reason != "" && taskRequirementCommentSyncNeedsAttention(current.state)
	}, func() {
		ui.Text(func() string { return status.Get().reason }).
			Style(style.FontSize(11), style.TextColor(p.danger), style.Width(style.Fill), style.MinWidth(0), style.Wrap(true)).Selectable()
	})
}

func (s *app) renderTaskRequirementCommentSyncNotifications() {
	view := s.taskUnit.state.requirementCommentSync
	if view == nil {
		return
	}
	const prefix = "task-requirement-comment-sync-"
	empty := ""
	inlineKey := view.inlineFailureKey
	for key, notice := range view.tasks {
		if key == inlineKey {
			// Closing a toast on navigation should not dismiss its underlying failure.
			failure := notice.failure
			s.operationNotifications.present(prefix+key, &empty, &empty)
			notice.failure = failure
			continue
		}
		s.operationNotifications.present(prefix+key, &empty, &notice.failure)
	}
	for scope := range s.operationNotifications.shown {
		if key, ok := strings.CutPrefix(scope, prefix); ok && view.tasks[key] == nil {
			s.operationNotifications.present(scope, &empty, &empty)
			delete(s.operationNotifications.shown, scope)
		}
	}
}
