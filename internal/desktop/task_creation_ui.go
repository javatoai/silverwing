package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type taskCreationPreview struct {
	configurationIdentity, home string
	signature                   string
	payload                     map[string]any
	conflicts                   []workspace.BranchReuseConflict
	sharedAck                   bool
}

type taskCreationState struct {
	token             string
	title             string
	config            domain.AppConfig
	configRevision    uint64
	observerConfig    taskCreationObserverConfig
	view              *taskCreationView
	draft             domain.RequirementDraftState
	serviceSearch     string
	serviceListScroll *ui.ScrollState
	activeServiceID   string
	requirements      *taskCreationRequirementsState
	services          map[string]bool
	modules           map[string]map[string]bool
	moduleData        map[string]map[string]*taskCreationModuleDraft
	moduleOrder       map[string][]string
	selectedModuleIDs map[string]string
	revealModuleTab   bool
	moduleFocus       string
	moduleFieldFocus  string
	taskFieldFocus    string
	validationTarget  *taskCreationValidationTarget

	phase                     string
	progressGeneration        uint64
	creationProgress          *taskCreationProgressState
	preview                   *taskCreationPreview
	readRequest               *taskCreationReadRequest
	preflight                 *taskCreationPreflightRequest
	pendingPreflight          bool
	inlineError               string
	aiError                   string
	aiPending                 bool
	directoryCheck            taskCreationDirectoryState
	aiNaming                  *taskCreationAINamingState
	aiEligible                bool
	lastName                  string
	lastBranch                string
	lastLink                  string
	configError               string
	rightTab                  string
	generatedPreview          *taskCreationGeneratedPreviewState
	agentPreview              *workspace.AgentDocumentPreview
	agentPreviewSig           string
	agentCodePreview          nativeCodePreviewState
	agentPreviewBusy          bool
	agentPreviewErr           string
	materialsPreview          domain.RequirementMaterialsDirectory
	materialsPreviewInputSig  string
	materialsPreviewPending   bool
	materialsPreviewErr       string
	previewScheduleSig        string
	previewScheduleGeneration uint64
	previewScheduleTimer      *time.Timer
}

type taskCreationValidationTarget struct {
	serviceID string
	moduleID  string
	field     string
}

var taskCreationSequence atomic.Uint64

func (s *app) initTaskCreation(title, requirementTitle, requirementURL string) {
	closeTaskCreationGeneratedPreview(s.taskUnit.state.taskCreation)
	s.cancelTaskCreationReads(s.taskUnit.state.taskCreation, false)
	s.closeTaskCreationRequirements()
	s.closeTaskCreationAINaming()
	cancelTaskRepositoryChoices(s.taskUnit.state.taskCreation)
	config := domain.DefaultAppConfig()
	configErr := json.Unmarshal([]byte(s.snapshot.ConfigJSON), &config)
	if configErr != nil {
		config = domain.DefaultAppConfig()
	}
	var selectedTitle *string
	if strings.TrimSpace(requirementTitle) != "" {
		selectedTitle = &requirementTitle
	}
	draft := domain.RequirementDraftState{RequirementLink: requirementURL, TaskName: requirementTitle}
	draft = draft.ChangeRequirement(requirementURL, config.DefaultBranchPrefix, selectedTitle)
	if strings.TrimSpace(requirementURL) == "" {
		draft.Branch = ""
		draft.MetadataHint = nil
	}
	state := &taskCreationState{
		token: fmt.Sprintf("%d", taskCreationSequence.Add(1)), title: title, config: config, configRevision: 1, draft: draft,
		services: make(map[string]bool), modules: make(map[string]map[string]bool), moduleData: make(map[string]map[string]*taskCreationModuleDraft), moduleOrder: make(map[string][]string),
		selectedModuleIDs: make(map[string]string), phase: "editing", aiEligible: strings.TrimSpace(requirementURL) != "", lastName: draft.TaskName,
		materialsPreview: domain.RequirementMaterialsDirectory{Status: domain.MaterialsNotRequested},
		lastBranch:       draft.Branch, lastLink: draft.RequirementLink,
	}
	if configErr != nil {
		state.configError = "无法读取当前任务配置：" + configErr.Error()
	}
	if strings.TrimSpace(requirementURL) == "" {
		state.taskFieldFocus = "taskName"
	}
	s.taskUnit.state.taskCreation = state
	s.syncTaskCreationLegacySelection()
	s.requestTaskCreationAINaming(false)
}

func duplicateTaskCreationCloneBranches(order []string, drafts map[string]*taskCreationModuleDraft) []string {
	counts := make(map[domain.RemoteBranchRef]int)
	var duplicates []string
	for _, id := range order {
		draft := drafts[id]
		if draft == nil || draft.Strategy != domain.WorkspaceIndependentClone {
			continue
		}
		ref, err := domain.ParseRemoteBranchRef(draft.BaseRef)
		if err == nil {
			counts[ref]++
			if counts[ref] == 2 {
				duplicates = append(duplicates, ref.String())
			}
		}
	}
	return duplicates
}

func (s *app) taskCreationService(serviceID string) *domain.ServiceConfig {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return nil
	}
	service, err := state.config.Service(serviceID)
	if err != nil {
		return nil
	}
	return &service
}

func (s *app) ensureTaskCreationService(serviceID string) {
	state := s.taskUnit.state.taskCreation
	if state == nil || state.services[serviceID] {
		return
	}
	service := s.taskCreationService(serviceID)
	if service == nil {
		return
	}
	state.services[serviceID] = true
	if _, initialized := state.moduleData[serviceID]; initialized {
		s.retargetTaskCreationServiceModules(serviceID, state.draft.Branch)
		s.syncTaskCreationLegacySelection()
		return
	}
	state.modules[serviceID] = make(map[string]bool, len(service.Modules))
	state.moduleData[serviceID] = make(map[string]*taskCreationModuleDraft, len(service.Modules))
	state.moduleOrder[serviceID] = make([]string, 0, len(service.Modules))
	for _, module := range service.Modules {
		state.modules[serviceID][module.ID] = true
		state.moduleData[serviceID][module.ID] = newTaskCreationModuleDraft(*service, module, state.draft.Branch)
		state.moduleOrder[serviceID] = append(state.moduleOrder[serviceID], module.ID)
	}
	if ids := state.moduleOrder[serviceID]; len(ids) > 0 {
		s.selectTaskCreationModule(serviceID, ids[0])
	}
	s.syncTaskCreationLegacySelection()
}

