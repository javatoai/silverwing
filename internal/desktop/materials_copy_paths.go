package desktop

import (
	"context"
	"fmt"
	"strings"

	"silverwing-go/internal/application"
)

type materialsPathCopyRequest struct {
	cancel context.CancelFunc
	taskID string
	root   string
}

func (s *materialsController) closeMaterialsPathCopy() {
	if state := s.state.materialsFileManagement; state != nil && state.pathCopyRequest != nil {
		state.pathCopyRequest.cancel()
		state.pathCopyRequest = nil
	}
}

func materialsSelectedPaths(state *materialsFileManagementState) []string {
	if state == nil {
		return nil
	}
	return state.materialsSelection.copyPaths()
}

func (s *app) copyMaterialsSelectionPaths(clipboard textClipboard) {
	state := s.ensureMaterialsFileManagementState()
	paths := materialsSelectedPaths(state)
	if len(paths) == 0 || state.pathCopyRequest != nil || s.backend == nil || s.win == nil || s.win.IsDestroyed() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	request := &materialsPathCopyRequest{cancel: cancel, taskID: state.taskID, root: state.root}
	state.pathCopyRequest = request
	backend, win := s.backend, s.win
	s.refreshDesktop()
	go func() {
		defer cancel()
		result, err := backend.Dispatch(ctx, application.Action{Kind: "document.copy-paths", TaskID: request.taskID, Payload: map[string]any{"paths": paths}})
		if win.IsDestroyed() {
			return
		}
		updated := make(chan struct{})
		s.postDesktop(win, func() {
			defer close(updated)
			if ctx.Err() != nil || win.IsDestroyed() || s.materialsUnit.state.materialsFileManagement != state || state.pathCopyRequest != request {
				return
			}
			state.pathCopyRequest = nil
			task := s.taskUnit.currentTask()
			if task.id != request.taskID || normalizedReadingRoot(task.materialsPath) != normalizedReadingRoot(request.root) {
				return
			}
			if err != nil {
				s.lastError = err.Error()
				return
			}
			s.applyMaterialsSelectionPaths(clipboard, paths, result)
		})
		select {
		case <-updated:
		case <-ctx.Done():
		}
	}()
}

func (s *app) applyMaterialsSelectionPaths(clipboard textClipboard, paths []string, result application.ActionResult) {
	resolved, decodeErr := decodeData[string](result.Data)
	if decodeErr != nil || len(resolved) != len(paths) {
		s.lastError = "复制路径的读取结果不完整，请刷新后重试。"
		return
	}
	s.copyTextToClipboard(clipboard, strings.Join(resolved, "\n"), fmt.Sprintf("已复制 %d 个路径", len(resolved)))
}
