package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/workspace"
)

type workspaceHistoryJob struct {
	action                                 application.Action
	dialog                                 *workspaceHistoryState
	taskPath, taskCreatedAt                string
	home, gitExecutable, workspaceIdentity string
	branchConfigIdentity                   string
	branchConfigTracked                    bool
	purpose                                workspaceHistoryPurpose
	generation                             uint64
	pageGeneration                         uint64
	ctx                                    context.Context
	cancel                                 context.CancelFunc
	done                                   chan struct{}
}

type workspaceHistoryPurpose uint8

const (
	workspaceHistoryComparison workspaceHistoryPurpose = iota
	workspaceHistoryPage
	workspaceHistoryMessage
)

type workspaceHistoryJobState struct {
	current         map[workspaceHistoryPurpose]*workspaceHistoryJob // owned by the window thread
	generations     map[workspaceHistoryPurpose]uint64
	pageGeneration  uint64
	mu              sync.Mutex
	running         map[*workspaceHistoryJob]struct{}
	closed          bool
	prefetchRunning map[*workspaceReviewPrefetchJob]struct{}
}

func workspaceHistoryActionPurpose(action application.Action) workspaceHistoryPurpose {
	if action.Kind == "workspace.history" {
		if stringPayloadValue(action.Payload["messageSha"]) != "" {
			return workspaceHistoryMessage
		}
		return workspaceHistoryPage
	}
	return workspaceHistoryComparison
}

func (state *workspaceHistoryJobState) currentFor(action application.Action) *workspaceHistoryJob {
	if state == nil {
		return nil
	}
	return state.current[workspaceHistoryActionPurpose(action)]
}

func independentWorkspaceHistoryAction(kind string) bool {
	return kind == "workspace.history" || kind == "workspace.file-preview" ||
		kind == "workspace.diff-files" || kind == "workspace.diff-preview"
}

func (s *app) ensureWorkspaceHistoryJobs() *workspaceHistoryJobState {
	if s.workspaceUnit.state.workspaceHistoryJobs == nil {
		s.workspaceUnit.state.workspaceHistoryJobs = &workspaceHistoryJobState{running: make(map[*workspaceHistoryJob]struct{})}
	} else if s.workspaceUnit.state.workspaceHistoryJobs.running == nil {
		s.workspaceUnit.state.workspaceHistoryJobs.running = make(map[*workspaceHistoryJob]struct{})
	}
	state := s.workspaceUnit.state.workspaceHistoryJobs
	if state.current == nil {
		state.current = make(map[workspaceHistoryPurpose]*workspaceHistoryJob)
		state.generations = make(map[workspaceHistoryPurpose]uint64)
	}
	return state
}

func cloneWorkspaceHistoryAction(action application.Action) application.Action {
	if action.Payload == nil {
		return action
	}
	payload := make(map[string]any, len(action.Payload))
	for key, value := range action.Payload {
		if nested, ok := value.(map[string]any); ok {
			copyNested := make(map[string]any, len(nested))
			for nestedKey, nestedValue := range nested {
				copyNested[nestedKey] = nestedValue
			}
			value = copyNested
		}
		payload[key] = value
	}
	action.Payload = payload
	return action
}

