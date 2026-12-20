package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

type requirementBatchScope struct {
	identity              requirementListIdentity
	profile, root, sprint string
}

type requirementBatchRow struct {
	key, title               string
	completed, needsBackfill *ui.Signal[bool]
	draft                    domain.RequirementDraftState
	name                     *ui.Signal[string]
	selected                 *ui.Signal[bool]
	outcome                  *ui.Signal[requirementBatchOutcome]
}

type requirementBatchOutcome struct {
	status, detail                              string
	failed, created, unavailable, alreadyLinked bool
}

func (r *requirementBatchRow) selectable() bool {
	outcome := r.outcome.Get()
	return !outcome.created && !outcome.unavailable && !outcome.alreadyLinked
}

type requirementBatchView struct {
	scope                      requirementBatchScope
	naming                     requirementNamingPreparationScope
	branchPrefix               string
	rows                       []*requirementBatchRow
	running, started, stopping *ui.Signal[bool]
	message                    *ui.Signal[string]
	cache                      *asyncjob.Lease
	lease                      *asyncjob.Lease
}

func (s *app) requirementBatchScope() requirementBatchScope {
	return requirementBatchScope{
		identity: s.currentRequirementListIdentity(), profile: s.snapshot.ProfileID, root: s.snapshotTaskRoot(),
		sprint: s.requirementUnit.state.requirementsSelectedSprintKey,
	}
}

func (s *app) currentRequirementBatch() *requirementBatchView {
	view := s.requirementUnit.state.batchCreate
	if view != nil && s.page == "requirements" && view.scope == s.requirementBatchScope() {
		return view
	}
	return nil
}

func (s *app) syncRequirementBatchDialog() {
	state := &s.requirementUnit.state
	view := s.currentRequirementBatch()
	if view == nil && state.batchCreate != nil {
		s.closeRequirementBatch(state.batchCreate)
	}
	if view != nil && !view.running.Peek() {
		view.refreshStatuses(state.requirements)
	}
	if state.batchDialog != nil {
		state.batchDialog.Set(view)
	}
}

func (s *app) openRequirementBatch() {
	state := &s.requirementUnit.state
	if _, ok := s.backend.(application.TaskBatchCreator); !ok || s.page != "requirements" ||
		s.busy || s.loading || len(state.requirements) == 0 || state.requirementsLoading || state.batchCreate != nil {
		return
	}
	if s.profileNeedsTaskRoot() {
		s.pickProfileTaskRoot()
		return
	}
	view := &requirementBatchView{
		scope: s.requirementBatchScope(), naming: s.currentRequirementNamingPreparationScope(),
		branchPrefix: s.configString("defaultBranchPrefix"),
		running:      ui.NewSignal(false), started: ui.NewSignal(false), stopping: ui.NewSignal(false), message: ui.NewSignal(""),
	}
	view.rows = requirementBatchRows(state.requirements, s.taskUnit.state.tasks, view.branchPrefix)
	if view.naming.enabled {
		if prep := state.requirementNaming; prep != nil && prep.scope == view.naming && prep.sprintKey == view.scope.sprint {
			prepared := prep.queue.snapshot().Items
			for _, row := range view.rows {
				view.applyNaming(row, prepared[row.key].Suggestion)
			}
		}
	}
	state.batchCreate = view
	s.readRequirementBatchNames(view)
	s.refreshRequirementDesktop()
}

