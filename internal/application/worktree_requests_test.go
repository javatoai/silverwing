package application

import (
	"os"
	"path/filepath"
	"testing"

	"silverwing-go/internal/domain"
)

func TestWorktreeRequestRetiresOnlyAppendedModules(t *testing.T) {
	app, cfg, m, path := taskContextScopeFixture(t)
	repo := t.TempDir()
	cfg.Repositories = []domain.RepositoryConfig{{ID: "api", Name: "api", RootPath: repo, GitCommonDirectory: filepath.Join(repo, ".git")}}
	cfg.Services = []domain.ServiceConfig{{ID: "api", RepositoryID: "api", DisplayName: "api", Enabled: true, MasterBranch: "origin/master", TestTagBaselineRef: "origin/staging",
		DevelopmentTool: domain.DevelopmentToolVisualStudioCode,
		Modules:         []domain.ServiceModuleConfig{{ID: "web", Name: "web", Strategy: domain.WorkspaceStandardWorktree, TagMode: domain.TagBuildCurrentBranch}, {ID: "job", Name: "job", Strategy: domain.WorkspaceStandardWorktree, TagMode: domain.TagBuildCurrentBranch}}}}
	if err := app.Config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	loc := TaskLocation{TaskID: m.TaskDirectoryName}
	if _, err := app.RequestWorktrees(t.Context(), WorktreeProposal{Location: loc, Services: []string{"api"}}); err == nil {
		t.Fatal("selected a module despite ambiguity")
	}
	initial, err := app.RequestWorktrees(t.Context(), WorktreeProposal{Location: loc, Services: []string{"api:web", "api:job"}})
	if err != nil || len(initial.Pending) != 2 {
		t.Fatal(initial, err)
	}
	owner := WorktreeOwner{TaskID: m.TaskDirectoryName, Path: path, CreatedAt: m.CreatedAt, Branch: m.FeatureBranch, Requirement: m.RequirementLink}
	stale := owner
	stale.CreatedAt = "replaced"
	if err := app.DismissWorktreeRequest(t.Context(), stale, initial.Pending[0].ID); err == nil {
		t.Fatal("stale dismissal succeeded")
	}
	m.Services = []domain.ServiceWorkspace{{Health: domain.WorkspaceReady, ModuleSource: domain.TaskModuleConfigured, DevelopmentTool: domain.DevelopmentToolVisualStudioCode, GroupServiceID: "api", RepositoryID: "api", ServiceName: "api", ModuleID: "web", ModuleName: "web", Branch: m.FeatureBranch, WorktreePath: filepath.Join(path, "web"), RepositoryPath: repo, Strategy: domain.WorkspaceStandardWorktree, TagMode: domain.TagBuildCurrentBranch}}
	if err := app.Manifests.Save(path, m); err != nil {
		t.Fatal(err)
	}
	if err := app.finishWorktreeAppend(t.Context(), owner, initial.Pending[:1], nil); err != nil {
		t.Fatal(err)
	}
	m.Services = []domain.ServiceWorkspace{}
	if err := app.Manifests.Save(path, m); err != nil {
		t.Fatal(err)
	}
	got, err := app.PendingWorktrees(t.Context(), owner)
	if err != nil || len(got) != 1 || got[0].ID != initial.Pending[1].ID {
		t.Fatal("removed module revived a request", got, err)
	}
	if err := app.DismissWorktreeRequest(t.Context(), owner, got[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(app.worktreeRequestPath(owner)); !os.IsNotExist(err) {
		t.Fatal("empty inbox not removed")
	}
}