func (s *app) addTaskCreationModule(serviceID string, strategy domain.WorkspaceStrategy) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	s.ensureTaskCreationService(serviceID)
	service := s.taskCreationService(serviceID)
	if service == nil {
		return
	}
	namePrefix := "module"
	if strategy == domain.WorkspaceIndependentClone {
		namePrefix = "clone"
	}
	name := fmt.Sprintf("%s-%d", namePrefix, len(state.moduleData[serviceID])+1)
	id := newDesktopEditorID(namePrefix)
	module := domain.ServiceModuleConfig{ID: id, Name: name, Strategy: strategy}
	draft := newTaskCreationModuleDraft(*service, module, state.draft.Branch)
	draft.Source = domain.TaskModuleTemporary
	draft.TagEnabled = false
	draft.TagTargetRef = ""
	state.moduleData[serviceID][id] = draft
	state.modules[serviceID][id] = true
	state.moduleOrder[serviceID] = append(state.moduleOrder[serviceID], id)
	s.setActiveTaskCreationService(serviceID)
	s.selectTaskCreationModule(serviceID, id)
	state.moduleFocus = serviceID + ":" + id
	s.retargetTaskCreationServiceModules(serviceID, state.draft.Branch)
	s.invalidateTaskCreationPreview("模块列表已变化，请重新预检。")
	s.syncTaskCreationLegacySelection()
}

func (s *app) removeTaskCreationModule(serviceID, moduleID string) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	order := state.moduleOrder[serviceID]
	index := slices.Index(order, moduleID)
	if len(order) <= 1 || index < 0 {
		return
	}
	wasSelected := state.selectedModuleIDs[serviceID] == moduleID
	if draft := state.moduleData[serviceID][moduleID]; draft != nil {
		cancelTaskRepositoryPickerRequests(&draft.repositoryPicker)
	}
	if state.moduleFocus == serviceID+":"+moduleID {
		state.moduleFocus = ""
	}
	if strings.HasPrefix(state.moduleFieldFocus, serviceID+":"+moduleID+":") {
		state.moduleFieldFocus = ""
	}
	delete(state.moduleData[serviceID], moduleID)
	delete(state.modules[serviceID], moduleID)
	order = slices.Delete(order, index, index+1)
	state.moduleOrder[serviceID] = order
	if wasSelected {
		nextID := order[min(index, len(order)-1)]
		s.selectTaskCreationModule(serviceID, nextID)
		if state.activeServiceID == serviceID {
			state.moduleFocus = serviceID + ":" + nextID
		}
	}
	s.retargetTaskCreationServiceModules(serviceID, state.draft.Branch)
	s.invalidateTaskCreationPreview("模块列表已变化，请重新预检。")
	s.syncTaskCreationLegacySelection()
}

func (s *app) setTaskCreationServiceSelected(serviceID string, selected bool) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	if state.services[serviceID] == selected {
		return
	}
	if !selected {
		for _, draft := range state.moduleData[serviceID] {
			if draft != nil {
				cancelTaskRepositoryPickerRequests(&draft.repositoryPicker)
			}
		}
		delete(state.services, serviceID)
		if state.activeServiceID == serviceID {
			var nextServiceID string
			for _, candidate := range state.config.ServiceCatalog() {
				if candidate.Enabled && state.services[candidate.ID] {
					nextServiceID = candidate.ID
					break
				}
			}
			s.setActiveTaskCreationService(nextServiceID)
		}
	} else {
		s.ensureTaskCreationService(serviceID)
	}
	state.validationTarget = nil
	s.invalidateTaskCreationPreview("任务服务选择已变化，请重新预检。")
	s.syncTaskCreationLegacySelection()
}

func (s *app) toggleTaskCreationService(serviceID string) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	s.setTaskCreationServiceSelected(serviceID, !state.services[serviceID])
}

func (s *app) focusTaskCreationService(serviceID string) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	if state.activeServiceID == serviceID {
		s.setActiveTaskCreationService("")
		return
	}
	if !state.services[serviceID] {
		s.setTaskCreationServiceSelected(serviceID, true)
	}
	if state.services[serviceID] {
		s.setActiveTaskCreationService(serviceID)
	}
}

func (s *app) syncTaskCreationLegacySelection() {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	s.taskUnit.state.taskServices = make(map[string]bool, len(state.services))
	s.taskUnit.state.taskModules = make(map[string]map[string]bool, len(state.modules))
	for serviceID, selected := range state.services {
		s.taskUnit.state.taskServices[serviceID] = selected
	}
	for serviceID, modules := range state.modules {
		copyModules := make(map[string]bool, len(modules))
		for moduleID, selected := range modules {
			copyModules[moduleID] = selected
		}
		s.taskUnit.state.taskModules[serviceID] = copyModules
	}
}

func (s *app) retargetUntouchedTaskCreationModules(feature string) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	for serviceID := range state.moduleData {
		s.retargetTaskCreationServiceModules(serviceID, feature)
	}
}

func (s *app) retargetTaskCreationServiceModules(serviceID, feature string) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	modules := state.moduleData[serviceID]
	for _, module := range modules {
		if module == nil {
			continue
		}
		module.taskModuleDraftValues = retargetTaskModuleDraftValues(module.taskModuleDraftValues, feature, len(modules))
	}
}

func (s *app) syncTaskCreationModuleDraft(serviceID string, draft *taskCreationModuleDraft) {
	if draft == nil {
		return
	}
	values, changes := syncTaskModuleDraftValues(draft.taskModuleDraftValues)
	draft.taskModuleDraftValues = values
	if changes.Name {
		s.retargetTaskCreationServiceModules(serviceID, s.taskUnit.state.taskCreation.draft.Branch)
	}
	if changes.any() {
		s.clearTaskCreationFieldError(serviceID, draft.ID, "")
		s.invalidateTaskCreationPreview("模块基础分支或目标分支已变化，请重新预检。")
	}
}

func (s *app) syncTaskCreationDraft() {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	if state.draft.TaskName != state.lastName {
		state.draft = state.draft.EditName(state.draft.TaskName)
		state.lastName = state.draft.TaskName
		if state.validationTarget != nil && state.validationTarget.field == "taskName" {
			state.validationTarget = nil
			state.inlineError = ""
		}
		if state.taskFieldFocus == "taskName" {
			state.taskFieldFocus = ""
		}
		s.invalidateTaskCreationPreview("任务名称已变化，请重新预检。")
	}
	if state.draft.Branch != state.lastBranch {
		state.draft = state.draft.EditBranch(state.draft.Branch)
		state.lastBranch = state.draft.Branch
		if state.validationTarget != nil && state.validationTarget.field == "taskBranch" {
			state.validationTarget = nil
			state.inlineError = ""
		}
		if state.taskFieldFocus == "taskBranch" {
			state.taskFieldFocus = ""
		}
		s.retargetUntouchedTaskCreationModules(state.draft.Branch)
		s.invalidateTaskCreationPreview("任务分支已变化，请重新预检。")
	}
	if state.draft.RequirementLink != state.lastLink {
		oldBranch := state.draft.Branch
		previous := state.draft
		previous.RequirementLink = state.lastLink
		s.cancelTaskCreationAINaming()
		state.draft = previous.ChangeRequirement(state.draft.RequirementLink, state.config.DefaultBranchPrefix, nil)
		state.lastLink = state.draft.RequirementLink
		state.lastName = state.draft.TaskName
		state.aiEligible = false // 手工输入的链接等需求读取成功后再启用 AI 命名。
		state.aiError = ""
		if state.validationTarget != nil && state.validationTarget.field == "requirement" {
			state.validationTarget = nil
			state.inlineError = ""
		}
		if state.draft.Branch != oldBranch {
			s.retargetUntouchedTaskCreationModules(state.draft.Branch)
		}
		state.lastBranch = state.draft.Branch
		s.invalidateTaskCreationPreview("需求链接已变化，请重新预检。")
	}
	s.checkTaskCreationPreviewSignature()
}