func (s *app) beginWorkspaceHistoryJob(action application.Action) (*workspaceHistoryJob, error) {
	dialog := s.workspaceUnit.state.workspaceHistory
	if !independentWorkspaceHistoryAction(action.Kind) || dialog == nil || !dialog.Open || !dialog.matches(action) {
		return nil, errors.New("工作区读取身份已变化，请重新打开后重试。")
	}
	task := s.taskUnit.taskByID(action.TaskID)
	item, exists := workspaceHistoryTaskWorkspace(task, action)
	if task.id == "" || s.taskUnit.currentTask().id != action.TaskID || !exists {
		return nil, errors.New("任务或工作区已切换，请重新打开后重试。")
	}
	state := s.ensureWorkspaceHistoryJobs()
	state.mu.Lock()
	closed := state.closed
	state.mu.Unlock()
	if closed {
		return nil, errors.New("工作区读取已关闭。")
	}
	purpose := workspaceHistoryActionPurpose(action)
	if previous := state.current[purpose]; previous != nil {
		previous.cancel()
		delete(state.current, purpose)
	}
	ctx, cancel := context.WithCancel(context.Background())
	state.generations[purpose]++
	request := &workspaceHistoryJob{
		action: cloneWorkspaceHistoryAction(action), dialog: dialog,
		taskPath: task.path, taskCreatedAt: task.createdAt,
		home: s.snapshot.Home, gitExecutable: s.configString("gitExecutablePath"),
		workspaceIdentity: workspaceHistoryWorkspaceIdentity(item),
		purpose:           purpose, generation: state.generations[purpose], ctx: ctx, cancel: cancel, done: make(chan struct{}),
	}
	if dialog.Mode == "review" {
		request.branchConfigIdentity = s.settingsUnit.state.configJSON
		request.branchConfigTracked = true
		request.pageGeneration = dialog.ReviewGeneration
	} else if workspaceHistoryTracksCurrentBranchConfig(action) {
		// The history baseline always comes from the current module/service
		// configuration. A task's historical BaseRef does not define this read.
		request.branchConfigIdentity = s.settingsUnit.state.configJSON
		request.branchConfigTracked = true
	}
	state.current[purpose] = request
	state.mu.Lock()
	if state.closed {
		state.mu.Unlock()
		cancel()
		delete(state.current, purpose)
		return nil, errors.New("工作区读取已关闭。")
	}
	state.running[request] = struct{}{}
	state.mu.Unlock()
	return request, nil
}

func workspaceHistoryTaskWorkspace(task task, action application.Action) (application.Workspace, bool) {
	for _, item := range task.workspaces {
		if item.ServiceID == action.ServiceID && item.ModuleID == action.ModuleID &&
			workspaceHealthPathKey(item.Path) == workspaceHealthPathKey(action.Path) {
			return item, true
		}
	}
	return application.Workspace{}, false
}

func workspaceHistoryWorkspaceIdentity(item application.Workspace) string {
	content, err := json.Marshal(item)
	if err != nil {
		return fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s\x00%s", item.ID, item.ServiceID, item.ModuleID, item.Path, item.BaseRef, item.Branch)
	}
	return string(content)
}

func (s *app) workspaceHistoryJobRelevant(request *workspaceHistoryJob) bool {
	state := s.workspaceUnit.state.workspaceHistoryJobs
	if state == nil || request == nil || state.current[request.purpose] != request || state.generations[request.purpose] != request.generation || request.ctx.Err() != nil ||
		s.workspaceUnit.state.workspaceHistory != request.dialog || request.dialog == nil || !request.dialog.Open ||
		!request.dialog.matches(request.action) || s.taskUnit.currentTask().id != request.action.TaskID {
		return false
	}
	if request.dialog.Mode == "review" && (request.dialog.ReviewGeneration != request.pageGeneration || !s.workspaceReviewPageVisible()) {
		return false
	}
	if request.dialog.Mode == "history" && request.dialog.TaskPath != "" && !s.workspaceCommitHistoryDialogVisible(request.dialog) {
		return false
	}
	state.mu.Lock()
	closed := state.closed
	state.mu.Unlock()
	if closed {
		return false
	}
	task := s.taskUnit.taskByID(request.action.TaskID)
	item, exists := workspaceHistoryTaskWorkspace(task, request.action)
	return task.id != "" && task.path == request.taskPath && task.createdAt == request.taskCreatedAt &&
		s.snapshot.Home == request.home && s.configString("gitExecutablePath") == request.gitExecutable && exists &&
		workspaceHistoryWorkspaceIdentity(item) == request.workspaceIdentity &&
		(!request.branchConfigTracked || s.settingsUnit.state.configJSON == request.branchConfigIdentity)
}

func workspaceHistoryAllScope(action application.Action) bool {
	all, _ := action.Payload["allHistory"].(bool)
	return all
}

