package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type taskAppendUIState struct {
	requestIDs                                        []string
	requestsRemaining                                 int
	token, taskID, taskUpdated, taskPath, taskBranch  string
	mode, serviceID, serviceQuery                     string
	activeServiceID                                   string
	open, pending, sharedAck                          bool
	pendingAction, pendingSignature, previewSignature string
	inlineError                                       string
	serviceOrder                                      []string
	services                                          map[string]domain.GroupServiceConfig
	selectedServices                                  map[string]bool
	moduleData                                        map[string]map[string]*taskCreationModuleDraft
	moduleOrder                                       map[string][]string
	moduleOptions                                     []domain.ServiceModuleConfig
	moduleDraftID                                     string
	nextModuleID                                      uint64
	conflicts                                         []workspace.BranchReuseConflict
	remoteCheck                                       *taskAppendRemoteCheckState
}

func (s *app) taskAppendCatalog() ([]domain.ServiceConfig, error) {
	var config domain.AppConfig
	err := json.Unmarshal([]byte(s.snapshot.ConfigJSON), &config)
	if err != nil {
		return nil, fmt.Errorf("无法读取服务配置：%w", err)
	}
	return config.ServiceCatalog(), nil
}

func taskAppendNewState(t task, mode string) *taskAppendUIState {
	return &taskAppendUIState{
		token: newDesktopEditorID("task-append"), taskID: t.id, taskUpdated: t.updated,
		taskPath: t.path, taskBranch: t.branch, mode: mode, open: true,
		services: make(map[string]domain.GroupServiceConfig), selectedServices: make(map[string]bool),
		moduleData:  make(map[string]map[string]*taskCreationModuleDraft),
		moduleOrder: make(map[string][]string),
	}
}

func (s *app) openTaskAppendServices(t task) {
	defer s.refreshDesktop()
	if t.id == "" || t.archived {
		return
	}
	catalog, err := s.taskAppendCatalog()
	if err != nil {
		s.lastError = err.Error()
		return
	}
	state := taskAppendNewState(t, "services")
	used := taskUsedServiceIDs(t)
	for _, service := range catalog {
		if !service.Enabled || used[service.ID] {
			continue
		}
		state.serviceOrder = append(state.serviceOrder, service.ID)
		state.services[service.ID] = service
	}
	if len(state.serviceOrder) == 0 {
		s.lastError = "没有可添加的服务。"
		return
	}
	state.activeServiceID = state.serviceOrder[0]
	s.workspaceUnit.state.workspaceAppend.clearRemoteCheck()
	cancelTaskAppendRepositoryChoices(s.workspaceUnit.state.workspaceAppend)
	s.workspaceUnit.state.workspaceAppend = state
	s.dialogOpen = false
	s.form = actionForm{}
	s.lastError, s.lastMessage = "", ""
}

func (s *app) openTaskAppendModules(t task, serviceID string) {
	defer s.refreshDesktop()
	if t.id == "" || t.archived {
		return
	}
	catalog, err := s.taskAppendCatalog()
	if err != nil {
		s.lastError = err.Error()
		return
	}
	var service *domain.GroupServiceConfig
	for i := range catalog {
		if catalog[i].ID == serviceID {
			service = &catalog[i]
			break
		}
	}
	if service == nil || !service.Enabled {
		s.lastError = "找不到可用的服务配置。"
		return
	}
	state := taskAppendNewState(t, "modules")
	state.serviceID = serviceID
	state.activeServiceID = serviceID
	state.services[serviceID] = *service
	used := taskUsedModuleIDs(t, serviceID)
	for _, module := range service.Modules {
		if !used[strings.ToLower(module.ID)] {
			state.moduleOptions = append(state.moduleOptions, module)
		}
	}
	if len(state.moduleOptions) > 0 {
		s.selectTaskAppendConfiguredModule(state, state.moduleOptions[0])
	} else {
		s.replaceTaskAppendModuleWithTemporary(state, domain.WorkspaceStandardWorktree)
	}
	s.workspaceUnit.state.workspaceAppend.clearRemoteCheck()
	cancelTaskAppendRepositoryChoices(s.workspaceUnit.state.workspaceAppend)
	s.workspaceUnit.state.workspaceAppend = state
	s.dialogOpen = false
	s.form = actionForm{}
	s.lastError, s.lastMessage = "", ""
}

func taskUsedServiceIDs(t task) map[string]bool {
	used := make(map[string]bool, len(t.serviceIDs)+len(t.workspaces))
	for _, id := range t.serviceIDs {
		used[id] = true
	}
	for _, item := range t.workspaces {
		if item.ServiceID != "" {
			used[item.ServiceID] = true
		}
	}
	return used
}

func taskUsedModuleIDs(t task, serviceID string) map[string]bool {
	used := make(map[string]bool)
	for _, item := range t.workspaces {
		if item.ServiceID == serviceID && item.ModuleID != "" {
			used[strings.ToLower(item.ModuleID)] = true
		}
	}
	return used
}

func (s *app) toggleTaskAppendService(serviceID string) {
	state := s.workspaceUnit.state.workspaceAppend
	if state == nil || state.mode != "services" || state.pending || s.busy {
		return
	}
	if state.selectedServices[serviceID] {
		for _, draft := range state.moduleData[serviceID] {
			if draft != nil {
				cancelTaskRepositoryPickerRequests(&draft.repositoryPicker)
			}
		}
		delete(state.selectedServices, serviceID)
		if state.activeServiceID == serviceID {
			state.activeServiceID = ""
			for _, candidate := range state.serviceOrder {
				if state.selectedServices[candidate] {
					state.activeServiceID = candidate
					break
				}
			}
		}
	} else {
		service, ok := state.services[serviceID]
		if !ok {
			return
		}
		state.selectedServices[serviceID] = true
		state.activeServiceID = serviceID
		if _, initialized := state.moduleData[serviceID]; !initialized {
			s.initializeTaskAppendServiceModules(state, service)
		}
	}
	s.invalidateTaskAppendPreview("服务或模块选择已变化，请重新预检。")
}