func (s *app) checkTaskCreationPreviewSignature() {
	state := s.taskUnit.state.taskCreation
	if state != nil && state.preflight != nil && !s.taskCreationPreflightScopeRelevant(state.preflight) {
		s.retireStaleTaskCreationPreflight(state.preflight)
	}
	if state != nil && state.preview != nil && state.preview.configurationIdentity != "" {
		identity, err := s.taskCreationObserverFingerprint(state)
		if err != nil || identity != state.preview.configurationIdentity || state.preview.home != s.snapshot.Home {
			if state.preflight != nil {
				s.retireStaleTaskCreationPreflight(state.preflight)
			}
			s.invalidateTaskCreationPreview("任务配置已变化，请重新预检。")
			return
		}
	}
	if state != nil && state.preview != nil && state.preview.signature != s.taskCreationSignature() {
		if state.preflight != nil {
			s.retireStaleTaskCreationPreflight(state.preflight)
		}
		state.preview = nil
		state.phase = "editing"
		state.inlineError = "任务信息在预检后发生变化，请重新预检。"
	}
}

func (s *app) invalidateTaskCreationPreview(_ string) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	if state.preview != nil || state.phase == "confirm" || state.phase == "preview" {
		state.preview = nil
		if state.phase == "confirm" || state.phase == "preview" {
			state.phase = "editing"
		}
	}
	if !state.pendingPreflight {
		state.inlineError = ""
	}
}

func (s *app) taskCreationPayload() (map[string]any, error) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return nil, fmt.Errorf("任务创建表单已关闭")
	}
	if state.requirements != nil && state.requirements.inputIsQuery {
		return nil, fmt.Errorf("请选择匹配需求，或填写完整需求链接。")
	}
	selections := s.taskCreationWorkspaceSelections(state)
	serviceIDs := make([]string, 0, len(selections))
	for _, selection := range selections {
		serviceIDs = append(serviceIDs, selection.ServiceID)
	}
	featureBranch := state.draft.Branch
	if domain.ContainsUnresolvedBranchPlaceholder(featureBranch) || (taskCreationHasSelectedServices(state) && !taskCreationHasSelectedWorktreeModules(state)) {
		featureBranch = ""
	}
	payload := map[string]any{
		"folderName": state.draft.TaskName, "featureBranch": featureBranch,
		"serviceIds": serviceIDs, "serviceSelections": selections,
		"requirementLink": state.draft.RequirementLink,
	}
	return payload, nil
}

func (s *app) taskCreationWorkspaceSelections(state *taskCreationState) []workspace.TaskServiceSelection {
	selections := make([]workspace.TaskServiceSelection, 0, len(state.services))
	for _, service := range state.config.ServiceCatalog() {
		if !service.Enabled || !state.services[service.ID] {
			continue
		}
		modules := make([]workspace.TaskModuleSelection, 0, len(state.modules[service.ID]))
		remote := s.taskModuleSoleRemote(service.RepositoryID, state.moduleOrder[service.ID], state.moduleData[service.ID])
		for _, moduleID := range state.moduleOrder[service.ID] {
			draft := state.moduleData[service.ID][moduleID]
			if draft == nil {
				continue
			}
			baseRef, baseRemote := draft.baseSelection(remote)
			modules = append(modules, workspace.TaskModuleSelection{
				ID: draft.ID, Name: draft.Name, Strategy: draft.Strategy,
				BaseRef: baseRef, BaseRemote: baseRemote,
				TargetBranch: draft.selectionTargetBranch(), Source: draft.Source,
				TagEnabled: draft.TagEnabled, TagMode: draft.TagMode, TagTargetRef: strings.TrimSpace(draft.TagTargetRef),
				TagMessagePrefix: draft.TagMessagePrefix,
			})
		}
		if len(modules) > 0 {
			selections = append(selections, workspace.TaskServiceSelection{ServiceID: service.ID, Modules: modules})
		}
	}
	return selections
}

