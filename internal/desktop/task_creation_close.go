package desktop

import (
	"context"
	"errors"
	"strings"

	"silverwing-go/internal/application"
)

// A form keeps its own read cancellation handle so closing it cannot cancel
// an unrelated operation that subsequently occupies the desktop action slot.
type taskCreationReadRequest struct {
	kind      string
	cancel    context.CancelFunc
	cancelled bool
}

func (s *app) startTaskCreationRead(kind string, payload map[string]any) {
	state := s.taskUnit.state.taskCreation
	if state == nil {
		return
	}
	action := application.Action{Kind: kind, Payload: payload}
	if kind == "task.create-preview" {
		s.startTaskCreationPreflight(action)
		return
	}
	if s.busy || s.backend == nil {
		message := "当前有操作正在执行，请等待完成或取消后重试。"
		if s.backend == nil {
			message = "应用后端不可用。"
		}
		s.taskCreationActionError(action, errors.New(message))
		return
	}
	request := &taskCreationReadRequest{kind: kind}
	state.readRequest = request
	s.dispatch(action)
	request.cancel = s.cancelOperation
}

func (s *app) cancelTaskCreationReads(state *taskCreationState, preflightOnly bool) {
	cancelTaskCreationDirectoryCheck(state)
	s.cancelTaskCreationPreflight(state)
	if state == nil || state.readRequest == nil {
		return
	}
	request := state.readRequest
	if request.cancelled || preflightOnly && request.kind != "task.create-preview" {
		return
	}
	request.cancelled = true
	if request.cancel != nil {
		request.cancel()
	}
}

func (s *app) finishTaskCreationRead(action application.Action) bool {
	state := s.taskUnit.state.taskCreation
	if state == nil || state.token != payloadString(action.Payload, "taskCreateToken") ||
		state.readRequest == nil || state.readRequest.kind != action.Kind {
		return false
	}
	request := state.readRequest
	state.readRequest = nil
	if request.cancel != nil {
		request.cancel()
	}
	return request.cancelled
}

func taskCreationHasDraftChanges(state *taskCreationState) bool {
	if state == nil {
		return false
	}
	if strings.TrimSpace(state.draft.TaskName) != "" || strings.TrimSpace(state.draft.RequirementLink) != "" ||
		state.draft.BranchEdited {
		return true
	}
	for _, selected := range state.services {
		if selected {
			return true
		}
	}
	return false
}

func (s *app) requestTaskCreationDismiss() {
	s.discardTaskCreation(s.taskUnit.state.taskCreation)
}

func (s *app) discardTaskCreation(state *taskCreationState) {
	if state == nil || s.taskUnit.state.taskCreation != state {
		return
	}
	s.retireTaskCreation(state)
	s.form = actionForm{}
	s.dialogOpen = false
}

func (s *app) retireTaskCreation(state *taskCreationState) {
	closeTaskCreationGeneratedPreview(state)
	s.cancelTaskCreationReads(state, false)
	s.closeTaskCreationRequirements()
	s.closeTaskCreationAINaming()
	cancelTaskRepositoryChoices(state)
	s.stopTaskCreationPreviewDebounce()
	s.taskUnit.state.taskCreation = nil
}