func (s *app) initializeTaskAppendServiceModules(state *taskAppendUIState, service domain.GroupServiceConfig) {
	state.moduleData[service.ID] = make(map[string]*taskCreationModuleDraft, len(service.Modules))
	state.moduleOrder[service.ID] = make([]string, 0, len(service.Modules))
	for _, module := range service.Modules {
		draft := newTaskCreationModuleDraft(service, module, state.taskBranch)
		state.moduleData[service.ID][module.ID] = draft
		state.moduleOrder[service.ID] = append(state.moduleOrder[service.ID], module.ID)
	}
}

func (s *app) addTaskAppendTemporaryModule(serviceID string, strategy domain.WorkspaceStrategy) {
	state := s.workspaceUnit.state.workspaceAppend
	if state == nil || state.mode != "services" || state.pending {
		return
	}
	service, ok := state.services[serviceID]
	if !ok || !state.selectedServices[serviceID] {
		return
	}
	if _, initialized := state.moduleData[serviceID]; !initialized {
		s.initializeTaskAppendServiceModules(state, service)
	}
	state.nextModuleID++
	namePrefix, idPrefix := "module", "module"
	if strategy == domain.WorkspaceIndependentClone {
		namePrefix, idPrefix = "clone", "clone"
	}
	name := fmt.Sprintf("%s-%d", namePrefix, len(state.moduleOrder[serviceID])+1)
	module := domain.ServiceModuleConfig{ID: newDesktopEditorID(idPrefix), Name: name, Strategy: strategy}
	draft := newTaskCreationModuleDraft(service, module, state.taskBranch)
	draft.Source, draft.TagEnabled, draft.TagTargetRef = domain.TaskModuleTemporary, false, ""
	state.moduleData[serviceID][draft.ID] = draft
	state.moduleOrder[serviceID] = append(state.moduleOrder[serviceID], draft.ID)
	s.retargetTaskAppendModules(state, serviceID)
	s.invalidateTaskAppendPreview("模块列表已变化，请重新预检。")
}

func (s *app) removeTaskAppendModule(serviceID, moduleID string) {
	state := s.workspaceUnit.state.workspaceAppend
	if state == nil || state.mode != "services" || state.pending || len(state.moduleOrder[serviceID]) <= 1 {
		return
	}
	if draft := state.moduleData[serviceID][moduleID]; draft != nil {
		cancelTaskRepositoryPickerRequests(&draft.repositoryPicker)
	}
	delete(state.moduleData[serviceID], moduleID)
	order := state.moduleOrder[serviceID][:0]
	for _, id := range state.moduleOrder[serviceID] {
		if id != moduleID {
			order = append(order, id)
		}
	}
	state.moduleOrder[serviceID] = order
	s.retargetTaskAppendModules(state, serviceID)
	s.invalidateTaskAppendPreview("模块列表已变化，请重新预检。")
}

func (s *app) retargetTaskAppendModules(state *taskAppendUIState, serviceID string) {
	order := state.moduleOrder[serviceID]
	count := len(order)
	if state.mode == "modules" {
		count = 2
	}
	for _, id := range order {
		draft := state.moduleData[serviceID][id]
		if draft == nil {
			continue
		}
		draft.taskModuleDraftValues = retargetTaskModuleDraftValues(draft.taskModuleDraftValues, state.taskBranch, count)
	}
}

func (s *app) selectTaskAppendConfiguredModule(state *taskAppendUIState, module domain.ServiceModuleConfig) {
	service := state.services[state.serviceID]
	for _, draft := range state.moduleData[state.serviceID] {
		if draft != nil {
			cancelTaskRepositoryPickerRequests(&draft.repositoryPicker)
		}
	}
	draft := newTaskCreationModuleDraft(service, module, state.taskBranch)
	draft.taskModuleDraftValues = retargetTaskModuleDraftValues(draft.taskModuleDraftValues, state.taskBranch, 2)
	state.moduleData[state.serviceID] = map[string]*taskCreationModuleDraft{draft.ID: draft}
	state.moduleOrder[state.serviceID] = []string{draft.ID}
	state.moduleDraftID = draft.ID
	s.invalidateTaskAppendPreview("模块选择已变化，请重新预检。")
}

func (s *app) replaceTaskAppendModuleWithTemporary(state *taskAppendUIState, strategy domain.WorkspaceStrategy) {
	service := state.services[state.serviceID]
	for _, draft := range state.moduleData[state.serviceID] {
		if draft != nil {
			cancelTaskRepositoryPickerRequests(&draft.repositoryPicker)
		}
	}
	name, prefix := "module", "module"
	if strategy == domain.WorkspaceIndependentClone {
		name, prefix = "clone", "clone"
	}
	module := domain.ServiceModuleConfig{ID: newDesktopEditorID(prefix), Name: name, Strategy: strategy}
	draft := newTaskCreationModuleDraft(service, module, state.taskBranch)
	draft.Source, draft.TagEnabled, draft.TagTargetRef = domain.TaskModuleTemporary, false, ""
	draft.taskModuleDraftValues = retargetTaskModuleDraftValues(draft.taskModuleDraftValues, state.taskBranch, 2)
	state.moduleData[state.serviceID] = map[string]*taskCreationModuleDraft{draft.ID: draft}
	state.moduleOrder[state.serviceID] = []string{draft.ID}
	state.moduleDraftID = draft.ID
	s.invalidateTaskAppendPreview("模块选择已变化，请重新预检。")
}

