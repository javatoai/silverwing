package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
	"silverwing-go/internal/editor"
)

func (s *app) dispatch(action application.Action) {
	s.dispatchTaskContextAction(action, nil)
}

// Task-menu actions carry a private, transient context in the action payload so
// the backend can revalidate it without making that task the visible selection.
func (s *app) dispatchTaskContextAction(action application.Action, scope *taskMenuScope) {
	s.dispatchTaskContextActionWithCompletion(action, scope, nil)
}

// The archive batch observes completion only after each ordinary delete has
// reconciled its snapshot and released the document and terminal barriers.
func (s *app) dispatchTaskContextActionWithCompletion(action application.Action, scope *taskMenuScope, complete func(application.ActionResult, error, error)) {
	started := false
	if complete != nil {
		defer func() {
			if !started {
				message := firstNonEmpty(s.lastError, "任务删除未能开始，请重试。")
				complete(application.ActionResult{}, errors.New(message), nil)
			}
		}()
	}
	if s.materialsGitRunning() {
		switch action.Kind {
		case "migration.apply", "migration.recover", "task.delete", "workspace.remove", "config.materials-root.save", "config.task-root.save":
			s.lastError = "资料 Git 同步正在执行，请稍后重试"
			return
		case "config.documents-git.bind", "config.documents-git.unbind":
			if materialsMutationNeedsWatchBarrier(action) {
				s.lastError = "资料 Git 同步正在执行，请稍后重试"
				return
			}
		}
	}
	var scopeUpdate func(func())
	var scopeWindow *mygo.Window
	if scope != nil {
		if !application.DescribeAction(action.Kind).TaskMenuScoped || action.TaskID != scope.taskID || !s.taskMenuScopeCurrent(*scope) {
			s.lastError = "任务或配置已变化，请重新打开任务菜单。"
			return
		}
		owned := *scope
		scope = &owned
		action = taskMenuContextAction(action, owned)
		window := s.win
		scopeWindow = window
		scopeUpdate = taskContextUpdater(window, s.taskUnit.state.taskContextUpdate)
		if scopeUpdate == nil {
			s.lastError = errTaskContextChanged.Error()
			return
		}
	}
	if s.dispatchTagJobAction(action) {
		return
	}
	if s.dispatchIndependentSystemOpen(action) {
		return
	}
	if s.dispatchIndependentSettingsConfigRead(action) {
		return
	}
	if s.dispatchIndependentTaskDeleteRisks(action) {
		return
	}
	if s.dispatchIndependentSettingsExtensionRead(action) {
		return
	}
	if s.dispatchSkillsBrowserRead(action) {
		return
	}
	if s.dispatchWorkspaceCommandJob(action) {
		return
	}
	if s.dispatchDeveloperToolJob(action) {
		return
	}
	if s.dispatchIndependentCLI(action) {
		return
	}
	if s.dispatchIndependentRequirementContent(action) {
		return
	}
	if s.dispatchIndependentWorkspaceHistory(action) {
		return
	}
	if s.dispatchIndependentMaterialsFileAction(action) {
		return
	}
	if s.busy {
		s.lastError = "当前有操作正在执行，请等待完成或取消后重试。"
		if s.win != nil {
			s.win.Invalidate()
		}
		return
	}
	if s.backend == nil {
		s.lastError = "应用后端不可用。"
		if s.win != nil {
			s.win.Invalidate()
		}
		return
	}
	var renamePlan *markdownAutosaveRenamePlan
	var renameRoot string
	if action.Kind == "document.rename" {
		name := payloadString(action.Payload, "name")
		if err := documents.ValidateFileName(name); err != nil {
			s.lastError = err.Error()
			return
		}
		task := s.taskUnit.taskByID(action.TaskID)
		var err error
		renameRoot = task.materialsPath
		renamePlan, err = s.captureMarkdownAutosaveRename(action.TaskID, renameRoot, action.Path, filepath.Join(filepath.Dir(action.Path), name))
		if err != nil {
			s.lastError = err.Error()
			return
		}
		payload := make(map[string]any, len(action.Payload)+3)
		for key, value := range action.Payload {
			payload[key] = value
		}
		payload["desktopRenameTaskPath"] = task.path
		payload["desktopRenameTaskCreatedAt"] = task.createdAt
		payload["desktopRenameMaterialsRoot"] = renameRoot
		action.Payload = payload
	}
	migrationPlan, captureErr := s.captureMarkdownTaskRootMigration(action)
	if captureErr != nil {
		s.lastError = captureErr.Error()
		if s.win != nil {
			s.win.Invalidate()
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	documentsDraftPlan := s.documentsGitDraftPlan(action)
	watchBarrier := s.pauseMaterialsLiveRefresh(action)
	fileBarrier := s.pauseMaterialsFileJobs(action)
	s.cancelOperation = cancel
	s.busy = true
	s.operation = actionLabel(action.Kind)
	s.operationKind = action.Kind
	s.operationCancelling = false
	s.lastError = ""
	s.lastMessage = ""
	var terminalDeleteBarrier func(context.Context) error
	if action.Kind == "task.delete" {
		terminalDeleteBarrier = s.prepareTaskTerminalDelete(action.TaskID)
	}
	if s.win != nil {
		s.win.Invalidate()
	}
	migrationProgress, finishMigrationProgress := s.taskRootMigrationProgressUpdates(ctx, action)
	taskCreationProgress := s.taskCreationProgressUpdates(ctx, action)
	var scheduleCodexFirstMessage func(application.TaskCodexFirstMessageJob)
	if action.Kind == "task.create" {
		scheduleCodexFirstMessage = s.taskCodexFirstMessageScheduler()
	}

	started = true
	go func() {
		defer finishMigrationProgress()
		var renameLease *markdownAutosaveRenameLease
		var migrationLease *markdownTaskRootMigrationLease
		err := fileBarrier.wait(ctx)
		if err == nil && terminalDeleteBarrier != nil {
			err = terminalDeleteBarrier(ctx)
		}
		if err == nil {
			migrationPlan, err = s.settleMaterialsBeforeRootAction(ctx, action, fileBarrier, migrationPlan)
		}
		if err == nil && renamePlan != nil {
			renameLease, err = s.prepareMarkdownAutosaveRename(ctx, renamePlan)
		}
		if err == nil && migrationPlan != nil {
			migrationLease, err = s.prepareMarkdownTaskRootMigration(ctx, migrationPlan)
		}
		if err == nil {
			err = watchBarrier.wait(ctx)
		}
		var documentsDraftLease *editor.AutosaveLease
		if err == nil {
			documentsDraftLease, err = documentsDraftPlan.prepare(ctx)
		}
		backendAcquired := false
		if err == nil {
			err = s.acquireBackend(ctx)
			backendAcquired = err == nil
		}
		if err == nil && scope != nil {
			err = waitForTaskMenuScope(ctx, scopeUpdate, func() bool {
				if scopeWindow != nil && scopeWindow.IsDestroyed() {
					return false
				}
				return s.taskMenuScopeCurrent(*scope)
			}, func() bool { return scopeWindow != nil && scopeWindow.IsDestroyed() })
		}
		var result application.ActionResult
		var refreshed application.Snapshot
		var refreshErr error
		var backendDispatched bool
		if err == nil {
			if canceled := ctx.Err(); canceled != nil {
				err = canceled
			} else if typed, ok := s.backend.(application.TaskRootMigrationDispatcher); ok && action.Kind == "migration.apply" {
				backendDispatched = true
				result, err = typed.DispatchTaskRootMigration(ctx, action, migrationProgress)
			} else {
				backendDispatched = true
				result, err = executeTaskOperation(ctx, s.backend, action, taskCreationProgress, scheduleCodexFirstMessage)
			}
			if (err == nil && reloadsSnapshot(action.Kind)) || application.DescribeAction(action.Kind).RefreshOnError || (migrationLease != nil && backendDispatched) {
				refreshContext := ctx
				var stopRefresh context.CancelFunc
				if (err != nil && (settingsExtensionSourceSaveAction(action.Kind) || migrationLease != nil)) ||
					(action.Kind == "task.delete" && ctx.Err() != nil) {
					// A source can be durably saved before a canceled checkout.
					// Read its committed configuration even after cancellation.
					refreshContext, stopRefresh = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				}
				refreshed, refreshErr = s.backend.Snapshot(refreshContext)
				if stopRefresh != nil {
					stopRefresh()
				}
			}
		}
		if backendAcquired {
			s.releaseBackend()
		}
		if s.win == nil || s.win.IsDestroyed() {
			_ = documentsDraftPlan.finish(documentsDraftLease, action.Kind, result, err)
			fileBarrier.Abandon()
			if renameLease != nil {
				renameLease.Abandon(materialsRenameCompleted(result))
			}
			abandonMarkdownTaskRootDispatch(migrationLease, result, backendDispatched, refreshed, refreshErr)
			return
		}
		s.win.Update(func() {
			if draftErr := documentsDraftPlan.finish(documentsDraftLease, action.Kind, result, err); draftErr != nil {
				defer func() { s.lastError = "仓库已切换，原仓库草稿状态需要检查：" + draftErr.Error() }()
			}
			// The window can close after the worker queues this callback.
			// Shutdown drains queued updates; keep that path lease-only too.
			if s.win == nil || s.win.IsDestroyed() {
				fileBarrier.Abandon()
				if renameLease != nil {
					renameLease.Abandon(materialsRenameCompleted(result))
				}
				abandonMarkdownTaskRootDispatch(migrationLease, result, backendDispatched, refreshed, refreshErr)
				return
			}
			if complete != nil {
				defer func() { complete(result, err, refreshErr) }()
			}
			defer func() { s.finishSettingsAutosaveAction(action, result, errors.Join(err, refreshErr)) }()
			defer func() { s.finishMeegleProjectPickerSave(action, result, err, refreshErr) }()
			defer func() { s.finishTaskRootChangeAction(action, result, errors.Join(err, refreshErr)) }()
			defer s.resumeMaterialsLiveRefresh(watchBarrier)
			defer s.resumeMaterialsFileJobs(fileBarrier)
			s.busy = false
			if action.Kind == "task.delete" {
				delete(s.taskTerminalUnit.deleting, action.TaskID)
			}
			s.operation = ""
			s.operationKind = ""
			s.operationCancelling = false
			s.cancelOperation = nil
			if scope != nil && !s.taskMenuScopeCurrent(*scope) {
				lifecycleOwnResult := backendDispatched && refreshErr == nil &&
					s.taskLifecycleResultBelongsToContext(action, *scope, refreshed)
				if !lifecycleOwnResult && action.Kind == "task.delete" {
					s.closeStaleTaskDeleteSubmission(action)
				}
				if !lifecycleOwnResult {
					return // A late task result cannot replace another context's UI.
				}
			}
			if s.finishSettingsLogsAction(action, result, err) {
				return
			}
			if settingsExtensionRead(action) && !s.settingsExtensionActionRelevant(action) {
				return
			}
			if renameLease != nil {
				if leaseErr := completeMaterialsRenameLease(renameLease, renameRoot, action, result); leaseErr != nil {
					s.lastError = "名称已更新，但草稿迁移未完成：" + leaseErr.Error()
				}
			}
			migrationCommitted, migrationLeaseErr := completeMarkdownTaskRootDispatch(migrationLease, result, backendDispatched, refreshed, refreshErr, err)
			if migrationLeaseErr != nil {
				if err == nil {
					err = migrationLeaseErr
				} else {
					err = fmt.Errorf("%w；%v", err, migrationLeaseErr)
				}
			}
			if err != nil {
				if migrationCommitted && refreshErr == nil && refreshed.ConfigJSON != "" {
					s.applySnapshot(refreshed)
				}
				if settingsExtensionSourceSaveAction(action.Kind) {
					if refreshErr == nil && refreshed.ConfigJSON != "" {
						s.applySnapshot(refreshed)
						s.reconcileSettingsExtensionSourceSave(action, refreshed, err)
					} else {
						s.settingsExtensionSourceRecoveryFailure(action, err, refreshErr)
					}
					return
				}
				if s.applyTagHistoryMutationFailure(action, result, err) {
					return
				}
				if s.applyTagHistoryRefreshFailure(action, err) {
					return
				}
				if (action.Kind == "codex.run" || action.Kind == "task.tools-launch" || action.Kind == "task.delete" || action.Kind == "task.restore-recycled-workspaces") && refreshErr == nil && refreshed.ConfigJSON != "" {
					// A failed launcher persists its FAILED tool state; task deletion
					// may finish removal while reporting retained backup cleanup errors.
					s.applySnapshot(refreshed)
				}
				if action.Kind == "task.delete" && refreshErr != nil {
					err = fmt.Errorf("%w；刷新任务列表失败：%v", err, refreshErr)
				}
				if s.applyTaskDeleteActionFailure(action, err) {
					return
				}
				if s.applySettingsExtensionFailure(action, err) {
					return
				}
				if s.applyMaterialsFileActionFailure(action, err) {
					return
				}
				if s.applyMeegleProjectCatalogFailure(action, err) || s.applyRequirementContentFailure(action, err) {
					return
				}
				if strings.HasPrefix(action.Kind, "skills.") {
					s.ensureSkillsBrowser().handleFailure(action, err)
				}
				if s.taskCreationActionError(action, err) {
					return
				}
				if s.taskAppendActionError(action, err) {
					return
				}
				if s.applyTagWorkspaceCheckFailure(action, err) {
					return
				}
				if s.applyTagTargetFailure(action, err) {
					return
				}
				if tagStatusAction(action.Kind) {
					s.applyTagStatusFailure(action, err)
					return
				}
				if workspaceDedicatedResult(action.Kind) || workspaceRepairAction(action.Kind) {
					s.applyWorkspaceCommandFailure(action, err)
					s.applyWorkspaceMergeFailure(action, err)
					s.applyWorkspaceMergeBatchFailure(action, err)
					s.applyWorkspaceGitFlowFailure(action, err)
					s.applyWorkspaceRemovalFailure(action, err)
					s.applyWorkspaceRepairFailure(action, err)
					s.applyWorkspaceHistoryFailure(action, err)
					return
				}
				if action.Kind == "instructions.read" {
					s.applyInstructionReadFailure(action, err)
					return
				}
				if action.Kind == "instructions.save" && dataBool(action.Payload, "localTaskRules") {
					s.applyTaskLocalNoteSave(action, application.ActionResult{}, err)
					return
				}
				s.lastError = err.Error()
				if action.Kind == "service.save" && s.workspaceUnit.state.serviceEditor != nil {
					s.workspaceUnit.state.serviceEditor.saving = false
					s.workspaceUnit.state.serviceEditor.error = err.Error()
				}
				if action.Kind == "repository.choices" && s.workspaceUnit.state.serviceEditor != nil && payloadString(action.Payload, "requestKey") == s.workspaceUnit.state.serviceEditor.choicesRequest {
					s.workspaceUnit.state.serviceEditor.choicesLoading = false
					s.workspaceUnit.state.serviceEditor.choicesError = err.Error()
					if s.workspaceUnit.state.serviceEditor.section == "git" && !s.workspaceUnit.state.serviceEditor.addressesLoaded {
						s.requestServiceRepositoryAddresses(false)
					}
				}
				if action.Kind == "repository.addresses" && s.workspaceUnit.state.serviceEditor != nil && payloadString(action.Payload, "requestKey") == s.workspaceUnit.state.serviceEditor.addressesRequest {
					s.workspaceUnit.state.serviceEditor.addressesLoading = false
					s.workspaceUnit.state.serviceEditor.addressesError = err.Error()
				}
				if action.Kind == "requirements.list" || action.Kind == "requirements.refresh" {
					s.requirementUnit.state.requirementsLoading = false
					s.requirementUnit.state.requirementsLoadError = err.Error()
				}
				if action.Kind == "document.list" && action.TaskID == s.taskUnit.currentTask().id {
					// Treat a failed initial read as settled so a capture cannot wait forever.
					s.materialsUnit.state.documentsRequested = false
					s.materialsUnit.state.documentsLoaded = true
				}
				if action.Kind == "document.read" && action.TaskID == s.taskUnit.currentTask().id && action.Path == s.materialsUnit.state.documentPath {
					s.materialsUnit.state.documentReadPending = false
				}
				return
			}
			// Reading the current materials is part of opening the page. Source
			// keeps successful reads quiet and only reports their failures.
			if !application.DescribeAction(action.Kind).QuietSuccess {
				s.lastMessage = result.Message
			}
			if s.actionResultRelevant(action) {
				if !(s.page == "settings" && settingsActionHasDedicatedResult(action.Kind)) && !application.DescribeAction(action.Kind).DedicatedResult {
					s.lastResult = resultText(result)
				}
				s.applyActionResult(action, result)
			}
			s.retireOptionalCLIsAfterConfigReplacement(action.Kind)
			if refreshErr != nil {
				s.lastError = "操作已完成，但刷新数据失败：" + refreshErr.Error()
			} else if reloadsSnapshot(action.Kind) {
				s.applySnapshot(refreshed)
				if action.Kind == "workspace.merge-batch" {
					s.reconcileWorkspaceMergeBatchAfterSnapshot()
				}
				s.afterSettingsCLIPathSave(action)
				s.applyTaskSnapshotSelection(action, result)
				s.applyTaskLifecycleSnapshotSelection(action, result)
				if refreshesWorkspaceHealth(action.Kind) || taskAppendRefreshesWorkspaceHealth(action.Kind) {
					s.requestWorkspaceGitStatus(true)
				}
			}
		})
	}()
}

func (s *app) act(kind string, taskID, serviceID, moduleID, path, text string, payload map[string]any) {
	s.dispatch(application.Action{Kind: kind, TaskID: taskID, ServiceID: serviceID, ModuleID: moduleID, Path: path, Text: text, Payload: payload})
}

func (s *app) applyActionResult(action application.Action, result application.ActionResult) {
	if s.applyTaskDeleteActionResult(action, result) {
		return
	}
	if strings.HasPrefix(action.Kind, "skills.") {
		s.ensureSkillsBrowser().handleResult(action, result)
	}
	if s.taskCreationActionResult(action, result) {
		return
	}
	if s.taskAppendActionResult(action, result) {
		return
	}
	if strings.HasPrefix(action.Kind, "tool.") {
		s.ensureToolState().handleResult(action, result)
	}
	if s.applyTaskActionResult(action, result) {
		return
	}
	if s.applyWorkspaceActionResult(action, result) {
		return
	}
	if s.applyServiceActionResult(action, result) {
		return
	}
	if s.applyMaterialsActionResult(action, result) {
		return
	}
	if s.applyRequirementActionResult(action, result) {
		return
	}
	if s.applyDeliveryActionResult(action, result) {
		return
	}
	if s.applyInstructionActionResult(action, result) {
		return
	}
	if s.applySettingsActionResult(action, result) {
		return
	}

}

func settingsActionHasDedicatedResult(kind string) bool {
	return application.DescribeAction(kind).SettingsDedicatedResult
}

func (s *app) actionResultRelevant(action application.Action) bool {
	if tagHistoryDedicatedResult(action.Kind) {
		return s.tagHistoryResultRelevant(action)
	}
	if settingsExtensionRead(action) {
		return s.settingsExtensionActionRelevant(action)
	}
	switch action.Kind {
	case "meegle.projects":
		return s.meegleCatalogActionRelevant(action)
	case "requirements.read", "requirements.comments", "requirements.attachment", "requirements.copy-document", "requirements.copy-comments":
		return s.requirementUnit.requirementReaderForAction(action) != nil
	case "workspace.command":
		return s.workspaceCommandActionRelevant(action)
	case "document.list":
		return action.TaskID == s.taskUnit.currentTask().id
	case "document.read":
		return action.TaskID == s.taskUnit.currentTask().id && action.Path == s.materialsUnit.state.documentPath
	case "document.save", "document.rename":
		return true
	case "instructions.read", "instructions.save":
		// Every successful instruction read must seed its autosave cache before
		// the editor's own task/tab generation guard decides whether to display it.
		return true
	case "requirements.refresh":
		if action.TaskID != "" {
			return action.TaskID == s.taskUnit.currentTask().id
		}
		if action.Path != "" {
			return action.Path == s.selectedRequirementURL()
		}
	}
	return true
}

func (s *app) currentNoteName() string {
	if s.taskUnit.state.noteTab < 0 || s.taskUnit.state.noteTab >= len(taskNoteNames) {
		return ""
	}
	return taskNoteNames[s.taskUnit.state.noteTab]
}

func (s *app) selectedRequirementURL() string {
	if s.requirementUnit.state.selectedRequirement < 0 || s.requirementUnit.state.selectedRequirement >= len(s.requirementUnit.state.requirements) {
		return ""
	}
	return s.requirementUnit.state.requirements[s.requirementUnit.state.selectedRequirement].URL
}

func firstDocument(items []application.Document) string {
	for _, item := range items {
		if item.Kind != "directory" && item.Kind != "dir" && item.Kind != "folder" {
			return item.Path
		}
		if path := firstDocument(item.Children); path != "" {
			return path
		}
	}
	return ""
}

func (s *app) selectDocument(path string) {
	s.selectDocumentWithReveal(path, true)
}

func (s *app) selectDocumentWithReveal(path string, reveal bool) {
	s.materialsUnit.state.documentLinkFragment = ""
	path = normalizeActionPath(path)
	if path == "" || path == s.materialsUnit.state.documentPath || s.materialsFileReadBlocked() {
		return
	}
	if err := s.captureMaterialTextInput(); err != nil {
		s.lastError = err.Error()
		return
	}
	if err := s.captureMarkdownEditorInput(s.materialsUnit.state.markdown); err != nil {
		s.lastError = err.Error()
		return
	}
	if s.materialsUnit.state.documentDirty && s.materialsUnit.state.documentPath != "" {
		s.materialsUnit.state.documentDrafts[s.materialsUnit.state.documentPath] = s.materialsUnit.state.documentContent
		s.materialsUnit.state.documentDirtyMap[s.materialsUnit.state.documentPath] = true
	}
	s.materialsUnit.closeNativeMedia()
	s.closeMarkdownEditor()
	s.materialsUnit.state.documentPath = path
	if reveal {
		s.revealMaterialsPath(path)
	}
	s.materialsUnit.state.documentKind = documentKindForPath(path)
	s.materialsUnit.state.documentReadOnly = markdownReadingOnly && s.materialsUnit.state.documentKind == "markdown"
	s.materialsUnit.state.documentHash = ""
	s.materialsUnit.state.documentContent = ""
	s.materialsUnit.state.documentReadPending = false
	s.materialsUnit.state.documentDirty = s.materialsUnit.state.documentDirtyMap[path]
	s.materialsUnit.state.documentEditing = false
	opened := false
	for _, tab := range s.materialsUnit.state.documentTabs {
		if tab == path {
			opened = true
			break
		}
	}
	if !opened {
		s.materialsUnit.state.documentTabs = append(s.materialsUnit.state.documentTabs, path)
	}
	s.restoreMaterialsDraftForOpening(path)
	s.materialsUnit.state.documentReadPending = true
	s.act("document.read", s.taskUnit.currentTask().id, "", "", path, "", nil)
}

func (s *app) loadDocuments() {
	if s.materialsFileReadBlocked() || s.backend == nil {
		return
	}
	task := s.taskUnit.currentTask()
	if task.id != "" && !s.materialsUnit.state.documentsRequested {
		s.materialsUnit.state.documentsRequested = true
		s.act("document.list", task.id, "", "", task.materialsPath, "", nil)
	}
}

func reloadsSnapshot(kind string) bool {
	return application.DescribeAction(kind).ReloadSnapshot
}

func actionLabel(kind string) string {
	return application.DescribeAction(kind).Label
}

func tagStatusAction(kind string) bool {
	return kind == "tag.status" || kind == "tag.genbu.refresh"
}

func resultText(result application.ActionResult) string {
	if result.Text != "" {
		return result.Text
	}
	if result.Data == nil {
		return ""
	}
	if text, ok := result.Data.(string); ok {
		return text
	}
	encoded, err := json.MarshalIndent(result.Data, "", "  ")
	if err != nil {
		return fmt.Sprint(result.Data)
	}
	return string(encoded)
}

func dataValue(data any, key string) any {
	if values, ok := data.(map[string]any); ok {
		return values[key]
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	var values map[string]any
	if json.Unmarshal(encoded, &values) != nil {
		return nil
	}
	return values[key]
}

func mapData(data any) map[string]any {
	if values, ok := data.(map[string]any); ok {
		return values
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	var values map[string]any
	if json.Unmarshal(encoded, &values) != nil {
		return nil
	}
	return values
}

func mapsFromData(data any) []map[string]any {
	if data == nil {
		return nil
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	var values []map[string]any
	if json.Unmarshal(encoded, &values) == nil {
		return values
	}
	return nil
}

func upsertMapByID(items []map[string]any, value any, key string) []map[string]any {
	encoded, err := json.Marshal(value)
	if err != nil {
		return items
	}
	var item map[string]any
	if json.Unmarshal(encoded, &item) != nil || item == nil {
		return items
	}
	id, _ := item[key].(string)
	if id == "" {
		return items
	}
	for index, existing := range items {
		if existing[key] == id {
			items[index] = item
			return items
		}
	}
	return append(items, item)
}

func upsertSkillSourceStatus(items []map[string]any, sourceID string, status any) []map[string]any {
	for index, item := range items {
		source := mapData(item["source"])
		if mapString(source, "id") == sourceID {
			item["status"] = mapData(status)
			items[index] = item
			return items
		}
	}
	return items
}

func removeMapByID(items []map[string]any, id string) []map[string]any {
	filtered := make([]map[string]any, 0, len(items))
	for _, item := range items {
		itemID := mapString(item, "sourceId")
		if itemID == "" {
			itemID = mapString(item, "id")
		}
		if itemID != id {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func migrationPreviewText(data any) string {
	if data == nil {
		return "后端未返回迁移预览。"
	}
	lines := []string{"任务目录迁移预览"}
	if value := dataString(data, "sourceRoot"); value != "" {
		lines = append(lines, "当前目录："+value)
	}
	if value := dataString(data, "targetRoot"); value != "" {
		lines = append(lines, "目标目录："+value)
	}
	if value := dataString(data, "mode"); value != "" {
		lines = append(lines, "迁移方式："+value)
	}
	lines = append(lines, fmt.Sprintf("任务：%d 个 · 工作区：%d 个 · 数据量：%s", dataInt64(data, "taskCount"), dataInt64(data, "workspaceCount"), formatBytes(dataInt64(data, "totalBytes"))))
	blockers := mapsString(dataValue(data, "blockers"))
	if len(blockers) > 0 {
		lines = append(lines, "暂不可迁移：")
		for _, blocker := range blockers {
			lines = append(lines, "• "+blocker)
		}
	} else if dataBool(data, "canMigrate") {
		lines = append(lines, "检查通过，可以开始迁移。")
	} else {
		lines = append(lines, "当前预览未允许迁移，请检查目录状态。")
	}
	return strings.Join(lines, "\n")
}

func platformResultSummary(kind string, result application.ActionResult) string {
	data := mapData(result.Data)
	lines := []string{}
	appendField := func(label, key string) {
		if value := mapString(data, key); value != "" {
			lines = append(lines, label+value)
		}
	}
	switch kind {
	case "cli.status":
		appendField("工具：", "tool")
		appendField("命令：", "command")
		if installed, ok := data["installed"].(bool); ok {
			if installed {
				lines = append(lines, "状态：已检测到")
			} else {
				lines = append(lines, "状态：未检测到")
			}
		}
		appendField("版本：", "version")
		switch mapString(data, "authenticationState") {
		case "AUTHENTICATED":
			lines = append(lines, "登录：已登录")
		case "LOGIN_REQUIRED":
			lines = append(lines, "登录：未登录")
		case "CHECK_FAILED":
			lines = append(lines, "登录检查失败："+mapString(data, "authenticationError"))
		}
		appendField("检测错误：", "error")
	case "git.version":
		appendField("命令：", "command")
		appendField("版本：", "version")
		appendField("错误：", "error")
	case "proxy.test":
		appendField("结果：", "message")
		appendField("代理：", "endpoint")
	case "diagnostics.export":
		appendField("诊断包：", "path")
		if size := dataInt64(data, "size"); size > 0 {
			lines = append(lines, "大小："+formatBytes(size))
		}
	case "logs.list":
		lines = append(lines, fmt.Sprintf("最近错误记录：%d 条。", len(mapsFromData(result.Data))))
	case "logs.read":
		appendField("日志文件：", "name")
		if value := mapString(data, "text"); value != "" {
			lines = append(lines, value)
		}
	default:
		if result.Text != "" {
			return result.Text
		}
	}
	if len(lines) == 0 {
		if result.Message != "" {
			return result.Message
		}
		return "操作已完成。"
	}
	return strings.Join(lines, "\n")
}

func dataInt64(data any, key string) int64 {
	switch value := dataValue(data, key).(type) {
	case int:
		return int64(value)
	case int64:
		return value
	case float64:
		return int64(value)
	case json.Number:
		parsed, _ := value.Int64()
		return parsed
	default:
		return 0
	}
}

func formatBytes(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	value := float64(size)
	for _, unit := range []string{"KB", "MB", "GB", "TB"} {
		value /= 1024
		if value < 1024 || unit == "TB" {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
	}
	return fmt.Sprintf("%d B", size)
}

func mapsString(value any) []string {
	items := make([]string, 0)
	encoded, err := json.Marshal(value)
	if err != nil {
		return items
	}
	_ = json.Unmarshal(encoded, &items)
	return items
}

func dataString(data any, key string) string {
	if values, ok := data.(map[string]any); ok {
		if value, ok := values[key].(string); ok {
			return value
		}
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return ""
	}
	var values map[string]any
	if json.Unmarshal(encoded, &values) != nil {
		return ""
	}
	value, _ := values[key].(string)
	return value
}

func dataBool(data any, key string) bool {
	value, _ := dataValue(data, key).(bool)
	return value
}

func (s *app) cancelAction() {
	if !s.canCancelOperation() {
		return
	}
	s.operationCancelling = true
	s.operation = "正在取消，请等待清理完成…"
	s.cancelOperation()
}

func (s *app) cancelPendingTaskCodexOpen() {
	if s.operationKind == "codex.run" && s.cancelOperation != nil {
		s.cancelOperation()
	}
}

func (s *app) canCancelOperation() bool {
	return s.busy && !s.operationCancelling && s.cancelOperation != nil && cancellableOperation(s.operationKind)
}

// OperationRunner defaults to non-cancellable in the source desktop. Only
// operations that explicitly opt in share the global cancellation control.
func cancellableOperation(kind string) bool {
	return application.DescribeAction(kind).Cancellable
}

func (s *app) setTheme(dark bool) {
	theme := "LIGHT"
	if dark {
		theme = "DARK"
	}
	s.saveConfigField("theme", theme)
}

func actionPayload(values ...string) map[string]any {
	if len(values)%2 != 0 {
		return nil
	}
	payload := make(map[string]any, len(values)/2)
	for index := 0; index < len(values); index += 2 {
		if strings.TrimSpace(values[index]) != "" {
			payload[values[index]] = values[index+1]
		}
	}
	return payload
}
