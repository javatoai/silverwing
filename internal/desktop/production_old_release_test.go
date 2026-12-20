package desktop

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
)

func TestProductionOldReleaseCountsOnlyConfirmedCreation(t *testing.T) {
	now := time.Date(2026, time.November, 21, 17, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		createdAt string
		confirmed bool
		ended     bool
		old       bool
	}{
		{name: "exact boundary", createdAt: now.Add(-12 * time.Hour).Format(time.RFC3339Nano), confirmed: true},
		{name: "past boundary", createdAt: now.Add(-12*time.Hour - time.Nanosecond).Format(time.RFC3339Nano), confirmed: true, old: true},
		{name: "preparing", createdAt: now.Add(-13 * time.Hour).Format(time.RFC3339Nano)},
		{name: "missing creation time", confirmed: true},
		{name: "malformed time", createdAt: "invalid", confirmed: true},
		{name: "future time", createdAt: now.Add(time.Hour).Format(time.RFC3339Nano), confirmed: true},
		{name: "ended", createdAt: now.Add(-13 * time.Hour).Format(time.RFC3339Nano), confirmed: true, ended: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := production.Batch{CreatedAt: now.Add(-48 * time.Hour).Format(time.RFC3339Nano), ReleaseCreatedAt: tc.createdAt, Ended: tc.ended, ReleaseBranch: "release/2.3.44"}
			if tc.confirmed {
				b.InitialSHA = "confirmed"
			}
			if got := productionReleaseIsOld(b, now); got != tc.old {
				t.Fatalf("productionReleaseIsOld=%t, want %t", got, tc.old)
			}
		})
	}
}

func oldProductionReleaseFixture(t *testing.T) (*app, *productionView, production.Batch, *productionTestBackend, *refreshTestWindow) {
	t.Helper()
	s, v, b, backend, window := productionRequestFixture(t)
	b.ReleaseCreatedAt = time.Now().UTC().Add(-13 * time.Hour).Format(time.RFC3339Nano)
	s.releaseUnit.state.production.batches[0] = b
	s.win = &mygo.Window{}
	return s, v, b, backend, window
}

func TestProductionOldReleasePromptUsesContinueAsDefault(t *testing.T) {
	for name, key := range map[string]ui.Key{"enter": ui.KeyEnter, "escape": ui.KeyEscape} {
		t.Run(name, func(t *testing.T) {
			s, v, b, backend, _ := oldProductionReleaseFixture(t)
			if !s.maybePromptOldProductionRelease(v, b) {
				t.Fatal("old release did not open a reminder")
			}
			tester := ui.NewTesterWith(func() { s.renderConfirmationDialog(setTheme(false)) }, float32(960), float32(630), ui.TesterOptions{Now: time.Now()})
			if !tester.Focused("继续发布") || !tester.HasText("检测到旧发布，是否清空旧发布并开启新发布？") ||
				!tester.HasText(b.Target.ServiceName) || !tester.HasText(b.ReleaseBranch) || !tester.HasText(productionHistoryCreated(b)) {
				t.Fatalf("reminder missing context or safe focus: %v", tester.Texts())
			}
			tester.Key(0, key)
			if s.confirmationDialog != nil || len(backend.calls) != 0 || v.BatchID != b.ID {
				t.Fatal("continuing changed the active release or sent a request")
			}
			if s.maybePromptOldProductionRelease(v, b) {
				t.Fatal("same release was prompted twice")
			}
			s.snapshot.Home = t.TempDir()
			s.ensureProduction().loadedHome = s.snapshot.Home
			if !s.maybePromptOldProductionRelease(v, b) {
				t.Fatal("a reminder in another data directory was incorrectly suppressed")
			}
			s.cancelConfirmationDialog()
		})
	}
}

func TestProductionOldReleasePromptClearsOnlyConfirmedBatch(t *testing.T) {
	for _, stale := range []bool{false, true} {
		name := "current"
		if stale {
			name = "stale"
		}
		t.Run(name, func(t *testing.T) {
			s, v, b, backend, window := oldProductionReleaseFixture(t)
			if !s.maybePromptOldProductionRelease(v, b) {
				t.Fatal("old release did not open a reminder")
			}
			if stale {
				s.releaseUnit.state.production.batches[0].Message = "构建状态更新"
			}
			s.win = nil
			s.finishConfirmationDialog(s.confirmationDialog, 0)
			if stale {
				if len(backend.calls) != 0 || v.Busy {
					t.Fatal("stale reminder changed the release")
				}
				return
			}
			token, err := production.BatchRecordToken(b)
			if err != nil {
				t.Fatal(err)
			}
			if call := productionTestCall(t, backend); call.Kind != "production.clear-old" || call.ServiceID != b.Target.ServiceID ||
				call.Payload["batchId"] != b.ID || call.Payload["recordToken"] != token || call.Payload["expectedHome"] != s.snapshot.Home ||
				call.Payload["confirmed"] != true {
				t.Fatalf("unexpected clear request: %+v", call)
			}
			backend.replies <- productionTestAnswer{err: errors.New("fixture failed to clear the release")}
			productionTestUpdate(t, window)
			if v.BatchID != b.ID || v.Busy || len(backend.calls) != 0 || v.Error == "" {
				t.Fatalf("failed clear did not retain the batch: %+v", v)
			}
		})
	}
}

func TestProductionOldReleaseClearRemovedService(t *testing.T) {
	s, v, b, backend, window := oldProductionReleaseFixture(t)
	s.ensureProduction().choices[0].Historical = true
	if !s.maybePromptOldProductionRelease(v, b) || s.confirmationDialog.Buttons[0].label != "清空旧发布" {
		t.Fatal("removed service must offer local clear without implying a new release")
	}
	s.win = nil
	s.finishConfirmationDialog(s.confirmationDialog, 0)
	if call := productionTestCall(t, backend); call.Kind != "production.clear-old" {
		t.Fatalf("unexpected clear request: %+v", call)
	}
	backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{ClearedBatchID: b.ID}}}
	productionTestUpdate(t, window)
	if len(s.ensureProduction().batches) != 0 || len(backend.calls) != 0 {
		t.Fatal("removed service was retained or attempted to start another release")
	}
}