func (s *app) taskCreationSignature() string {
	payload, err := s.taskCreationPayload()
	if err != nil {
		return ""
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (s *app) taskCreationAgentPreviewSignature() string {
	state := s.taskUnit.state.taskCreation
	payload, err := s.taskCreationPayload()
	if state == nil || err != nil {
		return ""
	}
	payload["requirementMaterials"] = state.materialsPreview
	encoded, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (s *app) taskCreationMaterialsPreviewSignature() string {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return ""
	}
	data, err := json.Marshal(struct {
		RequirementLink string                       `json:"requirementLink"`
		FolderName      string                       `json:"folderName"`
		MaterialsRoot   *string                      `json:"materialsRoot"`
		Subdirectory    *string                      `json:"subdirectory"`
		Projects        []domain.MeegleProjectConfig `json:"meegleProjects"`
	}{state.draft.RequirementLink, state.draft.TaskName, state.config.RequirementMaterialsRoot, state.config.RequirementMaterialsSubdirectory, state.config.MeegleProjects})
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func (s *app) stopTaskCreationPreviewDebounce() {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	state.previewScheduleGeneration++
	state.previewScheduleSig = ""
	if state.previewScheduleTimer != nil {
		state.previewScheduleTimer.Stop()
		state.previewScheduleTimer = nil
	}
}

func (s *app) scheduleTaskCreationPreviewRefresh() {
	// The creation form no longer previews task documents or material contents.
}

func (s *app) taskCreationValidationError() string {
	message, _ := s.taskCreationValidationFailure()
	return message
}

func (s *app) taskCreationValidationFailure() (string, *taskCreationValidationTarget) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return "任务创建表单已关闭。", nil
	}
	if state.configError != "" {
		return state.configError, nil
	}
	if err := domain.DirectoryNameValidationError(state.draft.TaskName); err != nil {
		return err.Error(), &taskCreationValidationTarget{field: "taskName"}
	}
	if state.directoryCheck.signature == s.taskCreationDirectorySignature() && state.directoryCheck.message != "" {
		return state.directoryCheck.message, &taskCreationValidationTarget{field: "taskName"}
	}
	hasWorktree := taskCreationHasSelectedWorktreeModules(state)
	if hasWorktree && strings.TrimSpace(state.draft.Branch) == "" {
		return "请填写任务分支。", &taskCreationValidationTarget{field: "taskBranch"}
	}
	if hasWorktree && domain.ContainsUnresolvedBranchPlaceholder(state.draft.Branch) {
		return "任务分支仍包含未解析的 {num} 或 {ai}，请修改需求编号/链接或手工调整分支。", &taskCreationValidationTarget{field: "taskBranch"}
	}
	for id, selected := range state.services {
		service := s.taskCreationService(id)
		if selected && (service == nil || !service.Enabled) {
			return "已选服务已不可用，请重新选择。", &taskCreationValidationTarget{field: "service"}
		}
	}
	for _, service := range state.config.ServiceCatalog() {
		if !service.Enabled || !state.services[service.ID] {
			continue
		}
		selectedModules := 0
		for _, moduleID := range state.moduleOrder[service.ID] {
			selectedModules++
			draft := state.moduleData[service.ID][moduleID]
			if draft == nil {
				return "模块配置无效，请重新选择服务。", &taskCreationValidationTarget{serviceID: service.ID, moduleID: moduleID, field: "module"}
			}
			if strings.TrimSpace(draft.BaseRef) == "" {
				label := "模块主分支"
				if draft.Strategy == domain.WorkspaceIndependentClone {
					label = "克隆分支"
				}
				return label + "不能为空：" + firstNonEmpty(draft.Name, draft.ID), &taskCreationValidationTarget{serviceID: service.ID, moduleID: moduleID, field: "baseRef"}
			}
			ref, err := domain.ParseRemoteBranchRef(draft.BaseRef)
			if err != nil {
				return err.Error(), &taskCreationValidationTarget{serviceID: service.ID, moduleID: moduleID, field: "baseRef"}
			}
			if strings.TrimSpace(draft.BaseRemote) == "" || ref.Remote != strings.TrimSpace(draft.BaseRemote) {
				return "模块主分支远程与引用不一致：" + draft.BaseRef, &taskCreationValidationTarget{serviceID: service.ID, moduleID: moduleID, field: "baseRef"}
			}
			if draft.Strategy != domain.WorkspaceStandardWorktree && draft.Strategy != domain.WorkspaceIndependentClone {
				return "请选择有效的模块工作区策略。", &taskCreationValidationTarget{serviceID: service.ID, moduleID: moduleID, field: "strategy"}
			}
			if draft.Strategy == domain.WorkspaceStandardWorktree && strings.TrimSpace(draft.TargetBranch) == "" {
				return "Worktree 模块目标分支不能为空：" + firstNonEmpty(draft.Name, draft.ID), &taskCreationValidationTarget{serviceID: service.ID, moduleID: moduleID, field: "targetBranch"}
			}
			if domain.ContainsUnresolvedBranchPlaceholder(draft.selectionTargetBranch()) {
				return "模块目标分支仍包含未解析的 {num} 或 {ai}：" + firstNonEmpty(draft.Name, draft.ID), &taskCreationValidationTarget{serviceID: service.ID, moduleID: moduleID, field: "targetBranch"}
			}
		}
		if selectedModules == 0 {
			return "已选服务至少需要一个模块：" + service.DisplayName, &taskCreationValidationTarget{serviceID: service.ID, field: "module"}
		}
	}
	return "", nil
}

func taskCreationHasSelectedServices(state *taskCreationState) bool {
	if state != nil {
		for _, selected := range state.services {
			if selected {
				return true
			}
		}
	}
	return false
}

func taskCreationHasSelectedWorktreeModules(state *taskCreationState) bool {
	for serviceID, selected := range state.services {
		if !selected {
			continue
		}
		for _, moduleID := range state.moduleOrder[serviceID] {
			if draft := state.moduleData[serviceID][moduleID]; draft != nil && draft.Strategy == domain.WorkspaceStandardWorktree {
				return true
			}
		}
	}
	return false
}

func (s *app) focusTaskCreationValidationTarget(target *taskCreationValidationTarget) {
	state := s.taskUnit.state.taskCreation
	if state == nil || target == nil {
		return
	}
	state.validationTarget = target
	s.revealTaskCreationSettings(state, *target)
}

func (s *app) revealTaskCreationSettings(state *taskCreationState, target taskCreationValidationTarget) {
	if target.serviceID == "" {
		state.taskFieldFocus = target.field
		return
	}
	s.ensureTaskCreationService(target.serviceID)
	if service := s.taskCreationService(target.serviceID); service != nil && strings.TrimSpace(state.serviceSearch) != "" {
		repositoryName, repositoryPath := s.repositoryDetails(service.RepositoryID)
		if !taskCreationServiceMatches(*service, repositoryName+" "+repositoryPath, state.serviceSearch) {
			state.serviceSearch = ""
		}
	}
	s.setActiveTaskCreationService(target.serviceID)
	if target.moduleID != "" {
		s.selectTaskCreationModule(target.serviceID, target.moduleID)
		state.revealModuleTab = true
		if target.field == "baseRef" {
			if draft := state.moduleData[target.serviceID][target.moduleID]; draft != nil {
				draft.repositoryPicker.branchFocusPending = true
			}
		} else if target.field != "module" {
			state.moduleFieldFocus = target.serviceID + ":" + target.moduleID + ":" + target.field
		}
	}
}

func (s *app) focusTaskCreationWorkspaceModule(state *taskCreationState, serviceID, moduleID string) {
	if s.busy || state.phase != "editing" || state.pendingPreflight || !state.services[serviceID] {
		return
	}
	draft := state.moduleData[serviceID][moduleID]
	if draft == nil {
		return
	}
	field := "targetBranch"
	if draft.Strategy == domain.WorkspaceIndependentClone {
		field = "baseRef"
	}
	s.revealTaskCreationSettings(state, taskCreationValidationTarget{serviceID: serviceID, moduleID: moduleID, field: field})
}

func (s *app) beginTaskCreationPreflight() bool {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return false
	}
	s.syncTaskCreationDraft()
	if s.busy {
		state.inlineError = "当前有操作正在执行，请等待完成或取消后重试。"
		return true
	}
	if state.pendingPreflight {
		return true
	}
	if s.startTaskCreationDirectoryCheck(true) {
		return true
	}
	if message, target := s.taskCreationValidationFailure(); message != "" {
		state.inlineError = message
		s.focusTaskCreationValidationTarget(target)
		return true
	}
	s.stopTaskCreationPreviewDebounce()
	payload, err := s.taskCreationPayload()
	if err != nil {
		state.inlineError = err.Error()
		if state.requirements != nil && state.requirements.inputIsQuery {
			s.focusTaskCreationValidationTarget(&taskCreationValidationTarget{field: "requirement"})
		}
		return true
	}
	s.cancelTaskCreationAINaming()
	cancelTaskRepositoryChoices(state)
	state.preview = s.snapshotTaskCreationPreview(payload)
	state.phase = "preview"
	state.inlineError = ""
	state.progressGeneration++
	state.creationProgress = newTaskCreationProgressState(s, state, state.progressGeneration)
	state.creationProgress.mode = "preflight"
	state.creationProgress.phase = workspace.TaskCreationPhaseChecking
	state.creationProgress.message = "正在检查任务信息与分支状态…"
	actionPayload := taskCreationActionPayload(state.preview.payload, state.token)
	s.startTaskCreationRead("task.create-preview", actionPayload)
	return true
}

