package application

import (
	"context"
	"errors"
	"sync"
	"testing"

	"silverwing-go/internal/storage"
	"silverwing-go/internal/taskprogress"
)

func TestTaskCommandsNeverReplayAfterLockAcquired(t *testing.T) {
	a, _, m, _ := taskContextScopeFixture(t)
	calls := 0
	err := a.withCommandTask(t.Context(), TaskLocation{TaskID: m.TaskDirectoryName}, func(commandTask) error {
		calls++
		return storage.ErrLockBusy
	})
	if !errors.Is(err, storage.ErrLockBusy) || calls != 1 {
		t.Fatalf("replayed mutation: calls=%d err=%v", calls, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tries := 0
	err = waitForTaskLock(ctx, func() error { tries++; cancel(); return storage.ErrLockBusy })
	if !errors.Is(err, context.Canceled) || tries != 1 {
		t.Fatalf("ignored cancellation: tries=%d err=%v", tries, err)
	}
}

func TestTaskProgressConcurrentWriters(t *testing.T) {
	a, _, m, _ := taskContextScopeFixture(t)
	loc := TaskLocation{TaskID: m.TaskDirectoryName}
	var group sync.WaitGroup
	start := make(chan struct{})
	for _, text := range []string{"one", "two", "three", "four", "five", "six"} {
		group.Go(func() {
			<-start
			result, err := a.TaskProgress(t.Context(), TaskProgressRequest{Location: loc, Change: &taskprogress.Change{Kind: taskprogress.Log, Text: text}})
			if err != nil || result.Recorded == nil || result.Recorded.Text != text {
				t.Errorf("%s write: %v", text, err)
			}
		})
	}
	close(start)
	group.Wait()
	v, err := a.TaskProgress(t.Context(), TaskProgressRequest{Location: loc, Full: true})
	if err != nil {
		t.Fatal(err)
	}
	unique := map[string]bool{}
	for _, event := range v.History {
		unique[event.Text] = true
	}
	if len(unique) != 6 || len(v.History) != 6 {
		t.Fatalf("lost or duplicated events: %+v", v.History)
	}
}

func TestTaskProgressConcurrentRetriesShareOneReceipt(t *testing.T) {
	a, _, m, _ := taskContextScopeFixture(t)
	loc := TaskLocation{TaskID: m.TaskDirectoryName}
	var group sync.WaitGroup
	start := make(chan struct{})
	receipts := make(chan string, 6)
	var created int
	var mu sync.Mutex
	for range cap(receipts) {
		group.Go(func() {
			<-start
			c := taskprogress.Change{Kind: taskprogress.Log, Text: "同一条进展", RequestID: "one-request"}
			result, err := a.TaskProgress(t.Context(), TaskProgressRequest{Location: loc, Change: &c})
			if err != nil || result.Recorded == nil {
				t.Errorf("write: %v", err)
				return
			}
			if !result.Duplicate {
				mu.Lock()
				created++
				mu.Unlock()
			}
			receipts <- result.Recorded.ID
		})
	}
	close(start)
	group.Wait()
	close(receipts)
	view, err := a.TaskProgress(t.Context(), TaskProgressRequest{Location: loc, Full: true})
	if err != nil || created != 1 || len(view.History) != 1 || len(receipts) != cap(receipts) {
		t.Fatalf("created %d, history %d, receipts %d: %v", created, len(view.History), len(receipts), err)
	}
	for id := range receipts {
		if id != view.History[0].ID {
			t.Fatalf("unexpected receipt: %s", id)
		}
	}
}