func workspaceHistoryTracksCurrentBranchConfig(action application.Action) bool {
	return action.Kind == "workspace.history" && !workspaceHistoryAllScope(action)
}

// dispatchIndependentWorkspaceHistory runs local Git history and file-preview
// reads before the app-wide busy gate. The backend receives only this request's
// context, so another task operation cannot block or cancel it.
func (s *app) dispatchIndependentWorkspaceHistory(action application.Action) bool {
	if !independentWorkspaceHistoryAction(action.Kind) {
		return false
	}
	if s.backend == nil || s.win == nil || s.win.IsDestroyed() {
		s.applyWorkspaceHistoryFailure(action, errors.New("工作区读取后端或窗口不可用，请重试。"))
		return true
	}
	request, err := s.beginWorkspaceHistoryJob(action)
	if err != nil {
		s.applyWorkspaceHistoryFailure(action, err)
		return true
	}
	backend, win := s.backend, s.win
	request.dialog.publishHistoryView()
	go func() {
		result, err := executeWorkspaceHistoryJob(backend, request)
		if win == nil || win.IsDestroyed() {
			if request.action.Kind == "workspace.diff-files" {
				s.releaseWorkspaceDiffSessionResult(result)
			}
			request.cancel()
			s.completeWorkspaceHistoryJob(request)
			return
		}
		updateDone := make(chan struct{})
		s.postDesktop(win, func() {
			defer close(updateDone)
			s.finishWorkspaceHistoryJob(request, result, err)
		})
		// The UI post returns before its callback runs. Keep the context alive
		// until the UI has applied the
		// result; cancellation still releases this worker during shutdown.
		select {
		case <-updateDone:
		case <-request.ctx.Done():
		}
		s.completeWorkspaceHistoryJob(request)
	}()
	return true
}

func executeWorkspaceHistoryJob(backend application.Backend, request *workspaceHistoryJob) (application.ActionResult, error) {
	if backend == nil || request == nil {
		return application.ActionResult{}, errors.New("工作区读取缺少后端或请求。")
	}
	if err := request.ctx.Err(); err != nil {
		return application.ActionResult{}, err
	}
	result, err := backend.Dispatch(request.ctx, request.action)
	if request.ctx.Err() != nil {
		// Preserve opaque session IDs created just before cancellation. The
		// stale-result path owns retiring them after the backend call returns.
		return result, errors.Join(request.ctx.Err(), err)
	}
	return result, err
}

func (s *app) finishWorkspaceHistoryJob(request *workspaceHistoryJob, result application.ActionResult, err error) {
	if request != nil {
		defer request.cancel()
	}
	if !s.workspaceHistoryJobRelevant(request) {
		if request != nil && request.action.Kind == "workspace.diff-files" {
			s.releaseWorkspaceDiffSessionResult(result)
		}
		return
	}
	delete(s.workspaceUnit.state.workspaceHistoryJobs.current, request.purpose)
	if err != nil {
		if request.action.Kind == "workspace.diff-files" {
			s.releaseWorkspaceDiffSessionResult(result)
		}
		s.applyWorkspaceHistoryFailure(request.action, err)
	} else {
		s.applyWorkspaceHistoryResult(request.action, result)
	}
}

func (s *app) completeWorkspaceHistoryJob(request *workspaceHistoryJob) {
	if request == nil {
		return
	}
	state := s.workspaceUnit.state.workspaceHistoryJobs
	if state == nil {
		return
	}
	state.mu.Lock()
	if _, exists := state.running[request]; exists {
		delete(state.running, request)
		close(request.done)
	}
	state.mu.Unlock()
}

func (s *app) cancelWorkspaceHistoryRead() {
	state := s.workspaceUnit.state.workspaceHistoryJobs
	if state == nil {
		return
	}
	for purpose := range state.current {
		s.cancelWorkspaceHistoryPurpose(purpose)
	}
}