func (s *app) snapshotTaskCreationPreview(payload map[string]any) *taskCreationPreview {
	identity, _ := taskCreationSnapshotConfigFingerprint(s.snapshot, s.taskUnit.state.taskCreation.config)
	return &taskCreationPreview{
		configurationIdentity: identity, home: s.snapshot.Home,
		signature: s.taskCreationSignature(),
		payload:   payload,
	}
}

func (s *app) resumeTaskCreationPreflightIfPending() bool {
	state := s.taskUnit.state.taskCreation
	if state == nil || !state.pendingPreflight {
		return false
	}
	state.pendingPreflight = false
	s.stopTaskCreationPreviewDebounce()
	s.beginTaskCreationPreflight()
	return true
}

func taskCreationActionPayload(payload map[string]any, token string) map[string]any {
	result := make(map[string]any, len(payload)+1)
	for key, value := range payload {
		result[key] = value
	}
	result["taskCreateToken"] = token
	return result
}

func (s *app) submitTaskCreation(keys []workspace.BranchReuseKey) {
	state := s.taskUnit.state.taskCreation
	if state == nil || state.preview == nil {
		return
	}
	if state.preview.signature != s.taskCreationSignature() {
		s.invalidateTaskCreationPreview("任务信息已变化，请重新预检。")
		return
	}
	if state.preview.configurationIdentity != "" {
		identity, err := taskCreationSnapshotConfigFingerprint(s.snapshot, state.config)
		if err != nil || identity != state.preview.configurationIdentity || state.preview.home != s.snapshot.Home {
			s.invalidateTaskCreationPreview("任务配置已变化，请重新预检。")
			return
		}
	}
	if s.busy {
		state.phase = "confirm"
		state.inlineError = "当前有操作正在执行，预检结果已保留；完成后可继续创建。"
		return
	}
	s.cancelTaskCreationAINaming()
	payload := taskCreationSubmissionPayload(state, keys)
	state.progressGeneration++
	state.creationProgress = newTaskCreationProgressState(s, state, state.progressGeneration)
	state.creationProgress.mode = "create"
	state.phase = "creating"
	state.inlineError = "正在创建任务并准备工作区…"
	s.act("task.create", "", "", "", "", "", payload)
}

func taskCreationSubmissionPayload(state *taskCreationState, keys []workspace.BranchReuseKey) map[string]any {
	if state == nil || state.preview == nil {
		return nil
	}
	payload := taskCreationActionPayload(state.preview.payload, state.token)
	payload["confirmedBranchReuseKeys"] = append([]workspace.BranchReuseKey(nil), keys...)
	return payload
}

func (s *app) refreshTaskCreationAgentPreview() {
	state := s.taskUnit.state.taskCreation
	if state == nil || state.phase != "editing" || state.agentPreviewBusy || s.busy {
		return
	}
	signature := s.taskCreationAgentPreviewSignature()
	if signature == "" || state.agentPreviewSig == signature {
		return
	}
	payload, err := s.taskCreationPayload()
	if err != nil {
		state.agentPreviewErr = err.Error()
		state.agentPreviewSig = signature
		return
	}
	state.agentPreviewBusy = true
	state.agentPreviewErr = ""
	state.agentPreviewSig = signature
	request := taskCreationActionPayload(payload, state.token)
	request["taskCreatePreviewSignature"] = signature
	request["requirementMaterials"] = state.materialsPreview
	s.startTaskCreationRead("task.agent-preview", request)
}

func (s *app) refreshTaskCreationMaterialsPreview() {
	state := s.taskUnit.state.taskCreation
	if state == nil || state.phase != "editing" {
		return
	}
	signature := s.taskCreationMaterialsPreviewSignature()
	if signature != state.materialsPreviewInputSig {
		state.materialsPreview = domain.RequirementMaterialsDirectory{Status: domain.MaterialsNotRequested}
		state.materialsPreviewErr = ""
		state.agentPreviewSig = ""
		state.agentPreview = nil
		state.agentPreviewErr = ""
	}
	if signature == "" || state.materialsPreviewInputSig == signature || state.materialsPreviewPending {
		return
	}
	if strings.TrimSpace(state.draft.RequirementLink) == "" || !state.config.RequirementMaterialsConfigured() {
		state.materialsPreview = domain.RequirementMaterialsDirectory{Status: domain.MaterialsNotRequested}
		state.materialsPreviewInputSig = signature
		state.materialsPreviewErr = ""
		state.agentPreviewSig = ""
		return
	}
	if s.busy {
		return
	}
	state.materialsPreviewPending = true
	request := map[string]any{
		"requirementLink":              state.draft.RequirementLink,
		"folderName":                   state.draft.TaskName,
		"taskCreateToken":              state.token,
		"taskCreateMaterialsSignature": signature,
	}
	s.startTaskCreationRead("task.materials-preview", request)
}

func (s *app) requestTaskCreationAINaming(force bool) {
	s.requestTaskCreationAINamingJob(force)
}

func decodeTaskCreationResult[T any](data any) (T, error) {
	var value T
	if data == nil {
		return value, fmt.Errorf("操作未返回可读取的数据")
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return value, err
	}
	if err := json.Unmarshal(encoded, &value); err != nil {
		return value, err
	}
	return value, nil
}