func (s *app) syncTaskAppendModuleDraft(state *taskAppendUIState, serviceID string, draft *taskCreationModuleDraft) {
	if draft == nil {
		return
	}
	values, changes := syncTaskModuleDraftValues(draft.taskModuleDraftValues)
	draft.taskModuleDraftValues = values
	if changes.Name {
		s.retargetTaskAppendModules(state, serviceID)
	}
	if changes.any() {
		s.invalidateTaskAppendPreview("模块基础分支或目标分支已变化，请重新预检。")
	}
}

func (s *app) invalidateTaskAppendPreview(_ string) {
	state := s.workspaceUnit.state.workspaceAppend
	if state == nil {
		return
	}
	state.clearRemoteCheck()
	state.previewSignature = ""
	state.conflicts = nil
	state.sharedAck = false
	if !state.pending {
		state.inlineError = ""
	}
}

func (s *app) taskAppendRequest() (map[string]any, string, error) {
	state := s.workspaceUnit.state.workspaceAppend
	if state == nil {
		return nil, "", fmt.Errorf("追加工作区表单已关闭")
	}
	t := s.taskUnit.taskByID(state.taskID)
	if t.id == "" || t.archived || t.updated != state.taskUpdated || t.path != state.taskPath || t.branch != state.taskBranch || s.taskUnit.currentTask().id != state.taskID {
		return nil, "", fmt.Errorf("任务状态已变化，请重新打开添加表单")
	}
	base := map[string]any{}
	switch state.mode {
	case "services":
		serviceIDs := make([]string, 0)
		selections := make([]workspace.TaskServiceSelection, 0)
		for _, serviceID := range state.serviceOrder {
			if !state.selectedServices[serviceID] {
				continue
			}
			service := state.services[serviceID]
			modules, err := s.taskAppendModuleSelections(state, serviceID)
			if err != nil {
				return nil, "", err
			}
			if len(modules) == 0 {
				return nil, "", fmt.Errorf("服务“%s”至少需要保留一个模块", firstNonEmpty(service.DisplayName, serviceID))
			}
			serviceIDs = append(serviceIDs, serviceID)
			selections = append(selections, workspace.TaskServiceSelection{ServiceID: serviceID, Modules: modules})
		}
		if len(serviceIDs) == 0 {
			return nil, "", fmt.Errorf("请选择至少一个服务")
		}
		base["serviceIds"], base["serviceSelections"] = serviceIDs, selections
		base["baseOverrides"] = []workspace.ModuleBaseOverride{}
	case "modules":
		modules, err := s.taskAppendModuleSelections(state, state.serviceID)
		if err != nil {
			return nil, "", err
		}
		if len(modules) != 1 {
			return nil, "", fmt.Errorf("请选择一个要添加的模块")
		}
		base["serviceId"], base["modules"] = state.serviceID, modules
	default:
		return nil, "", fmt.Errorf("未知的追加模式")
	}
	signatureInput := map[string]any{
		"taskId": t.id, "taskUpdated": t.updated, "taskPath": t.path, "taskBranch": t.branch,
		"mode": state.mode, "request": base,
	}
	encoded, err := json.Marshal(signatureInput)
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(encoded)
	return base, hex.EncodeToString(digest[:]), nil
}

func (s *app) taskAppendModuleSelections(state *taskAppendUIState, serviceID string) ([]workspace.TaskModuleSelection, error) {
	selections := make([]workspace.TaskModuleSelection, 0, len(state.moduleOrder[serviceID]))
	remote := s.taskModuleSoleRemote(state.services[serviceID].RepositoryID, state.moduleOrder[serviceID], state.moduleData[serviceID])
	for _, id := range state.moduleOrder[serviceID] {
		draft := state.moduleData[serviceID][id]
		if draft == nil {
			return nil, fmt.Errorf("模块配置无效，请重新选择服务")
		}
		if strings.TrimSpace(draft.Name) == "" {
			return nil, fmt.Errorf("模块名不能为空")
		}
		baseRef, baseRemote := draft.baseSelection(remote)
		ref, err := domain.ParseRemoteBranchRef(baseRef)
		if err != nil {
			return nil, err
		}
		if baseRemote == "" || ref.Remote != baseRemote {
			return nil, fmt.Errorf("模块主分支远程与引用不一致：%s", draft.BaseRef)
		}
		if draft.Strategy != domain.WorkspaceStandardWorktree && draft.Strategy != domain.WorkspaceIndependentClone {
			return nil, fmt.Errorf("请选择有效的模块工作区策略")
		}
		targetBranch := draft.selectionTargetBranch()
		if draft.Strategy == domain.WorkspaceStandardWorktree && targetBranch == "" {
			return nil, fmt.Errorf("Worktree 模块目标分支不能为空：%s", draft.Name)
		}
		if domain.ContainsUnresolvedBranchPlaceholder(targetBranch) {
			return nil, fmt.Errorf("模块目标分支仍包含未解析的 {num} 或 {ai}：%s", draft.Name)
		}
		selections = append(selections, workspace.TaskModuleSelection{
			ID: draft.ID, Name: strings.TrimSpace(draft.Name), Strategy: draft.Strategy,
			BaseRef: baseRef, BaseRemote: baseRemote,
			TargetBranch: targetBranch, Source: draft.Source,
			TagEnabled: draft.TagEnabled, TagMode: draft.TagMode, TagTargetRef: strings.TrimSpace(draft.TagTargetRef),
			TagMessagePrefix: draft.TagMessagePrefix,
		})
	}
	return selections, nil
}

func (s *app) beginTaskAppendPreflight() {
	state := s.workspaceUnit.state.workspaceAppend
	if state == nil || state.pending || s.busy {
		return
	}
	payload, signature, err := s.taskAppendRequest()
	if err != nil {
		state.inlineError = err.Error()
		return
	}
	state.clearRemoteCheck()
	cancelTaskAppendRepositoryChoices(state)
	state.pending, state.pendingAction, state.pendingSignature = true, taskAppendPreviewAction(state.mode), signature
	state.previewSignature, state.conflicts, state.inlineError = "", nil, "正在检查分支复用和工作区冲突…"
	payload["taskAppendToken"], payload["taskAppendSignature"] = state.token, signature
	s.act(state.pendingAction, state.taskID, state.serviceID, "", "", "", payload)
}

