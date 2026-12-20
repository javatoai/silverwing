package desktop

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/ui"
)

type uatBatchScope struct {
	owner            taskFilesIdentity
	profile, groupID string
}

type uatBatchTarget struct {
	item                      application.UATBatchReleaseItem
	createdAt, service, alias string
	unavailable               string
}

type uatBatchRowOutcome struct {
	status, detail string
	release        application.CLIUATOperationResult
}

type uatBatchReleaseDialog struct {
	open, completed bool
	scope           uatBatchScope
	title           string
	history         *tagHistoryViewState
	connection      context.Context
	configuration   string
	previewRequest  *genbuReadRequest
	targets         []uatBatchTarget
	selected        map[string]bool
	confirmed       []application.UATBatchReleaseItem
	submitted       []uatBatchTarget
	rows            []uatBatchRowOutcome
	failure         string
	scroll          *ui.ScrollState
}

func (s *app) tagBatchReleaseScope(groupID string) uatBatchScope {
	return uatBatchScope{owner: s.taskFilesIdentity(), profile: s.snapshot.ProfileID, groupID: groupID}
}

func (s *app) tagBatchReleaseRecords(taskID, groupID string) []application.TagRecord {
	var records []application.TagRecord
	for _, record := range s.snapshot.TagHistory {
		if record.TaskID == taskID && record.BatchID == groupID {
			records = append(records, record)
		}
	}
	return records
}

func (s *app) tagBatchReleaseTargets(records []application.TagRecord, groupID string, checkBuild bool) ([]uatBatchTarget, string) {
	if len(records) == 0 {
		return nil, "未找到该批次的 Tag 记录"
	}
	cfg, err := s.readSnapshotAppConfig()
	if err != nil {
		return nil, "无法读取服务配置"
	}
	targets := make([]uatBatchTarget, 0, len(records))
	for _, record := range records {
		if record.BatchID != groupID {
			return nil, "批次内的 Tag 记录已变化"
		}
		service, lookupErr := cfg.Service(record.ServiceID)
		if lookupErr == nil && !service.GenbuProbeEnabled {
			continue
		}
		_, reason := s.tagUATPodTargetService(record, checkBuild)
		targets = append(targets, uatBatchTarget{
			item:      application.UATBatchReleaseItem{OperationID: record.ID, ServiceID: record.ServiceID, ModuleID: record.ModuleID, Tag: record.Tag},
			createdAt: record.CreatedAt, service: firstNonEmpty(service.DisplayName, record.ServiceName, record.ServiceID, "批次记录"),
			alias: service.GenbuServiceName, unavailable: reason,
		})
	}
	// Probe refreshes can reorder the history. The batch's identity follows its members.
	slices.SortFunc(targets, func(a, b uatBatchTarget) int { return strings.Compare(a.item.OperationID, b.item.OperationID) })
	for i := 1; i < len(targets); i++ {
		if targets[i].item.OperationID == targets[i-1].item.OperationID {
			return nil, "批次中存在重复的 Tag 记录"
		}
	}
	return targets, ""
}

func (s *app) tagBatchReleaseCurrent(scope uatBatchScope, history *tagHistoryViewState) bool {
	return s.page == "tasks" && s.tab == taskTagTab && !s.workspaceReviewPageVisible() &&
		!scope.owner.archived && s.tagHistoryStateCurrent(history) && s.tagBatchReleaseScope(scope.groupID) == scope
}

func (s *app) openUATBatchRelease(history *tagHistoryViewState, group tagHistoryGroup, targets []uatBatchTarget) {
	scope := s.tagBatchReleaseScope(group.Item.GroupID)
	if group.Item.BatchID == nil || len(targets) == 0 ||
		!s.tagBatchReleaseCurrent(scope, history) || s.busy || s.taskServicesUnit.uatWriteRunning() {
		return
	}
	d := &uatBatchReleaseDialog{
		scope: scope, history: history, title: firstNonEmpty(group.Item.FolderName, s.taskUnit.currentTask().title, "Tag 批次"),
		connection: s.integrationContext("genbu"), configuration: s.tagConfigurationIdentity(),
		targets: targets, selected: make(map[string]bool),
	}
	d.targets = s.matchingUATBatchTargets(d, true)
	if len(d.targets) == 0 {
		return
	}
	s.openUATBatchDialog(d)
}

// The batch and its service/Tag pairs are fixed. Build evidence can change
// independently while the selector is open.
func (s *app) matchingUATBatchTargets(d *uatBatchReleaseDialog, checkBuild bool) []uatBatchTarget {
	if d.connection.Err() != nil || !s.tagBatchReleaseCurrent(d.scope, d.history) || s.tagConfigurationIdentity() != d.configuration {
		return nil
	}
	records := s.tagBatchReleaseRecords(d.history.TaskID, d.scope.groupID)
	active, reason := s.tagBatchReleaseTargets(records, d.scope.groupID, checkBuild)
	if reason != "" || !slices.EqualFunc(d.targets, active, func(a, b uatBatchTarget) bool {
		a.unavailable, b.unavailable = "", ""
		return a == b
	}) {
		return nil
	}
	return active
}

