package application

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
	"silverwing-go/internal/storage"
)

func TestProductionDeliveryRetainsPendingBranchesWhenManifestScanIsPartial(t *testing.T) {
	for name, invalid := range map[string][]byte{
		"malformed":   []byte("{"),
		"unsupported": []byte(`{"schemaVersion":"999"}`),
	} {
		t.Run(name, func(t *testing.T) {
			a, m, path := deliveryTask(t)
			ctx := t.Context()
			w := m.Services[0]
			other := m
			other.TaskDirectoryName, other.FolderName, other.FeatureBranch = "second", "Second", "feature/second"
			secondPath := filepath.Join(filepath.Dir(path), other.TaskDirectoryName)
			second := w
			second.Branch, second.WorktreePath = other.FeatureBranch, filepath.Join(secondPath, "api")
			other.Services = []domain.ServiceWorkspace{second}
			if err := a.Manifests.Save(secondPath, other); err != nil {
				t.Fatal(err)
			}
			commit := strings.Repeat("a", 40)
			merges := []production.MergedBranch{
				{Branch: w.Branch, Commit: commit, At: "2026-12-14T12:19:00Z"},
				{Branch: second.Branch, Commit: commit, At: "2026-12-14T12:20:00Z"},
			}
			b := production.Batch{
				ID: strings.Repeat("a", 32),
				Target: production.Target{Selection: production.Selection{ServiceID: w.GroupServiceID}, RepositoryID: w.RepositoryID,
					Repository: w.RepositoryPath, ServiceName: w.ServiceName},
				Branches: merges,
				Tags:     []production.Tag{{Name: "1.2.3", Commit: commit, PushedAt: "2026-12-14T12:30:00Z"}},
			}
			if err := a.captureProductionMergeOwner(ctx, b, merges[0]); err != nil {
				t.Fatal(err)
			}
			badDir := filepath.Join(filepath.Dir(path), "cannot-read")
			if err := os.MkdirAll(badDir, 0o700); err != nil {
				t.Fatal(err)
			}
			manifest := filepath.Join(badDir, storage.TaskManifestFileName)
			if err := os.WriteFile(manifest, invalid, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := a.captureProductionMergeOwner(ctx, b, merges[1]); err != nil {
				t.Fatal(err)
			}

			a.rememberProduction(ctx, b)
			if len(deliveryFacts(t, a, m)) != 1 || len(deliveryFacts(t, a, other)) != 0 {
				t.Fatal("only the previously confirmed owner can receive a fact with an incomplete scan")
			}
			status, err := a.ProductionDeliveryPending(ctx, a.Paths.Home, b.ID)
			if err != nil || !status.Pending || len(status.Tags) != 1 || status.Tags[0].Tag != b.Tags[0].Name ||
				len(status.Tags[0].Paths) != 1 || status.Tags[0].Paths[0] != badDir {
				t.Fatalf("pending status: %+v, %v", status, err)
			}
			aggregate, err := a.ProductionDeliveryPending(ctx, a.Paths.Home, "")
			if err != nil || !aggregate.Pending || len(aggregate.Tags) != 1 || aggregate.Tags[0].BatchID != b.ID {
				t.Fatalf("aggregate pending status: %+v, %v", aggregate, err)
			}
			if _, err := a.ReconcileProductionDelivery(ctx, "different-profile", b.ID); err == nil {
				t.Fatal("reconciled a different profile")
			}
			if got, err := os.ReadFile(manifest); err != nil || !bytes.Equal(got, invalid) {
				t.Fatalf("damaged manifest was changed: %q, %v", got, err)
			}

			repaired := m
			repaired.TaskDirectoryName, repaired.FolderName = filepath.Base(badDir), "Repaired"
			repaired.Services = nil
			if err := a.Manifests.Save(badDir, repaired); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				status, err := a.ReconcileProductionDelivery(ctx, a.Paths.Home, b.ID)
				if err != nil || status.Pending {
					t.Fatalf("local reconciliation: %+v, %v", status, err)
				}
			}
			if len(deliveryFacts(t, a, m)) != 1 || len(deliveryFacts(t, a, other)) != 1 {
				t.Fatal("missing or duplicate delivery after repair")
			}
		})
	}
}

