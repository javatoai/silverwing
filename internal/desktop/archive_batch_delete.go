package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/systemtrash"
	"silverwing-go/internal/workspace"
)

type archiveBatchDeleteScope struct {
	home, taskRoot, configJSON, page string
}

type archiveBatchDeleteItem struct {
	Task            task
	Scope           taskMenuScope
	Preview         workspace.TaskDeletePreview
	Previewed       bool
	PreviewError    string
	ForceConfirmed  bool
	DiscardChanges  bool
	DeleteMaterials bool
	Status          string
	ResultText      string
}

type archiveBatchDeletePreviewJob struct {
	state      *archiveBatchDeleteState
	generation uint64
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{}
}

type archiveBatchDeleteState struct {
	Open, PreviewLoading, Running, ExternalWindowsClosed bool
	StopRequested, AdvancePending, Closed, Started       bool
	Scope                                                archiveBatchDeleteScope
	Items                                                []archiveBatchDeleteItem
	Queue                                                []string
	QueuePosition                                        int
	CurrentKey, Error, Summary                           string
	Generation                                           uint64
	PreviewJob                                           *archiveBatchDeletePreviewJob
	advanceScheduled                                     bool
}

var archiveBatchPreviewSequence atomic.Uint64

// openArchiveBatchDelete starts a session-only preview for the selected
// archived task incarnations. The caller supplies the list in execution order.
func (s *app) openArchiveBatchDelete(selected []task) {
	defer s.refreshDesktop()
	if s.page != "archive" || s.busy || s.backend == nil || len(selected) == 0 {
		return
	}
	if previous := s.taskUnit.state.archiveBatchDelete; previous != nil {
		if previous.Running {
			s.lastMessage = "批量删除仍在执行，请先停止后续任务。"
			return
		}
		if previous.PreviewJob != nil {
			select {
			case <-previous.PreviewJob.done:
				previous.PreviewJob = nil
			default:
				previous.PreviewJob.cancel()
				s.lastMessage = "正在取消上一次删除检查，请稍后重试。"
				return
			}
		}
	}

	items := make([]archiveBatchDeleteItem, 0, len(selected))
	seen := make(map[string]bool, len(selected))
	for _, candidate := range selected {
		key := archiveBatchTaskKey(candidate)
		if key == "" || seen[key] {
			continue
		}
		current := s.taskUnit.taskByID(candidate.id)
		if archiveBatchTaskKey(current) != key {
			continue
		}
		scope, valid := s.taskMenuScopeFor(current)
		if !valid || !scope.archived || scope.page != "archive" {
			continue
		}
		seen[key] = true
		items = append(items, archiveBatchDeleteItem{Task: current, Scope: scope, Status: "检查中"})
	}
	if len(items) == 0 {
		s.lastError = "所选归档任务已变化，请重新选择。"
		return
	}

	state := &archiveBatchDeleteState{
		Open:       true,
		Scope:      archiveBatchDeleteScope{home: s.snapshot.Home, taskRoot: s.configString("taskRoot"), configJSON: s.settingsUnit.state.configJSON, page: s.page},
		Items:      items,
		Generation: 1,
	}
	s.taskUnit.state.archiveBatchDelete = state
	s.startArchiveBatchDeletePreview(state)
}

