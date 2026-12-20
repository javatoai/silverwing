package desktop

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type workspaceHistoryState struct {
	HistoryPageError                  string // paged reads never own comparison/legacy Error
	HistoryPageDiagnostic             workspaceHistoryDiagnosticState
	TaskID, ServiceID, ModuleID, Path string
	TaskPath, TaskCreatedAt           string
	RepositorySessionKey              string
	TaskSessionKey                    string
	Mode                              string // review, history, or legacy manual-proof mode
	Open                              bool
	HistoryOpener                     string
	ExpandedCommits                   map[string]bool
	Error, SelectedPath               string
	SelectedKind                      domain.WorkspaceGitFileChangeKind
	SelectedOldPath                   string
	// Loading, AllHistory and Health remain for the existing manual-proof
	// harnesses that exercise the retired dialog flow.
	Loading                         bool
	AllHistory                      bool
	Health                          domain.WorkspaceGitHealth
	BaselineRef, BaselineDisplayRef string
	ResultBaselineRef               string
	BaseCommit, TargetCommit        string
	DiffSessionID                   string
	StartCommit, EndCommit          string
	Notice                          string
	CompareMode                     string
	CommitHashes                    []string
	IncludeWorkingTree              bool
	SimulateOnMainline              bool
	CommitPickerOpen                bool
	CommitPickerScroll              *ui.ScrollState
	FileView                        string
	FileNavigation                  *workspaceReviewFileNavigation
	ExpandedDirectories             map[string]bool
	FileScrolls                     map[string]*ui.ScrollState
	ActiveComparisonKey             string
	ActiveDiffRendererKey           string
	ReviewSelections                map[string]workspaceReviewReadingState
	DiffRendererStates              map[string]*workspaceDiffRendererState
	SplitRatio                      float32
	Files                           []workspace.CompareChange
	// Read-only consumers can supply a file reader without adopting task state.
	FileSelected                                          func(workspace.CompareChange)
	DiffBaseLabel, DiffTargetLabel, FileContentLabel      string
	FilesLoading, HistoryLoading                          bool
	PreviewLoading                                        bool
	CommitsLoaded                                         bool
	ReviewGeneration                                      uint64
	CommitSelectionGeneration                             uint64
	CommitDebounce                                        *time.Timer
	InitialChange                                         *domain.WorkspaceGitFileChange
	LeftWidth                                             float32
	LeftCollapsed                                         bool
	PreviewMode                                           workspace.WorkspaceFilePreviewMode
	ChangedLinesOnly                                      bool
	DiffHunkIndex                                         int
	DiffHunkSelected                                      bool
	NativeDiff                                            *diffNativeViewState
	NativeDiffIdentity                                    *workspaceDiffIdentity
	DiffRows                                              *workspaceDiffRowsView
	ContentPreview                                        nativeCodePreviewState
	Commits                                               []domain.WorkspaceGitCommit
	HistoryHeadSHA, HistoryBaselineSHA, HistoryMessageSHA string
	HistoryNextOffset                                     int
	HistoryHasMore, HistorySummaries                      bool
	HistoryList, CommitPickerList                         *ui.ListElement[domain.WorkspaceGitCommit, string]
	HistoryMessages                                       map[string]workspace.WorkspaceGitCommitMessage
	HistoryMessageErrors                                  map[string]string
	HistoryMessageOrder                                   []string
	Preview                                               *workspace.WorkspaceGitFilePreview
	ReviewDiffWindow                                      *workspaceReviewDiffWindow
	pendingReviewDiff                                     *workspaceReviewDiffRequest
	NavigateReviewDiff                                    func(direction int) bool
	CanNavigateReviewDiff                                 func(direction int) bool
	ReviewDiffNavigationLoading                           func() bool
	OnReviewDiffOverscroll                                func(ui.ScrollEvent) bool
	PreviewStartedAt                                      time.Time
	PreviewFirstFrame                                     bool
	Prefetch                                              *workspaceReviewPrefetchJob
	PrefetchKey                                           string
	PrefetchVisible                                       []workspace.CompareChange
	PrefetchFrameVisible                                  []workspace.CompareChange
	PrefetchViewport                                      ui.Rect
	ContextLinesOnly                                      bool
	viewChanges                                           *ui.Signal[uint64]
}

// historyChanges gives retained bindings a notification after a workspace
// mutation. Each pane reads only the keys that can affect its own content.
func (state *workspaceHistoryState) historyChanges() *ui.Signal[uint64] {
	if state.viewChanges == nil {
		state.viewChanges = ui.NewSignal(uint64(0))
	}
	return state.viewChanges
}

func (state *workspaceHistoryState) publishHistoryView() {
	if state != nil && state.viewChanges != nil {
		state.viewChanges.Set(state.viewChanges.Peek() + 1)
	}
}

const (
	workspaceReviewMainline    = "MAINLINE"
	workspaceReviewCommits     = "COMMITS"
	workspaceReviewUncommitted = "UNCOMMITTED"
)

func (s *app) openWorkspaceHistory(task task, item application.Workspace, focus ...string) {
	defer s.refreshDesktop()
	s.dismissWorkspaceHistory()
	displayRef, localRef := s.workspaceHistoryBaseline(task, item)
	state := &workspaceHistoryState{
		TaskID: task.id, TaskPath: task.path, TaskCreatedAt: task.createdAt,
		ServiceID: item.ServiceID, ModuleID: item.ModuleID, Path: item.Path,
		Mode: "history", Open: true, BaselineRef: localRef, BaselineDisplayRef: displayRef,
		AllHistory: false, Loading: localRef != "", HistoryLoading: localRef != "",
		ExpandedCommits: make(map[string]bool),
	}
	if len(focus) > 0 {
		state.HistoryOpener = focus[0]
	}
	s.workspaceUnit.state.workspaceHistory = state
	if localRef == "" {
		state.HistoryPageError = "请先在仓库配置中设置此模块的主分支。"
		return
	}
	s.readWorkspaceHistoryPage(state, true)
}

