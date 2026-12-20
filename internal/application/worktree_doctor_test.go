package application

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/taskprogress"
)

func TestDoctorUsesBoundedWorkersAndHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rows := make([]domain.ServiceWorkspace, 20)
	var calls atomic.Int32
	entered := make(chan bool, len(rows))
	done := make(chan error, 1)
	go func() {
		done <- checkWorktrees(ctx, rows, 3, func(_ int, _ domain.ServiceWorkspace) {
			calls.Add(1)
			entered <- true
			<-ctx.Done()
		})
	}()
	for range 3 {
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("workers ran sequentially")
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || calls.Load() != 3 {
		t.Fatal(err, calls.Load())
	}
}

func TestTaskSummaryConcurrentEditsRequireFreshRevision(t *testing.T) {
	a, _, m, _ := taskContextScopeFixture(t)
	loc := TaskLocation{TaskID: m.TaskDirectoryName}
	view, err := a.TaskProgress(t.Context(), TaskProgressRequest{Location: loc})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, summary := range []string{"开发", "联调"} {
		go func() {
			<-start
			_, err := a.TaskProgress(t.Context(), TaskProgressRequest{Location: loc, IfRevision: view.Revision, Change: &taskprogress.Change{Kind: taskprogress.Update, Summary: summary}})
			done <- err
		}()
	}
	close(start)
	aErr, bErr := <-done, <-done
	if (aErr == nil) == (bErr == nil) {
		t.Fatalf("expected one winner, got %v / %v", aErr, bErr)
	}
	final, err := a.TaskProgress(t.Context(), TaskProgressRequest{Location: loc, Full: true})
	if err != nil || len(final.History) != 1 || view.Revision == final.Revision {
		t.Fatal(final, err)
	}
}
