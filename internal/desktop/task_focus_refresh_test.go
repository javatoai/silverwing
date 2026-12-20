package desktop

import (
	"testing"
	"time"
)

func TestTaskFocusRereadsOnlyVisibleWorkspaceWithoutResettingDraft(t *testing.T) {
	s, backend, _ := taskSelectionGitFixture(t)
	s.materialsUnit.state.documentContent, s.materialsUnit.state.documentDirty = "draft", true
	now := time.Now()
	s.refreshVisibleTaskOnFocus(now)
	if state := s.workspaceUnit.state.workspaceGit; state != nil && state.current != nil {
		t.Fatal("the details tab triggered a hidden Git read")
	}
	s.tab = 0
	s.refreshVisibleTaskOnFocus(now)
	read := taskSelectionGitWaitRead(t, backend)
	state := s.workspaceUnit.state.workspaceGit
	s.refreshVisibleTaskOnFocus(state.lastRead.Add(time.Minute))
	if state.pending || read.action.TaskID != "task-a" {
		t.Fatal("focus queued duplicate work or read a hidden task")
	}
	taskSelectionGitFinish(s, read, taskSelectionGitReply{result: taskSelectionGitResult(s, 2)})
	s.refreshVisibleTaskOnFocus(state.lastRead.Add(taskFocusReadInterval - time.Millisecond))
	if state.current != nil {
		t.Fatal("repeated focus ignored the freshness interval")
	}
	s.refreshVisibleTaskOnFocus(state.lastRead.Add(taskFocusReadInterval))
	second := taskSelectionGitWaitRead(t, backend)
	taskSelectionGitFinish(s, second, taskSelectionGitReply{result: taskSelectionGitResult(s, 4)})
	taskSelectionGitAssertHealth(t, s, 4)
	if s.materialsUnit.state.documentContent != "draft" || !s.materialsUnit.state.documentDirty {
		t.Fatal("focus discarded an unsaved document")
	}
}
