package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

func TestTagHistoryPublishesPreflightJournalsOnlyWhenStarted(t *testing.T) {
	ctx, task := context.Background(), t.TempDir()
	s := &Service{paths: storage.NewPaths(t.TempDir())}
	op := normalizeTagOperation(domain.TagOperation{OperationID: newUUID(), PreflightID: newUUID(), State: domain.TagOperationCreated,
		FolderName: "task", ServiceName: "api", RepositoryID: "repo", SourceBranch: "feature/task", Remote: "origin"})
	plan := TagBatchPreflight{ID: op.PreflightID, Ready: true, Items: []TagBatchPreflightItem{
		{OperationID: op.OperationID, Preview: TagPreflight{TagMode: op.TagMode}},
	}}
	if err := s.saveTagPlan(plan); err != nil {
		t.Fatal(err)
	}
	if _, err := s.readTagPlan(plan.ID); err != nil {
		t.Fatalf("invalid test preflight: %v", err)
	}
	if err := s.store.stagePreflight(ctx, task, op); err != nil {
		t.Fatal(err)
	}
	if items, err := s.visibleTagOperations(task); err != nil || len(items) != 0 {
		t.Fatalf("partial batch visible: %+v %v", items, err)
	}
	op.CreatedAt, op.UpdatedAt = "later", "later"
	if err := s.store.stagePreflight(ctx, task, op); err != nil {
		t.Fatalf("cannot recover interrupted registration: %v", err)
	}
	plan.Started = true
	if err := s.saveTagPlan(plan); err != nil {
		t.Fatal(err)
	}
	if items, err := s.visibleTagOperations(task); err != nil || len(items) != 1 || items[0].OperationID != op.OperationID {
		t.Fatalf("registered batch missing: %+v %v", items, err)
	}
	second := op
	second.OperationID = newUUID()
	plan.Items = append(plan.Items, TagBatchPreflightItem{OperationID: second.OperationID, Preview: TagPreflight{TagMode: op.TagMode}})
	if err := s.saveTagPlan(plan); err != nil {
		t.Fatal(err)
	}
	pending := op
	pending.PreflightID, pending.OperationID = newUUID(), newUUID()
	if err := s.saveTagPlan(TagBatchPreflight{ID: pending.PreflightID, Items: []TagBatchPreflightItem{
		{OperationID: pending.OperationID, Preview: TagPreflight{TagMode: pending.TagMode}},
	}}); err != nil {
		t.Fatal(err)
	}
	changed := op
	changed.State = domain.TagOperationSourceBranchPushed
	reads := 0
	items, err := s.readPublishedTagOperations(func() ([]domain.TagOperation, error) {
		reads++
		if reads == 1 {
			return []domain.TagOperation{changed}, nil // listing began before the second journal arrived
		}
		return []domain.TagOperation{changed, second, pending}, nil
	})
	if err != nil || len(items) != 2 || reads != 2 || items[1].OperationID != second.OperationID {
		t.Fatalf("observed part of a committed batch: %+v %v", items, err)
	}
	if err := s.store.save(ctx, task, changed); err != nil {
		t.Fatal(err)
	}
	if s.store.discardUnstarted(ctx, task, op) == nil || s.store.stagePreflight(ctx, task, op) == nil {
		t.Fatal("replaced a changed journal")
	}
	if saved, err := s.store.load(task, op.OperationID); err != nil || saved.State != changed.State {
		t.Fatalf("lost an in-progress operation: %+v %v", saved, err)
	}
}

func TestTagHistoryRetentionPreservesIncompletePreflightBatch(t *testing.T) {
	groups := []domain.TagHistoryItem{
		{GroupID: "newer", Operations: []domain.TagOperation{{OperationID: "new", State: domain.TagOperationSuccess}}},
		{GroupID: "unfinished", Operations: []domain.TagOperation{
			{OperationID: "pushed", PreflightID: "unfinished", State: domain.TagOperationSuccess},
			{OperationID: "interrupted", PreflightID: "unfinished", State: domain.TagOperationSourceBranchPushed},
		}},
		{GroupID: "finished", Operations: []domain.TagOperation{{OperationID: "old", PreflightID: "finished", State: domain.TagOperationSuccess}}},
	}
	deleted, err := HistoryRetentionOperationIDs(groups, 1)
	if err != nil || len(deleted) != 1 || deleted[0] != "old" {
		t.Fatalf("expected only the finished old batch to be pruned: %v, %v", deleted, err)
	}
}