func taskAppendPreviewAction(mode string) string {
	if mode == "modules" {
		return "task.modules-add-preview"
	}
	return "task.services-add-preview"
}

func taskAppendAddAction(mode string) string {
	if mode == "modules" {
		return "task.modules-add"
	}
	return "task.services-add"
}

func (s *app) submitTaskAppend(keys []workspace.BranchReuseKey) {
	state := s.workspaceUnit.state.workspaceAppend
	if state == nil || state.pending || s.busy {
		return
	}
	payload, signature, err := s.taskAppendRequest()
	if err != nil {
		state.inlineError = err.Error()
		return
	}
	if state.previewSignature != signature {
		s.invalidateTaskAppendPreview("表单内容已变化，请重新预检。")
		return
	}
	state.clearRemoteCheck()
	cancelTaskAppendRepositoryChoices(state)
	if len(state.requestIDs) > 0 {
		payload["worktreeRequestIds"] = state.requestIDs
	}
	payload["confirmedBranchReuseKeys"] = append([]workspace.BranchReuseKey(nil), keys...)
	payload["taskAppendToken"], payload["taskAppendSignature"] = state.token, signature
	state.pending, state.pendingAction, state.pendingSignature = true, taskAppendAddAction(state.mode), signature
	state.inlineError = "正在添加服务和准备工作区…"
	s.act(state.pendingAction, state.taskID, state.serviceID, "", "", "", payload)
}

func (s *app) taskAppendActionResult(action application.Action, result application.ActionResult) bool {
	if !taskAppendOwnedAction(action.Kind) {
		return false
	}
	state := s.workspaceUnit.state.workspaceAppend
	if state == nil || payloadString(action.Payload, "taskAppendToken") != state.token {
		return true
	}
	if state.pendingAction != action.Kind || payloadString(action.Payload, "taskAppendSignature") != state.pendingSignature {
		return true
	}
	state.pending = false
	state.pendingAction = ""
	switch action.Kind {
	case "task.services-add-preview", "task.modules-add-preview":
		if !state.open {
			s.workspaceUnit.state.workspaceAppend = nil
			return true
		}
		_, currentSignature, err := s.taskAppendRequest()
		if err != nil || currentSignature != state.pendingSignature {
			state.previewSignature, state.conflicts = "", nil
			state.inlineError = "表单或任务状态在预检期间发生变化，请重新检查。"
			return true
		}
		conflicts, err := decodeData[workspace.BranchReuseConflict](result.Data)
		if err != nil {
			state.inlineError = "分支复用预检结果格式错误：" + err.Error()
			state.previewSignature = ""
			return true
		}
		state.previewSignature, state.conflicts, state.inlineError = currentSignature, conflicts, ""
		if len(conflicts) == 0 {
			s.submitTaskAppend(nil)
		}
	case "task.services-add", "task.modules-add":
		s.workspaceUnit.state.workspaceAppend = nil
		s.lastError = ""
		s.lastMessage = firstNonEmpty(result.Message, "工作区已添加。")
		if state.requestsRemaining > 0 {
			s.lastMessage += "。还有待审申请，可在「任务分支」继续审核。"
		}
	case "task.services-retry":
		s.workspaceUnit.state.workspaceAppend = nil
		s.lastError = ""
		s.lastMessage = firstNonEmpty(result.Message, "失败服务已重试。")
	}
	return true
}

func (s *app) taskAppendActionError(action application.Action, cause error) bool {
	if !taskAppendOwnedAction(action.Kind) {
		return false
	}
	state := s.workspaceUnit.state.workspaceAppend
	if state == nil || payloadString(action.Payload, "taskAppendToken") != state.token {
		return true
	}
	if state.pendingAction != action.Kind || payloadString(action.Payload, "taskAppendSignature") != state.pendingSignature {
		return true
	}
	state.pending, state.pendingAction = false, ""
	state.inlineError = "操作失败：" + cause.Error()
	if action.Kind == "task.services-add" || action.Kind == "task.modules-add" {
		state.previewSignature, state.conflicts, state.sharedAck = "", nil, false
		state.requestIDs = nil
		state.requestsRemaining = 0
		state.inlineError += " 请重新预检后重试。"
	}
	if action.Kind == "task.services-retry" {
		s.lastError = state.inlineError
		s.workspaceUnit.state.workspaceAppend = nil
	}
	return true
}

func taskAppendOwnedAction(kind string) bool {
	switch kind {
	case "task.services-add-preview", "task.modules-add-preview", "task.services-add", "task.modules-add", "task.services-retry":
		return true
	default:
		return false
	}
}

func taskAppendRefreshesWorkspaceHealth(kind string) bool {
	switch kind {
	case "task.services-add", "task.modules-add", "task.services-retry", "task.tools-retry":
		return true
	default:
		return false
	}
}

func (s *app) taskFailedServiceIDs(t task) []string {
	seen := make(map[string]bool)
	failed := make([]string, 0)
	for _, item := range t.workspaces {
		if item.ServiceID == "" || seen[item.ServiceID] || !strings.EqualFold(item.State, "FAILED") {
			continue
		}
		seen[item.ServiceID] = true
		failed = append(failed, item.ServiceID)
	}
	return failed
}