func (s *app) workspaceHistoryBaseline(task task, item application.Workspace) (displayRef, localRef string) {
	_ = task
	var sourceRef string
	for _, service := range s.snapshot.Services {
		if service.ID != item.ServiceID {
			continue
		}
		sourceRef = strings.TrimSpace(service.MasterBranch)
		for _, module := range service.Modules {
			if module.ID == item.ModuleID && strings.TrimSpace(module.MasterBranch) != "" {
				sourceRef = strings.TrimSpace(module.MasterBranch)
				break
			}
		}
		break
	}
	displayRef, localRef = s.workspaceDisplayBranch(item, sourceRef), sourceRef
	if sourceRef == "" || item.Record.Strategy != domain.WorkspaceIndependentClone {
		return displayRef, localRef
	}
	ref, err := workspace.ParseRemoteBranchRef(sourceRef)
	if err == nil {
		ref.Remote = "origin"
		localRef = workspace.FormatRemoteBranchRef(ref)
	}
	return displayRef, localRef
}

func (s *app) openWorkspaceDirtyFiles(task task, item application.Workspace, focus ...string) {
	var returnFocus string
	if len(focus) > 0 {
		returnFocus = focus[0]
	}
	s.openWorkspaceReview(task, item, workspaceReviewUncommitted, nil, returnFocus)
}

func (s *app) openWorkspaceReview(task task, item application.Workspace, mode string, initial *domain.WorkspaceGitFileChange, focus string) {
	s.openWorkspaceReviewWithCommits(task, item, mode, initial, focus, nil, nil)
}

func (s *app) openWorkspaceReviewWithCommits(task task, item application.Workspace, mode string, initial *domain.WorkspaceGitFileChange, focus string, commits []domain.WorkspaceGitCommit, selectedHashes []string) {
	defer s.refreshDesktop()
	s.dismissWorkspaceHistory()
	displayRef, localRef := s.workspaceHistoryBaseline(task, item)
	jobs := s.ensureWorkspaceHistoryJobs()
	jobs.pageGeneration++
	session, repositoryKey, taskKey := s.ensureWorkspaceReviewSession(task, item)
	state := &workspaceHistoryState{
		TaskID: task.id, TaskPath: task.path, TaskCreatedAt: task.createdAt,
		ServiceID: item.ServiceID, ModuleID: item.ModuleID, Path: item.Path,
		Mode: "review", Open: true, HistoryOpener: focus, CompareMode: mode, BaselineRef: localRef,
		BaselineDisplayRef: displayRef, InitialChange: initial, LeftWidth: 260,
		RepositorySessionKey: repositoryKey, TaskSessionKey: taskKey,
		FileView: "tree", ExpandedDirectories: make(map[string]bool), FileScrolls: make(map[string]*ui.ScrollState),
		ExpandedCommits:  make(map[string]bool),
		ReviewSelections: session.TaskReadings[taskKey], DiffRendererStates: session.RendererStates,
		SplitRatio:       session.SplitRatio,
		ReviewGeneration: jobs.pageGeneration, Commits: append([]domain.WorkspaceGitCommit(nil), commits...),
		CommitsLoaded: commits != nil, CommitHashes: append([]string(nil), selectedHashes...),
	}
	if state.SplitRatio <= 0 {
		state.SplitRatio = 0.5
	}
	if len(state.CommitHashes) == 1 {
		state.StartCommit, state.EndCommit = state.CommitHashes[0], state.CommitHashes[0]
	}
	s.workspaceUnit.state.workspaceHistory = state
	if mode == workspaceReviewCommits && len(state.CommitHashes) == 0 {
		state.CommitPickerOpen = true
		s.readWorkspaceReviewCommits(state)
		return
	}
	s.readWorkspaceReviewFiles(state)
}

func (s *app) cancelWorkspaceReviewDebounce(state *workspaceHistoryState) {
	if state == nil || state.CommitDebounce == nil {
		return
	}
	state.CommitDebounce.Stop()
	state.CommitDebounce = nil
}

func (s *app) readWorkspaceReviewCommits(state *workspaceHistoryState) {
	if state == nil || state.Mode != "review" || state.CompareMode != workspaceReviewCommits || s.workspaceUnit.state.workspaceHistory != state {
		return
	}
	defer state.publishHistoryView()
	if strings.TrimSpace(state.BaselineRef) == "" {
		state.HistoryLoading = false
		state.HistoryPageError = "请先在仓库配置中设置此模块的主分支。"
		return
	}
	s.readWorkspaceHistoryPage(state, true)
}

// The compatibility helpers below keep the package's focused manual-proof
// harnesses compiling while the visible UI now routes to the review page.
func (s *app) setWorkspaceHistoryScope(state *workspaceHistoryState, all bool) {
	if state == nil || state.Mode != "history" || s.workspaceUnit.state.workspaceHistory != state || !state.Open {
		return
	}
	s.cancelWorkspaceHistoryRead()
	state.AllHistory = all
	s.readWorkspaceHistoryPage(state, true)
}

func (s *app) selectWorkspaceDirtyFile(change domain.WorkspaceGitFileChange) {
	state := s.workspaceUnit.state.workspaceHistory
	if state == nil || state.Mode != "dirty-files" || !state.Open {
		return
	}
	s.cancelWorkspaceHistoryPurpose(workspaceHistoryComparison)
	state.SelectedPath, state.SelectedKind = change.Path, change.Kind
	state.Loading, state.Error, state.Preview = true, "", nil
	s.act("workspace.file-preview", state.TaskID, state.ServiceID, state.ModuleID, state.Path, "", map[string]any{
		"change": map[string]any{"path": change.Path, "kind": change.Kind},
	})
}

func workspaceReviewComparePayload(state *workspaceHistoryState) map[string]any {
	payload := map[string]any{"mode": state.CompareMode}
	switch state.CompareMode {
	case workspaceReviewMainline:
		payload["includeWorkingTree"] = state.IncludeWorkingTree
	case workspaceReviewCommits:
		payload["commitHashes"] = append([]string(nil), state.CommitHashes...)
		payload["startCommit"], payload["endCommit"] = state.StartCommit, state.EndCommit
		payload["simulateOnMainline"] = state.SimulateOnMainline
	}
	return payload
}