func TestProductionDeliveryDoesNotReassignAnEarlierMerge(t *testing.T) {
	a, m, path := deliveryTask(t)
	ctx := t.Context()
	w := m.Services[0]
	commit := strings.Repeat("c", 40)
	merge := production.MergedBranch{Branch: w.Branch, Commit: commit, At: "2026-12-14T12:19:00Z"}
	b := production.Batch{
		ID: strings.Repeat("b", 32),
		Target: production.Target{Selection: production.Selection{ServiceID: w.GroupServiceID}, RepositoryID: w.RepositoryID,
			Repository: w.RepositoryPath, ServiceName: w.ServiceName},
		Branches: []production.MergedBranch{merge},
		Tags:     []production.Tag{{Name: "1.2.3", Commit: commit, PushedAt: "2026-12-14T12:30:00Z"}},
	}
	if err := a.captureProductionMergeOwner(ctx, b, merge); err != nil {
		t.Fatal(err)
	}
	replacement := m
	replacement.CreatedAt = "2026-12-14T12:22:00Z"
	if err := a.Manifests.Save(path, replacement); err != nil {
		t.Fatal(err)
	}
	a.rememberProduction(ctx, b)
	status, err := a.ProductionDeliveryPending(ctx, a.Paths.Home, b.ID)
	if err != nil || !status.Pending {
		t.Fatalf("replaced owner lost pending receipt: %+v, %v", status, err)
	}
	if got := deliveryFacts(t, a, replacement); len(got) != 0 {
		t.Fatalf("older merge recorded against replacement: %+v", got)
	}
}

func TestProductionDeliveryRecoversSavedPushWithoutAttributingALaterMerge(t *testing.T) {
	a, m, path := deliveryTask(t)
	a.Paths.ProfileID = "fixture"
	root := filepath.Dir(path)
	w := m.Services[0]
	other := m
	other.TaskDirectoryName, other.FolderName, other.FeatureBranch = "later", "Later", "feature/later"
	otherPath := filepath.Join(root, other.TaskDirectoryName)
	later := w
	later.Branch, later.WorktreePath = other.FeatureBranch, filepath.Join(otherPath, "api")
	other.Services = []domain.ServiceWorkspace{later}
	if err := a.Manifests.Save(otherPath, other); err != nil {
		t.Fatal(err)
	}
	commit := strings.Repeat("d", 40)
	b := production.Batch{
		ID: strings.Repeat("c", 32), Version: "1.2.3", ReleaseBranch: "release/1.2.3",
		Target: production.Target{Selection: production.Selection{ServiceID: w.GroupServiceID}, RepositoryID: w.RepositoryID,
			Repository: w.RepositoryPath, ServiceName: w.ServiceName,
			WorktreeRoot: filepath.Join(root, "silverwing-fixture", "production-worktrees")},
		Branches: []production.MergedBranch{
			{Branch: w.Branch, Commit: commit, At: "2026-12-14T12:19:00Z"},
			{Branch: later.Branch, Commit: strings.Repeat("e", 40), At: "2026-12-14T12:31:00Z"},
		},
		Tags: []production.Tag{{Name: "1.2.3", Commit: commit, PushedAt: "2026-12-14T12:30:00Z"}},
	}
	if err := a.captureProductionMergeOwner(t.Context(), b, b.Branches[0]); err != nil {
		t.Fatal(err)
	}
	if err := production.New(a.Paths, nil, nil, nil).Store.Save(&b); err != nil {
		t.Fatal(err)
	}
	status, err := a.ProductionDeliveryPending(t.Context(), a.Paths.Home, b.ID)
	if err != nil || !status.Pending || len(status.Tags) != 1 {
		t.Fatalf("missing saved-push recovery: %+v %v", status, err)
	}
	if got := deliveryFacts(t, a, m); len(got) != 0 {
		t.Fatal("status query changed the task progress")
	}
	status, err = a.ReconcileProductionDelivery(t.Context(), a.Paths.Home, b.ID)
	if err != nil || status.Pending || len(deliveryFacts(t, a, m)) != 1 || len(deliveryFacts(t, a, other)) != 0 {
		t.Fatalf("failed valid recovery or recorded a later merge: %+v %v", status, err)
	}
}

