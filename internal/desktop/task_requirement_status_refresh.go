package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"
	"silverwing-go/internal/process"
)

type taskRequirementStatusTarget struct {
	id, path, createdAt, url string
}

func taskRequirementStatusTargetFor(item task) taskRequirementStatusTarget {
	return taskRequirementStatusTarget{item.id, item.path, item.createdAt, strings.TrimSpace(item.requirementURL)}
}

type taskRequirementStatusValue struct {
	target    taskRequirementStatusTarget
	status    *string
	fetchedAt int64
}

type taskStatusRefreshMode uint8

const (
	taskStatusManual taskStatusRefreshMode = iota
	taskStatusRestore
	taskStatusBackground
)

type taskRequirementStatusRefresh struct {
	mode               taskStatusRefreshMode
	manualAfterRestore bool
	lease              *asyncjob.Lease
	targets            []taskRequirementStatusTarget
	identity           requirementListIdentity
	identityContext    requirementIdentityContext
	taskRoot           string
}

type taskRequirementStatusRefreshState struct {
	current          *taskRequirementStatusRefresh
	startupAttempted bool
	lastRemoteRead   time.Time
	values           map[string]taskRequirementStatusValue
	projection       requirementStatusProjection
	message, failure string
	window           requirementRefreshWindow
}

func (state *taskRequirementStatusRefreshState) manualRefreshRunning() bool {
	return state.current != nil && (state.current.mode == taskStatusManual || state.current.manualAfterRestore)
}

// Wait for the account already confirmed by the startup identity job. A page
// switch or repaint must not kick off another round of network requests.
func (s *app) observeTaskRequirementStatuses() {
	state := &s.requirementUnit.state.taskStatusRefresh
	if s.loading || state.startupAttempted || state.current != nil || s.backend == nil || len(s.taskUnit.state.tasks) == 0 {
		return
	}
	account := s.requirementUnit.state.requirementIdentityJobs
	if account == nil || !account.confirmed || account.state != application.RequirementIdentityAuthenticated || account.identity == "" {
		return
	}
	state.startupAttempted = true
	s.startTaskStatusRead(taskStatusRestore)
}

func (s *app) startTaskRequirementStatusRefresh() {
	state := &s.requirementUnit.state.taskStatusRefresh
	if s.backend == nil || state.manualRefreshRunning() {
		return
	}
	state.message, state.failure = "", ""
	if state.current != nil {
		// Keep the local fallback even when the user clicks immediately on startup.
		if state.current.mode == taskStatusRestore {
			state.current.manualAfterRestore = true
			return
		}
		state.current.lease.Cancel()
		state.current = nil
	}
	s.startTaskStatusRead(taskStatusManual)
}

func (s *app) startTaskStatusRead(mode taskStatusRefreshMode) {
	state := &s.requirementUnit.state.taskStatusRefresh
	targets := make([]taskRequirementStatusTarget, 0, len(s.taskUnit.state.tasks))
	seen := make(map[string]bool)
	var urls []string
	for _, item := range s.taskUnit.state.tasks {
		if mode == taskStatusBackground && item.archived {
			continue
		}
		target := taskRequirementStatusTargetFor(item)
		if target.id == "" || target.url == "" {
			continue
		}
		targets = append(targets, target)
		if !seen[target.url] {
			seen[target.url] = true
			urls = append(urls, target.url)
		}
	}
	if len(targets) == 0 {
		if mode == taskStatusManual {
			state.message = "当前工作区没有关联需求的任务"
		}
		return
	}
	window := state.window
	if s.win != nil {
		window = s.win
	}
	if window == nil || window.IsDestroyed() {
		if mode == taskStatusManual {
			state.failure = "需求状态刷新窗口不可用，请重试"
		}
		return
	}
	jobs := &s.requirementUnit.state.batchJobs
	lease, err := jobs.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return
	}
	request := &taskRequirementStatusRefresh{
		mode: mode, lease: lease, targets: targets, identity: s.currentRequirementListIdentity(),
		identityContext: s.currentRequirementIdentityContext(), taskRoot: s.configString("taskRoot"),
	}
	state.current = request
	if mode != taskStatusRestore {
		state.lastRemoteRead = time.Now()
	}
	payload := s.bindRequirementAccount(map[string]any{"urls": urls})
	if mode == taskStatusRestore {
		payload["cacheOnly"] = true
	}
	backend := s.backend
	go func() {
		var err error
		defer func() {
			lease.Cancel()
			if process.IsCleanupFailure(err) {
				lease.Complete(err)
			} else {
				lease.Complete(nil)
			}
		}()
		var statuses application.RequirementStatuses
		// Independent read-only jobs must not queue editing and navigation
		// behind a slow Meegle request.
		result, err := backend.Dispatch(lease.Context(), application.Action{Kind: "requirements.statuses", Payload: payload})
		if err == nil {
			statuses, err = application.ResultData[application.RequirementStatuses](result)
		}
		jobs.Post(func(apply func()) bool {
			if window.IsDestroyed() {
				return false
			}
			window.Update(apply)
			return true
		}, func() {
			if state.current != request {
				return
			}
			s.finishTaskRequirementStatusRefresh(request, statuses, err)
			s.refreshDesktop()
		})
	}()
}