func (s *app) readWorkspaceReviewFiles(state *workspaceHistoryState) {
	if state == nil || state.Mode != "review" || state.CompareMode == workspaceReviewCommits && len(state.CommitHashes) == 0 || s.workspaceUnit.state.workspaceHistory != state {
		return
	}
	defer state.publishHistoryView()
	s.cancelWorkspaceReviewDebounce(state)
	s.cancelWorkspaceReviewPrefetch(state)
	comparisonKey := workspaceReviewComparisonKey(state)
	if state.ActiveComparisonKey != comparisonKey {
		s.releaseWorkspaceReviewDiffSession(state)
		state.ActiveComparisonKey = comparisonKey
		state.Files = nil
		state.Preview = nil
		state.BaseCommit, state.TargetCommit = "", ""
		state.SelectedPath, state.SelectedOldPath, state.SelectedKind = "", "", ""
		if saved, ok := state.ReviewSelections[comparisonKey]; ok {
			state.SelectedPath, state.SelectedOldPath = saved.Path, saved.OldPath
			state.SelectedKind = saved.Kind
			state.PreviewMode, state.ChangedLinesOnly = saved.PreviewMode, saved.ChangedOnly
			state.ContextLinesOnly = saved.ContextOnly
			state.FileView = firstNonEmpty(saved.FileView, "tree")
			state.ExpandedDirectories = cloneBoolMap(saved.ExpandedDirectories)
			state.FileScrolls = cloneFileScrollMap(saved.FileScrolls)
		}
		state.resetWorkspaceDiffView()
		state.DiffRows = nil
		state.resetWorkspaceContentPreview()
	}
	state.FilesLoading = true
	state.Error = ""
	s.act("workspace.diff-files", state.TaskID, state.ServiceID, state.ModuleID, state.Path, "", map[string]any{
		"compare": workspaceReviewComparePayload(state),
	})
}

func (s *app) selectWorkspaceReviewFile(state *workspaceHistoryState, change workspace.CompareChange) {
	if state == nil || s.workspaceUnit.state.workspaceHistory != state || state.Mode != "review" || !state.Open {
		return
	}
	defer state.publishHistoryView()
	if state.SelectedPath == change.Path && state.SelectedOldPath == change.OldPath && string(state.SelectedKind) == change.Kind && state.PreviewLoading {
		return
	}
	state.pendingReviewDiff = nil
	s.cancelWorkspaceReviewPrefetch(state)
	s.cancelWorkspaceHistoryPurpose(workspaceHistoryComparison)
	s.saveWorkspaceReviewSelection(state)
	state.SelectedPath, state.SelectedOldPath = change.Path, change.OldPath
	state.SelectedKind = domain.WorkspaceGitFileChangeKind(change.Kind)
	state.Preview = nil
	state.PreviewMode = ""
	state.resetWorkspaceDiffView()
	state.DiffRows = nil
	state.resetWorkspaceContentPreview()
	state.Error = ""
	state.PreviewLoading = true
	state.PreviewStartedAt = time.Now()
	state.PreviewFirstFrame = false
	compare := workspaceReviewComparePayload(state)
	if !workspaceReviewSnapshotsReady(state) {
		state.PreviewLoading = false
		state.Error = "比较快照尚未就绪，请刷新文件列表后重试。"
		return
	}
	compare["expectedBaseCommit"] = state.BaseCommit
	compare["expectedTargetCommit"] = state.TargetCommit
	s.act("workspace.diff-preview", state.TaskID, state.ServiceID, state.ModuleID, state.Path, "", map[string]any{
		"sessionId": state.DiffSessionID,
		"compare":   compare,
		"change":    map[string]any{"path": change.Path, "oldPath": change.OldPath, "kind": change.Kind},
	})
}

// A root commit has no base commit ID: its diff is anchored to the empty tree.
// TargetCommit is the immutable snapshot identity required to safely request
// the preview; an empty BaseCommit is a valid value and must be sent as-is.
func workspaceReviewSnapshotsReady(state *workspaceHistoryState) bool {
	return state != nil && strings.TrimSpace(state.DiffSessionID) != "" && strings.TrimSpace(state.TargetCommit) != ""
}

func (s *app) setWorkspaceReviewMode(state *workspaceHistoryState, mode string) {
	if state == nil || state != s.workspaceUnit.state.workspaceHistory || !state.Open || state.Mode != "review" || state.CompareMode == mode {
		return
	}
	defer state.publishHistoryView()
	s.cancelWorkspaceReviewDebounce(state)
	s.cancelWorkspaceHistoryRead()
	s.saveWorkspaceReviewSelection(state)
	s.cancelWorkspaceReviewDiff(state)
	state.CompareMode = mode
	state.FilesLoading, state.HistoryLoading, state.PreviewLoading = false, false, false
	state.Error = ""
	state.Notice = ""
	if mode == workspaceReviewCommits {
		if len(state.CommitHashes) == 0 {
			state.CommitPickerOpen = true
			state.StartCommit, state.EndCommit = "", ""
			s.clearWorkspaceReviewResult(state)
		}
		if !state.CommitsLoaded {
			s.readWorkspaceReviewCommits(state)
		} else if len(state.CommitHashes) > 0 {
			s.readWorkspaceReviewFiles(state)
		}
		return
	}
	state.CommitPickerOpen = false
	s.readWorkspaceReviewFiles(state)
}

func (s *app) selectWorkspaceReviewCommit(state *workspaceHistoryState, hash string) {
	if state == nil || state != s.workspaceUnit.state.workspaceHistory || !state.Open || state.CompareMode != workspaceReviewCommits {
		return
	}
	defer state.publishHistoryView()
	start, end, hashes, err := workspaceReviewNextCommitRange(state.Commits, state.StartCommit, state.EndCommit, hash, state.CommitHashes)
	if err != nil {
		state.Error = err.Error()
		return
	}
	s.saveWorkspaceReviewSelection(state)
	state.StartCommit, state.EndCommit = start, end
	state.CommitHashes = hashes
	state.CommitSelectionGeneration++
	generation := state.CommitSelectionGeneration
	s.cancelWorkspaceReviewDebounce(state)
	s.cancelWorkspaceHistoryPurpose(workspaceHistoryComparison)
	state.FilesLoading, state.PreviewLoading = false, false
	state.Error = ""
	if len(state.CommitHashes) == 0 {
		state.CommitPickerOpen = true
		s.clearWorkspaceReviewResult(state)
		return
	}
	// A new range must never label the previous range's code as its result,
	// including the short debounce interval before the request is sent.
	s.clearWorkspaceReviewResult(state)
	state.ActiveComparisonKey = ""
	state.FilesLoading = true
	window := s.win
	state.CommitDebounce = time.AfterFunc(250*time.Millisecond, func() {
		if window == nil || window.IsDestroyed() {
			return
		}
		s.postDesktop(window, func() {
			if s.workspaceUnit.state.workspaceHistory != state || state.ReviewGeneration != s.workspaceUnit.state.workspaceHistory.ReviewGeneration ||
				!s.workspaceReviewPageVisible() || state.CommitSelectionGeneration != generation ||
				state.CompareMode != workspaceReviewCommits || len(state.CommitHashes) == 0 {
				return
			}
			state.CommitDebounce = nil
			s.readWorkspaceReviewFiles(state)
		})
	})
}