func (s *app) startArchiveBatchDeletePreview(state *archiveBatchDeleteState) {
	if state == nil || !state.Open || state.Closed || s.backend == nil {
		return
	}
	update := taskContextUpdater(s.win, s.taskUnit.state.taskContextUpdate)
	if update == nil {
		state.Error = "删除检查暂不可用，请重新打开。"
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &archiveBatchDeletePreviewJob{state: state, generation: state.Generation, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	state.PreviewJob = job
	state.PreviewLoading = true
	state.Error = ""
	backend, window := s.backend, s.win
	snapshot := make([]archiveBatchDeleteItem, len(state.Items))
	copy(snapshot, state.Items)
	go s.runArchiveBatchDeletePreview(job, snapshot, backend, update, window)
}

func (s *app) runArchiveBatchDeletePreview(job *archiveBatchDeletePreviewJob, items []archiveBatchDeleteItem, backend application.Backend, update func(func()), window *mygo.Window) {
	defer func() {
		close(job.done)
		if window != nil && !window.IsDestroyed() {
			update(s.refreshDesktop)
		}
	}()
	for _, item := range items {
		if job.ctx.Err() != nil {
			return
		}
		if item.Previewed {
			continue
		}
		if err := waitForTaskMenuScope(job.ctx, update, func() bool {
			return s.archiveBatchDeletePreviewCurrent(job, item)
		}, func() bool { return window != nil && window.IsDestroyed() }); err != nil {
			if job.ctx.Err() != nil {
				return
			}
			if s.stopArchiveBatchPreviewForGlobalDrift(job, update, window) {
				return
			}
			if !s.deliverArchiveBatchDeletePreview(job, update, window, item, workspace.TaskDeletePreview{}, err) {
				return
			}
			continue
		}

		requestID := fmt.Sprint(archiveBatchPreviewSequence.Add(1))
		action := application.Action{Kind: "task.delete-risks", TaskID: item.Task.id, Path: item.Task.path,
			Payload: map[string]any{"taskDeleteCreatedAt": item.Task.createdAt, "taskDeleteRequestID": requestID}}
		action = taskMenuContextAction(action, item.Scope)
		if err := s.acquireBackend(job.ctx); err != nil {
			if job.ctx.Err() != nil {
				return
			}
			if !s.deliverArchiveBatchDeletePreview(job, update, window, item, workspace.TaskDeletePreview{}, err) {
				return
			}
			continue
		}
		result, err := backend.Dispatch(job.ctx, action)
		s.releaseBackend()
		if job.ctx.Err() != nil {
			return
		}
		if s.stopArchiveBatchPreviewForGlobalDrift(job, update, window) {
			return
		}
		var preview workspace.TaskDeletePreview
		if err == nil {
			preview, err = decodeArchiveBatchDeletePreview(result.Data)
			if err == nil && preview.Force.CanForce && (strings.TrimSpace(preview.Force.Guard) == "" || !archiveBatchSamePath(preview.Force.TaskPath, item.Task.path)) {
				err = errors.New("强制回收预检未能核对任务目录身份")
			}
		}
		if !s.deliverArchiveBatchDeletePreview(job, update, window, item, preview, err) {
			return
		}
	}
	update(func() {
		if s.archiveBatchDeleteJobCurrent(job) {
			state := job.state
			state.PreviewLoading = false
			s.refreshDesktop()
		}
	})
}

func archiveBatchSamePath(left, right string) bool {
	if strings.TrimSpace(left) == "" || strings.TrimSpace(right) == "" {
		return false
	}
	leftAbs, leftErr := filepath.Abs(filepath.Clean(strings.TrimSpace(left)))
	rightAbs, rightErr := filepath.Abs(filepath.Clean(strings.TrimSpace(right)))
	if leftErr != nil || rightErr != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(leftAbs, rightAbs)
	}
	return leftAbs == rightAbs
}

func (s *app) stopArchiveBatchPreviewForGlobalDrift(job *archiveBatchDeletePreviewJob, update func(func()), window *mygo.Window) bool {
	if window != nil && window.IsDestroyed() {
		job.cancel()
		return true
	}
	changed := make(chan bool, 1)
	update(func() {
		drift := s.archiveBatchDeleteJobCurrent(job) && !s.archiveBatchDeleteGlobalScopeCurrent(job.state)
		if drift {
			s.expireArchiveBatchPreview(job.state)
		}
		changed <- drift
	})
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case drift := <-changed:
			return drift
		case <-job.ctx.Done():
			return true
		case <-ticker.C:
			if window != nil && window.IsDestroyed() {
				job.cancel()
				return true
			}
		}
	}
}

func (s *app) expireArchiveBatchPreview(state *archiveBatchDeleteState) {
	state.Error = "页面或应用配置已变化，删除检查已停止。"
	state.PreviewLoading = false
	for index := range state.Items {
		item := &state.Items[index]
		if item.Status == "检查中" || item.Status == "等待检查" {
			item.Status = "已跳过：页面或应用配置已变化"
		}
	}
	if state.PreviewJob != nil {
		state.PreviewJob.cancel()
	}
	s.refreshDesktop()
}

func decodeArchiveBatchDeletePreview(value any) (workspace.TaskDeletePreview, error) {
	if value == nil {
		return workspace.TaskDeletePreview{}, errors.New("删除预检没有返回检查结果")
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return workspace.TaskDeletePreview{}, err
	}
	var preview workspace.TaskDeletePreview
	if err := json.Unmarshal(encoded, &preview); err != nil {
		return workspace.TaskDeletePreview{}, errors.New("删除预检结果格式无效")
	}
	return preview, nil
}