func TestProductionDeliveryPendingNeverFollowsAnOlderTaskOntoTheBranch(t *testing.T) {
	for _, candidateCaptured := range []bool{false, true} {
		name := "legacy"
		if candidateCaptured {
			name = "partial"
		}
		t.Run(name, func(t *testing.T) {
			a, original, path := deliveryTask(t)
			ctx := t.Context()
			root, workspace := filepath.Dir(path), original.Services[0]
			replacement := original
			replacement.TaskDirectoryName, replacement.FolderName = "preexisting", "Preexisting"
			replacement.CreatedAt, replacement.FeatureBranch = "2026-10-18T10:00:00Z", "feature/original-other-work"
			replacement.Services = nil
			replacementPath := filepath.Join(root, replacement.TaskDirectoryName)
			if err := a.Manifests.Save(replacementPath, replacement); err != nil {
				t.Fatal(err)
			}
			bad := filepath.Join(root, "bad")
			if err := os.MkdirAll(bad, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bad, storage.TaskManifestFileName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			commit := strings.Repeat("e", 40)
			b := production.Batch{
				ID: strings.Repeat("e", 32),
				Target: production.Target{Selection: production.Selection{ServiceID: workspace.GroupServiceID}, RepositoryID: workspace.RepositoryID,
					Repository: workspace.RepositoryPath, ServiceName: workspace.ServiceName},
				Branches: []production.MergedBranch{{Branch: workspace.Branch, Commit: commit, At: "2026-12-14T12:20:00Z"}},
				Tags:     []production.Tag{{Name: "1.2.3", Commit: commit, PushedAt: "2026-12-14T12:30:00Z"}},
			}
			if candidateCaptured {
				if err := a.captureProductionMergeOwner(ctx, b, b.Branches[0]); err != nil {
					t.Fatal(err)
				}
			}
			a.rememberProduction(ctx, b)

			original.Services = nil
			if err := a.Manifests.Save(path, original); err != nil {
				t.Fatal(err)
			}
			replacement.FeatureBranch, workspace.WorktreePath = workspace.Branch, filepath.Join(replacementPath, "api")
			replacement.Services = []domain.ServiceWorkspace{workspace}
			if err := a.Manifests.Save(replacementPath, replacement); err != nil {
				t.Fatal(err)
			}
			fixed := original
			fixed.TaskDirectoryName, fixed.FolderName = filepath.Base(bad), "Fixed"
			if err := a.Manifests.Save(bad, fixed); err != nil {
				t.Fatal(err)
			}
			status, err := a.ReconcileProductionDelivery(ctx, a.Paths.Home, b.ID)
			if err != nil || !status.Pending || len(status.Tags) != 1 || status.Tags[0].ManualOnly == candidateCaptured {
				t.Fatalf("reassignment must leave original receipt pending: %+v %v", status, err)
			}
			if len(deliveryFacts(t, a, replacement)) != 0 || len(deliveryFacts(t, a, original)) != 0 {
				t.Fatal("production Tag was associated with the wrong task or written after losing its former owner")
			}
		})
	}
}

type productionHistoryLocalTransport struct{ t *testing.T }

func (transport productionHistoryLocalTransport) RoundTrip(*http.Request) (*http.Response, error) {
	transport.t.Error("clearing production history contacted a platform")
	return nil, context.Canceled
}

func productionDeliveryHistoryFixture(t *testing.T, a *App, task domain.TaskManifest, path, key string, ended bool) (production.Batch, string) {
	t.Helper()
	workspace := task.Services[0]
	commit := strings.Repeat("a", 40)
	b := production.Batch{
		ID: strings.Repeat(key, 32), Ended: ended, Phase: "READY", Version: "1.2.3", ReleaseBranch: "release/1.2.3",
		InitialSHA: commit, ReleaseCreatedAt: time.Now().Add(-13 * time.Hour).Format(time.RFC3339Nano),
		Target: production.Target{Selection: production.Selection{ServiceID: workspace.GroupServiceID}, RepositoryID: workspace.RepositoryID,
			Repository: workspace.RepositoryPath, ServiceName: workspace.ServiceName,
			WorktreeRoot: filepath.Join(filepath.Dir(path), "silverwing-"+a.Paths.ProfileID, "production-worktrees")},
		Tags: []production.Tag{{Name: "1.2.3", Commit: commit, PushedAt: "2026-12-14T12:30:00Z",
			Status: domain.GenbuTagProbeStatus{Build: domain.GenbuSuccess}}},
		Branches: []production.MergedBranch{{Branch: workspace.Branch, Commit: commit, At: "2026-12-14T12:20:00Z"}},
	}
	if ended {
		b.Phase = "ENDED"
	}
	if err := production.New(a.Paths, nil, nil, nil).Store.Save(&b); err != nil {
		t.Fatal(err)
	}
	token, err := production.BatchRecordToken(b)
	if err != nil {
		t.Fatal(err)
	}
	return b, token
}

func TestProductionDeliveryPreservedFromBatchBeforeHistoryClear(t *testing.T) {
	for _, method := range []string{"production.delete", "production.clear-old", "production.clear-history"} {
		t.Run(method, func(t *testing.T) {
			a, m, path := deliveryTask(t)
			a.Paths.ProfileID = "fixture"
			a.optionalCLIRequire = func(context.Context, string) error { return nil }
			a.connections.transport = productionHistoryLocalTransport{t}
			ctx := t.Context()
			b, token := productionDeliveryHistoryFixture(t, a, m, path, "a", method == "production.delete")
			store := production.New(a.Paths, nil, nil, nil).Store
			if _, err := os.Lstat(a.productionDeliveryPath(b.ID)); !os.IsNotExist(err) {
				t.Fatalf("saved-only fixture already had a delivery journal: %v", err)
			}
			action := Action{Kind: method, ServiceID: b.Target.ServiceID, Payload: map[string]any{
				"confirmed": true, "expectedHome": a.Paths.Home, "batchId": b.ID, "recordToken": token,
				"recordTokens": map[string]string{b.ID: token}, "oldReleaseServices": map[string]string{b.ID: b.Target.ServiceID},
			}}
			res, err := a.Dispatch(ctx, action)
			if err != nil {
				t.Fatal(err)
			}
			if method == "production.clear-history" {
				report, ok := res.Data.(ProductionHistoryClearResult)
				if !ok || len(report.Cleared) != 1 || len(report.Failures) != 0 {
					t.Fatalf("clear report: %+v", res.Data)
				}
			}
			if _, err := store.Load(b.ID); !os.IsNotExist(err) {
				t.Fatalf("original batch was not removed: %v", err)
			}
			inbox, err := a.ProductionDeliveryPending(ctx, a.Paths.Home, "")
			if err != nil || len(inbox.Tags) != 1 || inbox.Tags[0].Tag != b.Tags[0].Name || inbox.Tags[0].BatchID != b.ID ||
				!inbox.Tags[0].ManualOnly || !strings.Contains(inbox.Tags[0].Evidence, b.Target.Repository) ||
				!strings.Contains(inbox.Tags[0].Evidence, b.Tags[0].Commit) || !strings.Contains(inbox.Tags[0].Evidence, b.Branches[0].Branch) {
				t.Fatalf("saved push not available in the inbox after deletion: %+v %v", inbox, err)
			}
			j, err := a.loadProductionDelivery(b.ID)
			if err != nil || len(j.Receipts) != 1 || j.Receipts[0].Commit != b.Tags[0].Commit ||
				j.Receipts[0].Merges[0] != b.Branches[0] || len(deliveryFacts(t, a, m)) != 0 {
				t.Fatalf("could not recover saved evidence or clearing wrote task progress: %+v %v", j, err)
			}
			if err := a.preserveProductionReceipts(ctx, b); err != nil {
				t.Fatal(err)
			}
			j, err = a.loadProductionDelivery(b.ID)
			if err != nil || len(j.Receipts) != 1 {
				t.Fatalf("repeat preservation duplicated a receipt: %+v %v", j, err)
			}
		})
	}
}

func TestProductionDeliveryClearRetainsBatchWhenItsJournalCannotBePreserved(t *testing.T) {
	a, m, path := deliveryTask(t)
	a.Paths.ProfileID = "fixture"
	a.optionalCLIRequire = func(context.Context, string) error { return nil }
	a.connections.transport = productionHistoryLocalTransport{t}
	ctx := t.Context()
	good, goodToken := productionDeliveryHistoryFixture(t, a, m, path, "b", true)
	blocked, blockedToken := productionDeliveryHistoryFixture(t, a, m, path, "c", true)
	badPath := a.productionDeliveryPath(blocked.ID)
	if err := os.MkdirAll(filepath.Dir(badPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badPath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := a.Dispatch(ctx, Action{Kind: "production.clear-history", Payload: map[string]any{
		"expectedHome": a.Paths.Home, "confirmed": true, "recordTokens": map[string]string{
			good.ID: goodToken, blocked.ID: blockedToken,
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	report := result.Data.(ProductionHistoryClearResult)
	if len(report.Cleared) != 1 || report.Cleared[0] != good.ID || len(report.Failures) != 1 ||
		report.Failures[0].BatchID != blocked.ID || !strings.Contains(report.Failures[0].Reason, "原批次仍保留") {
		t.Fatalf("one bad journal must only block its own batch: %+v", report)
	}
	current, err := production.New(a.Paths, nil, nil, nil).Store.Load(blocked.ID)
	if err != nil || len(current.Tags) != 1 || current.Tags[0].PushedAt != blocked.Tags[0].PushedAt {
		t.Fatalf("confirmed remote push evidence was discarded: %+v %v", current, err)
	}
	if data, err := os.ReadFile(badPath); err != nil || string(data) != "{" {
		t.Fatalf("damaged journal was overwritten: %q %v", data, err)
	}
	inbox, err := a.ProductionDeliveryPending(ctx, a.Paths.Home, "")
	if err != nil || len(inbox.Tags) != 1 || inbox.Tags[0].BatchID != good.ID {
		t.Fatalf("unrelated receipt was hidden: %+v %v", inbox, err)
	}
}
