package editor

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAutosavePublishesBackgroundErrorsAfterRecordingStatus(t *testing.T) {
	const path = "document.md"
	for _, test := range []struct {
		label    string
		failure  error
		conflict bool
	}{
		{label: "disk write failure", failure: errors.New("disk write failed")},
		{label: "external conflict", failure: ConflictSaveError{Err: errors.New("external edit")}, conflict: true},
	} {
		t.Run(test.label, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			autosave := NewAutosave(func(context.Context, string, SaveSnapshot) error { return test.failure }, nil)
			defer autosave.Close(ctx)
			statuses := make(chan SaveState, 2)
			autosave.SetOnBackgroundStatusChange(func() { statuses <- autosave.Status(path) })
			autosave.Seed(path, "disk")
			autosave.Edit(path, "draft")
			if failures := autosave.Flush(ctx); len(failures) != 1 {
				t.Fatalf("expected one save failure, got %v", failures)
			}
			select {
			case status := <-statuses:
				if status.Saving || !status.Dirty || status.Error != test.failure.Error() || status.Conflict != test.conflict {
					t.Fatalf("reported status does not match save failure: %+v", status)
				}
			case <-ctx.Done():
				t.Fatal("save status change was not delivered")
			}
		})
	}
	t.Run("draft cache failure and recovery", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		autosave := NewAutosave(func(context.Context, string, SaveSnapshot) error { return nil }, nil)
		defer autosave.Close(ctx)
		autosave.SetDebounce(time.Hour)
		statuses := make(chan SaveState, 2)
		autosave.SetOnBackgroundStatusChange(func() { statuses <- autosave.Status(path) })
		cacheError := errors.New("draft cache failed")
		autosave.SetDraftWriter(func(context.Context, string, string) error { return cacheError }, nil)
		autosave.Seed(path, "disk")
		autosave.Edit(path, "draft")
		if err := autosave.FlushDrafts(ctx); err == nil || err.Error() != cacheError.Error() {
			t.Fatalf("expected cache failure, got %v", err)
		}
		select {
		case status := <-statuses:
			if status.CacheError != cacheError.Error() {
				t.Fatalf("reported status does not match cache failure: %+v", status)
			}
		case <-ctx.Done():
			t.Fatal("cache failure was not delivered")
		}
		autosave.SetDraftWriter(func(context.Context, string, string) error { return nil }, nil)
		if err := autosave.FlushDrafts(ctx); err != nil {
			t.Fatal(err)
		}
		select {
		case status := <-statuses:
			if status.CacheError != "" || status.DraftSavedRevision != status.Revision {
				t.Fatalf("reported status does not match cache recovery: %+v", status)
			}
		case <-ctx.Done():
			t.Fatal("cache recovery was not delivered")
		}
	})
}
