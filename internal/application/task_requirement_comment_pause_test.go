package application

import (
	"errors"
	"testing"
)

func TestTaskRequirementCommentPausePreservesConflictAcrossRestart(t *testing.T) {
	a, config, remote := taskCommentFixture(t)
	m, path := savedTaskCommentFixture(t, a, config, "manual-hold")
	a.enqueueTaskRequirementComment(path, m)
	remote.mu.Lock()
	account := remote.account
	remote.account = "changed-account"
	remote.mu.Unlock()
	a.StartTaskRequirementCommentSync()
	status := awaitTaskCommentFixture(t, a, path, m.CreatedAt, "conflict")
	stale := status
	stale.Revision++
	if err := a.SetTaskCommentConflictPaused(path, m.CreatedAt, stale, true); !errors.Is(err, errDesktopTaskContextChanged) {
		t.Fatal("accepted old conflict", err)
	}
	if err := a.SetTaskCommentConflictPaused(path, m.CreatedAt, status, true); err != nil {
		t.Fatal(err)
	}
	if err := a.RetryTaskRequirementCommentSync(path, m.CreatedAt); err == nil {
		t.Fatal("retry bypassed manual pause")
	}
	closeTaskCommentFixture(t, a)
	b := composeApp(a.Paths, a.Manifests)
	b.taskRequirementCommentClient = remote
	t.Cleanup(func() { closeTaskCommentFixture(t, b) })
	remote.mu.Lock()
	remote.account = account
	remote.mu.Unlock()
	b.StartTaskRequirementCommentSync()
	b.enqueueTaskRequirementComment(path, m)
	paused := b.TaskRequirementCommentSyncStatus(path, m.CreatedAt)
	if !paused.Paused || paused.State != "conflict" || paused.Message != status.Message || len(remote.written()) != 0 {
		t.Fatal(paused)
	}
	if err := b.SetTaskCommentConflictPaused(path, m.CreatedAt, paused, false); err != nil {
		t.Fatal(err)
	}
	if got := b.TaskRequirementCommentSyncStatus(path, m.CreatedAt); got != status || len(remote.written()) != 0 {
		t.Fatal("resuming must not send", got)
	}
	if err := b.RetryTaskRequirementCommentSync(path, m.CreatedAt); err != nil {
		t.Fatal(err)
	}
	awaitTaskCommentFixture(t, b, path, m.CreatedAt, "synced")
	if len(remote.written()) != 1 {
		t.Fatal("expected one reviewed write")
	}
}