// taskCreationActionResult is called by the desktop result router before its generic result handling.
func (s *app) taskCreationActionResult(action application.Action, result application.ActionResult) bool {
	state := s.taskUnit.state.taskCreation
	if state == nil || payloadString(action.Payload, "taskCreateToken") != state.token {
		return payloadString(action.Payload, "taskCreateToken") != "" && taskCreationOwnedAction(action.Kind)
	}
	if !taskCreationOwnedAction(action.Kind) {
		return false
	}
	if s.finishTaskCreationRead(action) {
		return true
	}
	switch action.Kind {
	case "task.materials-preview":
		state.materialsPreviewPending = false
		if s.resumeTaskCreationPreflightIfPending() {
			return true
		}
		requestSignature := payloadString(action.Payload, "taskCreateMaterialsSignature")
		if requestSignature != s.taskCreationMaterialsPreviewSignature() {
			state.materialsPreviewInputSig = ""
			state.materialsPreview = domain.RequirementMaterialsDirectory{Status: domain.MaterialsNotRequested}
			state.materialsPreviewErr = ""
			state.agentPreviewSig = ""
			state.agentPreview = nil
			return true
		}
		state.materialsPreviewInputSig = requestSignature
		state.materialsPreviewErr = ""
		materialDirectory, err := decodeTaskCreationResult[domain.RequirementMaterialsDirectory](result.Data)
		if err != nil {
			state.materialsPreview = domain.RequirementMaterialsDirectory{Status: domain.MaterialsNotRequested}
			state.materialsPreviewErr = "需求资料预览格式错误：" + err.Error()
		} else if materialDirectory.Status == domain.MaterialsReady && materialDirectory.WriteRoot != nil && strings.TrimSpace(*materialDirectory.WriteRoot) != "" {
			state.materialsPreview = materialDirectory
		} else {
			state.materialsPreview = domain.RequirementMaterialsDirectory{Status: domain.MaterialsNotRequested}
			if materialDirectory.FailureReason != nil {
				state.materialsPreviewErr = *materialDirectory.FailureReason
			}
		}
		state.agentPreviewSig = ""
		s.refreshTaskCreationAgentPreview()
		return true
	case "task.agent-preview":
		state.agentPreviewBusy = false
		if s.resumeTaskCreationPreflightIfPending() {
			return true
		}
		requestSignature := payloadString(action.Payload, "taskCreatePreviewSignature")
		if requestSignature != s.taskCreationAgentPreviewSignature() {
			state.agentPreview = nil
			state.agentPreviewSig = ""
			state.agentPreviewErr = ""
			return true
		}
		preview, err := decodeTaskCreationResult[workspace.AgentDocumentPreview](result.Data)
		if err != nil {
			state.agentPreview = nil
			state.agentPreviewErr = "任务说明预览格式错误：" + err.Error()
			return true
		}
		state.agentPreview = &preview
		state.agentPreviewErr = ""
		return true
	case "requirements.ai-name":
		state.aiPending = false
		if state.pendingPreflight {
			state.pendingPreflight = false
			state.aiEligible = false
			state.aiError = ""
			s.beginTaskCreationPreflight()
			return true
		}
		requestedLink := payloadString(action.Payload, "requestLink")
		if requestedLink != state.draft.RequirementLink || !state.aiEligible {
			return true
		}
		suggestion, err := decodeTaskCreationResult[domain.RequirementAiNamingSuggestion](result.Data)
		if err != nil {
			state.aiError = "AI 命名返回格式错误：" + err.Error()
			return true
		}
		oldBranch := state.draft.Branch
		updated, err := state.draft.ApplyAINaming(requestedLink, suggestion, state.config.DefaultBranchPrefix)
		if err != nil {
			state.aiError = "AI 命名建议不可用：" + err.Error()
			return true
		}
		state.draft = updated
		state.lastName, state.lastBranch = state.draft.TaskName, state.draft.Branch
		if oldBranch != state.draft.Branch {
			s.retargetUntouchedTaskCreationModules(state.draft.Branch)
		}
		state.aiError = ""
		state.inlineError = ""
		s.invalidateTaskCreationPreview("AI 命名已更新，请重新预检。")
		return true
	case "task.create-preview":
		if state.preview == nil || state.preview.signature != s.taskCreationSignature() {
			state.preview = nil
			state.phase = "editing"
			state.inlineError = "任务信息在预检期间发生变化，请重新预检。"
			return true
		}
		conflicts, err := decodeData[workspace.BranchReuseConflict](result.Data)
		if err != nil {
			state.preview = nil
			state.phase = "editing"
			state.inlineError = "分支复用预检结果格式错误：" + err.Error()
			return true
		}
		state.preview.conflicts = conflicts
		state.inlineError = ""
		if state.creationProgress != nil && state.creationProgress.mode == "preflight" {
			state.creationProgress.finished = true
			state.creationProgress.cancelling = false
			state.creationProgress.message = "预检已完成。"
		}
		if len(conflicts) == 0 {
			s.submitTaskCreation(nil)
		} else {
			state.phase = "confirm"
		}
		return true
	case "task.create":
		closeTaskCreationGeneratedPreview(state)
		s.closeTaskCreationRequirements()
		s.closeTaskCreationAINaming()
		s.stopTaskCreationPreviewDebounce()
		s.dialogOpen = false
		s.form = actionForm{}
		s.taskUnit.state.taskCreation = nil
		s.lastMessage = result.Message
		s.taskUnit.state.taskCreationWarning = ""
		if strings.TrimSpace(result.Text) != "" {
			s.taskUnit.state.taskCreationWarning = "任务已创建。\n" + result.Text
		}
		s.lastError = ""
		return true
	}
	return false
}

// taskCreationActionError is called by the desktop dispatcher before generic error handling.
func (s *app) taskCreationActionError(action application.Action, cause error) bool {
	state := s.taskUnit.state.taskCreation
	if state == nil || payloadString(action.Payload, "taskCreateToken") != state.token {
		return payloadString(action.Payload, "taskCreateToken") != "" && taskCreationOwnedAction(action.Kind)
	}
	if !taskCreationOwnedAction(action.Kind) {
		return false
	}
	if s.finishTaskCreationRead(action) {
		return true
	}
	message := cause.Error()
	switch action.Kind {
	case "task.materials-preview":
		state.materialsPreviewPending = false
		if s.resumeTaskCreationPreflightIfPending() {
			return true
		}
		requestSignature := payloadString(action.Payload, "taskCreateMaterialsSignature")
		if requestSignature != s.taskCreationMaterialsPreviewSignature() {
			state.materialsPreviewInputSig = ""
			state.materialsPreview = domain.RequirementMaterialsDirectory{Status: domain.MaterialsNotRequested}
			state.materialsPreviewErr = ""
			state.agentPreviewSig = ""
			state.agentPreview = nil
			return true
		}
		state.materialsPreviewInputSig = requestSignature
		state.materialsPreview = domain.RequirementMaterialsDirectory{Status: domain.MaterialsNotRequested}
		state.materialsPreviewErr = message
		state.agentPreviewSig = ""
		s.refreshTaskCreationAgentPreview()
		return true
	case "task.agent-preview":
		state.agentPreviewBusy = false
		if s.resumeTaskCreationPreflightIfPending() {
			return true
		}
		requestSignature := payloadString(action.Payload, "taskCreatePreviewSignature")
		if requestSignature != s.taskCreationAgentPreviewSignature() {
			state.agentPreviewSig = ""
			state.agentPreview = nil
			state.agentPreviewErr = ""
			return true
		}
		state.agentPreview = nil
		state.agentPreviewErr = message
		return true
	case "requirements.ai-name":
		state.aiPending = false
		if state.pendingPreflight {
			state.pendingPreflight = false
			state.aiEligible = false
			state.aiError = ""
			s.beginTaskCreationPreflight()
			return true
		}
		if !state.aiEligible {
			return true
		}
		state.aiError = "AI 命名失败，可继续手工填写：" + message
		return true
	case "task.create-preview":
		s.failTaskCreationProgress(state, cause)
		state.preview = nil
		state.phase = "editing"
		state.inlineError = "创建前预检失败：" + message
		return true
	case "task.create":
		s.failTaskCreationProgress(state, cause)
		state.preview = nil
		state.phase = "editing"
		state.inlineError = "任务创建未完成，请修正后重新预检：" + message
		return true
	}
	return false
}

func taskCreationOwnedAction(kind string) bool {
	switch kind {
	case "task.materials-preview", "task.agent-preview", "requirements.ai-name", "task.create-preview", "task.create":
		return true
	default:
		return false
	}
}