func (s *app) openUATBatchDialog(d *uatBatchReleaseDialog) {
	s.closeUATPodAction(s.taskServicesUnit.uatDialog)
	s.closeUATBatchDialog(s.taskServicesUnit.uatBatchDialog)
	s.closeGenbuReadDialogs()
	s.leaveLinkedTaskServices()
	d.open = true
	d.scroll = ui.NewScrollState()
	s.taskServicesUnit.uatBatchDialog = d
	s.refreshDesktop()
}

func (s *app) closeUATBatchDialog(d *uatBatchReleaseDialog) {
	if d != nil && s.taskServicesUnit.uatBatchDialog == d {
		s.taskServicesUnit.uatBatchDialog = nil
		d.open = false
		cancelGenbuRead(&d.previewRequest)
	}
}

func (s *app) activeUATBatchTargets(d *uatBatchReleaseDialog) []uatBatchTarget {
	if d == nil || !d.open || s.taskServicesUnit.uatBatchDialog != d || s.taskServicesUnit.stopped {
		return nil
	}
	return s.matchingUATBatchTargets(d, !d.completed && s.taskServicesUnit.uatBatchSubmission != d)
}

func (s *app) syncUATBatchDialog(d *uatBatchReleaseDialog) bool {
	active := s.activeUATBatchTargets(d)
	if len(active) == 0 {
		return false
	}
	// Keep the submitted targets and receipt intact after dispatch.
	if d.completed || s.taskServicesUnit.uatBatchSubmission == d {
		return true
	}
	d.targets = active
	removed := false
	for _, target := range active {
		if id := target.item.OperationID; target.unavailable != "" && d.selected[id] {
			delete(d.selected, id)
			removed = true
		}
	}
	if removed {
		d.changeSelection()
		d.failure = "已取消勾选不可发布的服务，请重新核对发布目标。"
	}
	return true
}

// A click or a preflight response can arrive before the next UI refresh.
// Never silently narrow a request to the remaining eligible services.
func (s *app) uatBatchSelectionCurrent(d *uatBatchReleaseDialog) bool {
	if d == nil || d.completed || s.taskServicesUnit.uatBatchSubmission == d {
		return false
	}
	active := s.activeUATBatchTargets(d)
	return len(active) != 0 && !slices.ContainsFunc(active, func(target uatBatchTarget) bool {
		return d.selected[target.item.OperationID] && target.unavailable != ""
	})
}

func (d *uatBatchReleaseDialog) action(phase string, items []application.UATBatchReleaseItem) application.Action {
	payload := tagHistoryScopePayload(d.history)
	payload["groupId"], payload["items"] = d.scope.groupID, items
	payload["explicitSelection"] = true
	return application.Action{Kind: "tag.history.uat-batch-" + phase, TaskID: d.history.TaskID, Payload: payload}
}

func (d *uatBatchReleaseDialog) selectedTargets() []uatBatchTarget {
	var selected []uatBatchTarget
	for _, target := range d.targets {
		if d.selected[target.item.OperationID] && target.unavailable == "" {
			selected = append(selected, target)
		}
	}
	return selected
}

func (d *uatBatchReleaseDialog) changeSelection() {
	cancelGenbuRead(&d.previewRequest)
	d.rows, d.confirmed, d.failure = nil, nil, ""
}

func (s *app) previewUATBatchRelease(d *uatBatchReleaseDialog) {
	defer s.refreshDesktop()
	if !s.uatBatchSelectionCurrent(d) || s.busy || s.taskServicesUnit.uatWriteRunning() || d.previewRequest != nil || len(d.confirmed) != 0 {
		return
	}
	targets := d.selectedTargets()
	if len(targets) == 0 {
		return
	}
	d.changeSelection()
	items := make([]application.UATBatchReleaseItem, 0, len(targets))
	for _, target := range targets {
		items = append(items, target.item)
	}
	s.runGenbuRead(&d.previewRequest, func() bool { return s.uatBatchSelectionCurrent(d) }, d.action("preview", items), func(result application.ActionResult, err error) {
		s.finishUATBatchPreview(d, result, err)
	})
}

func (t uatBatchTarget) matchesItem(item application.UATBatchReleaseItem) bool {
	item.Preflight = ""
	return item == t.item
}

func (t uatBatchTarget) matchesResult(result application.CLIUATOperationResult) bool {
	return result.Action == uatRelease && strings.EqualFold(result.Environment, "uat") && result.GenbuService == t.alias && result.Tag == t.item.Tag
}

