package application

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"silverwing-go/internal/production"
)

func TestProductionClearHistoryUsesConfirmedLocalRecords(t *testing.T) {
	app, err := NewTagCLI(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	useVerifiedGenbuFixture(t, app)
	service := production.New(app.Paths, nil, nil, nil)
	worktree := t.TempDir()
	marker := filepath.Join(worktree, "unfinished.go")
	if err := os.WriteFile(marker, []byte("retained change"), 0o600); err != nil {
		t.Fatal(err)
	}
	save := func(key, serviceID string, ended bool) production.Batch {
		t.Helper()
		batch := production.Batch{ID: strings.Repeat(key, 32), Ended: ended, Version: "1.0.2", ReleaseBranch: "release/1.0.2",
			Target: production.Target{Selection: production.Selection{ServiceID: serviceID}, WorktreeRoot: worktree}}
		if err := service.Store.Save(&batch); err != nil {
			t.Fatal(err)
		}
		return batch
	}
	first := save("a", "first", true)
	changed := save("b", "first", true)
	removedService := save("c", "removed", true)
	active := save("d", "first", false)
	tokens := make(map[string]string)
	for _, batch := range []production.Batch{first, changed, removedService, active} {
		token, err := production.BatchRecordToken(batch)
		if err != nil {
			t.Fatal(err)
		}
		tokens[batch.ID] = token
	}
	changed.Message = "批次在确认时发生变化"
	if err := service.Store.Save(&changed); err != nil {
		t.Fatal(err)
	}
	newHistory := save("e", "removed", true)

	action := Action{Kind: "production.clear-history", Payload: map[string]any{"expectedHome": app.Paths.Home, "recordTokens": tokens}}
	if _, err := app.Dispatch(context.Background(), action); err == nil {
		t.Fatal("unconfirmed history clear succeeded")
	}
	action.Payload["confirmed"], action.Payload["expectedHome"] = true, t.TempDir()
	if _, err := app.Dispatch(context.Background(), action); err == nil {
		t.Fatal("history clear ran for a different data directory")
	}
	action.Payload["expectedHome"] = app.Paths.Home
	result, err := app.Dispatch(context.Background(), action)
	if err != nil {
		t.Fatal(err)
	}
	report, ok := result.Data.(ProductionHistoryClearResult)
	if !ok || !slices.Equal(report.Cleared, []string{first.ID, removedService.ID}) || len(report.Failures) != 2 {
		t.Fatalf("unexpected history clear result: %+v", result.Data)
	}
	if failure := report.Failures[0]; failure.BatchID != changed.ID || !strings.Contains(failure.Reason, "已变化") || failure.Current == nil || failure.Current.Message != changed.Message {
		t.Fatalf("changed record missing from report: %+v", failure)
	}
	if failure := report.Failures[1]; failure.BatchID != active.ID || !strings.Contains(failure.Reason, "只能删除已结束") {
		t.Fatalf("active record missing from report: %+v", failure)
	}
	remaining, err := service.Store.List()
	if err != nil || len(remaining) != 3 {
		t.Fatalf("unexpected remaining records: %+v %v", remaining, err)
	}
	for _, id := range []string{changed.ID, active.ID, newHistory.ID} {
		if !slices.ContainsFunc(remaining, func(batch production.Batch) bool { return batch.ID == id }) {
			t.Errorf("history clear removed unconfirmed record %s", id)
		}
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "retained change" {
		t.Fatal("history clear changed the worktree", err)
	}
}