func (s *app) clearWorkspaceReviewResult(state *workspaceHistoryState) {
	if state == nil {
		return
	}
	s.releaseWorkspaceReviewDiffSession(state)
	state.resetWorkspaceDiffView()
	state.DiffRows = nil
	state.resetWorkspaceContentPreview()
	state.Files = nil
	state.Preview = nil
	state.SelectedPath, state.SelectedOldPath, state.SelectedKind = "", "", ""
	state.BaseCommit, state.TargetCommit = "", ""
	state.ResultBaselineRef, state.Notice = "", ""
	state.PreviewMode, state.ChangedLinesOnly = "", false
	state.PrefetchVisible, state.PrefetchFrameVisible = nil, nil
	state.PrefetchViewport = ui.Rect{}
	state.FilesLoading, state.PreviewLoading = false, false
	state.Error = ""
	state.ActiveComparisonKey = workspaceReviewComparisonKey(state)
}

func (s *app) retryWorkspaceReviewComparison(state *workspaceHistoryState) {
	if state == nil || state != s.workspaceUnit.state.workspaceHistory || !state.Open || state.Mode != "review" || state.FilesLoading || state.PreviewLoading {
		return
	}
	// Revalidate the selected range and file list before retrying its preview.
	// This clears only the comparison's error; paged history keeps its owner.
	s.readWorkspaceReviewFiles(state)
}

// dismissWorkspaceHistory cancels the visible review and invalidates its session.
func (s *app) dismissWorkspaceHistory() {
	s.cancelWorkspaceHistoryRead()
	state := s.workspaceUnit.state.workspaceHistory
	if state != nil {
		s.releaseWorkspaceReviewDiffSession(state)
		if state.Mode == "review" {
			s.saveWorkspaceReviewSession(state)
		}
		s.cancelWorkspaceReviewDebounce(state)
		state.Open = false
		state.releaseWorkspaceReviewRenderData()
		state.ReviewGeneration++
	}
	if jobs := s.workspaceUnit.state.workspaceHistoryJobs; jobs != nil {
		jobs.pageGeneration++
	}
	s.workspaceUnit.state.workspaceHistory = nil
	s.workspaceUnit.state.workspaceReviewFocusReturn = nil
}

func (s *app) backWorkspaceReview(state *workspaceHistoryState, byPointer bool) {
	if state == nil || s.workspaceUnit.state.workspaceHistory != state {
		return
	}
	defer s.refreshDesktop()
	if state.HistoryOpener != "" && s.workspaceReviewPageVisible() {
		s.workspaceUnit.state.workspaceReviewFocusReturn = &workspaceReviewFocusReturn{
			Key: state.HistoryOpener, TaskID: state.TaskID, TaskPath: state.TaskPath, TaskCreatedAt: state.TaskCreatedAt,
			Page: s.page, Tab: s.tab, ByPointer: byPointer,
		}
	}
	s.cancelWorkspaceHistoryRead()
	s.cancelWorkspaceReviewDebounce(state)
	s.releaseWorkspaceReviewDiffSession(state)
	state.Open = false
	s.saveWorkspaceReviewSession(state)
	state.releaseWorkspaceReviewRenderData()
	state.ReviewGeneration++
	if s.taskUnit.currentTask().id == state.TaskID {
		s.requestWorkspaceGitStatus(true)
	}
}

func (state *workspaceHistoryState) releaseWorkspaceReviewRenderData() {
	state.resetWorkspaceDiffView()
	state.DiffRows = nil
	state.resetWorkspaceContentPreview()
	state.Preview = nil
}

