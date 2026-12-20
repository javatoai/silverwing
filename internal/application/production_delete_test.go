package application

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/production"
)

func TestProductionDeleteActionOnlyRemovesConfirmedLocalHistory(t *testing.T) {
	for _, scenario := range []string{"unconfirmed", "active", "stale", "missing-token", "delete", "repeat"} {
		t.Run(scenario, func(t *testing.T) {
			a, err := NewTagCLI(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			useVerifiedGenbuFixture(t, a)
			s := production.New(a.Paths, nil, nil, nil)
			b := production.Batch{ID: strings.Repeat("a", 32), Ended: true, Version: "1.0.2", ReleaseBranch: "release/1.0.2", CreatedAt: "created", Phase: "ENDED",
				Target: production.Target{Selection: production.Selection{GroupID: "removed-group", ServiceID: "removed-service"}, CommonDirectory: filepath.Join(a.Paths.Home, "missing-repo", ".git")}}
			if scenario == "active" {
				b.Ended = false
			}
			if err := s.Store.Save(&b); err != nil {
				t.Fatal(err)
			}
			token, err := production.BatchRecordToken(b)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "stale" {
				b.Message = "updated after confirmation"
				if err := s.Store.Save(&b); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "missing-token" {
				token = ""
			}
			// Deletion must not depend on successfully listing unrelated history.
			other := filepath.Join(s.Store.Directory, strings.Repeat("b", 32)+".json")
			if err := os.WriteFile(other, []byte("unrelated malformed record"), 0600); err != nil {
				t.Fatal(err)
			}
			action := Action{Kind: "production.delete", Payload: map[string]any{"batchId": b.ID, "recordToken": token, "confirmed": scenario != "unconfirmed"}}
			raw, err := json.Marshal(action)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &action); err != nil {
				t.Fatal(err)
			}
			result, err := a.Dispatch(context.Background(), action)
			wantSuccess := scenario == "delete" || scenario == "repeat"
			if (err == nil) != wantSuccess {
				t.Fatalf("unexpected deletion result: %+v %v", result, err)
			}
			_, recordErr := os.Stat(filepath.Join(s.Store.Directory, b.ID+".json"))
			if os.IsNotExist(recordErr) != wantSuccess {
				t.Fatal("confirmation/current-record checks did not protect deletion")
			}
			if data, err := os.ReadFile(other); err != nil || string(data) != "unrelated malformed record" {
				t.Fatal("deleting one record touched unrelated history", err)
			}
			if wantSuccess && (result.Data != nil || !strings.Contains(result.Message, "已删除")) {
				t.Fatal("deletion returned an old batch or hid a completed removal")
			}
			if scenario == "repeat" {
				if _, err := a.Dispatch(context.Background(), action); err != nil {
					t.Fatal("retrying a completed local deletion failed", err)
				}
			}
		})
	}
}

func TestProductionClearOldActionBindsConfirmationToHomeAndService(t *testing.T) {
	app, err := NewTagCLI(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	useVerifiedGenbuFixture(t, app)
	service := production.New(app.Paths, nil, nil, nil)
	batch := production.Batch{ID: strings.Repeat("a", 32), Version: "1.0.2", ReleaseBranch: "release/1.0.2", InitialSHA: "ready",
		ReleaseCreatedAt: time.Now().UTC().Add(-13 * time.Hour).Format(time.RFC3339Nano),
		Target:           production.Target{Selection: production.Selection{ServiceID: "service"}}}
	if err := service.Store.Save(&batch); err != nil {
		t.Fatal(err)
	}
	token, err := production.BatchRecordToken(batch)
	if err != nil {
		t.Fatal(err)
	}
	action := Action{Kind: "production.clear-old", ServiceID: "service", Payload: map[string]any{
		"batchId": batch.ID, "recordToken": token, "expectedHome": app.Paths.Home,
	}}
	ctx := context.Background()
	if _, err := app.Dispatch(ctx, action); err == nil {
		t.Fatal("unconfirmed clear succeeded")
	}
	action.Payload["confirmed"], action.Payload["expectedHome"] = true, t.TempDir()
	if _, err := app.Dispatch(ctx, action); err == nil {
		t.Fatal("another data directory authorized a clear")
	}
	action.Payload["expectedHome"] = app.Paths.Home
	action.ServiceID = "other"
	if _, err := app.Dispatch(ctx, action); err == nil {
		t.Fatal("another service authorized a clear")
	}
	action.ServiceID = "service"
	result, err := app.Dispatch(ctx, action)
	report, ok := result.Data.(production.Report)
	if err != nil || !ok || report.ClearedBatchID != batch.ID {
		t.Fatalf("missing confirmed clear result: %+v %v", result, err)
	}
}
