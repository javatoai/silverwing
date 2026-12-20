package desktop

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"silverwing-go/internal/application"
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

func TestTaskFocusLocalTagReadCoalescesWithoutForcingRemote(t *testing.T) {
	s, _, w := tagDesktopTestApp()
	emitted, release := make(chan struct{}), make(chan struct{})
	backend := &tagPollTestBackend{historyEmitted: emitted, historyRelease: release, calls: make(chan tagPollTestCall, 4)}
	s.backend, s.win, s.tab = backend, &mygo.Window{}, taskTagTab
	state := s.ensureTagGenbuAutoProbeState()
	defer func() {
		close(release)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := s.closeTagGenbuAutoProbe(ctx); err != nil {
			t.Error(err)
		}
		w.drain()
	}()
	s.snapshot.TagHistory = []application.TagRecord{{ID: "last-known", TaskID: "task-a"}}
	s.refreshVisibleTaskOnFocus(time.Now())
	select {
	case <-emitted:
	case <-time.After(2 * time.Second):
		t.Fatal("local Tag history was not read on focus")
	}
	s.refreshVisibleTaskOnFocus(time.Now().Add(time.Minute))
	if state.refreshPending || state.forcePending || state.current == nil || len(state.current.forceRecords) != 0 || len(backend.calls) != 0 {
		t.Fatal("focus forced remote probes or scheduled redundant history reads")
	}
	if len(s.snapshot.TagHistory) != 1 || s.snapshot.TagHistory[0].ID != "last-known" {
		t.Fatal("in-flight focus read cleared the last local snapshot")
	}
}
