package desktop

import (
	"slices"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
)

func TestProductionActiveServicesEligibility(t *testing.T) {
	now := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		age       time.Duration
		change    func(*production.Batch)
		wantPhase string
		wantOld   bool
	}{
		{name: "created release", age: time.Hour, wantPhase: "进行中"},
		{name: "reused release", age: time.Hour, wantPhase: "进行中", change: func(b *production.Batch) {
			b.ReleaseReused = true
		}},
		{name: "preparing", age: time.Hour, change: func(b *production.Batch) {
			b.Phase, b.InitialSHA = "MAIN_READY", ""
		}},
		{name: "release branch missing", age: time.Hour, change: func(b *production.Batch) {
			b.ReleaseBranch = ""
		}},
		{name: "merge conflict", age: time.Hour, wantPhase: "等待解决冲突", change: func(b *production.Batch) {
			b.Phase = "CONFLICT"
		}},
		{name: "paused", age: time.Hour, wantPhase: "已暂停", change: func(b *production.Batch) {
			b.Phase = "PAUSED"
		}},
		{name: "successful build", age: time.Hour, wantPhase: "进行中", change: func(b *production.Batch) {
			b.Tags = []production.Tag{{Status: domain.GenbuTagProbeStatus{Build: domain.GenbuSuccess}}}
		}},
		{name: "ended old batch", age: 24 * time.Hour, change: func(b *production.Batch) {
			b.Ended, b.Phase = true, "ENDED"
		}},
		{name: "exact boundary", age: 12 * time.Hour, wantPhase: "进行中"},
		{name: "recently refreshed old batch", age: 12*time.Hour + time.Nanosecond, wantPhase: "进行中", wantOld: true},
		{name: "future time", age: -time.Hour},
		{name: "missing confirmation time", age: time.Hour, change: func(b *production.Batch) {
			b.ReleaseCreatedAt = ""
		}},
		{name: "invalid confirmation time", age: time.Hour, change: func(b *production.Batch) {
			b.ReleaseCreatedAt = "invalid"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readyAt := now.Add(-tc.age)
			batch := activeServiceTestBatch("batch", "job-manager", readyAt)
			batch.CreatedAt = now.Add(-24 * time.Hour).Format(time.RFC3339Nano)
			batch.UpdatedAt = now.Format(time.RFC3339Nano)
			if tc.change != nil {
				tc.change(&batch)
			}
			state := productionUIState{
				choices: []productionServiceChoice{activeServiceTestChoice("job-manager")},
				batches: []production.Batch{batch},
			}
			entries, nextChange := state.activeProductionServices(now)
			if tc.wantPhase == "" {
				if len(entries) != 0 || !nextChange.IsZero() {
					t.Fatalf("entries = %+v, age change = %v, want an empty list and no timer", entries, nextChange)
				}
				return
			}
			if len(entries) != 1 || entries[0].Choice.ID != "job-manager" || entries[0].Phase != tc.wantPhase || entries[0].Old != tc.wantOld {
				t.Fatalf("entries = %+v, want one job-manager in phase %q, old=%v", entries, tc.wantPhase, tc.wantOld)
			}
			var wantChange time.Time
			if !tc.wantOld {
				wantChange = readyAt.Add(12*time.Hour + time.Nanosecond)
			}
			if !nextChange.Equal(wantChange) {
				t.Fatalf("age change = %v, want %v", nextChange, wantChange)
			}
		})
	}
}

func TestProductionActiveServicesOrderAndAgeChange(t *testing.T) {
	now := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
	oldest := activeServiceTestBatch("oldest", "data-center", now.Add(-11*time.Hour))
	latest := activeServiceTestBatch("latest", "job-manager", now.Add(-time.Hour))
	duplicate := activeServiceTestBatch("duplicate", "job-manager", now.Add(-4*time.Hour))
	duplicate.Phase = "PAUSED"
	ended := activeServiceTestBatch("ended", "job-manager", now)
	ended.Ended = true
	state := productionUIState{
		selected: productionKey(oldest.Target.Selection),
		choices: []productionServiceChoice{
			activeServiceTestChoice("operation-center"),
			activeServiceTestChoice("data-center"),
			activeServiceTestChoice("api-service"),
			activeServiceTestChoice("job-manager"),
			activeServiceTestChoice("no-batch"),
		},
		batches: []production.Batch{
			oldest, duplicate, ended,
			activeServiceTestBatch("api", "api-service", now.Add(-2*time.Hour)),
			activeServiceTestBatch("operation", "operation-center", now.Add(-2*time.Hour)),
			latest,
		},
	}
	entries, nextChange := state.activeProductionServices(now)
	assertActiveProductionServiceIDs(t, entries, "job-manager", "operation-center", "api-service", "data-center")
	if entries[0].Phase != "进行中" {
		t.Fatalf("phase = %q, want phase from newest unfinished batch", entries[0].Phase)
	}
	if want := now.Add(time.Hour + time.Nanosecond); !nextChange.Equal(want) {
		t.Fatalf("age change = %v, want earliest marker transition %v", nextChange, want)
	}
	entries, followingChange := state.activeProductionServices(nextChange)
	assertActiveProductionServiceIDs(t, entries, "job-manager", "operation-center", "api-service", "data-center")
	if !entries[3].Old || entries[0].Old || entries[1].Old || entries[2].Old {
		t.Fatalf("only the oldest row should be marked old: %+v", entries)
	}
	if !followingChange.Equal(now.Add(10*time.Hour + time.Nanosecond)) {
		t.Fatalf("following age change = %v, want next marker transition", followingChange)
	}
	if state.selected != productionKey(oldest.Target.Selection) || state.batches[0].Ended {
		t.Fatal("changing the age marker changed the selected service or ended its batch")
	}
}

func TestProductionActiveServicesMatchLegacyViewSelection(t *testing.T) {
	now := time.Date(2026, time.December, 1, 10, 0, 0, 0, time.UTC)
	batch := activeServiceTestBatch("current", "job-manager", now.Add(-2*time.Hour))
	batch.Target.GroupID, batch.Phase = "legacy-group", "CONFLICT"
	differentSelection := activeServiceTestBatch("other", "job-manager", now.Add(-time.Hour))
	state := productionUIState{
		choices: []productionServiceChoice{activeServiceTestChoice("job-manager"), activeServiceTestChoice("job-manager")},
		views:   map[string]*productionView{productionKey(batch.Target.Selection): {Selection: batch.Target.Selection}},
		batches: []production.Batch{batch, differentSelection},
	}
	entries, _ := state.activeProductionServices(now)
	assertActiveProductionServiceIDs(t, entries, "job-manager")
	if entries[0].Phase != "等待解决冲突" {
		t.Fatalf("phase = %q, want the phase of the batch accessible from the service view", entries[0].Phase)
	}
}

func activeServiceTestChoice(serviceID string) productionServiceChoice {
	return productionServiceChoice{Service: application.Service{ID: serviceID, Name: serviceID}}
}

func activeServiceTestBatch(id, serviceID string, readyAt time.Time) production.Batch {
	return production.Batch{
		ID:               id,
		Target:           production.Target{Selection: production.Selection{ServiceID: serviceID}, ServiceName: serviceID},
		Phase:            "READY",
		InitialSHA:       "confirmed",
		ReleaseBranch:    "release/1.0.0",
		ReleaseCreatedAt: readyAt.Format(time.RFC3339Nano),
	}
}

func assertActiveProductionServiceIDs(t *testing.T, entries []productionActiveService, want ...string) {
	t.Helper()
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Choice.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("active services = %v, want %v", got, want)
	}
}