func (s *app) archiveBatchDeletePreviewCurrent(job *archiveBatchDeletePreviewJob, item archiveBatchDeleteItem) bool {
	if !s.archiveBatchDeleteJobCurrent(job) || !s.archiveBatchDeleteGlobalScopeCurrent(job.state) {
		return false
	}
	current := s.taskUnit.taskByID(item.Task.id)
	actual, valid := s.taskMenuScopeFor(current)
	return valid && actual == item.Scope && archiveBatchTaskKey(current) == archiveBatchTaskKey(item.Task)
}

func (s *app) archiveBatchDeleteJobCurrent(job *archiveBatchDeletePreviewJob) bool {
	return job != nil && job.ctx != nil && job.ctx.Err() == nil &&
		s.taskUnit.state.archiveBatchDelete == job.state && job.state != nil && job.state.Open && !job.state.Closed &&
		job.state.PreviewJob == job && job.state.Generation == job.generation
}

func (s *app) deliverArchiveBatchDeletePreview(job *archiveBatchDeletePreviewJob, update func(func()), window *mygo.Window, item archiveBatchDeleteItem, preview workspace.TaskDeletePreview, err error) bool {
	ack := make(chan struct{}, 1)
	update(func() {
		defer func() { ack <- struct{}{} }()
		if !s.archiveBatchDeleteJobCurrent(job) {
			return
		}
		if !s.archiveBatchDeletePreviewCurrent(job, item) {
			err = errTaskContextChanged
			preview = workspace.TaskDeletePreview{}
		}
		for index := range job.state.Items {
			current := &job.state.Items[index]
			if archiveBatchTaskKey(current.Task) != archiveBatchTaskKey(item.Task) {
				continue
			}
			current.Previewed = err == nil
			current.PreviewError = ""
			current.Preview = preview
			current.ForceConfirmed = false
			current.DiscardChanges = false
			current.DeleteMaterials = false
			if err != nil {
				current.PreviewError = err.Error()
				current.Status = "检查失败"
			} else {
				current.Status = archiveBatchPreviewStatus(*current)
			}
			break
		}
		s.refreshDesktop()
	})
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ack:
			return job.ctx.Err() == nil
		case <-job.ctx.Done():
			return false
		case <-ticker.C:
			if window != nil && window.IsDestroyed() {
				return false
			}
		}
	}
}

func (s *app) archiveBatchDeleteGlobalScopeCurrent(state *archiveBatchDeleteState) bool {
	if state == nil {
		return false
	}
	return s.page == state.Scope.page && s.snapshot.Home == state.Scope.home &&
		s.settingsUnit.state.configJSON == state.Scope.configJSON && s.configString("taskRoot") == state.Scope.taskRoot
}

func archiveBatchPreviewStatus(item archiveBatchDeleteItem) string {
	if !item.Previewed {
		return item.Status
	}
	if item.Preview.Force.CanForce {
		return "需确认强制回收"
	}
	if archiveBatchHasStatusFailure(item.Preview.Risks) || item.Preview.Force.Reason != "" {
		return "无法安全确认"
	}
	if archiveBatchHasOperationInProgress(item.Preview.Risks) || archiveBatchHasOperationInProgress(item.Preview.Force.Risks) {
		return "Git 操作进行中"
	}
	if item.Preview.Materials.CanDelete {
		return "可删除，可选删除资料"
	}
	return "可删除"
}

func archiveBatchHasStatusFailure(risks []domain.DeleteRisk) bool {
	for _, risk := range risks {
		if risk.StatusCheckError != nil {
			return true
		}
	}
	return false
}

func archiveBatchNeedsDiscardAck(preview workspace.TaskDeletePreview) bool {
	if preview.Force.CanForce {
		return false
	}
	for _, risk := range preview.Risks {
		if risk.StatusCheckError == nil {
			return true
		}
	}
	return false
}

func archiveBatchItemCanDelete(item archiveBatchDeleteItem) bool {
	if !item.Previewed || item.PreviewError != "" {
		return false
	}
	if item.Preview.Force.CanForce && (!item.ForceConfirmed || strings.TrimSpace(item.Preview.Force.Guard) == "") {
		return false
	}
	if (archiveBatchHasStatusFailure(item.Preview.Risks) || item.Preview.Force.Reason != "") && !item.ForceConfirmed {
		return false
	}
	if archiveBatchHasOperationInProgress(item.Preview.Risks) || archiveBatchHasOperationInProgress(item.Preview.Force.Risks) {
		return false
	}
	if archiveBatchNeedsDiscardAck(item.Preview) && !item.DiscardChanges {
		return false
	}
	if item.DeleteMaterials && (!item.Preview.Materials.CanDelete || strings.TrimSpace(item.Preview.Materials.Guard) == "") {
		return false
	}
	return true
}