func TestTagHistoryRetentionLimitIsPerTask(t *testing.T) {
	root := t.TempDir()
	config := domain.DefaultAppConfig()
	config.TaskRoot, config.TagHistoryMaxGroups = &root, 2
	s := &Service{locks: workspace.NewOperationLocks(filepath.Join(t.TempDir(), "locks"))}
	tasks := []domain.TaskManifest{{TaskDirectoryName: "a"}, {TaskDirectoryName: "b"}}
	for _, task := range tasks {
		directory := filepath.Join(root, task.TaskDirectoryName)
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			operation := domain.TagOperation{OperationID: NewTagJobID(), FolderName: task.TaskDirectoryName,
				ServiceName: "fixture", RepositoryID: "repository", SourceBranch: "feature/fixture", Remote: "origin",
				TagMode: domain.TagBuildCurrentBranch, State: domain.TagOperationFailed,
				CreatedAt: fmt.Sprintf("2026-10-20 12:0%d:00", i), UpdatedAt: fmt.Sprintf("2026-10-20 12:0%d:00", i), ConflictFiles: []string{},
				GenbuStatus: domain.GenbuTagProbeStatus{Build: domain.GenbuUnknown, UAT: domain.GenbuUnknown, Production: domain.GenbuUnknown}}
			if err := s.store.save(context.Background(), directory, operation); err != nil {
				t.Fatal(err)
			}
		}
	}
	deleted, err := s.EnforceHistoryRetention(context.Background(), config, tasks)
	if err != nil || deleted != 2 {
		t.Fatalf("want one deletion per task, got %d: %v", deleted, err)
	}
	for _, task := range tasks {
		records, err := s.store.list(filepath.Join(root, task.TaskDirectoryName))
		if err != nil || len(records) != 2 {
			t.Fatalf("task %s lost its own retention allowance: %d, %v", task.TaskDirectoryName, len(records), err)
		}
	}
}

func TestTagHistoryRetentionRemovesWholeOldBatchAndSummary(t *testing.T) {
	for _, change := range []string{"none", "recreated", "corrupt"} {
		t.Run(change, func(t *testing.T) {
			paths := storage.NewPaths(t.TempDir())
			s := NewService(paths, nil, nil, nil, nil)
			config := domain.DefaultAppConfig()
			config.TaskRoot, config.TagHistoryMaxGroups = &paths.Tasks, 2
			task := domain.DefaultTaskManifest()
			task.FolderName, task.TaskDirectoryName, task.FeatureBranch = "fixture", "fixture", "feature/fixture"
			task.CreatedAt, task.UpdatedAt = "2026-10-19 12:00:00", "2026-10-19 12:00:00"
			directory := filepath.Join(paths.Tasks, task.TaskDirectoryName)
			if err := s.manifests.Save(directory, task); err != nil {
				t.Fatal(err)
			}
			batch := "old-batch"
			kept := map[string]bool{}
			for i := 0; i < 4; i++ {
				operation := domain.TagOperation{OperationID: NewTagJobID(), FolderName: task.TaskDirectoryName,
					ServiceName: "fixture", RepositoryID: "repository", SourceBranch: task.FeatureBranch, Remote: "origin",
					TagMode: domain.TagBuildCurrentBranch, State: domain.TagOperationFailed,
					CreatedAt: task.CreatedAt, UpdatedAt: fmt.Sprintf("2026-10-20 12:0%d:00", i), ConflictFiles: []string{},
					GenbuStatus: domain.GenbuTagProbeStatus{Build: domain.GenbuUnknown, UAT: domain.GenbuUnknown, Production: domain.GenbuUnknown}}
				if i < 2 {
					operation.BatchID = &batch
				} else {
					kept[operation.OperationID] = true
				}
				if err := s.store.save(context.Background(), directory, operation); err != nil {
					t.Fatal(err)
				}
				if err := s.store.appendHistory(context.Background(), directory, operation); err != nil {
					t.Fatal(err)
				}
			}
			if change == "recreated" {
				replacement := task
				replacement.CreatedAt = "2026-10-20 13:00:00"
				if err := s.manifests.Save(directory, replacement); err != nil {
					t.Fatal(err)
				}
			} else if change == "corrupt" {
				if err := os.WriteFile(filepath.Join(directory, tagOperationDirectory, NewTagJobID()+".json"), []byte("not json"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			deleted, err := s.EnforceHistoryRetention(context.Background(), config, []domain.TaskManifest{task})
			if change == "none" && (err != nil || deleted != 2) {
				t.Fatalf("whole oldest batch was not removed: %d, %v", deleted, err)
			}
			if change != "none" && (err == nil || deleted != 0) {
				t.Fatalf("unsafe retention was accepted: %d, %v", deleted, err)
			}
			history, readErr := os.ReadFile(filepath.Join(directory, "tag-build-history.jsonl"))
			if readErr != nil {
				t.Fatal(readErr)
			}
			lines := strings.Split(strings.TrimSpace(string(history)), "\n")
			want := 2
			if change != "none" {
				want = 4
			}
			if len(lines) != want {
				t.Fatalf("summary has %d entries, want %d", len(lines), want)
			}
			for _, line := range lines {
				var entry domain.TagBuildHistoryEntry
				if err := json.Unmarshal([]byte(line), &entry); err != nil {
					t.Fatal(err)
				}
				if change == "none" && !kept[entry.OperationID] {
					t.Fatal("deleted batch remained in the persisted summary")
				}
			}
		})
	}
}