func (s *app) finishUATBatchPreview(d *uatBatchReleaseDialog, result application.ActionResult, err error) {
	if !s.uatBatchSelectionCurrent(d) {
		return
	}
	response, ok := result.Data.(application.UATBatchReleaseResult)
	targets := d.selectedTargets()
	valid := ok && len(targets) != 0 && len(response.Items) == len(targets)
	items := make([]application.UATBatchReleaseItem, 0, len(targets))
	rows := make([]uatBatchRowOutcome, len(d.targets))
	selectedIndex := 0
	for i, target := range d.targets {
		if !d.selected[target.item.OperationID] || target.unavailable != "" {
			continue
		}
		j := selectedIndex
		selectedIndex++
		rows[i].status = "not-sent"
		if j >= len(response.Items) || !target.matchesItem(response.Items[j].Item) {
			valid = false
			continue
		}
		row := response.Items[j]
		rows[i].detail = row.Error
		if row.Error != "" || row.Result.Status != "preview" || row.Result.Preflight == "" || !target.matchesResult(row.Result) ||
			row.Result.GroupID <= 0 || row.Result.Group == "" || row.Result.Namespace == "" || row.Result.PodCount <= 0 {
			valid = false
			continue
		}
		item := target.item
		item.Preflight = row.Result.Preflight
		items = append(items, item)
		release := row.Result
		release.Preflight = ""
		rows[i] = uatBatchRowOutcome{status: "preview", release: release}
	}
	if err != nil || !valid {
		d.rows, d.failure = rows, "批次未提交，无法核对全部发布目标。"
		if err != nil {
			d.failure = err.Error()
		}
		return
	}
	d.rows, d.confirmed = rows, items
}

func (s *app) submitUATBatchRelease(d *uatBatchReleaseDialog) {
	defer s.refreshDesktop()
	if !s.uatBatchSelectionCurrent(d) || len(d.confirmed) == 0 || d.previewRequest != nil {
		return
	}
	unit := &s.taskServicesUnit
	if s.busy || unit.uatWriteRunning() {
		d.failure = "有操作正在执行，完成后可重试。"
		return
	}
	targets := d.selectedTargets()
	if len(targets) != len(d.confirmed) {
		d.changeSelection()
		return
	}
	for i, target := range targets {
		if !target.matchesItem(d.confirmed[i]) {
			d.changeSelection()
			return
		}
	}
	d.failure = ""
	d.submitted = targets
	unit.uatBatchSubmission = d
	if !s.dispatchUATWrite(d.action("submit", slices.Clone(d.confirmed)), func(result application.ActionResult, err error) { s.finishUATBatchRelease(d, result, err) }) {
		unit.uatBatchSubmission = nil
		d.submitted = nil
		d.failure = "Genbu 操作不可用，请重试。"
	}
}

func (s *app) finishUATBatchRelease(d *uatBatchReleaseDialog, result application.ActionResult, err error) {
	unit := &s.taskServicesUnit
	if unit.uatBatchSubmission != d {
		return
	}
	unit.uatBatchSubmission = nil
	d.completed = true
	if err != nil {
		d.failure = err.Error()
	}
	response, _ := result.Data.(application.UATBatchReleaseResult)
	d.rows = make([]uatBatchRowOutcome, len(d.targets))
	counts := map[string]int{}
	submitted := make(map[string]int, len(d.submitted))
	for i, target := range d.submitted {
		submitted[target.item.OperationID] = i
	}
	for i, target := range d.targets {
		j, sent := submitted[target.item.OperationID]
		if !sent {
			d.rows[i].status = "unselected"
			continue
		}
		outcome := uatBatchRowOutcome{status: "unknown"}
		if j < len(response.Items) && target.matchesItem(response.Items[j].Item) {
			row := response.Items[j]
			outcome.detail = row.Error
			switch {
			case row.Result.Status == "submitted" && target.matchesResult(row.Result):
				outcome.status = "submitted"
				outcome.release = row.Result
			case row.Result.Status == "preview" || row.Result.Status == "not-sent" || row.Result.Status == "rejected":
				outcome.status = "not-sent"
			}
		}
		d.rows[i] = outcome
		counts[outcome.status]++
	}
	s.checkSubmittedUATBatchPods(d)
	if len(s.activeUATBatchTargets(d)) == 0 {
		scope := d.title + " · 批量发布到 UAT"
		if counts["submitted"] == len(d.submitted) && err == nil {
			s.lastError, s.lastMessage = "", fmt.Sprintf("%s · 已提交 %d 项", scope, counts["submitted"])
		} else {
			s.lastMessage, s.lastError = "", fmt.Sprintf("%s · 已提交 %d 项 · 未提交 %d 项 · 待确认 %d 项", scope, counts["submitted"], counts["not-sent"], counts["unknown"])
		}
	}
}
