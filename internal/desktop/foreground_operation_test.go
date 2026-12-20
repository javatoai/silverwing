package desktop

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"
)

type foregroundBackend struct {
	*taskMenuBackend
	read func(context.Context) (application.Snapshot, error)
}

func (b foregroundBackend) Snapshot(ctx context.Context) (application.Snapshot, error) {
	return b.read(ctx)
}

func TestForegroundSnapshotPolicy(t *testing.T) {
	failure := errors.New("operation failed")
	for _, tc := range []struct {
		kind                                string
		failure                             error
		migrating, canceled, read, detached bool
	}{
		{"task.archive", nil, false, false, true, false},
		{"task.archive", failure, false, false, false, false},
		{"instructions.read", nil, false, false, false, false},
		{"task.tools-launch", failure, false, false, true, false},
		{"task.delete", nil, false, true, true, true},
		{"task.delete", failure, false, true, true, true},
		{"skills.sources/save", failure, false, true, true, true},
		{"migration.apply", failure, true, true, true, true},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			reads := 0
			backend := foregroundBackend{read: func(readCtx context.Context) (application.Snapshot, error) {
				reads++
				if readCtx.Err() != nil {
					t.Fatal("read inherited cancellation")
				}
				if tc.detached {
					deadline, ok := readCtx.Deadline()
					if !ok || time.Until(deadline) > 10*time.Second {
						t.Fatal("recovery read must be bounded")
					}
				} else if readCtx != ctx {
					t.Fatal("ordinary read detached from the caller")
				}
				return application.Snapshot{Home: "updated"}, failure
			}}
			snapshot := readActionSnapshot(ctx, backend, tc.kind, tc.failure, tc.migrating)
			if tc.read && (reads != 1 || snapshot.value.Home != "updated" || !errors.Is(snapshot.err, failure)) {
				t.Fatalf("lost read outcome: %d %+v", reads, snapshot)
			}
			if !tc.read && (reads != 0 || snapshot.err != nil) {
				t.Fatalf("unnecessary refresh: %d", reads)
			}
		})
	}
}

func TestForegroundScopeCheckedUnderGateBeforeDispatch(t *testing.T) {
	for _, reason := range []string{"current", "task changed", "canceled"} {
		t.Run(reason, func(t *testing.T) {
			s, backend := taskMenuFixture(t)
			target := s.taskUnit.state.tasks[1]
			scope, _ := s.taskMenuScopeFor(target)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.taskUnit.state.taskContextUpdate = func(update func()) {
				if len(s.backendGate) != 1 {
					t.Fatal("context checked outside the gate")
				}
				if reason == "task changed" {
					s.snapshot.Home = "different"
				}
				if reason == "canceled" {
					cancel()
				}
				update()
			}
			action, request, err := s.bindTaskMenuRequest(application.Action{Kind: "task.archive", TaskID: target.id, Path: target.path}, &scope)
			if err != nil {
				t.Fatal(err)
			}
			scope.taskID = "overwritten"
			reads := 0
			op := &foregroundOperation{action: action, target: request, backend: foregroundBackend{backend, func(context.Context) (application.Snapshot, error) {
				reads++
				if len(s.backendGate) != 1 || len(backend.calls) != 1 {
					t.Fatal("refresh did not follow dispatch under the same gate")
				}
				return application.Snapshot{}, nil
			}}}
			out := s.runForegroundOperation(ctx, op)
			if len(s.backendGate) != 0 {
				t.Fatal("gate not released")
			}
			if reason == "current" {
				if !out.dispatched || out.err != nil || reads != 1 || len(backend.calls) != 1 {
					t.Fatalf("unexpected outcome: %+v", out)
				}
				if action := (<-backend.calls); action.TaskID != target.id || action.Payload[applicationTaskContextPayloadKey] == nil {
					t.Fatalf("lost original target: %+v", action)
				}
				return
			}
			if out.dispatched || out.err == nil || reads != 0 || len(backend.calls) != 0 {
				t.Fatalf("stale dispatch: %+v", out)
			}
		})
	}
}

func TestForegroundDeleteReleasesGuardsBeforeBatchCallback(t *testing.T) {
	s, b := taskMenuFixture(t)
	target := s.taskUnit.state.tasks[1]
	action := application.Action{Kind: "task.delete", TaskID: target.id, Path: target.path}
	op := &foregroundOperation{action: action, backend: b, materials: s.pauseOperationMaterials(action, nil), terminals: s.prepareTaskTerminalDelete(target.id)}
	s.busy = true
	s.operationKind = action.Kind
	s.cancelOperation = func() {}
	failure := errors.New("terminal did not exit")
	op.terminals.owners = []*taskTerminalOwner{{closeErrors: []taskTerminalCloseError{{err: failure, done: make(chan struct{})}}}}
	called := 0
	op.complete = func(_ application.ActionResult, err, refreshErr error) {
		called++
		if !errors.Is(err, failure) || refreshErr != nil {
			t.Fatalf("batch error: %v / %v", err, refreshErr)
		}
		if s.busy || s.cancelOperation != nil || s.operationKind != "" || len(s.taskTerminalUnit.deleting) != 0 ||
			op.materials.files.owner.barrier != nil || op.materials.watch.owner.barrier != nil {
			t.Fatal("batch callback observed unreleased guards")
		}
		if s.materialsUnit.state.documentDrafts["draft.md"] != "保留草稿" {
			t.Fatal("failed delete lost draft")
		}
	}
	out := s.runForegroundOperation(t.Context(), op)
	if out.dispatched || len(b.calls) != 0 || !errors.Is(out.err, failure) {
		t.Fatalf("dispatched after terminal failure: %+v", out)
	}
	s.finishForegroundOperation(op, out)
	if called != 1 {
		t.Fatalf("batch callbacks: %d", called)
	}
}