func requirementBatchRows(items []application.Requirement, tasks []task, branchPrefix string) []*requirementBatchRow {
	linked := make(map[[3]string]struct{})
	for _, item := range tasks {
		if item.id == "" {
			continue
		}
		if link := domain.ParseFeishuWorkItemLink(item.requirementURL); link != nil {
			linked[[3]string{link.Space, link.Kind, link.WorkItemID}] = struct{}{}
		}
	}
	rows := make([]*requirementBatchRow, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, group := range groupRequirementList(items) {
		for _, item := range group.items {
			key := requirementKey(item)
			if seen[key] {
				continue
			}
			seen[key] = true
			number := firstNonEmpty(item.ID, item.WorkItem.ID)
			outcome := requirementBatchOutcome{}
			if link := domain.ParseFeishuWorkItemLink(item.URL); link == nil {
				outcome = requirementBatchOutcome{status: "缺少有效需求链接", unavailable: true}
			} else {
				number = link.WorkItemID
				if _, exists := linked[[3]string{link.Space, link.Kind, link.WorkItemID}]; exists {
					continue
				}
			}
			title := strings.TrimSpace(requirementCardTitle(item.Title))
			name := "需求-" + number
			if clean, err := domain.RequireValidDirectoryName(title); err == nil {
				name = clean
			} else if clean, err := domain.DirectoryName(title); err == nil && (clean != "task" || strings.Contains(strings.ToLower(title), "task")) {
				name = clean
			}
			rows = append(rows, &requirementBatchRow{
				key: key, title: firstNonEmpty(title, "未命名需求"),
				completed:     ui.NewSignal(taskIndexStatusGroup(item.Status) == taskIndexGroupComplete),
				needsBackfill: ui.NewSignal(false),
				draft:         domain.RequirementDraftState{TaskName: name, RequirementLink: item.URL}.ChangeRequirement(item.URL, branchPrefix, &item.Title),
				name:          ui.NewSignal(name), selected: ui.NewSignal(false), outcome: ui.NewSignal(outcome),
			})
		}
	}
	return rows
}

func (v *requirementBatchView) applyNaming(row *requirementBatchRow, suggestion domain.RequirementAiNamingSuggestion) {
	if v.started.Peek() || !row.selectable() || suggestion.FolderName == "" {
		return
	}
	draft, err := row.draft.ApplyAINaming(row.draft.RequirementLink, suggestion, v.branchPrefix)
	if err != nil {
		return
	}
	row.draft = draft
	if !draft.NameEdited {
		row.name.Set(draft.TaskName)
	}
}

func (s *app) readRequirementBatchNames(view *requirementBatchView) {
	backend, ok := s.backend.(application.RequirementNamingCacheBackend)
	identity := s.requirementUnit.state.requirementIdentityJobs
	if !ok || !view.naming.enabled || s.win == nil || identity == nil || !identity.confirmed ||
		identity.state != application.RequirementIdentityAuthenticated || identity.identity == "" {
		return
	}
	type lookup struct {
		row  *requirementBatchRow
		link string
	}
	rows := make([]lookup, 0, len(view.rows))
	for _, row := range view.rows {
		if row.selectable() {
			rows = append(rows, lookup{row, row.draft.RequirementLink})
		}
	}
	cursor := identity.identity
	jobs := &s.requirementUnit.state.batchJobs
	lease, err := jobs.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return
	}
	view.cache = lease
	post := s.requirementBatchPost()
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		for _, row := range rows {
			if lease.Context().Err() != nil {
				return
			}
			suggestion, found, err := backend.CachedRequirementAINaming(lease.Context(), row.link, cursor)
			var identityChanged *application.RequirementIdentityChangedError
			if errors.As(err, &identityChanged) {
				jobs.Post(post, func() {
					if s.currentRequirementBatch() == view {
						s.applyRequirementListIdentityFailure(identityChanged.Snapshot, err)
						s.refreshRequirementDesktop()
					}
				})
				return
			}
			if err == nil && found {
				jobs.Post(post, func() {
					if s.currentRequirementBatch() == view && view.naming == s.currentRequirementNamingPreparationScope() {
						view.applyNaming(row.row, suggestion)
					}
				})
			}
		}
	}()
}

func (s *app) requirementBatchPost() func(func()) bool {
	window := s.win
	return func(callback func()) bool {
		if window == nil || window.IsDestroyed() {
			return false
		}
		window.Update(callback)
		return true
	}
}

func (s *app) closeRequirementBatch(view *requirementBatchView) {
	if s.requirementUnit.state.batchCreate != view {
		return
	}
	if view.cache != nil {
		view.cache.Cancel()
	}
	if view.lease != nil {
		view.lease.Cancel()
	}
	s.requirementUnit.state.batchCreate = nil
}

func (s *requirementController) stopBatchJobs() {
	s.state.batchJobs.Close()
}

func (s *requirementController) closeRequirementBatchJobs(ctx context.Context) error {
	s.stopBatchJobs()
	return s.state.batchJobs.Wait(ctx)
}

func (row *requirementBatchRow) visible() bool {
	outcome := row.outcome.Get()
	return !outcome.created && !outcome.alreadyLinked
}

func (view *requirementBatchView) hasVisibleRows() bool {
	for _, row := range view.rows {
		if row.visible() {
			return true
		}
	}
	return false
}

func (view *requirementBatchView) completionWarnings() string {
	var warnings []string
	for _, row := range view.rows {
		if outcome := row.outcome.Get(); outcome.created && outcome.detail != "" {
			warnings = append(warnings, row.title+"："+outcome.detail)
		}
	}
	return strings.Join(warnings, "\n")
}

func (view *requirementBatchView) selectionCounts() (selected, eligible int) {
	for _, row := range view.rows {
		if row.selectable() {
			eligible++
			if row.selected.Get() {
				selected++
			}
		}
	}
	return
}