func (s *app) renderTaskCreationSelections(p palette) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	view := state.view
	if state.serviceListScroll == nil {
		state.serviceListScroll = ui.NewScrollState()
	}
	type serviceRow struct {
		id, repositoryID string
	}
	services := func() []serviceRow {
		_ = view.revision.Get()
		query := view.search.Get()
		var rows []serviceRow
		for _, service := range state.config.ServiceCatalog() {
			repositoryName, repositoryPath := s.repositoryDetails(service.RepositoryID)
			if service.Enabled && taskCreationServiceMatches(service, repositoryName+" "+repositoryPath, query) {
				rows = append(rows, serviceRow{service.ID, service.RepositoryID})
			}
		}
		return rows
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0),
		style.Padding(10), style.Gap(8), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10),
	).Label("任务服务与模块").Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(5)).Children(func() {
			label("服务与模块", 14, p.text).Style(style.FontWeight(600), style.Grow(1))
			taskCreationText(func() string { _ = view.revision.Get(); return taskCreationSelectedCount(state) }, 10, p.muted).
				Style(style.NoShrink(true))
		})
		input := ui.TextInput(view.search).Placeholder("搜索名称、路径或 ID")
		input.Key("task-create-service-search").Style(style.Width(style.Fill), style.Height(34)).Label("搜索服务名称、仓库路径或 ID")
		input.OnChange(func() {
			state.serviceSearch = view.search.Peek()
			s.taskCreationViewChanged()
		})
		taskCreationDescription(func() string {
			_ = view.revision.Get()
			if target := state.validationTarget; target != nil && target.field == "service" {
				return state.inlineError
			}
			return ""
		}, 10, p.amber)
		ui.Show(func() bool {
			_ = view.revision.Get()
			return state.activeServiceID != "" && strings.TrimSpace(view.search.Get()) != "" &&
				!slices.ContainsFunc(services(), func(row serviceRow) bool { return row.id == state.activeServiceID })
		}, func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				label("当前配置服务被搜索条件隐藏。", 10, p.muted).Style(style.Grow(1), style.SingleLine(true))
				action("task-create-clear-service-search", "close", "清除搜索", p, false).OnClick(func() {
					state.serviceSearch = ""
					s.taskCreationViewChanged()
				})
			})
		})
		ui.ScrollView().TrackScroll(state.serviceListScroll).Style(style.Grow(1), style.Width(style.Fill),
			style.MinHeight(0), style.Gap(5),
		).Label("任务服务列表").Children(func() {
			ui.For(services, func(row serviceRow) string { return row.id }, func(row serviceRow) {
				service := s.taskCreationService(row.id)
				if service == nil {
					return
				}
				name := taskServiceDisplayName(s, *service)
				renderTaskServiceChoiceRow(p, taskServiceChoiceRowProps{
					key: "task-create-service-" + row.id, name: name, buttonLabel: "配置服务：" + name,
					read: func() taskServiceChoiceVisual {
						_ = view.revision.Get()
						selected := state.services[row.id]
						count := len(service.Modules)
						if selected {
							count = len(state.moduleOrder[row.id])
						}
						detail := fmt.Sprintf("%d 个模块", count)
						if root := s.repositoryRootPath(row.repositoryID); root != "" {
							detail += " · " + root
						}
						return taskServiceChoiceVisual{detail, selected, selected && state.activeServiceID == row.id, s.busy || state.pendingPreflight}
					},
					onClick: func() {
						s.focusTaskCreationService(row.id)
						s.taskCreationViewChanged()
					},
					onSelectionChange: func(selected bool) {
						s.setTaskCreationServiceSelected(row.id, selected)
						s.taskCreationViewChanged()
					},
				})
				ui.Show(func() bool {
					_ = view.revision.Get()
					return state.services[row.id] && state.activeServiceID == row.id
				}, func() {
					s.renderTaskCreationServiceModules(p, *service)
				})
			})
			ui.Show(func() bool { return len(services()) == 0 }, func() {
				ui.Show(func() bool { return strings.TrimSpace(view.search.Get()) != "" }, func() {
					emptyPanel(p, "没有匹配的服务", "可按名称、仓库路径或 ID 搜索。")
				}, func() {
					emptyPanel(p, "没有可选服务", "可直接创建任务，之后再添加服务。")
				})
			})
		})
	})
}

func (s *app) renderTaskCreationServiceModules(p palette, service domain.GroupServiceConfig) {
	state := s.taskUnit.state.taskCreation
	view := state.view
	serviceID := service.ID
	ui.Column().Key("task-create-service-modules-"+serviceID).Style(style.Width(style.Fill), style.MinWidth(0),
		style.Gap(8), style.Padding(0, 4, 4),
	).Children(func() {
		s.renderTaskCreationModuleTabs(p, serviceID)
		taskCreationDescription(func() string {
			_ = view.revision.Get()
			if target := state.validationTarget; target != nil && target.serviceID == serviceID && target.field == "module" {
				return state.inlineError
			}
			return ""
		}, 10, p.amber)
		ui.DynamicOn(func() *taskCreationModuleDraft {
			_ = view.revision.Get()
			return state.moduleData[serviceID][state.selectedModuleIDs[serviceID]]
		}, func(draft *taskCreationModuleDraft) {
			if draft == nil {
				label("此服务尚无模块。", 11, p.muted).Style(style.Width(style.Fill), style.Wrap(true))
				return
			}
			s.renderTaskCreationModule(p, service, draft)
		})
		ui.Row().Style(style.Width(style.Fill), style.Padding(8, 0)).Children(func() {
			action("task-create-module-add-"+serviceID, "plus", "添加临时模块", p, false).OnClick(func() {
				s.addTaskCreationModule(serviceID, domain.WorkspaceStandardWorktree)
				s.taskCreationViewChanged()
			})
		})
		taskCreationDescription(func() string {
			_ = view.revision.Get()
			ids, drafts := state.moduleOrder[serviceID], state.moduleData[serviceID]
			duplicates := duplicateTaskCreationCloneBranches(ids, drafts)
			if len(duplicates) == 0 {
				return ""
			}
			remote := s.taskModuleSoleRemote(service.RepositoryID, ids, drafts)
			for index, branch := range duplicates {
				duplicates[index] = displayGitBranch(branch, remote)
			}
			return "多个克隆模块跟踪同一远程分支：" + strings.Join(duplicates, "、")
		}, 10, p.amber)
	})
}