func archiveBatchHasOperationInProgress(risks []domain.DeleteRisk) bool {
	for _, risk := range risks {
		if risk.OperationInProgress != nil && strings.TrimSpace(*risk.OperationInProgress) != "" {
			return true
		}
	}
	return false
}

func (s *app) archiveBatchDeleteCountReady(state *archiveBatchDeleteState) int {
	if state == nil {
		return 0
	}
	count := 0
	for _, item := range state.Items {
		if archiveBatchItemCanDelete(item) {
			count++
		}
	}
	return count
}

func (s *app) archiveBatchDeleteConfirmationEnabled(state *archiveBatchDeleteState) bool {
	return state != nil && state.Open && !state.Started && !state.PreviewLoading && !state.Running && !state.StopRequested &&
		state.ExternalWindowsClosed && s.archiveBatchDeleteCountReady(state) > 0 && !s.busy && s.archiveBatchDeleteGlobalScopeCurrent(state)
}

func (s *app) confirmArchiveBatchDelete() {
	state := s.taskUnit.state.archiveBatchDelete
	if !s.archiveBatchDeleteConfirmationEnabled(state) {
		return
	}
	state.Queue = nil
	state.QueuePosition = 0
	for index := range state.Items {
		item := &state.Items[index]
		if !item.Previewed || item.PreviewError != "" {
			item.Status = "已跳过：预检未通过"
			continue
		}
		if !archiveBatchItemCanDelete(*item) {
			item.Status = "已跳过：尚未完成本项确认"
			continue
		}
		item.Status = "等待回收"
		state.Queue = append(state.Queue, archiveBatchTaskKey(item.Task))
	}
	if len(state.Queue) == 0 {
		state.Error = "没有完成确认且通过检查的任务。"
		return
	}
	state.Running = true
	state.Started = true
	state.StopRequested = false
	state.AdvancePending = true
	state.CurrentKey = ""
	state.Summary = ""
	state.Error = ""
	s.refreshDesktop()
}

func (s *app) stopArchiveBatchDeleteQueue() {
	state := s.taskUnit.state.archiveBatchDelete
	if state == nil || !state.Running {
		return
	}
	state.StopRequested = true
	state.AdvancePending = true
	s.refreshDesktop()
}

// advanceArchiveBatchDelete starts at most one ordinary delete. Its completion
// marks the next item pending and leaves dispatch to a later UI-thread callback.
func (s *app) advanceArchiveBatchDelete() {
	state := s.taskUnit.state.archiveBatchDelete
	if state == nil || !state.Running || !state.AdvancePending || state.CurrentKey != "" || state.Closed {
		return
	}
	state.AdvancePending = false
	if state.StopRequested {
		s.finishArchiveBatchDeleteQueue(state, "已按要求停止后续任务。")
		return
	}
	if !s.archiveBatchDeleteGlobalScopeCurrent(state) {
		s.finishArchiveBatchDeleteQueue(state, "页面或应用配置已变化，已停止尚未开始的删除。")
		return
	}
	if s.busy {
		state.AdvancePending = true
		return
	}
	for state.QueuePosition < len(state.Queue) {
		key := state.Queue[state.QueuePosition]
		state.QueuePosition++
		index := s.archiveBatchDeleteItemIndex(state, key)
		if index < 0 {
			continue
		}
		item := &state.Items[index]
		current := s.taskUnit.taskByID(item.Task.id)
		actual, valid := s.taskMenuScopeFor(current)
		if !valid || actual != item.Scope || archiveBatchTaskKey(current) != key {
			item.Status = "已跳过：任务身份已变化"
			state.AdvancePending = true
			s.refreshDesktop()
			return
		}
		if !archiveBatchItemCanDelete(*item) {
			item.Status = "已跳过：确认状态已变化"
			state.AdvancePending = true
			s.refreshDesktop()
			return
		}
		if !state.ExternalWindowsClosed {
			item.Status = "已跳过：未确认外部窗口已关闭"
			state.AdvancePending = true
			s.refreshDesktop()
			return
		}
		requestID := fmt.Sprintf("archive-batch-%d-%d", state.Generation, state.QueuePosition)
		action := archiveBatchDeleteAction(*item, requestID)
		item.Status = "正在移入" + systemtrash.Label()
		state.CurrentKey = key
		scope := item.Scope
		s.dispatchTaskContextActionWithCompletion(action, &scope, func(result application.ActionResult, actionErr, refreshErr error) {
			s.completeArchiveBatchDeleteItem(state, key, result, actionErr, refreshErr)
		})
		return
	}
	s.finishArchiveBatchDeleteQueue(state, "所选任务处理完成。")
}