func (s *app) retryFailedTaskServices(t task, serviceIDs []string) {
	if t.id == "" || t.archived || s.busy || len(s.taskFailedServiceIDs(t)) == 0 {
		return
	}
	state := taskAppendNewState(t, "retry")
	state.open = false
	payload := map[string]any{"taskAppendToken": state.token}
	if len(serviceIDs) > 0 {
		payload["serviceIds"] = append([]string(nil), serviceIDs...)
	}
	signatureBytes, _ := json.Marshal(map[string]any{"taskId": t.id, "taskUpdated": t.updated, "serviceIds": serviceIDs})
	digest := sha256.Sum256(signatureBytes)
	state.pendingSignature = hex.EncodeToString(digest[:])
	state.pendingAction, state.pending = "task.services-retry", true
	payload["taskAppendSignature"] = state.pendingSignature
	s.workspaceUnit.state.workspaceAppend.clearRemoteCheck()
	cancelTaskAppendRepositoryChoices(s.workspaceUnit.state.workspaceAppend)
	s.workspaceUnit.state.workspaceAppend = state
	s.act("task.services-retry", t.id, "", "", "", "", payload)
}

func (s *app) taskAppendOwnerCurrent(state *taskAppendUIState) bool {
	if s.workspaceUnit.state.workspaceAppend != state || !state.open {
		return false
	}
	t := s.taskUnit.taskByID(state.taskID)
	return t.id != "" && !t.archived && t.updated == state.taskUpdated && t.path == state.taskPath &&
		t.branch == state.taskBranch && s.taskUnit.currentTask().id == state.taskID
}

func (s *app) closeTaskAppend(state *taskAppendUIState) {
	state.open = false
	if state.pending {
		return
	}
	state.clearRemoteCheck()
	cancelTaskAppendRepositoryChoices(state)
	if s.workspaceUnit.state.workspaceAppend == state {
		s.workspaceUnit.state.workspaceAppend = nil
	}
}

func (s *app) renderTaskAppendDialog(p palette) bool {
	state := s.workspaceUnit.state.workspaceAppend
	if state == nil || !state.open {
		return false
	}
	c := ui.Current()
	size := c.Size()
	changed := s.desktopState().changes
	open := ui.NewSignal(s.taskAppendOwnerCurrent(state))
	close := func() {
		if state.pending || s.workspaceUnit.state.workspaceAppend != state {
			return
		}
		s.closeTaskAppend(state)
		open.Set(false)
		s.refreshDesktop()
	}
	ui.Watch(func() taskAppendDialogScope {
		changed.Get()
		return taskAppendDialogScope{s.taskAppendOwnerCurrent(state), s.snapshot.Home, s.snapshot.ConfigJSON}
	}, func(scope, _ taskAppendDialogScope) {
		if s.workspaceUnit.state.workspaceAppend != state {
			return
		}
		if !scope.current {
			state.inlineError = "任务状态已变化，请重新打开添加表单。"
			s.closeTaskAppend(state)
			open.Set(false)
			c.Post(s.refreshDesktop)
		} else if check := state.remoteCheck; check != nil && (check.home != scope.home || check.configJSON != scope.config) {
			state.clearRemoteCheck()
			c.Post(s.refreshDesktop)
		}
	})
	ui.Watch(func() bool {
		changed.Get()
		if state.pending || state.previewSignature == "" || !s.taskAppendOwnerCurrent(state) {
			return false
		}
		_, signature, err := s.taskAppendRequest()
		return err != nil || signature != state.previewSignature
	}, func(stale, _ bool) {
		if stale {
			s.invalidateTaskAppendPreview("表单内容已变化，请重新预检。")
			c.Post(s.refreshDesktop)
		}
	})
	ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.32)))
		panel.Key("task-append-dialog").Style(
			style.Width(func() style.Length { return style.Px(max(1, min(1120, size.Get().Width-24))) }),
			style.MaxHeight(func() style.Length { return style.Px(max(1, min(900, size.Get().Height-24))) }),
			style.Padding(16), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(18),
		)
		title := "添加服务"
		if state.mode == "modules" {
			title = "为服务添加模块"
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			label(title, 20, p.text).Style(style.FontWeight(600), style.Grow(1), style.SingleLine(true))
			if state.taskBranch != "" {
				label("沿用任务分支", 11, p.muted).Style(style.SingleLine(true)).Tooltip("新增工作区沿用任务分支：" + state.taskBranch)
			} else {
				label("按模块填写分支", 11, p.muted).Style(style.SingleLine(true))
			}
		})
		if len(state.requestIDs) > 0 {
			description := fmt.Sprintf("本组审核 %d 项申请", len(state.requestIDs))
			if state.requestsRemaining > 0 {
				description += fmt.Sprintf(" · 另有 %d 项，请在任务分支继续审核", state.requestsRemaining)
			}
			label(description, 12, p.blue).Style(style.Width(style.Fill), style.Wrap(true), style.NoShrink(true))
		}
		ui.Divider().Style(style.NoShrink(true))
		ui.Row().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Gap(12), style.Align(style.Stretch)).Children(func() {
			ui.ScrollView().Style(style.Width(280), style.MinWidth(248), style.MaxWidth(300), style.MinHeight(0), style.Padding(2), style.Gap(8)).Children(func() {
				if state.mode == "services" {
					s.renderTaskAppendServices(p, state)
				} else {
					s.renderTaskAppendModules(p, state)
				}
			})
			ui.ScrollView().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(2), style.Gap(10)).Children(func() {
				if state.mode == "services" {
					s.renderTaskAppendServiceConfiguration(p, state)
				} else {
					s.renderTaskAppendModuleConfiguration(p, state)
				}
				inlineError := func() string { changed.Get(); return state.inlineError }
				ui.Show(func() bool { return inlineError() != "" }, func() {
					taskCreationText(inlineError, 11, p.amber).Style(style.Wrap(true))
				})
				ui.DynamicOn(func() taskAppendRemoteNotice {
					changed.Get()
					check := state.remoteCheck
					if check == nil {
						return taskAppendRemoteNotice{}
					}
					return taskAppendRemoteNotice{check, check.running, check.cancelRequested, check.message}
				}, func(notice taskAppendRemoteNotice) {
					renderTaskAppendRemoteCheck(p, notice.check)
				})
				ui.DynamicOn(func() string {
					changed.Get()
					return state.previewSignature
				}, func(signature string) {
					if signature != "" && len(state.conflicts) > 0 {
						s.renderTaskAppendConflicts(p, state)
					}
				})
			})
		})
		s.renderTaskAppendActions(p, state, close)
	}, close)
	return true
}