// applyWorkspaceHistoryResult applies legacy history metadata and the new
// selected-comparison file/preview responses to the current review session.
func (s *app) applyWorkspaceHistoryResult(action application.Action, result application.ActionResult) {
	state := s.workspaceUnit.state.workspaceHistory
	if state == nil || !state.matches(action) {
		return
	}
	defer state.publishHistoryView()
	switch action.Kind {
	case "workspace.history":
		if workspacePayloadBool(action.Payload, "paged") {
			if sha := stringPayloadValue(action.Payload["messageSha"]); sha != "" {
				var message workspace.WorkspaceGitCommitMessage
				if err := decodeWorkspaceValue(result.Data, &message); err != nil || message.SHA != sha {
					s.applyWorkspaceHistoryFailure(action, errors.New("提交详情身份或格式错误"))
					return
				}
				state.rememberHistoryMessage(message)
				state.HistoryMessageSHA = ""
				return
			}
			var page workspace.WorkspaceGitHistoryPage
			if err := decodeWorkspaceValue(result.Data, &page); err != nil {
				s.applyWorkspaceHistoryFailure(action, err)
				return
			}
			if err := state.acceptHistoryPage(page); err != nil {
				s.applyWorkspaceHistoryFailure(action, err)
			}
			return
		}
		var commits []domain.WorkspaceGitCommit
		if err := decodeWorkspaceSlice(result.Data, &commits); err != nil {
			state.HistoryLoading = false
			state.Loading = false
			state.Error = "提交历史格式错误：" + err.Error()
			return
		}
		state.Commits = commits
		state.CommitsLoaded = true
		state.HistoryLoading = false
		state.Loading = false
		state.Error = ""
		if state.Mode == "review" && state.CompareMode == workspaceReviewCommits && len(state.CommitHashes) > 0 {
			if len(state.CommitHashes) == 1 {
				state.StartCommit, state.EndCommit = state.CommitHashes[0], state.CommitHashes[0]
			}
			_, hasStart := workspaceReviewCommitByHash(state.Commits, state.StartCommit)
			_, hasEnd := workspaceReviewCommitByHash(state.Commits, state.EndCommit)
			if !hasStart || !hasEnd {
				state.StartCommit, state.EndCommit, state.CommitHashes = "", "", nil
				state.CommitPickerOpen = true
				s.clearWorkspaceReviewResult(state)
				state.Error = "所选提交已不在当前分支的新增提交中，请重新选择。"
				return
			}
			s.readWorkspaceReviewFiles(state)
		}
	case "workspace.file-preview":
		var preview workspace.WorkspaceGitFilePreview
		if err := decodeWorkspaceValue(result.Data, &preview); err != nil {
			state.Loading = false
			state.Error = "文件差异格式错误：" + err.Error()
			return
		}
		state.Preview = &preview
		state.PreviewMode = preview.DefaultMode()
		state.Loading = false
		state.Error = ""
	case "workspace.diff-files":
		var files workspace.CompareFilesResult
		if err := decodeWorkspaceValue(result.Data, &files); err != nil {
			s.releaseWorkspaceDiffSessionResult(result)
			state.FilesLoading = false
			state.Error = "差异文件列表格式错误：" + err.Error()
			return
		}
		if strings.TrimSpace(files.SessionID) == "" {
			s.releaseWorkspaceDiffSessionResult(result)
			s.releaseWorkspaceReviewDiffSession(state)
			state.FilesLoading = false
			state.Error = "Git 差异会话未建立，请重新读取文件列表。"
			return
		}
		previousFiles := append([]workspace.CompareChange(nil), state.Files...)
		previousBase, previousTarget := state.BaseCommit, state.TargetCommit
		previousPath, previousOldPath, previousKind := state.SelectedPath, state.SelectedOldPath, state.SelectedKind
		hadPreview := state.Preview != nil
		state.Files = files.Files
		previousSessionID := state.DiffSessionID
		if len(files.Files) == 0 {
			state.DiffSessionID = ""
			s.releaseWorkspaceGitDiffSession(files.SessionID)
			s.releaseWorkspaceGitDiffSession(previousSessionID)
		} else {
			state.DiffSessionID = files.SessionID
			if previousSessionID != files.SessionID {
				s.releaseWorkspaceGitDiffSession(previousSessionID)
			}
		}
		state.ResultBaselineRef = files.BaselineRef
		state.BaseCommit, state.TargetCommit = files.BaseCommit, files.TargetCommit
		state.Notice = files.Notice
		state.FilesLoading = false
		state.Error = ""
		if previousBase != state.BaseCommit || previousTarget != state.TargetCommit {
			s.cancelWorkspaceReviewDiff(state)
		}
		if change, ok := workspaceReviewInitialSelection(state.Files, state.InitialChange); ok {
			state.InitialChange = nil
			s.selectWorkspaceReviewFile(state, change)
		} else if selected, ok := workspaceReviewSelection(state.Files, state.SelectedPath, state.SelectedOldPath, state.SelectedKind); ok {
			if hadPreview && previousBase == state.BaseCommit && previousTarget == state.TargetCommit &&
				previousPath == selected.Path && previousOldPath == selected.OldPath && previousKind == domain.WorkspaceGitFileChangeKind(selected.Kind) {
				state.SelectedPath, state.SelectedOldPath = selected.Path, selected.OldPath
				state.SelectedKind = domain.WorkspaceGitFileChangeKind(selected.Kind)
				s.saveWorkspaceReviewSelection(state)
			} else {
				s.selectWorkspaceReviewFile(state, selected)
			}
		} else if len(state.Files) > 0 {
			state.InitialChange = nil
			if previousPath == "" {
				rows := workspaceReviewNavigation(state).rows(state)
				if index, ok := workspaceReviewNextFileRow(rows, workspace.CompareChange{}, true); ok {
					s.selectWorkspaceReviewFile(state, rows[index].File)
					return
				}
			}
			index := min(workspaceReviewPreviousSelectionIndex(previousFiles, previousPath, previousOldPath, previousKind), len(state.Files)-1)
			s.selectWorkspaceReviewFile(state, state.Files[index])
		} else {
			state.resetWorkspaceDiffView()
			state.DiffRows = nil
			state.resetWorkspaceContentPreview()
			state.SelectedPath, state.SelectedOldPath, state.SelectedKind = "", "", ""
			state.Preview = nil
			state.PreviewLoading = false
		}
	case "workspace.diff-preview":
		var preview workspace.WorkspaceGitFilePreview
		if err := decodeWorkspaceValue(result.Data, &preview); err != nil {
			state.PreviewLoading = false
			state.Error = "文件差异格式错误：" + err.Error()
			s.showPendingWorkspaceReviewDiff(state)
			return
		}
		state.Preview = &preview
		if state.Mode == "review" {
			state.PreviewMode = workspace.PreviewContent
		} else {
			state.PreviewMode = preview.DefaultMode()
			state.ChangedLinesOnly, state.ContextLinesOnly = false, false
		}
		state.resetWorkspaceDiffView()
		state.DiffRows = nil
		state.resetWorkspaceContentPreview()
		state.PreviewLoading = false
		state.Error = ""
		s.saveWorkspaceReviewSelection(state)
		s.showPendingWorkspaceReviewDiff(state)
		s.updateWorkspaceReviewPrefetch(state, nil)
	}
}

func workspaceReviewPreviousSelectionIndex(files []workspace.CompareChange, path, oldPath string, kind domain.WorkspaceGitFileChangeKind) int {
	for index, file := range files {
		if file.Path == path && file.OldPath == oldPath && file.Kind == string(kind) {
			return index
		}
	}
	return 0
}

func workspaceReviewInitialSelection(files []workspace.CompareChange, initial *domain.WorkspaceGitFileChange) (workspace.CompareChange, bool) {
	if initial == nil {
		return workspace.CompareChange{}, false
	}
	for _, file := range files {
		if file.Path == initial.Path && file.Kind == string(initial.Kind) {
			return file, true
		}
	}
	return workspace.CompareChange{}, false
}