func (view *requirementBatchView) selectAll(selected bool) {
	for _, row := range view.rows {
		if !selected || !row.completed.Peek() {
			row.selected.Set(selected && row.selectable())
		}
	}
}

func (view *requirementBatchView) allActiveSelected() (all, hasActive bool) {
	all = true
	for _, row := range view.rows {
		if !row.completed.Get() && row.selectable() {
			hasActive = true
			all = all && row.selected.Get()
		}
	}
	return
}

// A selection made while a work item is open does not authorize backfilling it
// after it ends. A selection made explicitly while ended stays selected.
func (view *requirementBatchView) refreshStatuses(items []application.Requirement) (map[string]application.Requirement, bool) {
	available := make(map[string]application.Requirement, len(items))
	for _, item := range items {
		available[requirementKey(item)] = item
	}
	selectionChanged := false
	for _, row := range view.rows {
		item, exists := available[row.key]
		if !exists || !sameRequirementReaderLink(item.URL, row.draft.RequirementLink) {
			continue
		}
		completed := taskIndexStatusGroup(item.Status) == taskIndexGroupComplete
		if completed == row.completed.Peek() {
			continue
		}
		row.completed.Set(completed)
		row.needsBackfill.Set(completed)
		if completed && row.selected.Peek() {
			row.selected.Set(false)
			selectionChanged = true
		}
	}
	return available, selectionChanged
}

func (view *requirementBatchView) rowsForSubmit(items []application.Requirement, only *requirementBatchRow) []*requirementBatchRow {
	available, selectionChanged := view.refreshStatuses(items)
	if selectionChanged || (only != nil && only.completed.Peek() && !only.selected.Peek()) {
		view.message.Set("需求状态已更新。需要补建已结束的需求时，请手动重新选择后再创建。")
		return nil
	}
	var submitted []*requirementBatchRow
	for _, row := range view.rows {
		if !row.selectable() || (only != nil && row != only) || (only == nil && !row.selected.Peek()) {
			continue
		}
		item, exists := available[row.key]
		if !exists || !sameRequirementReaderLink(item.URL, row.draft.RequirementLink) {
			row.selected.Set(false)
			row.outcome.Set(requirementBatchOutcome{status: "需求已移出当前 Sprint", unavailable: true})
			continue
		}
		submitted = append(submitted, row)
	}
	return submitted
}

func (s *app) startRequirementBatch(view *requirementBatchView, only *requirementBatchRow) {
	backend, ok := s.backend.(application.TaskBatchCreator)
	if !ok || s.win == nil || s.currentRequirementBatch() != view || view.running.Peek() {
		return
	}
	request := application.TaskBatchCreateRequest{
		ExpectedTaskRoot: view.scope.root, ScheduleCodexFirstMessage: s.taskBatchCodexFirstMessageScheduler(),
	}
	if _, verifies := s.backend.(application.RequirementIdentityBackend); verifies {
		identity := s.requirementUnit.state.requirementIdentityJobs
		if identity == nil || !identity.confirmed || identity.state != application.RequirementIdentityAuthenticated || identity.identity == "" {
			view.message.Set("无法确认当前 Meegle 账号，请关闭弹窗并刷新需求列表后再试。")
			return
		}
		request.ExpectedRequirementIdentity = identity.identity
	}
	submitted := view.rowsForSubmit(s.requirementUnit.state.requirements, only)
	for _, row := range submitted {
		request.Rows = append(request.Rows, application.TaskBatchRow{
			RequirementLink: row.draft.RequirementLink, FolderName: row.name.Peek(), FeatureBranch: row.draft.Branch,
		})
	}
	if len(submitted) == 0 {
		return
	}
	jobs := &s.requirementUnit.state.batchJobs
	lease, err := jobs.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		view.message.Set(err.Error())
		return
	}
	view.lease = lease
	view.started.Set(true)
	view.running.Set(true)
	view.stopping.Set(false)
	view.message.Set("")
	if view.cache != nil {
		view.cache.Cancel()
	}
	for _, row := range submitted {
		row.outcome.Set(requirementBatchOutcome{status: "等待创建"})
	}
	post := s.requirementBatchPost()
	snapshotSource := s.backend
	configJSON := s.snapshot.ConfigJSON
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		ctx := lease.Context()
		results, err := backend.CreateTaskBatch(ctx, request, func(progress application.TaskBatchCreateProgress) {
			jobs.Post(post, func() {
				if s.currentRequirementBatch() == view && view.lease == lease {
					applyRequirementBatchProgress(submitted, progress)
				}
			})
		})
		var refresh pageSnapshotRead
		var refreshErr error
		if len(results) != 0 && !jobs.Closed() {
			refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			refresh, refreshErr = s.readRequirementBatchSnapshot(refreshCtx, snapshotSource, configJSON)
			cancel()
		}
		jobs.Post(post, func() {
			snapshot := refresh.snapshot
			if refreshErr == nil && snapshot.ConfigJSON != "" &&
				snapshot.Home == s.snapshot.Home && snapshot.ProfileID == s.snapshot.ProfileID &&
				s.snapshotTaskRoot() == view.scope.root &&
				(s.snapshot.ConfigJSON == configJSON || s.snapshot.ConfigJSON == snapshot.ConfigJSON) {
				s.applySnapshot(refresh.merge(s.snapshot))
			}
			if s.currentRequirementBatch() == view && view.lease == lease {
				var identityChanged *application.RequirementIdentityChangedError
				if errors.As(err, &identityChanged) {
					s.applyRequirementListIdentityFailure(identityChanged.Snapshot, err)
					s.refreshRequirementDesktop()
					return
				}
				view.finish(submitted, results, err, refreshErr)
				view.refreshStatuses(s.requirementUnit.state.requirements)
			}
		})
	}()
}

