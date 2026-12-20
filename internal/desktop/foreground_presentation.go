package desktop

import (
	"strings"

	"silverwing-go/internal/application"
)

func (s *app) presentForegroundSuccess(action application.Action, result application.ActionResult) {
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

}

func (s *app) presentForegroundFailure(action application.Action, result application.ActionResult, err error) {
	if s.applyTagHistoryMutationFailure(action, result, err) {
		return
	}
	if s.applyTagHistoryRefreshFailure(action, err) {
		return
	}
	if s.applyTaskDeleteActionFailure(action, err) {
		return
	}
	if s.applySettingsExtensionFailure(action, err) {
		return
	}
	if s.applyCLIBundleFailure(action, err) {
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
	if action.Kind == "document.list" && action.TaskID == s.currentMaterials().ID {
		// Treat a failed initial read as settled so a capture cannot wait forever.
		s.materialsUnit.state.documentsRequested = false
		s.materialsUnit.state.documentsLoaded = true
	}
	if action.Kind == "document.read" && action.TaskID == s.currentMaterials().ID && action.Path == s.materialsUnit.state.documentPath {
		s.materialsUnit.state.documentReadPending = false
	}
}