// History pages and expanded messages are independent of the selected diff.
// Only replacing the same purpose, invalidating the snapshot, or closing the
// view cancels its owner; all owners still share the shutdown join registry.
func (s *app) cancelWorkspaceHistoryPurpose(purpose workspaceHistoryPurpose) {
	state := s.workspaceUnit.state.workspaceHistoryJobs
	if state == nil || state.current[purpose] == nil {
		return
	}
	request := state.current[purpose]
	delete(state.current, purpose)
	request.cancel()
	if s.workspaceUnit.state.workspaceHistory == request.dialog {
		switch request.action.Kind {
		case "workspace.history":
			if purpose == workspaceHistoryMessage {
				if request.dialog.HistoryMessageSHA == stringPayloadValue(request.action.Payload["messageSha"]) {
					request.dialog.HistoryMessageSHA = ""
				}
			} else {
				request.dialog.Loading = false
				request.dialog.HistoryLoading = false
			}
		case "workspace.file-preview":
			request.dialog.Loading = false
		case "workspace.diff-files":
			request.dialog.FilesLoading = false
		case "workspace.diff-preview":
			request.dialog.PreviewLoading = false
		}
	}
}

func (s *app) releaseWorkspaceReviewDiffSession(state *workspaceHistoryState) {
	if state == nil {
		return
	}
	s.cancelWorkspaceReviewDiff(state)
	s.cancelWorkspaceReviewPrefetch(state)
	id := state.DiffSessionID
	state.DiffSessionID = ""
	s.releaseWorkspaceGitDiffSession(id)
}

func (s *app) releaseWorkspaceDiffSessionResult(result application.ActionResult) {
	var files workspace.CompareFilesResult
	if decodeWorkspaceValue(result.Data, &files) == nil {
		s.releaseWorkspaceGitDiffSession(files.SessionID)
	}
}

func (s *app) releaseWorkspaceGitDiffSession(id string) {
	if s == nil || s.backend == nil || id == "" {
		return
	}
	backend := s.backend
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	go func() {
		defer cancel()
		_, _ = backend.Dispatch(ctx, application.Action{
			Kind:    workspace.CompareSessionCloseAction,
			Payload: map[string]any{"sessionId": id},
		})
	}()
}

func (s *app) observeWorkspaceHistoryJobs() {
	s.observeWorkspaceReviewPrefetch()
	if review := s.workspaceUnit.state.workspaceHistory; review != nil && review.Mode == "review" && review.Open && !s.workspaceReviewPageVisible() {
		s.saveWorkspaceReviewSession(review)
		s.releaseWorkspaceReviewDiffSession(review)
		s.cancelWorkspaceReviewDebounce(review)
		review.Open = false
		review.releaseWorkspaceReviewRenderData()
		review.ReviewGeneration++
	}
	state := s.workspaceUnit.state.workspaceHistoryJobs
	if state == nil {
		return
	}
	for purpose, request := range state.current {
		if !s.workspaceHistoryJobRelevant(request) {
			s.cancelWorkspaceHistoryPurpose(purpose)
		}
	}
}

func (s *workspaceController) closeWorkspaceHistoryJobs(ctx context.Context) error {
	state := s.state.workspaceHistoryJobs
	if state == nil {
		return nil
	}
	state.mu.Lock()
	state.closed = true
	prefetchRunning := make([]*workspaceReviewPrefetchJob, 0, len(state.prefetchRunning))
	for request := range state.prefetchRunning {
		request.cancel()
		prefetchRunning = append(prefetchRunning, request)
	}
	for purpose, request := range state.current {
		request.cancel()
		delete(state.current, purpose)
	}
	running := make([]*workspaceHistoryJob, 0, len(state.running))
	for request := range state.running {
		request.cancel()
		running = append(running, request)
	}
	state.mu.Unlock()
	for _, request := range prefetchRunning {
		select {
		case <-request.done:
		case <-ctx.Done():
			return fmt.Errorf("等待工作区预读清理：%w", ctx.Err())
		}
	}
	for _, request := range running {
		select {
		case <-request.done:
		case <-ctx.Done():
			return fmt.Errorf("等待工作区历史/预览读取清理：%w", ctx.Err())
		}
	}
	return nil
}
