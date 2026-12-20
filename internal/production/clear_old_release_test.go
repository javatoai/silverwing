package production

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"silverwing-go/internal/storage"
)

func oldReleaseDeleteFixture(t *testing.T) (*Service, Batch, string) {
	t.Helper()
	service, batch, _ := localDeleteFixture(t)
	batch.Ended, batch.Phase, batch.InitialSHA = false, "CONFLICT", "ready"
	batch.ReleaseCreatedAt = time.Now().UTC().Add(-ReleaseAgeLimit - time.Hour).Format(time.RFC3339Nano)
	worktree := t.TempDir()
	batch.Intent = &Intent{Kind: "feature", Merge: &Merge{Worktree: worktree, Conflicts: []string{"unsaved.go"}}}
	if err := os.WriteFile(filepath.Join(worktree, "unsaved.go"), []byte("retained conflict resolution"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := service.Store.Save(&batch); err != nil {
		t.Fatal(err)
	}
	token, err := BatchRecordToken(batch)
	if err != nil {
		t.Fatal(err)
	}
	return service, batch, token
}

func TestProductionClearOldReleaseOnlyRemovesItsConfirmedRecord(t *testing.T) {
	service, batch, token := oldReleaseDeleteFixture(t)
	ctx := context.Background()
	other := batch
	other.ID, other.Ended = newID(), true
	if err := service.Store.Save(&other); err != nil {
		t.Fatal(err)
	}
	clear := func() error { return service.ClearOldRelease(ctx, batch.ID, batch.Target.ServiceID, token) }
	if err := service.withBatchRecordLock(batch.ID, func() error {
		if err := clear(); !errors.Is(err, storage.ErrLockBusy) {
			t.Fatalf("clear bypassed the record lock: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	service.Store.removeFile = func(string) error { return os.ErrPermission }
	if err := clear(); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("unexpected removal failure: %v", err)
	}
	failed, err := service.Store.Load(batch.ID)
	if err != nil || failed.Ended || failed.Phase != batch.Phase || failed.Intent == nil {
		t.Fatalf("failed clear altered the active release: %+v %v", failed, err)
	}
	service.Store.removeFile = nil
	if err := clear(); err != nil {
		t.Fatal(err)
	}
	if err := clear(); err == nil {
		t.Fatal("repeating a successful clear authorized another new release")
	}
	if _, err := service.Store.Load(batch.ID); !os.IsNotExist(err) {
		t.Fatalf("confirmed old release record remains: %v", err)
	}
	if _, err := service.Store.Load(other.ID); err != nil {
		t.Fatalf("other batch did not survive: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(batch.Intent.Merge.Worktree, "unsaved.go"))
	if err != nil || string(data) != "retained conflict resolution" {
		t.Fatalf("conflict worktree changed: %q %v", data, err)
	}
}

func TestProductionClearOldReleaseRejectsChangedOrIneligibleRecords(t *testing.T) {
	for _, scenario := range []string{"stale", "young", "ended", "wrong-service"} {
		t.Run(scenario, func(t *testing.T) {
			service, batch, token := oldReleaseDeleteFixture(t)
			serviceID := batch.Target.ServiceID
			switch scenario {
			case "stale":
				batch.Message = "another process updated the record"
			case "young":
				batch.ReleaseCreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			case "ended":
				batch.Ended = true
			case "wrong-service":
				serviceID = "another-service"
			}
			if err := service.Store.Save(&batch); err != nil {
				t.Fatal(err)
			}
			currentToken, err := BatchRecordToken(batch)
			if err != nil {
				t.Fatal(err)
			}
			if scenario != "stale" {
				token = currentToken
			}
			if err := service.ClearOldRelease(context.Background(), batch.ID, serviceID, token); err == nil {
				t.Fatal("unsafe clear succeeded")
			}
			current, err := service.Store.Load(batch.ID)
			if err != nil {
				t.Fatal(err)
			}
			if actual, err := BatchRecordToken(current); err != nil || actual != currentToken {
				t.Fatal("rejected clear altered the record", err)
			}
		})
	}
}