func (s *app) finishTaskRequirementStatusRefresh(request *taskRequirementStatusRefresh, statuses application.RequirementStatuses, err error) {
	state := &s.requirementUnit.state.taskStatusRefresh
	if state.current != request {
		return
	}
	manual := state.manualRefreshRunning()
	state.current = nil
	if request.identity != s.currentRequirementListIdentity() || request.identityContext != s.currentRequirementIdentityContext() ||
		request.taskRoot != s.configString("taskRoot") {
		if manual {
			state.failure = "工作区或 Meegle 账号已变化，请重新刷新需求状态"
		}
		state.startupAttempted = false
		return
	}
	nextMode := taskStatusBackground
	if request.manualAfterRestore {
		nextMode = taskStatusManual
	}
	if err != nil {
		var changed *application.RequirementIdentityChangedError
		if errors.As(err, &changed) {
			s.applyRequirementListIdentityFailure(changed.Snapshot, err)
		} else if request.mode == taskStatusRestore {
			s.startTaskStatusRead(nextMode)
			return
		}
		if manual {
			state.failure = fmt.Sprintf("需求状态刷新失败（成功 0 个，失败 %d 个）：%s", len(request.targets), err)
		}
		return
	}
	results := make(map[string]application.RequirementStatusResult, len(statuses.Items))
	for _, result := range statuses.Items {
		results[result.URL] = result
	}
	if state.values == nil {
		state.values = make(map[string]taskRequirementStatusValue)
	}
	var succeeded, failed, unsaved int
	changed := false
	projection, listChanged := s.requirementStatuses(), false
	var firstFailure string
	for _, target := range request.targets {
		item := s.taskUnit.taskByID(target.id)
		if taskRequirementStatusTargetFor(item) != target {
			continue
		}
		result := results[target.url]
		status := strings.TrimSpace(result.Status)
		if status == "" || result.Error != "" || result.FetchedAt <= 0 {
			failed++
			firstFailure = firstNonEmpty(firstFailure, result.Error, "Meegle 未返回状态")
			continue
		}
		previous := s.taskRequirementMetadataFor(item).Metadata
		statusAt := result.FetchedAt
		if previous.Status == nil || previous.statusTime() <= statusAt {
			listChanged = projection.remember(target.url, status, statusAt) || listChanged
		}
		if evidence, ok := projection.items[requirementLinkedKey(target.url)]; ok && evidence.fetchedAt >= statusAt {
			status, statusAt = evidence.status, evidence.fetchedAt
		}
		if previous.Status == nil || previous.statusTime() <= statusAt {
			changed = changed || previous.Status == nil || *previous.Status != status
			state.values[target.id] = taskRequirementStatusValue{target, &status, statusAt}
		}
		if result.CacheError != "" {
			unsaved++
			firstFailure = firstNonEmpty(firstFailure, result.CacheError)
		}
		succeeded++
	}
	if changed {
		s.taskUnit.state.metadataRevision++
	}
	if listChanged {
		s.projectRequirementStatuses(projection)
	}
	if request.mode == taskStatusRestore {
		s.startTaskStatusRead(nextMode)
		return
	}
	if request.mode == taskStatusBackground {
		return
	}
	switch {
	case unsaved > 0:
		state.failure = fmt.Sprintf("需求状态刷新完成（成功 %d 个，失败 %d 个，%d 个未保存）：%s", succeeded, failed, unsaved, firstFailure)
	case failed > 0:
		state.failure = fmt.Sprintf("需求状态刷新完成（成功 %d 个，失败 %d 个）：%s", succeeded, failed, firstFailure)
	case succeeded > 0:
		state.message = fmt.Sprintf("已刷新 %d 个任务的需求状态", succeeded)
	default:
		state.message = "待刷新的任务关联已变更"
	}
}

func (s *app) retireOlderTaskRequirementStatus(taskID string, metadata requirementMetadata) {
	values := s.requirementUnit.state.taskStatusRefresh.values
	if latest, ok := values[taskID]; ok && metadata.Status != nil && metadata.statusTime() > latest.fetchedAt && !metadata.Stale {
		delete(values, taskID)
		s.taskUnit.state.metadataRevision++
	}
}

func (s *app) invalidateTaskRequirementStatusRefresh() {
	state := &s.requirementUnit.state.taskStatusRefresh
	state.startupAttempted = false
	state.lastRemoteRead = time.Time{}
	state.projection = requirementStatusProjection{}
	if state.current != nil {
		state.current.lease.Cancel()
		state.current = nil
	}
	if len(state.values) > 0 {
		clear(state.values)
		s.taskUnit.state.metadataRevision++
	}
	state.message, state.failure = "", ""
}

func (s *app) renderTaskRequirementStatusNotifications() {
	state := &s.requirementUnit.state.taskStatusRefresh
	title := ""
	if state.manualRefreshRunning() {
		title = "正在刷新全部需求状态…"
	}
	s.operationNotifications.progress("task-requirement-status-progress", title, "", "", nil)
	s.operationNotifications.present("task-requirement-status", &state.message, &state.failure)
}