func TestForegroundDeleteKeepsBothErrors(t *testing.T) {
	s, _ := taskMenuFixture(t)
	failed := errors.New("delete")
	out := foregroundResult{err: failed, dispatched: true, snapshot: actionSnapshot{err: errors.New("read failed")}}
	s.reconcileFailedActionSnapshot(application.Action{Kind: "task.delete"}, &out, false)
	if !errors.Is(out.err, failed) || !strings.Contains(out.err.Error(), "read failed") {
		t.Fatalf("lost error: %v", out.err)
	}
}

func TestForegroundResultDeliverySettlesExactlyOnce(t *testing.T) {
	for _, phase := range []string{"before post", "queued", "applied"} {
		t.Run(phase, func(t *testing.T) {
			jobs := &asyncjob.Group{}
			defer jobs.Close()
			if phase == "before post" {
				jobs.Close()
			}
			posted := make(chan func(), 1)
			done := make(chan struct{})
			applied, abandoned := 0, 0
			go func() {
				defer close(done)
				deliverForegroundResult(jobs, func(f func()) { posted <- f }, func() { applied++ }, func() { abandoned++ })
			}()
			var late func()
			if phase != "before post" {
				select {
				case late = <-posted:
				case <-time.After(3 * time.Second):
					t.Fatal("result not posted")
				}
				if phase == "applied" {
					late()
				}
				jobs.Close()
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("worker stuck waiting for a closed window")
			}
			if late != nil && phase == "queued" {
				late()
			}
			if applied+abandoned != 1 || (phase == "applied") != (applied == 1) {
				t.Fatalf("applied %d, abandoned %d", applied, abandoned)
			}
		})
	}
}

func TestForegroundDeleteReconcilesPersistedStateBeforeCompletion(t *testing.T) {
	for _, scenario := range []string{"success", "cleanup failed", "workspace changed"} {
		t.Run(scenario, func(t *testing.T) {
			s, b := taskMenuFixture(t)
			target := s.taskUnit.state.tasks[1]
			scope, _ := s.taskMenuScopeFor(target)
			action, request, err := s.bindTaskMenuRequest(application.Action{Kind: "task.delete", TaskID: target.id, Path: target.path}, &scope)
			if err != nil {
				t.Fatal(err)
			}
			snapshot := application.Snapshot{Home: s.snapshot.Home, ConfigJSON: scope.configJSON, Tasks: []application.Task{
				{ID: "task-api", CreatedAt: s.taskUnit.state.tasks[0].createdAt, Path: s.taskUnit.state.tasks[0].path},
			}}
			op := &foregroundOperation{
				action: action, target: request,
				materials: s.pauseOperationMaterials(action, nil),
				terminals: s.prepareTaskTerminalDelete(target.id),
				backend:   foregroundBackend{b, func(context.Context) (application.Snapshot, error) { return snapshot, nil }},
			}
			s.busy = true
			out := s.runForegroundOperation(t.Context(), op)
			if !out.dispatched || out.err != nil || len(b.calls) != 1 {
				t.Fatalf("delete failed: %+v", out)
			}
			if scenario == "cleanup failed" {
				out.err = errors.New("retained backup")
			}
			if scenario == "workspace changed" {
				s.snapshot.Home = "another workspace"
			}
			called := false
			op.complete = func(_ application.ActionResult, operationErr, refreshErr error) {
				called = true
				if s.busy || operationErr != out.err || refreshErr != nil {
					t.Fatalf("inconsistent completion: %v %v", operationErr, refreshErr)
				}
				remains := s.taskUnit.taskByID(target.id).id != ""
				if remains != (scenario == "workspace changed") {
					t.Fatalf("incorrect task presence on completion: %t", remains)
				}
				if scenario == "workspace changed" && s.snapshot.Home != "another workspace" {
					t.Fatal("late result replaced the workspace")
				}
			}
			s.finishForegroundOperation(op, out)
			if !called {
				t.Fatal("delete queue was not notified")
			}
		})
	}
}

func TestForegroundShutdownCancelsQueuedActionAndDrains(t *testing.T) {
	s, b := taskMenuFixture(t)
	if err := s.acquireBackend(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer s.releaseBackend()
	action := application.Action{Kind: "task.archive", TaskID: "task-api"}
	if err := s.startForegroundOperation(action, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.drainForegroundOperations(); err != nil {
		t.Fatal(err)
	}
	if len(b.calls) != 0 || len(s.backendGate) != 1 {
		t.Fatal("queued action dispatched or released another worker's gate")
	}
	if err := s.startForegroundOperation(action, nil, nil); !errors.Is(err, asyncjob.ErrClosed) {
		t.Fatalf("action admitted after shutdown: %v", err)
	}
}