type taskAppendDialogScope struct {
	current      bool
	home, config string
}

type taskAppendRemoteNotice struct {
	check             *taskAppendRemoteCheckState
	running, canceled bool
	message           string
}

func (s *app) renderTaskAppendActions(p palette, state *taskAppendUIState, close func()) {
	changed := s.desktopState().changes
	busy := func() bool { changed.Get(); return s.busy || state.pending }
	conflicts := func() bool { changed.Get(); return state.previewSignature != "" && len(state.conflicts) > 0 }
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.NoShrink(true), style.Wrap(true), style.Justify(style.End)).Children(func() {
		taskAppendButton("task-append-cancel", "取消", p, false, func() bool { changed.Get(); return state.pending }).OnClick(close)
		s.renderTaskAppendRemoteCheckButton(p, state)
		ui.Show(conflicts, func() {
			taskAppendButton("task-append-back", "返回修改", p, false, busy).OnClick(func() {
				s.invalidateTaskAppendPreview("")
				s.refreshDesktop()
			})
			ui.Show(func() bool {
				changed.Get()
				_, occupied := taskAppendConflictFlags(state.conflicts)
				return occupied
			}, func() {
				formChoice(p, "task-append-shared-ack", "我了解已检出的分支会在多个 Worktree 间共享", func() bool {
					changed.Get()
					return state.sharedAck
				}, func() {
					if !state.pending {
						state.sharedAck = !state.sharedAck
						s.refreshDesktop()
					}
				})
			})
			taskAppendButton("task-append-confirm-reuse", "确认复用并添加", p, true, func() bool {
				locked, occupied := taskAppendConflictFlags(state.conflicts)
				return busy() || locked || occupied && !state.sharedAck
			}).OnClick(func() {
				keys := make([]workspace.BranchReuseKey, 0, len(state.conflicts))
				for _, conflict := range state.conflicts {
					keys = append(keys, conflict.Key)
				}
				s.submitTaskAppend(keys)
				s.refreshDesktop()
			})
		}, func() {
			taskAppendButton("task-append-preflight", func() string {
				changed.Get()
				if state.pending {
					return "正在检查…"
				}
				return "检查并添加"
			}, p, true, func() bool {
				return busy() || state.mode == "services" && len(state.selectedServices) == 0
			}).OnClick(func() {
				state.inlineError = ""
				s.beginTaskAppendPreflight()
				s.refreshDesktop()
			})
		})
	})
}

func taskAppendButton[T ui.StringValue, B ui.BoolValue](key string, text T, p palette, primary bool, disabled B) ui.Element {
	button := ui.ButtonBase().Key(key).Style(style.Height(34), style.Padding(0, 16), style.Radius(18)).Label(text).Disabled(disabled)
	color := p.text
	if primary {
		button.Style(style.Background(p.blue))
		color = style.Hex("#FFFFFF")
	} else {
		button.Style(style.BorderWidth(1), style.BorderColor(p.line))
	}
	button.Children(func() { ui.Text(text).Style(style.FontSize(12), style.TextColor(color)) })
	return button
}

func (s *app) renderTaskAppendServices(p palette, state *taskAppendUIState) {
	changed := s.desktopState().changes
	pending := func() bool { changed.Get(); return state.pending }
	label("选择服务", 13, p.text).Style(style.FontWeight(600))
	query := ui.NewSignal(state.serviceQuery)
	ui.TextInput(query).Placeholder("搜索名称、仓库路径或 ID").ReadOnly(pending).OnChange(func() {
		state.serviceQuery = query.Peek()
	}).Key("task-append-service-search").Style(style.Width(style.Fill), style.Height(34))
	visible := ui.NewMemoFunc(func() []string {
		queryText := query.Get()
		var ids []string
		for _, id := range state.serviceOrder {
			service := state.services[id]
			name, path := s.repositoryDetails(service.RepositoryID)
			if taskAppendServiceMatches(service, name+" "+path, queryText) {
				ids = append(ids, id)
			}
		}
		return ids
	}, slices.Equal)
	ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
		ui.For(visible, func(id string) string { return id }, func(serviceID string) {
			service := state.services[serviceID]
			name := taskServiceDisplayName(s, service)
			detail := fmt.Sprintf("%d 个模块", len(service.Modules))
			if root := s.repositoryRootPath(service.RepositoryID); root != "" {
				detail += " · " + root
			}
			toggle := func() {
				s.toggleTaskAppendService(serviceID)
				s.refreshDesktop()
			}
			renderTaskServiceChoiceRow(p, taskServiceChoiceRowProps{
				key: "task-append-service-" + serviceID, name: name,
				buttonLabel: "选择或取消服务：" + name,
				read: func() taskServiceChoiceVisual {
					changed.Get()
					selected := state.selectedServices[serviceID]
					return taskServiceChoiceVisual{detail, selected, selected && state.activeServiceID == serviceID, state.pending || s.busy}
				},
				onClick: toggle, onSelectionChange: func(bool) { toggle() },
			})
		})
		ui.Show(func() bool { return len(visible.Get()) == 0 }, func() {
			emptyPanel(p, "没有匹配的服务", "已添加到此任务的服务不会出现在候选列表中。")
		})
	})
}

func taskAppendServiceMatches(service domain.GroupServiceConfig, repositoryPath, query string) bool {
	query = strings.TrimSpace(query)
	if query == "" {
		return true
	}
	query = strings.ToLower(query)
	for _, value := range []string{service.DisplayName, service.ID, service.RepositoryID, repositoryPath} {
		if strings.Contains(strings.ToLower(value), query) {
			return true
		}
	}
	return false
}

