package application

import (
	"context"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

func TestRepositoryChoicesUseIndependentCloneRemote(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("Git unavailable: %v", err)
	}
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "no-global-git-config"))
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	remote, parent := filepath.Join(root, "remote.git"), filepath.Join(root, "parent")
	annualLocalGit(t, root, "init", "--bare", "--initial-branch=main", remote)
	annualLocalGit(t, root, "init", "--initial-branch=main", parent)
	annualLocalGit(t, parent, "commit", "--allow-empty", "-m", "initial")
	annualLocalGit(t, parent, "branch", "release/test")
	annualLocalGit(t, parent, "remote", "add", "mirror", remote)
	annualLocalGit(t, parent, "push", "mirror", "main", "release/test")

	paths := storage.NewPaths(filepath.Join(root, "profile"))
	app := &App{Paths: paths, Config: storage.NewConfigStore(paths), Manifests: storage.NewManifestStore()}
	config := domain.DefaultAppConfig()
	config.TaskRoot = &paths.Tasks
	config.Repositories = []domain.RepositoryConfig{{ID: "repo", Name: "Parent", RootPath: parent, GitCommonDirectory: filepath.Join(parent, ".git")}}
	config.Groups[0].Services = []domain.GroupServiceConfig{{
		ID: "service", RepositoryID: "repo", DisplayName: "Service", Enabled: true,
		MasterBranch: "mirror/main", TestTagBaselineRef: "mirror/release/test", DevelopmentTool: domain.DevelopmentToolIntelliJIdea,
		Modules: []domain.ServiceModuleConfig{{ID: "module", Name: "Module", Strategy: domain.WorkspaceIndependentClone, TagMode: domain.TagBuildCurrentBranch}},
	}}
	if err := app.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	service := workspace.NewTaskApplicationService(app.Manifests, app.git(config), paths)
	manifest, err := service.CreateTask(ctx, config, workspace.CreateTaskRequest{
		FolderName: "clone-task", GroupID: config.Groups[0].ID,
		ServiceSelections: []workspace.TaskServiceSelection{{ServiceID: "service", Modules: []workspace.TaskModuleSelection{{
			ID: "module", Name: "Module", Strategy: domain.WorkspaceIndependentClone,
			BaseRef: "mirror/main", BaseRemote: "mirror", TagMode: domain.TagBuildCurrentBranch,
		}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	clone := manifest.Services[0].WorktreePath
	action := Action{Kind: "repository.choices", Payload: map[string]any{"repositoryId": "repo"}}
	readChoices := func(action Action) RepositoryChoices {
		t.Helper()
		result, err := app.Dispatch(ctx, action)
		if err != nil {
			t.Fatal(err)
		}
		return result.Data.(RepositoryChoices)
	}
	if got := readChoices(action); !slices.Equal(got.Remotes, []string{"mirror"}) || !sameTaskContextPath(got.RootPath, parent) {
		t.Fatalf("configured parent repository choices = %+v", got)
	}

	action.TaskID, action.ServiceID, action.ModuleID, action.Path = manifest.TaskDirectoryName, "service", "module", clone
	action.Payload["taskCreatedAt"] = manifest.CreatedAt
	if got := readChoices(action); !slices.Equal(got.Remotes, []string{"origin"}) || !sameTaskContextPath(got.RootPath, clone) {
		t.Fatalf("independent clone repository choices = %+v", got)
	}
	action.Payload["remote"] = "origin"
	if got := readChoices(action); !slices.Contains(got.Branches, "origin/release/test") {
		t.Fatalf("independent clone branch choices = %+v", got)
	}
	action.Payload["remote"] = "mirror"
	if _, err := app.Dispatch(ctx, action); err == nil {
		t.Fatal("the parent remote was selectable on the independent clone")
	}
	action.Path = parent
	if _, err := app.Dispatch(ctx, action); err == nil {
		t.Fatal("an arbitrary checkout path was accepted for the task module")
	}
	action.Path = clone
	action.Payload["taskCreatedAt"] = "previous task"
	if _, err := app.Dispatch(ctx, action); err == nil {
		t.Fatal("an outdated task identity was accepted for the current clone")
	}
}
