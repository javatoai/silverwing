package application

import (
	"encoding/json"

	"os"
	"path/filepath"

	"testing"

	"silverwing-go/internal/delivery"
	"silverwing-go/internal/domain"
)

func tagJobProbeFixture(t *testing.T) (*App, TagJobScope, map[string]domain.TagOperation) {
	t.Helper()
	a, scopes, tasks := tagJobManagerFixture(t, "synthetic")
	scope := scopes["synthetic"]
	manifest := tasks[scope.TaskID].manifest
	operations := map[string]domain.TagOperation{}
	for _, key := range []string{"fast", "slow"} {
		origin := "https://example.invalid/" + key + ".git"
		manifest.Services = append(manifest.Services, domain.ServiceWorkspace{RepositoryID: key, ServiceName: key, RepositoryPath: filepath.Join(scope.TaskPath, key), WorktreePath: filepath.Join(scope.TaskPath, key), Branch: "feature/synthetic", DevelopmentTool: domain.DevelopmentToolIntelliJIdea, Health: domain.WorkspaceReady, Strategy: domain.WorkspaceStandardWorktree, ModuleSource: domain.TaskModuleConfigured, Warnings: []string{}, GroupServiceID: key, ModuleID: "module", OriginURL: &origin, TagMode: domain.TagBuildCurrentBranch, PushRemote: "origin", TagEnabled: true})
		tag := "1.0.1"
		operations[key] = domain.TagOperation{OperationID: delivery.NewTagJobID(), FolderName: scope.TaskID, ServiceName: key, RepositoryID: key, SourceBranch: "feature/synthetic", Remote: "origin", TagMode: domain.TagBuildCurrentBranch, State: domain.TagOperationSuccess, CreatedAt: "2026-10-15 18:00:00", UpdatedAt: "2026-10-15 18:00:00", Tag: &tag, BuildStatus: domain.BuildStatus{Build: domain.StageUnknown, Production: domain.StageUnknown}, GroupServiceID: key, ModuleID: "module", ConflictFiles: []string{}}
	}
	if err := a.Manifests.Save(scope.TaskPath, manifest); err != nil {
		t.Fatal(err)
	}
	for _, operation := range operations {
		saveTagProbeFixture(t, scope.TaskPath, operation)
	}
	return a, scope, operations
}

func saveTagProbeFixture(t *testing.T, directory string, operation domain.TagOperation) {
	t.Helper()
	directory = filepath.Join(directory, "tag-operations")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(operation)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, operation.OperationID+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func tagProbeFixtureAction(scope TagJobScope, kind, id string) Action {
	return Action{Kind: kind, TaskID: scope.TaskID, Payload: map[string]any{"operationId": id, "force": false, "tagHistoryHome": scope.Home, "tagHistoryTaskRoot": scope.TaskRoot, "tagHistoryTaskPath": scope.TaskPath, "tagHistoryTaskCreatedAt": scope.TaskCreatedAt, "tagJobAccountIdentity": scope.AccountIdentity}}
}