func (s *app) renderTaskAppendModules(p palette, state *taskAppendUIState) {
	changed := s.desktopState().changes
	pending := func() bool { changed.Get(); return state.pending }
	used := taskUsedModuleIDs(s.taskUnit.taskByID(state.taskID), state.serviceID)
	label("选择未添加的模块", 13, p.text).Style(style.FontWeight(600))
	for _, module := range state.moduleOptions {
		if used[strings.ToLower(module.ID)] {
			continue
		}
		selected := func() bool { changed.Get(); return state.moduleDraftID == module.ID }
		name := taskCreationModuleName(module)
		ui.ButtonBase().Key("task-append-module-option-"+module.ID).Label(name).Checked(selected).Disabled(pending).
			Style(style.Width(style.Fill), style.Height(34), style.Padding(0, 9), style.Radius(7), style.BorderWidth(1),
				style.BorderColor(p.line), style.When(selected, style.Background(p.selected))).
			Children(func() { label(name, 10, p.text).Style(style.SingleLine(true)) }).OnClick(func() {
			if !state.pending {
				s.selectTaskAppendConfiguredModule(state, module)
				s.refreshDesktop()
			}
		})
	}
	if len(state.moduleOptions) == 0 {
		label("服务配置中的模块已全部添加。", 10, p.muted).Style(style.Wrap(true))
	}
	taskAppendButton("task-append-module-temp", "添加临时模块", p, false, pending).OnClick(func() {
		if !state.pending {
			s.replaceTaskAppendModuleWithTemporary(state, domain.WorkspaceStandardWorktree)
			s.refreshDesktop()
		}
	})
}

func (s *app) renderTaskAppendServiceConfiguration(p palette, state *taskAppendUIState) {
	changed := s.desktopState().changes
	ui.DynamicOn(func() string {
		changed.Get()
		if !state.selectedServices[state.activeServiceID] {
			return ""
		}
		return state.activeServiceID
	}, func(serviceID string) {
		if serviceID == "" {
			emptyPanel(p, "选择要配置的服务", "在左侧选择一个服务；可连续选择多个服务并逐个设置模块。")
			return
		}
		service := state.services[serviceID]
		root := s.repositoryRootPath(service.RepositoryID)
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
				label(taskServiceDisplayName(s, service), 15, p.text).Style(style.FontWeight(600), style.SingleLine(true))
				if root != "" {
					label(root, 10, p.muted).Style(style.SingleLine(true)).Tooltip(root)
				}
			})
			taskAppendButton("task-append-add-module-"+serviceID, "添加临时模块", p, false, func() bool {
				changed.Get()
				return state.pending
			}).OnClick(func() {
				s.addTaskAppendTemporaryModule(serviceID, domain.WorkspaceStandardWorktree)
				s.refreshDesktop()
			})
		})
		drafts := ui.NewMemoFunc(func() []*taskCreationModuleDraft {
			changed.Get()
			order := state.moduleOrder[serviceID]
			values := make([]*taskCreationModuleDraft, 0, len(order))
			for _, id := range order {
				if draft := state.moduleData[serviceID][id]; draft != nil {
					values = append(values, draft)
				}
			}
			return values
		}, slices.Equal)
		ui.For(drafts, func(draft *taskCreationModuleDraft) string { return draft.ID }, func(draft *taskCreationModuleDraft) {
			s.renderTaskAppendModuleDraft(p, state, serviceID, draft, true)
		})
		warning := ui.NewMemo(func() string {
			changed.Get()
			duplicates := duplicateTaskCreationCloneBranches(state.moduleOrder[serviceID], state.moduleData[serviceID])
			if len(duplicates) == 0 {
				return ""
			}
			remote := s.taskModuleSoleRemote(service.RepositoryID, state.moduleOrder[serviceID], state.moduleData[serviceID])
			for index, branch := range duplicates {
				duplicates[index] = displayGitBranch(branch, remote)
			}
			return "多个克隆模块跟踪同一远程分支：" + strings.Join(duplicates, "、")
		})
		ui.Show(func() bool { return warning.Get() != "" }, func() {
			taskCreationText(warning.Get, 11, p.amber).Style(style.Wrap(true))
		})
	})
}

func (s *app) renderTaskAppendModuleConfiguration(p palette, state *taskAppendUIState) {
	service := state.services[state.serviceID]
	label(taskServiceDisplayName(s, service), 15, p.text).Style(style.FontWeight(600), style.SingleLine(true))
	changed := s.desktopState().changes
	ui.DynamicOn(func() *taskCreationModuleDraft {
		changed.Get()
		return state.moduleData[state.serviceID][state.moduleDraftID]
	}, func(draft *taskCreationModuleDraft) {
		if draft == nil {
			emptyPanel(p, "选择一个模块", "从左侧选择已配置模块，或添加临时模块。")
			return
		}
		s.renderTaskAppendModuleDraft(p, state, state.serviceID, draft, false)
		warning := ui.NewMemo(func() string {
			changed.Get()
			t := s.taskUnit.taskByID(state.taskID)
			if draft.Source == domain.TaskModuleConfigured && taskUsedModuleIDs(t, state.serviceID)[strings.ToLower(draft.ID)] {
				return "所选模块已存在于任务中，请选择其他模块。"
			}
			selected, err := domain.ParseRemoteBranchRef(draft.BaseRef)
			if err != nil || draft.Strategy != domain.WorkspaceIndependentClone {
				return ""
			}
			for _, existing := range t.workspaces {
				if existing.Record.RepositoryID != service.RepositoryID || existing.Record.Strategy != domain.WorkspaceIndependentClone {
					continue
				}
				base, err := domain.ParseRemoteBranchRef(taskCreationOptionalString(existing.Record.BaseRef))
				if err == nil && base.Remote == selected.Remote && existing.Record.Branch == selected.Branch {
					return "任务中已有克隆模块使用同一远程分支：" + displayGitBranch(selected.String(), draft.repositoryPicker.implicitRemote())
				}
			}
			return ""
		})
		ui.Show(func() bool { return warning.Get() != "" }, func() {
			taskCreationText(warning.Get, 11, p.amber).Style(style.Wrap(true))
		})
	})
}