func (s *app) renderTaskCreationModule(p palette, service domain.GroupServiceConfig, draft *taskCreationModuleDraft) {
	state := s.taskUnit.state.taskCreation
	view := state.view
	id := service.ID + ":" + draft.ID
	name := ui.NewSignal(draft.Name)
	target := ui.NewSignal(draft.TargetBranch)
	edit := func() {
		s.syncTaskCreationModuleDraft(service.ID, draft)
		s.taskCreationViewChanged()
	}
	ui.Watch(func() string { _ = view.revision.Get(); return draft.Name }, func(v, _ string) { name.Set(v) })
	ui.Watch(func() string { _ = view.revision.Get(); return draft.TargetBranch }, func(v, _ string) { target.Set(v) })
	ui.Column().Key("task-create-module-section-"+id).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Padding(8, 0)).
		Label("模块设置：" + id).Children(func() {
		ui.Row().Key("task-create-module-heading-"+id).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
			input := ui.TextInput(name).Placeholder("例如 api-service")
			input.Key("name").Style(style.Grow(1), style.MinWidth(0), style.Height(34)).Label("模块名称 · " + id)
			input.OnChange(func() {
				draft.Name = name.Peek()
				edit()
			})
			taskCreationFocus(view, input.Element, func() bool { return state.moduleFocus == id || state.moduleFieldFocus == id+":name" }, func() {
				state.moduleFocus = ""
				state.moduleFieldFocus = ""
			})
			ui.Show(func() bool {
				_ = view.revision.Get()
				return len(state.moduleOrder[service.ID]) > 1
			}, func() {
				label := func() string { return "删除模块 " + name.Get() }
				iconButton("task-create-module-delete-"+service.ID+"-"+draft.ID, "delete", label(), p).
					Style(style.Width(30), style.Height(30)).Label(label).Tooltip(label).
					Disabled(func() bool { _ = view.revision.Get(); return s.busy }).OnClick(func() {
					s.removeTaskCreationModule(service.ID, draft.ID)
					s.taskCreationViewChanged()
				})
			})
		})
		showError := func(field string) {
			taskCreationDescription(func() string {
				_ = view.revision.Get()
				return taskCreationModuleFieldError(state, service.ID, draft.ID, field)
			}, 10, p.amber)
		}
		showError("name")

		strategyRow := ui.Row().Key("task-create-strategy-"+id).Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center))
		ctx := ui.Current()
		ui.Watch(view.revision.Get, func(_, _ uint64) {
			if state.moduleFieldFocus == id+":strategy" {
				ctx.Post(func() {
					if strategyRow.Valid() && state.moduleFieldFocus == id+":strategy" {
						strategyRow.ScrollIntoView(ui.ScrollIntoViewOptions{})
						state.moduleFieldFocus = ""
					}
				})
			}
		})
		strategyRow.Children(func() {
			label("工作区策略", 11, p.muted).Style(style.NoShrink(true))
			strategyChoice := func(key, title string, strategy domain.WorkspaceStrategy) {
				selected := func() bool {
					_ = view.revision.Get()
					return draft.Strategy == strategy
				}
				s.settingsBoundChoice(p, key, title, selected, func() {
					draft.Strategy = strategy
					if strategy == domain.WorkspaceStandardWorktree {
						s.retargetTaskCreationServiceModules(service.ID, state.draft.Branch)
					}
					s.clearTaskCreationFieldError(service.ID, draft.ID, "strategy")
					s.invalidateTaskCreationPreview("模块策略已变化，请重新预检。")
					if s.shell == nil {
						s.publishTaskCreationView()
					}
				})
			}
			strategyChoice("task-create-worktree-"+id, "Worktree", domain.WorkspaceStandardWorktree)
			strategyChoice("task-create-clone-"+id, "独立克隆", domain.WorkspaceIndependentClone)
		})
		showError("strategy")
		showError("baseRef")
		s.renderTaskRepositoryBranchPicker(p, taskRepositoryChoicesCreateOwner, state.token, "", service.ID, draft.ID, service.RepositoryID, draft, false)
		ui.Show(func() bool {
			_ = view.revision.Get()
			return draft.Strategy == domain.WorkspaceStandardWorktree
		}, func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				label("目标分支（必填）", 11, p.muted)
				input := ui.TextInput(target).Placeholder(func() string { return firstNonEmpty(view.branch.Get(), "输入模块目标分支") })
				input.Key("target").Style(style.Width(style.Fill), style.Height(34)).Label("模块目标分支 · " + id)
				input.OnChange(func() {
					draft.TargetBranch = target.Peek()
					edit()
				})
				taskCreationFocus(view, input.Element, func() bool { return state.moduleFieldFocus == id+":targetBranch" }, func() { state.moduleFieldFocus = "" })
			})
			showError("targetBranch")
		})
		ui.Divider()
	})
}

func taskCreationModuleFieldError(state *taskCreationState, serviceID, moduleID, field string) string {
	if state == nil || state.validationTarget == nil || state.validationTarget.serviceID != serviceID || state.validationTarget.moduleID != moduleID || state.validationTarget.field != field {
		return ""
	}
	return state.inlineError
}

func (s *app) clearTaskCreationFieldError(serviceID, moduleID, field string) {
	state := s.taskUnit.state.taskCreation
	if state == nil || state.validationTarget == nil || state.validationTarget.serviceID != serviceID || state.validationTarget.moduleID != moduleID {
		return
	}
	if field == "" || state.validationTarget.field == field {
		state.validationTarget = nil
		state.inlineError = ""
	}
}

func taskCreationServiceMatches(service domain.GroupServiceConfig, repositoryPath, query string) bool {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return true
	}
	for _, value := range []string{service.DisplayName, service.ID, service.RepositoryID, repositoryPath} {
		if strings.Contains(strings.ToLower(value), query) {
			return true
		}
	}
	return false
}

func taskServiceDisplayName(s *app, service domain.GroupServiceConfig) string {
	if name := strings.TrimSpace(service.DisplayName); name != "" {
		return name
	}
	if s != nil {
		if name, _ := s.repositoryDetails(service.RepositoryID); strings.TrimSpace(name) != "" && name != service.RepositoryID {
			return name
		}
	}
	return "未命名服务"
}

func (s *app) focusTaskCreationConflict(conflict workspace.BranchReuseConflict) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	var moduleID string
	for _, candidateID := range state.moduleOrder[conflict.ServiceID] {
		draft := state.moduleData[conflict.ServiceID][candidateID]
		if draft == nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(draft.Name), strings.TrimSpace(conflict.ModuleName)) || strings.EqualFold(strings.TrimSpace(draft.ID), strings.TrimSpace(conflict.ModuleName)) {
			moduleID = candidateID
			break
		}
		if strings.EqualFold(strings.TrimSpace(draft.TargetBranch), strings.TrimSpace(conflict.Key.Branch)) {
			moduleID = candidateID
		}
	}
	if moduleID == "" {
		s.focusTaskCreationValidationTarget(&taskCreationValidationTarget{serviceID: conflict.ServiceID, field: "module"})
		return
	}
	field := "targetBranch"
	if state.moduleData[conflict.ServiceID][moduleID].Strategy == domain.WorkspaceIndependentClone {
		field = "baseRef"
	}
	s.focusTaskCreationValidationTarget(&taskCreationValidationTarget{serviceID: conflict.ServiceID, moduleID: moduleID, field: field})
}