// applyWorkspaceHistoryFailure leaves the failed request visible and never
// replaces another page, task, mode or selected file.
func (s *app) applyWorkspaceHistoryFailure(action application.Action, err error) {
	state := s.workspaceUnit.state.workspaceHistory
	if state == nil || !state.matches(action) {
		return
	}
	defer state.publishHistoryView()
	switch action.Kind {
	case "workspace.history":
		if errors.Is(err, workspace.ErrWorkspaceGitHistoryChanged) {
			s.resetWorkspaceHistorySnapshot(state)
			state.Loading, state.HistoryLoading = false, false
			if workspacePayloadBool(action.Payload, "paged") {
				state.HistoryPageError = err.Error()
			} else {
				state.Error = err.Error()
			}
			return
		}
		if sha := stringPayloadValue(action.Payload["messageSha"]); sha != "" {
			if state.HistoryMessageErrors == nil {
				state.HistoryMessageErrors = make(map[string]string)
			}
			state.HistoryMessageErrors[sha], state.HistoryMessageSHA = err.Error(), ""
			return
		}
		state.Loading = false
		if state.HistoryLoading {
			state.HistoryLoading = false
			if workspacePayloadBool(action.Payload, "paged") {
				state.HistoryPageError = err.Error()
			} else {
				state.Error = err.Error()
			}
		}
	case "workspace.diff-files":
		if state.FilesLoading {
			state.FilesLoading = false
			state.Error = err.Error()
		}
	case "workspace.diff-preview":
		if state.PreviewLoading {
			state.PreviewLoading = false
			state.Error = err.Error()
			s.showPendingWorkspaceReviewDiff(state)
		}
	case "workspace.file-preview":
		state.Loading = false
		state.Error = err.Error()
	}
}

func (state *workspaceHistoryState) matches(action application.Action) bool {
	if state == nil || action.TaskID != state.TaskID || action.ServiceID != state.ServiceID ||
		action.ModuleID != state.ModuleID || workspaceHealthPathKey(action.Path) != workspaceHealthPathKey(state.Path) {
		return false
	}
	switch action.Kind {
	case "workspace.history":
		baseline, _ := action.Payload["baselineRef"].(string)
		if workspacePayloadBool(action.Payload, "paged") {
			if !workspaceHistoryPageActionMatches(state, action) {
				return false
			}
			if state.Mode == "review" {
				return state.CompareMode == workspaceReviewCommits && baseline == state.BaselineRef && !workspaceHistoryAllScope(action)
			}
			expected := state.BaselineRef
			if state.AllHistory {
				expected = ""
			}
			return state.Mode == "history" && workspaceHistoryAllScope(action) == state.AllHistory && baseline == expected
		}
		if state.Mode == "review" {
			return state.CompareMode == workspaceReviewCommits && state.HistoryLoading && baseline == state.BaselineRef && !workspacePayloadBool(action.Payload, "allHistory")
		}
		return state.Mode == "history" && state.Loading && workspaceHistoryAllScope(action) == state.AllHistory && baseline == state.BaselineRef
	case "workspace.file-preview":
		return state.Mode == "dirty-files" && state.Loading &&
			nestedPayloadString(action.Payload, "change", "path") == state.SelectedPath &&
			nestedPayloadString(action.Payload, "change", "kind") == string(state.SelectedKind)
	case "workspace.diff-files":
		return state.Mode == "review" && state.Open && state.FilesLoading && workspaceComparePayloadMatches(state, action.Payload)
	case "workspace.diff-preview":
		return state.Mode == "review" && state.Open && state.PreviewLoading && workspaceComparePayloadMatches(state, action.Payload) &&
			stringPayloadValue(action.Payload["sessionId"]) == state.DiffSessionID &&
			nestedPayloadString(action.Payload, "change", "path") == state.SelectedPath &&
			nestedPayloadString(action.Payload, "change", "oldPath") == state.SelectedOldPath &&
			nestedPayloadString(action.Payload, "change", "kind") == string(state.SelectedKind)
	default:
		return false
	}
}

func workspaceComparePayloadMatches(state *workspaceHistoryState, payload map[string]any) bool {
	compare, ok := payload["compare"].(map[string]any)
	if !ok || stringPayloadValue(compare["mode"]) != state.CompareMode {
		return false
	}
	if state.CompareMode == workspaceReviewCommits {
		hashes := workspacePayloadStrings(compare["commitHashes"])
		if len(hashes) != len(state.CommitHashes) {
			return false
		}
		for index := range hashes {
			if hashes[index] != state.CommitHashes[index] {
				return false
			}
		}
	}
	if state.CompareMode == workspaceReviewCommits &&
		(stringPayloadValue(compare["startCommit"]) != state.StartCommit || stringPayloadValue(compare["endCommit"]) != state.EndCommit ||
			workspacePayloadBool(compare, "simulateOnMainline") != state.SimulateOnMainline) {
		return false
	}
	if state.CompareMode == workspaceReviewMainline && workspacePayloadBool(compare, "includeWorkingTree") != state.IncludeWorkingTree {
		return false
	}
	if _, hasExpectedBase := compare["expectedBaseCommit"]; hasExpectedBase && stringPayloadValue(compare["expectedBaseCommit"]) != state.BaseCommit {
		return false
	}
	if _, hasExpectedTarget := compare["expectedTargetCommit"]; hasExpectedTarget && stringPayloadValue(compare["expectedTargetCommit"]) != state.TargetCommit {
		return false
	}
	return true
}

func workspacePayloadStrings(value any) []string {
	switch values := value.(type) {
	case []string:
		return values
	case []any:
		result := make([]string, 0, len(values))
		for _, value := range values {
			if text, ok := value.(string); ok {
				result = append(result, text)
			}
		}
		return result
	default:
		return nil
	}
}

func stringPayloadValue(value any) string {
	text, _ := value.(string)
	return text
}

func workspacePayloadBool(payload map[string]any, key string) bool {
	value, _ := payload[key].(bool)
	return value
}

func nestedPayloadString(payload map[string]any, key, child string) string {
	value, ok := payload[key].(map[string]any)
	if !ok {
		return ""
	}
	text, _ := value[child].(string)
	return text
}

func (s *app) renderWorkspaceFilePreview(p palette, state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview) {
	s.renderWorkspaceFilePreviewBody(p, state, preview, true)
}