func (s *app) renderTaskAppendModuleDraft(p palette, state *taskAppendUIState, serviceID string, draft *taskCreationModuleDraft, removable bool) {
	c := ui.Current()
	changed := s.desktopState().changes
	readOnly := func() bool { changed.Get(); return state.pending }
	isWorktree := func() bool { changed.Get(); return draft.Strategy == domain.WorkspaceStandardWorktree }
	current := func() bool { return s.taskAppendOwnerCurrent(state) && state.moduleData[serviceID][draft.ID] == draft }
	sync := func() {
		s.syncTaskAppendModuleDraft(state, serviceID, draft)
		s.refreshDesktop()
	}
	name := taskAppendInputDraft(changed, &draft.Name)
	target := taskAppendInputDraft(changed, &draft.TargetBranch)
	base := draft.BaseRef
	ui.Watch(func() string { changed.Get(); return draft.BaseRef }, func(next, _ string) {
		if base == next {
			return
		}
		base = next
		c.Post(func() {
			if current() && !state.pending {
				sync()
			}
		})
	})
	ui.Column().Style(style.Width(style.Fill), style.Padding(9), style.Gap(7), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).Children(func() {
		ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
			label("模块名", 11, p.muted)
			ui.TextInput(name).Placeholder("模块名").ReadOnly(readOnly).OnChange(func() {
				if current() && !state.pending {
					draft.Name = name.Peek()
					sync()
				}
			}).Key("task-append-module-name-"+serviceID+"-"+draft.ID).Style(style.Grow(1), style.Height(34))
			if draft.Source == domain.TaskModuleTemporary {
				label("临时", 10, p.amber)
			}
			if removable {
				iconButton("task-append-module-delete-"+serviceID+"-"+draft.ID, "delete", "删除模块", p).
					Disabled(func() bool { return readOnly() || len(state.moduleOrder[serviceID]) <= 1 }).OnClick(func() {
					s.removeTaskAppendModule(serviceID, draft.ID)
					s.refreshDesktop()
				})
			}
		})
		ui.Row().Style(style.Gap(6)).Children(func() {
			formChoice(p, "task-append-strategy-worktree-"+serviceID+"-"+draft.ID, "Worktree", isWorktree, func() {
				if current() && !state.pending && !isWorktree() {
					draft.Strategy = domain.WorkspaceStandardWorktree
					s.retargetTaskAppendModules(state, serviceID)
					s.invalidateTaskAppendPreview("模块策略已变化，请重新预检。")
					s.refreshDesktop()
				}
			})
			formChoice(p, "task-append-strategy-clone-"+serviceID+"-"+draft.ID, "独立克隆", func() bool { return !isWorktree() }, func() {
				if current() && !state.pending && isWorktree() {
					draft.Strategy = domain.WorkspaceIndependentClone
					s.invalidateTaskAppendPreview("模块策略已变化，请重新预检。")
					s.refreshDesktop()
				}
			})
		})
		type pickerMode struct{ worktree, readOnly bool }
		ui.DynamicOn(func() pickerMode { return pickerMode{isWorktree(), readOnly()} }, func(mode pickerMode) {
			service := state.services[serviceID]
			s.renderTaskRepositoryBranchPicker(p, taskRepositoryChoicesAppendOwner, state.token, state.taskID, serviceID, draft.ID, service.RepositoryID, draft, mode.readOnly)
		})
		ui.Show(isWorktree, func() {
			ui.Column().Style(style.Gap(3)).Children(func() {
				label("目标分支（必填）", 10, p.muted)
				ui.TextInput(target).Placeholder("请输入目标分支").ReadOnly(readOnly).OnChange(func() {
					if current() && !state.pending {
						draft.TargetBranch = target.Peek()
						sync()
					}
				}).Key("task-append-target-"+serviceID+"-"+draft.ID).Style(style.Width(style.Fill), style.Height(34)).Label("请输入目标分支")
			})
		})
	})
}

func taskAppendInputDraft(changed ui.Reader[uint64], value *string) *ui.Signal[string] {
	draft := ui.NewSignal(*value)
	ui.Watch(func() string { changed.Get(); return *value }, func(text, _ string) { draft.Set(text) })
	return draft
}

func taskAppendConflictFlags(conflicts []workspace.BranchReuseConflict) (locked, occupied bool) {
	for _, conflict := range conflicts {
		locked = locked || len(conflict.LockedWorktreePaths) > 0
		occupied = occupied || conflict.RequiresForceAttach
	}
	return locked, occupied
}

func (s *app) renderTaskAppendConflicts(p palette, state *taskAppendUIState) {
	locked, occupied := taskAppendConflictFlags(state.conflicts)
	ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Gap(8), style.Background(p.amberBg), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10)).Children(func() {
		label("确认复用已有分支", 14, p.text).Style(style.FontWeight(600))
		label("预检发现分支状态冲突。确认会在任务工作区中复用这些分支；执行时会再次校验状态指纹。", 11, p.muted)
		for _, conflict := range state.conflicts {
			renderBranchReuseConflict(p, conflict)
		}
		if occupied {
			label("复用已检出的分支会使多个 Worktree 共享同一分支。", 11, p.amber)
		}
		if locked {
			label("锁定的 Worktree 不能自动清理或强制复用；请先解锁并重新预检。", 11, p.amber)
		}
	})
}