func archiveBatchDeleteAction(item archiveBatchDeleteItem, requestID string) application.Action {
	forceDiscard := item.DiscardChanges && !item.Preview.Force.CanForce
	payload := map[string]any{
		"forceDiscard":        forceDiscard,
		"forceGuard":          "",
		"deleteGuard":         item.Preview.Guard,
		"deleteMaterials":     item.DeleteMaterials,
		"materialsGuard":      item.Preview.Materials.Guard,
		"taskDeleteCreatedAt": item.Task.createdAt,
		"taskDeleteRequestID": requestID,
	}
	if item.ForceConfirmed {
		payload["forceGuard"] = item.Preview.Force.Guard
	}
	return application.Action{Kind: "task.delete", TaskID: item.Task.id, Path: item.Task.path, Payload: payload}
}

func (s *app) archiveBatchDeleteItemIndex(state *archiveBatchDeleteState, key string) int {
	for index := range state.Items {
		if archiveBatchTaskKey(state.Items[index].Task) == key {
			return index
		}
	}
	return -1
}

func (s *app) completeArchiveBatchDeleteItem(state *archiveBatchDeleteState, key string, result application.ActionResult, actionErr, refreshErr error) {
	if state == nil || state != s.taskUnit.state.archiveBatchDelete || state.Closed {
		return
	}
	index := s.archiveBatchDeleteItemIndex(state, key)
	if index < 0 {
		state.CurrentKey = ""
		state.AdvancePending = true
		return
	}
	item := &state.Items[index]
	state.CurrentKey = ""
	switch {
	case actionErr != nil:
		item.Status = "失败：" + actionErr.Error()
	case strings.HasPrefix(result.Message, application.TaskDeleteCleanupWarningMessage):
		item.Status = "已回收，工作区登记待清理"
		item.ResultText = result.Text
	default:
		item.Status = "已移入" + systemtrash.Label()
	}
	if actionErr == nil && (strings.HasPrefix(result.Message, application.TaskDeleteCleanupWarningMessage) || s.taskUnit.taskByID(item.Task.id).id == "") {
		selection := s.taskIndexBrowsingFor(true).archiveBatchSelected
		delete(selection, archiveBatchTaskKey(item.Task))
	}
	if refreshErr != nil {
		state.StopRequested = true
		state.Error = "刷新归档任务失败，已停止后续删除：" + refreshErr.Error()
		if actionErr == nil {
			item.Status = "结果待核实：刷新归档失败"
			item.ResultText = refreshErr.Error()
		}
	}
	if !s.archiveBatchDeleteGlobalScopeCurrent(state) {
		state.StopRequested = true
		state.Error = "页面或应用配置已变化，已停止尚未开始的删除。"
	}
	state.AdvancePending = true
	s.refreshDesktop()
}

func (s *app) finishArchiveBatchDeleteQueue(state *archiveBatchDeleteState, summary string) {
	if state == nil {
		return
	}
	state.Running = false
	state.StopRequested = false
	state.AdvancePending = false
	state.CurrentKey = ""
	state.Queue = nil
	state.QueuePosition = 0
	for index := range state.Items {
		if state.Items[index].Status == "等待回收" {
			state.Items[index].Status = "已跳过：" + firstNonEmpty(strings.TrimSpace(summary), "未执行")
		}
	}
	state.Summary = archiveBatchDeleteSummary(state)
	if strings.TrimSpace(summary) != "" && strings.TrimSpace(summary) != "所选任务处理完成。" {
		state.Summary += " · " + summary
	}
	if state.Error != "" {
		state.Summary += " · " + state.Error
	}
	s.refreshDesktop()
}

func (s *app) closeArchiveBatchDeleteDialog() {
	state := s.taskUnit.state.archiveBatchDelete
	if state == nil || state.Running {
		return
	}
	state.Open = false
	if state.PreviewJob != nil {
		state.PreviewLoading = false
		state.PreviewJob.cancel()
	}
	s.refreshDesktop()
}