func (s *app) readRequirementBatchSnapshot(ctx context.Context, backend snapshotReader, configJSON string) (pageSnapshotRead, error) {
	if err := s.acquireBackend(ctx); err != nil {
		return pageSnapshotRead{}, err
	}
	defer s.releaseBackend()
	if scoped, ok := backend.(scopedSnapshotReader); ok {
		request := application.SnapshotRequest{Tasks: true}
		snapshot, err := scoped.SnapshotFor(ctx, request)
		if err != nil {
			return pageSnapshotRead{}, err
		}
		if snapshot.ConfigJSON == configJSON {
			return pageSnapshotRead{snapshot: snapshot, partial: true, request: request}, nil
		}
	}
	snapshot, err := backend.Snapshot(ctx)
	return pageSnapshotRead{snapshot: snapshot}, err
}

func applyRequirementBatchProgress(rows []*requirementBatchRow, progress application.TaskBatchCreateProgress) {
	if progress.Index < 0 || progress.Index >= len(rows) {
		return
	}
	row := rows[progress.Index]
	if progress.Result != nil {
		row.applyResult(*progress.Result)
	} else if progress.Creation != nil {
		row.outcome.Set(requirementBatchOutcome{status: "创建中", detail: progress.Creation.Message})
	}
}

func (row *requirementBatchRow) applyResult(result application.TaskBatchRowResult) {
	if result.Err != nil {
		switch {
		case errors.Is(result.Err, context.Canceled):
			row.outcome.Set(requirementBatchOutcome{status: "已停止"})
		case errors.Is(result.Err, workspace.ErrRequirementTaskAlreadyAssociated):
			row.selected.Set(false)
			row.outcome.Set(requirementBatchOutcome{status: "已创建", alreadyLinked: true})
		default:
			row.outcome.Set(requirementBatchOutcome{status: "创建失败", detail: result.Err.Error(), failed: true})
		}
		return
	}
	row.name.Set(firstNonEmpty(result.Result.Data.TaskDirectoryName, result.Row.FolderName, row.name.Peek()))
	row.selected.Set(false)
	row.outcome.Set(requirementBatchOutcome{status: "已创建", detail: result.Result.Text, created: true})
}

func (view *requirementBatchView) finish(rows []*requirementBatchRow, results []application.TaskBatchRowResult, err, refreshErr error) {
	for _, result := range results {
		applyRequirementBatchProgress(rows, application.TaskBatchCreateProgress{Index: result.Index, Result: &result})
	}
	succeeded, failed, skipped := 0, 0, 0
	for _, row := range rows {
		outcome := row.outcome.Peek()
		switch {
		case outcome.created:
			succeeded++
		case outcome.failed:
			failed++
		case outcome.alreadyLinked:
			skipped++
		case outcome.status != "已停止":
			row.outcome.Set(requirementBatchOutcome{status: "未创建"})
		}
	}
	message := fmt.Sprintf("已创建 %d 个", succeeded)
	if failed > 0 {
		message += fmt.Sprintf("，%d 个失败", failed)
	}
	if skipped > 0 {
		message += fmt.Sprintf("，%d 个已关联，已跳过", skipped)
	}
	if errors.Is(err, context.Canceled) {
		message += "。已停止本批操作"
	} else if err != nil {
		message += "。" + err.Error()
	}
	if refreshErr != nil {
		message += "。任务列表刷新失败：" + refreshErr.Error()
	}
	if view.completionWarnings() != "" {
		message += "。部分任务有后续操作提示"
	}
	view.message.Set(message)
	view.running.Set(false)
	view.stopping.Set(false)
	view.lease = nil
}