func (s *app) renderWorkspaceFilePreviewBody(p palette, state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview, showChoices bool) {
	if preview == nil {
		return
	}
	if preview.UnavailableReason != "" {
		label(preview.UnavailableReason, 11, p.amber).Style(style.Wrap(true))
	}
	if preview.Notice != "" {
		label(preview.Notice, 11, p.muted).Style(style.Wrap(true))
	}

	comparison := preview.Comparison
	hasComparison, hasContent := comparison != nil && len(comparison.Rows) > 0, preview.Content != nil
	if state.SelectedKind == domain.WorkspaceGitAdded {
		// Added files keep their one meaningful source without changing the
		// comparison preference that applies to later files.
		mode := workspace.PreviewContent
		if hasComparison {
			mode = workspace.PreviewComparison
		}
		if message := workspaceFilePreviewTruncationMessage(preview, mode); message != "" {
			label(message, 11, p.amber).Style(style.Wrap(true))
		}
		if hasComparison {
			s.renderWorkspaceComparison(p, state, comparison, false)
		} else if hasContent {
			renderWorkspaceFileContentPreview(p, state, preview).Style(style.Grow(1))
		}
		return
	}
	prepareWorkspacePreviewMode(state, preview)
	if showChoices {
		s.renderWorkspacePreviewChoices(p, state, preview, false)
	}
	changes := state.historyChanges()
	type selection struct {
		mode workspace.WorkspaceFilePreviewMode
		rows bool
	}
	// A new mode may change the renderer. A context projection uses the same
	// viewer and its existing caret, wrap, and scroll state.
	ui.DynamicOn(func() selection {
		changes.Get()
		return selection{mode: state.PreviewMode, rows: state.PreviewMode == workspace.PreviewComparison && state.ChangedLinesOnly}
	}, func(current selection) {
		if message := workspaceFilePreviewTruncationMessage(preview, current.mode); message != "" {
			label(message, 11, p.amber).Style(style.Wrap(true))
		}
		switch {
		case current.mode == workspace.PreviewComparison && hasComparison:
			s.renderWorkspaceComparison(p, state, comparison, current.rows)
		case current.mode == workspace.PreviewContent && hasContent:
			renderWorkspaceFileContentPreview(p, state, preview).Style(style.Grow(1))
		}
	})
}

func prepareWorkspacePreviewMode(state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview) {
	if state.PreviewMode == "" {
		state.PreviewMode = preview.DefaultMode()
	}
	state.PreviewMode = workspacePreviewDisplayedMode(preview, state.PreviewMode)
}

// The same controls appear beside the file identity or on a narrow preview's
// own wrapping row. Changing the toolbar's layout never remounts the editor.
func (s *app) renderWorkspacePreviewChoices(p palette, state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview, inline bool) {
	if preview == nil || state.SelectedKind == domain.WorkspaceGitAdded || preview.Comparison == nil || len(preview.Comparison.Rows) == 0 {
		return
	}
	prepareWorkspacePreviewMode(state, preview)
	changes := state.historyChanges()
	mode := func() workspace.WorkspaceFilePreviewMode { changes.Get(); return state.PreviewMode }
	setMode := func(value workspace.WorkspaceFilePreviewMode) {
		state.saveActiveWorkspaceDiffRenderer()
		state.PreviewMode = value
		s.saveWorkspaceReviewSelection(state)
		state.publishHistoryView()
	}
	row := ui.Row().Key("workspace-file-preview-choices").Style(style.MinWidth(0), style.Gap(5), style.Wrap(true), style.Align(style.Center))
	if inline {
		row.Style(style.NoShrink(true))
	} else {
		row.Style(style.Width(style.Fill))
	}
	row.Children(func() {
		if preview.Content != nil {
			ui.Row().Style(style.Gap(5), style.NoShrink(true)).Children(func() {
				workspacePreviewChoice("workspace-preview-comparison", "左右对比", func() bool { return mode() == workspace.PreviewComparison }, p).
					OnClick(func() { setMode(workspace.PreviewComparison) })
				workspacePreviewChoice("workspace-preview-content", workspacePreviewContentLabel(state, preview), func() bool { return mode() == workspace.PreviewContent }, p).
					OnClick(func() { setMode(workspace.PreviewContent) })
			})
		}
		if !inline {
			ui.Spacer()
		} else if preview.Content != nil {
			ui.Show(func() bool { return mode() == workspace.PreviewComparison }, func() {
				ui.Box().Style(style.Width(1), style.Height(14), style.Margin(0, 3), style.NoShrink(true), style.Background(p.line))
			})
		}
		ui.Show(func() bool { return mode() == workspace.PreviewComparison }, func() {
			ui.Row().Style(style.Gap(5), style.NoShrink(true)).Children(func() {
				for _, option := range []struct {
					key, title, tooltip string
					context, changed    bool
				}{
					{"all", "查看全部", "显示完整文件", false, false},
					{"context", "改动上下文", "显示改动及附近 3 行，相同内容可展开", true, false},
					{"changed", "仅看改动", "严格显示改动行，保留原始行号", false, true},
				} {
					workspacePreviewChoice("workspace-preview-lines-"+option.key, option.title, func() bool {
						changes.Get()
						return state.ChangedLinesOnly == option.changed && state.ContextLinesOnly == option.context
					}, p).Tooltip(option.tooltip).OnClick(func() {
						state.saveActiveWorkspaceDiffRenderer()
						state.ContextLinesOnly, state.ChangedLinesOnly = option.context, option.changed
						s.saveWorkspaceReviewSelection(state)
						state.publishHistoryView()
					})
				}
			})
		})
	})
}

func workspacePreviewContentLabel(state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview) string {
	if state.FileContentLabel != "" {
		if preview.Content.Origin == workspace.PreviewOriginBaseline && state.DiffBaseLabel != "" {
			return state.DiffBaseLabel + "内容"
		}
		return state.FileContentLabel
	}
	switch preview.Content.Origin {
	case workspace.PreviewOriginHead:
		return "HEAD 内容"
	case workspace.PreviewOriginMainline, workspace.PreviewOriginBaseline:
		return "主分支基线"
	case workspace.PreviewOriginSelectedCommits:
		return "选中提交内容"
	default:
		return "文件内容"
	}
}

func workspacePreviewChoice(key, title string, selected func() bool, p palette) ui.Element {
	return workspaceHistoryChoice(key, title, selected, p).Style(style.Height(24), style.MaxWidth(160), style.Padding(4, 10), style.Radius(5), style.NoShrink(true), style.Overflow(style.Clip)).Tooltip(title)
}