func (s *app) observeArchiveBatchDelete() {
	state := s.taskUnit.state.archiveBatchDelete
	if state == nil {
		return
	}
	if state.PreviewJob != nil {
		select {
		case <-state.PreviewJob.done:
			state.PreviewJob = nil
			state.PreviewLoading = false
		default:
		}
	}
	if state.Closed {
		return
	}
	if state.Running && !state.Open {
		// Escape or backdrop dismissal must not hide an active deletion queue.
		state.Open = true
	}
	if !state.Open && state.PreviewJob != nil {
		state.PreviewLoading = false
		state.PreviewJob.cancel()
	}
	if state.Open && state.PreviewLoading && !s.archiveBatchDeleteGlobalScopeCurrent(state) {
		s.expireArchiveBatchPreview(state)
	}
	if state.Running {
		if !s.archiveBatchDeleteGlobalScopeCurrent(state) {
			state.StopRequested = true
			if state.CurrentKey == "" {
				state.AdvancePending = true
			}
		}
	}
	if !state.Open && !state.Running && state.PreviewJob == nil {
		s.taskUnit.state.archiveBatchDelete = nil
		return
	}
	s.scheduleArchiveBatchDeleteAdvance(state)
}

func (s *app) scheduleArchiveBatchDeleteAdvance(state *archiveBatchDeleteState) {
	window := s.win
	if window == nil || window.IsDestroyed() || state.advanceScheduled ||
		!state.Running || !state.AdvancePending || state.CurrentKey != "" ||
		s.busy && !state.StopRequested {
		return
	}
	state.advanceScheduled = true
	s.postDesktop(window, func() {
		state.advanceScheduled = false
		if s.taskUnit.state.archiveBatchDelete == state && !window.IsDestroyed() {
			s.advanceArchiveBatchDelete()
		}
	})
}

func (s *app) stopArchiveBatchDelete() {
	state := s.taskUnit.state.archiveBatchDelete
	if state == nil {
		return
	}
	state.Closed = true
	state.Open = false
	state.StopRequested = true
	if state.PreviewJob != nil {
		state.PreviewLoading = false
		state.PreviewJob.cancel()
	}
}

func (s *app) drainArchiveBatchDelete(ctx context.Context) error {
	state := s.taskUnit.state.archiveBatchDelete
	if state == nil || state.PreviewJob == nil {
		return nil
	}
	select {
	case <-state.PreviewJob.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("等待批量删除预检结束：%w", ctx.Err())
	}
}

func (s *app) renderArchiveBatchDelete(p palette) {
	state := s.taskUnit.state.archiveBatchDelete
	if state == nil || !state.Open || state.Closed {
		return
	}
	size := ui.Current().Size()
	changed := s.desktopState().changes
	open := ui.NewSignal(true)
	externalClosed := s.lifecycleCheckboxValue(&state.ExternalWindowsClosed, changed)
	running := func() bool { changed.Get(); return state.Running }
	previewLoading := func() bool { changed.Get(); return state.PreviewLoading }
	close := func() {
		if s.taskUnit.state.archiveBatchDelete == state && !state.Running {
			open.Set(false)
		}
	}
	ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
		lifecyclePanel(p, backdrop, panel, "archive-batch-delete-dialog",
			func() style.Length { return style.Px(max(1, min(920, size.Get().Width-48))) },
			func() style.Length { return style.Px(max(1, min(760, size.Get().Height-48))) },
		)
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			icon("delete", 18, p.danger)
			label(fmt.Sprintf("删除所选归档任务（%d）", len(state.Items)), 17, p.text).Style(style.FontWeight(600), style.Grow(1))
		})
		label("任务目录和工作区将移入系统"+systemtrash.Label()+"，本地与远程分支保留。任务资料目录默认保留，未完成逐项确认的任务会跳过。", 12, p.text).Style(style.Wrap(true))
		ui.Box().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(9), style.Background(p.amberBg), style.BorderWidth(1), style.BorderColor(p.line)).Children(func() {
			label("请先关闭 Codex、IDE 和文件管理器中打开的相关任务或目录。正在使用的文件可能导致回收失败。", 11, p.danger).Style(style.Wrap(true))
		})
		ui.Checkbox(externalClosed, "我已关闭上述外部窗口和文件夹").Key("archive-batch-delete-external").Style(style.Width(style.Fill)).Disabled(running)
		ui.Show(previewLoading, func() {
			ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
				ui.Spinner().Style(style.Width(15), style.Height(15), style.TextColor(p.blue)).Label("检查中")
				label("正在逐项检查工作区和资料目录…", 12, p.muted)
			})
		})
		ui.Show(func() bool {
			changed.Get()
			return !state.PreviewLoading && !state.Running && !state.Started &&
				s.archiveBatchDeleteGlobalScopeCurrent(state) && s.archiveBatchDeleteHasPreviewFailures(state)
		}, func() {
			action("archive-batch-delete-retry-preview", "refresh", "重新检查失败项", p, false).
				OnClick(s.archiveBatchDeletePreviewRetry)
		})
		ui.ScrollView().Key("archive-batch-delete-items").Style(style.Width(style.Fill), style.MinHeight(0), style.Padding(3), style.Gap(8),
			style.MaxHeight(func() style.Length { return style.Px(max(1, min(450, size.Get().Height-360))) }),
		).Children(func() {
			for index := range state.Items {
				s.renderArchiveBatchDeleteItem(p, state, index)
			}
		})
		ui.DynamicOn(func() string { changed.Get(); return state.Error }, func(message string) {
			if message != "" {
				label(message, 12, p.danger).Style(style.Wrap(true)).Selectable()
			}
		})
		ui.DynamicOn(func() string { changed.Get(); return state.Summary }, func(summary string) {
			if summary != "" {
				label(summary, 12, p.blue).Style(style.Wrap(true))
			}
		})
		ui.Show(running, func() {
			ui.Text(func() string {
				changed.Get()
				if state.CurrentKey != "" {
					return "正在处理：" + s.archiveBatchDeleteTaskTitle(state, state.CurrentKey)
				}
				return "正在按确认顺序处理任务…"
			}).Style(style.FontSize(12), style.TextColor(p.muted), style.Wrap(true))
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End), style.NoShrink(true), style.Wrap(true)).Children(func() {
			ui.Show(running, func() {
				action("archive-batch-delete-stop", "close", "停止后续删除", p, false).
					OnClick(s.stopArchiveBatchDeleteQueue)
			}, func() {
				action("archive-batch-delete-cancel", "close", "关闭", p, false).AutoFocus().OnClick(close)
			})
			confirmLabel := func() string {
				changed.Get()
				if state.Started && !state.Running {
					return "本批已处理"
				}
				return fmt.Sprintf("移入 %s（%d 项）", systemtrash.Label(), s.archiveBatchDeleteCountReady(state))
			}
			lifecyclePrimary("archive-batch-delete-confirm", "delete", confirmLabel, p.danger, style.Hex("#FFFFFF")).
				Disabled(func() bool { changed.Get(); return !s.archiveBatchDeleteConfirmationEnabled(state) }).
				OnClick(s.confirmArchiveBatchDelete)
		})
	}, close)
	ui.Watch(open.Get, func(on, _ bool) {
		if !on && s.taskUnit.state.archiveBatchDelete == state {
			s.closeArchiveBatchDeleteDialog()
		}
	})
}

