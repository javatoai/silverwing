package production

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"silverwing-go/internal/domain"
)

func TestProductionOldBatchProtectsLastBuildAfterProbeFailure(t *testing.T) {
	for _, build := range []domain.GenbuStageStatus{domain.GenbuSuccess, domain.GenbuFailed} {
		t.Run(string(build), func(t *testing.T) {
			s, b, _ := oldReleaseDeleteFixture(t)
			b.Intent, b.Phase = nil, "READY"
			reason := "读取失败"
			b.Tags = []Tag{{Name: "1.0.2", PushedAt: timestamp(),
				Status: domain.GenbuTagProbeStatus{Build: build, FailureReason: &reason}}}
			if err := s.Store.Save(&b); err != nil {
				t.Fatal(err)
			}
			token, err := BatchRecordToken(b)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.ClearOldHistoryRecord(t.Context(), b.ID, b.Target.ServiceID, token); err == nil {
				t.Fatal("cleared a batch after a failed probe")
			}
			results, err := s.EndSelected(t.Context(), []BatchEndSelection{
				{BatchID: b.ID, ServiceID: b.Target.ServiceID, RecordToken: token},
			})
			if err != nil || len(results) != 1 || results[0].Error == "" {
				t.Fatalf("end after failed probe: %+v %v", results, err)
			}
			kept, err := s.Store.Load(b.ID)
			if err != nil || kept.Ended || kept.Tags[0].Status.Build != build {
				t.Fatalf("protected batch changed: %+v %v", kept, err)
			}
			kept.Tags[0].Status.FailureReason = nil
			kept.Tags[0].Status.NotFound = true
			if BatchEndBlocker(kept) == "" {
				t.Fatal("accepted a missing Tag")
			}
			kept.Tags[0].observeBuild(domain.GenbuTagProbeStatus{Build: build})
			if reason := BatchEndBlocker(kept); reason != "" {
				t.Fatalf("blocked after verified terminal result: %s", reason)
			}
		})
	}
}

func TestProductionEndSelectedPreservesHistoryAndReportsConflicts(t *testing.T) {
	s, ready, _ := localDeleteFixture(t)
	ready.Ended, ready.Phase, ready.InitialSHA = false, "READY", "created"
	ready.Tags = []Tag{{Name: "1.0.2", Commit: "saved", PushedAt: timestamp(),
		Status: domain.GenbuTagProbeStatus{Build: domain.GenbuSuccess}}}
	ready.RetainedWorktrees = []string{t.TempDir()}
	retained := filepath.Join(ready.RetainedWorktrees[0], "retain.txt")
	if err := os.WriteFile(retained, []byte("user draft"), 0o600); err != nil {
		t.Fatal(err)
	}
	conflict, stale, busy := ready, ready, ready
	conflict.ID, conflict.Target.ServiceID, conflict.Phase = newID(), "conflict", "CONFLICT"
	conflict.Intent = &Intent{Kind: "feature", Step: "merge"}
	stale.ID, stale.Target.ServiceID = newID(), "stale"
	busy.ID, busy.Target.ServiceID = newID(), "building"
	busy.Tags = []Tag{{Name: "1.0.2", Commit: "saved", PushedAt: timestamp(),
		Status: domain.GenbuTagProbeStatus{Build: domain.GenbuBuilding}}}
	var selected []BatchEndSelection
	for _, b := range []Batch{conflict, stale, ready, busy} {
		if err := s.Store.Save(&b); err != nil {
			t.Fatal(err)
		}
		token, err := BatchRecordToken(b)
		if err != nil {
			t.Fatal(err)
		}
		selected = append(selected, BatchEndSelection{BatchID: b.ID, ServiceID: b.Target.ServiceID, RecordToken: token})
	}
	stale.Message = "release 已变化"
	if err := s.Store.Save(&stale); err != nil {
		t.Fatal(err)
	}
	rows, err := s.EndSelected(context.Background(), selected)
	if err != nil || len(rows) != 4 || rows[0].Error == "" || rows[1].Error == "" || rows[3].Error == "" ||
		rows[2].Batch == nil || rows[2].Error != "" || !rows[2].Batch.Ended {
		t.Fatalf("unexpected partial receipts: %+v, %v", rows, err)
	}
	record, err := s.Store.Load(ready.ID)
	if err != nil || !record.Ended || len(record.Tags) != 1 || record.Tags[0].Name != ready.Tags[0].Name ||
		record.ReleaseBranch != ready.ReleaseBranch || len(record.RetainedWorktrees) != 1 {
		t.Fatalf("ending removed history: %+v %v", record, err)
	}
	if data, err := os.ReadFile(retained); err != nil || string(data) != "user draft" {
		t.Fatalf("ending modified retained workspace: %q %v", data, err)
	}
	for _, before := range []Batch{conflict, stale, busy} {
		if after, err := s.Store.Load(before.ID); err != nil || after.Ended || after.Message != before.Message {
			t.Fatalf("rejected batch changed: %+v %v", after, err)
		}
	}
}