// renderWorkspaceCommitHistory and renderWorkspaceDirtyFilePreview are retained
// for the existing manual-proof harnesses. The normal UI now uses the full-page
// review experience below.

func (s *app) renderWorkspaceCommitHistory(p palette, state *workspaceHistoryState) {
	if state == nil {
		return
	}
	c := ui.Current()
	changes := state.historyChanges()
	ui.Show(func() bool { changes.Get(); return state.Loading }, func() {
		label("正在读取提交历史…", 12, p.muted)
	}, func() {
		ui.Show(func() bool { changes.Get(); return len(state.Commits) == 0 }, func() {
			label("相对服务基线没有新增提交。", 12, p.muted).Style(style.Wrap(true))
		}, func() {
			ui.List(func() []domain.WorkspaceGitCommit { changes.Get(); return state.Commits }, workspaceHistoryCommitKey, func(commit domain.WorkspaceGitCommit, _ ui.ListRow) {
				ui.Column().Key("workspace-legacy-commit-"+commit.FullHash).Style(style.Width(style.Fill), style.Gap(5), style.Padding(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9)).Children(func() {
					label(commit.FullHash, 11, p.muted).Style(style.Wrap(true))
					label(commit.Message, 13, p.text).Style(style.Wrap(true))
					committerName := firstNonEmpty(strings.TrimSpace(commit.CommitterName), "未知提交人")
					if strings.TrimSpace(commit.CommitterEmail) != "" {
						label("提交者邮箱："+commit.CommitterEmail, 11, p.muted).Style(style.Wrap(true))
					} else {
						label(committerName, 11, p.muted).Style(style.Wrap(true))
					}
					authorName, authorEmail := firstNonEmpty(strings.TrimSpace(commit.AuthorName), "未知"), strings.TrimSpace(commit.AuthorEmail)
					if authorName != strings.TrimSpace(commit.CommitterName) || authorEmail != strings.TrimSpace(commit.CommitterEmail) {
						author := "作者：" + authorName
						if authorEmail != "" {
							author += " <" + authorEmail + ">"
						}
						label(author, 11, p.muted).Style(style.Wrap(true))
					}
					if commit.FullHash != "" {
						action("workspace-legacy-commit-copy-"+commit.FullHash, "copy", "复制完整提交 SHA", p, false).OnClick(func() {
							s.copyTextToClipboard(c, commit.FullHash, "提交 SHA 已复制")
						})
					}
				})
			}).Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(8))
		})
	})
}

func workspaceHistoryCommitKey(commit domain.WorkspaceGitCommit) string {
	return commit.FullHash
}

func (s *app) renderWorkspaceDirtyFilePreview(p palette, state *workspaceHistoryState) {
	c := ui.Current()
	if state == nil {
		return
	}
	changes := state.historyChanges()
	path := func() string { changes.Get(); return strings.TrimSpace(state.SelectedPath) }
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(path).Style(style.FontSize(12), style.TextColor(p.text), style.Wrap(true), style.Grow(1))
			ui.Show(func() bool { return path() != "" }, func() {
				action("workspace-legacy-file-copy-path", "copy", "复制相对路径", p, false).OnClick(func() {
					s.copyTextToClipboard(c, path(), "相对路径已复制")
				})
			})
		})
		type previewStatus struct {
			loading bool
			error   string
			preview *workspace.WorkspaceGitFilePreview
		}
		ui.DynamicOn(func() previewStatus { changes.Get(); return previewStatus{state.Loading, state.Error, state.Preview} }, func(status previewStatus) {
			switch {
			case status.loading:
				label("正在读取文件差异…", 12, p.muted)
			case status.error != "":
				label(status.error, 12, p.danger).Style(style.Wrap(true))
			case status.preview != nil:
				s.renderWorkspaceFilePreview(p, state, status.preview)
			}
		})
	})
}

func (s *app) renderWorkspaceComparison(p palette, state *workspaceHistoryState, comparison *workspace.WorkspaceFileComparison, changedOnly bool) {
	if state == nil || comparison == nil {
		return
	}
	if native := s.workspaceNativeDiffView(state, comparison); native != nil {
		s.renderWorkspaceNativeComparison(p, state, native)
		return
	}
	renderWorkspaceDiffRows(p, state, comparison, changedOnly)
}

func workspaceComparisonRowChanged(row workspace.WorkspaceFileComparisonRow) bool {
	return row.OldLine == nil || row.OldLine.Kind != workspace.PreviewContext ||
		row.NewLine == nil || row.NewLine.Kind != workspace.PreviewContext
}

func workspaceHistoryChoice(key, text string, selected func() bool, p palette) ui.Element {
	button := ui.ButtonBase().Key(key).Style(
		style.Direction(style.Horizontal), style.Padding(7, 10), style.Gap(5), style.Radius(7),
		style.Background(p.surface), style.When(selected, style.Background(p.selected)),
	).Label(text)
	button.Children(func() { label(text, 10, p.text).Style(style.NoWrap(true)) })
	return button
}

func workspaceChangeKindLabel(kind domain.WorkspaceGitFileChangeKind) string {
	switch kind {
	case domain.WorkspaceGitModified:
		return "修改"
	case domain.WorkspaceGitAdded:
		return "新增"
	case domain.WorkspaceGitDeleted:
		return "删除"
	case domain.WorkspaceGitRenamed:
		return "重命名"
	case domain.WorkspaceGitCopied:
		return "复制"
	case domain.WorkspaceGitTypeChanged:
		return "类型变更"
	case domain.WorkspaceGitConflicted:
		return "冲突"
	case domain.WorkspaceGitUntracked:
		return "未跟踪"
	default:
		return string(kind)
	}
}

func decodeWorkspaceSlice[T any](value any, target *[]T) error {
	content, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if string(content) == "null" {
		*target = []T{}
		return nil
	}
	return json.Unmarshal(content, target)
}

// The review page is rendered by taskWorkspace; this global hook owns only the
// commit-history modal so it cannot render the full review page twice.
func (s *app) renderWorkspaceHistoryDialog(p palette) {
	state := s.workspaceUnit.state.workspaceHistory
	if state == nil || state.Mode != "history" {
		return
	}
	s.renderWorkspaceCommitHistoryDialog(p, state)
}