func (s *app) renderArchiveBatchDeleteItem(p palette, state *archiveBatchDeleteState, index int) {
	if state == nil || index < 0 || index >= len(state.Items) {
		return
	}
	item := &state.Items[index]
	changed := s.desktopState().changes
	force := s.lifecycleCheckboxValue(&item.ForceConfirmed, changed)
	discard := s.lifecycleCheckboxValue(&item.DiscardChanges, changed)
	materials := s.lifecycleCheckboxValue(&item.DeleteMaterials, changed)
	disabled := func() bool { changed.Get(); return state.Started || state.PreviewLoading }
	status := func() string { changed.Get(); return item.Status }
	statusColor := func() style.Color {
		message := status()
		switch {
		case strings.Contains(message, "失败"), strings.Contains(message, "无法"), strings.Contains(message, "进行中"):
			return p.danger
		case strings.HasPrefix(message, "已回收"), strings.HasPrefix(message, "已移入"):
			return p.green
		default:
			return p.muted
		}
	}
	type previewIdentity struct {
		generation uint64
		ready      bool
		err        string
	}
	ui.Column().Key("archive-batch-delete-item-"+fmt.Sprint(index)).Style(style.Width(style.Fill), style.Padding(11, 12), style.Gap(7), style.Radius(9), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			label(firstNonEmpty(strings.TrimSpace(item.Task.title), item.Task.id), 13, p.text).Style(style.FontWeight(600), style.Grow(1), style.Wrap(true))
			ui.Text(status).Style(style.FontSize(11), style.TextColor(statusColor), style.Wrap(true))
		})
		label(item.Task.path, 11, p.muted).Style(style.Wrap(true)).Selectable()
		ui.DynamicOn(func() previewIdentity {
			changed.Get()
			return previewIdentity{state.Generation, item.Previewed, item.PreviewError}
		}, func(key previewIdentity) {
			if key.err != "" {
				label("无法安全确认："+key.err, 11, p.danger).Style(style.Wrap(true)).Selectable()
			} else if key.ready {
				renderArchiveBatchDeletePreview(p, item.Preview, index, force, discard, materials, disabled)
			}
		})
		ui.DynamicOn(func() string { changed.Get(); return item.ResultText }, func(message string) {
			if message != "" {
				label(message, 11, p.amber).Style(style.Wrap(true)).Selectable()
			}
		})
	})
}

func renderArchiveBatchDeletePreview(p palette, preview workspace.TaskDeletePreview, index int, force, discard, deleteMaterials *ui.Signal[bool], disabled func() bool) {
	if !preview.Force.CanForce {
		for riskIndex, risk := range preview.Risks {
			label("• "+taskDeleteRiskSummary(risk, riskIndex), 11, p.danger).Style(style.Wrap(true)).Selectable()
		}
	}
	if preview.Force.Reason != "" {
		label(preview.Force.Reason, 11, p.danger).Style(style.Wrap(true)).Selectable()
	}
	if preview.Force.CanForce {
		label("强制回收目标：", 11, p.danger).Style(style.Wrap(true))
		if preview.Force.TaskPath != "" {
			label("任务目录："+preview.Force.TaskPath, 11, p.text).Style(style.Wrap(true)).Selectable()
		}
		for _, path := range preview.Force.Workspaces {
			label("工作区："+path, 11, p.text).Style(style.Wrap(true)).Selectable()
		}
		for riskIndex, risk := range preview.Force.Risks {
			label("• "+taskDeleteRiskSummary(risk, riskIndex), 11, p.danger).Style(style.Wrap(true)).Selectable()
		}
		ui.Checkbox(force, "我已核对路径和风险，确认将工作区及本地改动移入"+systemtrash.Label()).
			Key("archive-batch-force-" + fmt.Sprint(index)).Style(style.Width(style.Fill)).Disabled(disabled)
	}
	if archiveBatchNeedsDiscardAck(preview) {
		ui.Checkbox(discard, "我确认将此项中显示的未提交改动或未推送提交移入"+systemtrash.Label()).
			Key("archive-batch-discard-" + fmt.Sprint(index)).Style(style.Width(style.Fill)).Disabled(disabled)
	}
	if preview.Materials.CanDelete {
		ui.Checkbox(deleteMaterials, "同时删除任务资料目录").
			Key("archive-batch-materials-" + fmt.Sprint(index)).Style(style.Width(style.Fill)).Disabled(disabled)
	}
	if preview.Materials.Root != "" {
		label(preview.Materials.Root, 11, p.muted).Style(style.Wrap(true)).Selectable()
	}
	if preview.Materials.Reason != "" {
		label(preview.Materials.Reason, 11, p.muted).Style(style.Wrap(true))
	}
}

func (s *app) archiveBatchDeleteTaskTitle(state *archiveBatchDeleteState, key string) string {
	if index := s.archiveBatchDeleteItemIndex(state, key); index >= 0 {
		return firstNonEmpty(state.Items[index].Task.title, state.Items[index].Task.id)
	}
	return "所选任务"
}

func (s *app) archiveBatchDeletePreviewRetry() {
	defer s.refreshDesktop()
	state := s.taskUnit.state.archiveBatchDelete
	if state == nil || state.Running || !state.Open || !s.archiveBatchDeleteGlobalScopeCurrent(state) {
		return
	}
	for index := range state.Items {
		item := &state.Items[index]
		if item.Previewed {
			continue
		}
		item.PreviewError = ""
		item.Status = "检查中"
	}
	state.Generation++
	s.startArchiveBatchDeletePreview(state)
}

func (s *app) archiveBatchDeleteHasPreviewFailures(state *archiveBatchDeleteState) bool {
	if state == nil {
		return false
	}
	for _, item := range state.Items {
		if !item.Previewed && item.PreviewError != "" {
			return true
		}
	}
	return false
}

func archiveBatchDeleteSummary(state *archiveBatchDeleteState) string {
	if state == nil {
		return ""
	}
	counts := map[string]int{}
	for _, item := range state.Items {
		switch {
		case strings.HasPrefix(item.Status, "已移入"+systemtrash.Label()):
			counts["done"]++
		case strings.HasPrefix(item.Status, "已回收"):
			counts["warning"]++
		case strings.HasPrefix(item.Status, "失败"):
			counts["failed"]++
		case strings.HasPrefix(item.Status, "结果待核实"):
			counts["unknown"]++
		case strings.HasPrefix(item.Status, "已跳过"):
			counts["skipped"]++
		}
	}
	return fmt.Sprintf("已回收 %d 项 · 登记待清理 %d 项 · 结果待核实 %d 项 · 失败 %d 项 · 跳过 %d 项", counts["done"], counts["warning"], counts["unknown"], counts["failed"], counts["skipped"])
}
