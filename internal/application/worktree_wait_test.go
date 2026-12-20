package application

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

func waitFixture(t *testing.T) (*App, WorktreeOwner) {
	t.Helper()
	app, cfg, m, path := taskContextScopeFixture(t)
	repo := t.TempDir()
	cfg.Repositories = []domain.RepositoryConfig{{ID: "api", Name: "api", RootPath: repo, GitCommonDirectory: filepath.Join(repo, ".git")}}
	cfg.Services = []domain.ServiceConfig{{ID: "api", RepositoryID: "api", DisplayName: "api", Enabled: true, MasterBranch: "origin/main", TestTagBaselineRef: "origin/main",
		DevelopmentTool: domain.DevelopmentToolVisualStudioCode, Modules: []domain.ServiceModuleConfig{
			{ID: "web", Name: "web", Strategy: domain.WorkspaceStandardWorktree, TagMode: domain.TagBuildCurrentBranch},
			{ID: "job", Name: "job", Strategy: domain.WorkspaceStandardWorktree, TagMode: domain.TagBuildCurrentBranch}}}}
	if err := app.Config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	return app, WorktreeOwner{TaskID: m.TaskDirectoryName, Path: path, CreatedAt: m.CreatedAt, Branch: m.FeatureBranch, Requirement: m.RequirementLink}
}

type waitingReport struct {
	report WorktreeReport
	err    error
}

func startWorktreeWait(ctx context.Context, a *App, owner WorktreeOwner, selectors ...string) <-chan waitingReport {
	ready := make(chan waitingReport, 1)
	go func() {
		r, err := a.RequestWorktrees(ctx, WorktreeProposal{Location: TaskLocation{TaskID: owner.TaskID}, Services: selectors, Wait: true, Timeout: 20 * time.Second})
		ready <- waitingReport{r, err}
	}()
	return ready
}

func readWaitingReport(t *testing.T, done <-chan waitingReport) []WorktreeRequestResult {
	t.Helper()
	select {
	case v := <-done:
		if v.err != nil {
			t.Fatal(v.err)
		}
		return v.report.Results
	case <-time.After(25 * time.Second):
		t.Fatal("wait did not end")
		return nil
	}
}

func awaitProposals(t *testing.T, a *App, owner WorktreeOwner, n int) []WorktreeRequest {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		items, err := a.PendingWorktrees(t.Context(), owner)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == n {
			return items
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no proposals received")
	return nil
}

func TestWorktreeWaitRejectionDoesNotFollowNextRequest(t *testing.T) {
	a, owner := waitFixture(t)
	first := startWorktreeWait(t.Context(), a, owner, "api:web")
	id := awaitProposals(t, a, owner, 1)[0].ID
	if err := a.DismissWorktreeRequest(t.Context(), owner, id); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	second := startWorktreeWait(ctx, a, owner, "api:web")
	next := awaitProposals(t, a, owner, 1)[0].ID
	if id == next {
		t.Fatal("new request reused a rejected id")
	}
	rows := readWaitingReport(t, first)
	if len(rows) != 1 || rows[0].ID != id || rows[0].Status != "rejected" || rows[0].CanEdit {
		t.Fatalf("first wait: %+v", rows)
	}
	stop()
	rows = readWaitingReport(t, second)
	if len(rows) != 1 || rows[0].ID != next || rows[0].Status != "cancelled" || rows[0].CanEdit {
		t.Fatalf("stopped wait: %+v", rows)
	}
	if p := awaitProposals(t, a, owner, 1); p[0].ID != next {
		t.Fatal(p)
	}
}

func confirmedAppend(owner WorktreeOwner, service, branch string) Action {
	return Action{Kind: "task.services-add", TaskID: owner.TaskID, ServiceID: service, Payload: map[string]any{
		"modules": []workspace.TaskModuleSelection{{ID: "default", Name: "default", Strategy: domain.WorkspaceStandardWorktree,
			BaseRef: "origin/main", BaseRemote: "origin", TargetBranch: branch, Source: domain.TaskModuleConfigured, TagMode: domain.TagBuildCurrentBranch}},
	}}
}

func TestWorktreeWaitConfirmedGitAndFailure(t *testing.T) {
	a, cfg, m, path, _ := worktreeAppendFixture(t)
	if _, err := a.taskService(cfg).Documents.EnsureTaskDocuments(path, m, cfg); err != nil {
		t.Fatal(err)
	}
	owner := WorktreeOwner{TaskID: m.TaskDirectoryName, Path: path, CreatedAt: m.CreatedAt, Branch: m.FeatureBranch, Requirement: m.RequirementLink}
	done := startWorktreeWait(t.Context(), a, owner, "api", "legacy", "api:default")
	p := awaitProposals(t, a, owner, 2)
	if p[0].BatchID == "" || p[0].BatchID != p[1].BatchID {
		t.Fatal("missing batch", p)
	}
	add := confirmedAppend(owner, "api", "feature/approved")
	preview := add
	preview.Kind += "-preview"
	if _, err := a.Dispatch(t.Context(), preview); err != nil {
		t.Fatal(err)
	}
	if p2 := awaitProposals(t, a, owner, 2); p2[0].ID != p[0].ID {
		t.Fatal("preview changed the request")
	}
	if _, err := a.Dispatch(t.Context(), add); err != nil {
		t.Fatal(err)
	}
	if p2 := awaitProposals(t, a, owner, 1); p2[0].ID != p[1].ID {
		t.Fatal("unexpected remaining request")
	}
	if _, err := a.Dispatch(t.Context(), confirmedAppend(owner, "legacy", "bad branch")); err == nil {
		t.Fatal("invalid branch accepted")
	}
	rows := readWaitingReport(t, done)
	if len(rows) != 2 || rows[0].ID != p[0].ID || !rows[0].CanEdit || rows[0].Status != "ready" || rows[0].Branch != "feature/approved" || !filepath.IsAbs(rows[0].Path) || filepath.Dir(rows[0].Path) != path {
		t.Fatalf("wrong workspace: %+v", rows)
	}
	if rows[1].ID != p[1].ID || rows[1].Status != "failed" || rows[1].CanEdit || !strings.Contains(rows[1].Message, "分支") {
		t.Fatalf("wrong failure: %+v", rows)
	}
	if data, err := os.ReadFile(filepath.Join(path, "AGENTS.md")); err != nil || !strings.Contains(string(data), "feature/approved") {
		t.Fatalf("latest task guide missing approved branch: %v", err)
	}
	awaitProposals(t, a, owner, 0)
}

func TestWorktreeWaitInvalidatesStaleScope(t *testing.T) {
	for _, kind := range []string{"archive", "delete", "replace", "relink", "repository"} {
		t.Run(kind, func(t *testing.T) {
			a, owner := waitFixture(t)
			done := startWorktreeWait(t.Context(), a, owner, "api:web")
			id := awaitProposals(t, a, owner, 1)[0].ID
			m, err := a.Manifests.Load(owner.Path)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "delete":
				err = os.Rename(owner.Path, owner.Path+"-removed")
			case "repository":
				cfg, e := a.Config.Load()
				if e != nil {
					t.Fatal(e)
				}
				cfg.Repositories[0].RootPath = t.TempDir()
				cfg.Repositories[0].GitCommonDirectory = filepath.Join(cfg.Repositories[0].RootPath, ".git")
				err = a.Config.Save(cfg)
			default:
				switch kind {
				case "archive":
					m.LifecycleStatus = domain.TaskArchived
				case "replace":
					m.CreatedAt = "2026-10-20T10:00:00Z"
				case "relink":
					m.RequirementLink += "/new"
				}
				err = a.Manifests.Save(owner.Path, m)
			}
			if err != nil {
				t.Fatal(err)
			}
			rows := readWaitingReport(t, done)
			if len(rows) != 1 || rows[0].ID != id || rows[0].Status != "invalidated" || rows[0].CanEdit {
				t.Fatal(rows)
			}
			receipt, err := a.worktreeReceipt(owner, id)
			if err != nil || receipt == nil || receipt.Status != "invalidated" {
				t.Fatalf("missing invalidation receipt %v, %v", receipt, err)
			}
		})
	}
}

func TestWorktreeReceiptExpiryPreservesPendingAndUnrelatedFiles(t *testing.T) {
	a, owner := waitFixture(t)
	req := WorktreeProposal{Location: TaskLocation{TaskID: owner.TaskID}, Services: []string{"api:web", "api:job"}}
	report, err := a.RequestWorktrees(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	old := report.Pending[0]
	if err := a.DismissWorktreeRequest(t.Context(), owner, old.ID); err != nil {
		t.Fatal(err)
	}
	path := a.worktreeReceiptPath(owner, old.ID)
	junk := filepath.Join(a.WorktreeRequestDirectory(), "result-unrelated.json")
	if err := os.WriteFile(junk, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	aged := time.Now().Add(-25 * time.Hour)
	for _, p := range []string{path, junk, a.worktreeRequestPath(owner)} {
		if err := os.Chtimes(p, aged, aged); err != nil {
			t.Fatal(err)
		}
	}
	if receipt, err := a.worktreeReceipt(owner, old.ID); err != nil || receipt != nil {
		t.Fatalf("read an expired receipt before cleanup: %v, %v", receipt, err)
	}
	req.Services = []string{"api:job"}
	again, err := a.RequestWorktrees(t.Context(), req)
	if err != nil || len(again.Pending) != 1 || again.Pending[0].ID != report.Pending[1].ID {
		t.Fatal(again, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("expired receipt kept", err)
	}
	if _, err := os.Stat(junk); err != nil {
		t.Fatal(err)
	}
}

func TestWorktreeWaitRechecksGitAfterOtherApproval(t *testing.T) {
	a, _, m, path, _ := worktreeAppendFixture(t)
	owner := WorktreeOwner{TaskID: m.TaskDirectoryName, Path: path, CreatedAt: m.CreatedAt, Branch: m.FeatureBranch, Requirement: m.RequirementLink}
	done := startWorktreeWait(t.Context(), a, owner, "api", "legacy")
	p := awaitProposals(t, a, owner, 2)
	if _, err := a.Dispatch(t.Context(), confirmedAppend(owner, "api", "feature/current")); err != nil {
		t.Fatal(err)
	}
	r, err := a.worktreeReceipt(owner, p[0].ID)
	if err != nil || r == nil || !r.CanEdit {
		t.Fatal(r, err)
	}
	annualLocalGit(t, r.Path, "switch", "-c", "feature/other")
	if err := a.DismissWorktreeRequest(t.Context(), owner, p[1].ID); err != nil {
		t.Fatal(err)
	}
	rows := readWaitingReport(t, done)
	if len(rows) != 2 || rows[0].Status != "failed" || rows[0].Branch != "feature/other" || rows[0].CanEdit || rows[1].Status != "rejected" {
		t.Fatal(rows)
	}
}

func TestWorktreeWaitStaleDesktopFormCannotFailReissuedProposal(t *testing.T) {
	a, _, m, path, _ := worktreeAppendFixture(t)
	owner := WorktreeOwner{TaskID: m.TaskDirectoryName, Path: path, CreatedAt: m.CreatedAt, Branch: m.FeatureBranch, Requirement: m.RequirementLink}
	propose := func() WorktreeRequest {
		report, err := a.RequestWorktrees(t.Context(), WorktreeProposal{Location: TaskLocation{TaskID: m.TaskDirectoryName}, Services: []string{"api"}})
		if err != nil || len(report.Pending) != 1 {
			t.Fatal(report, err)
		}
		return report.Pending[0]
	}
	prior := propose()
	if err := a.DismissWorktreeRequest(t.Context(), owner, prior.ID); err != nil {
		t.Fatal(err)
	}
	current := propose()
	action := confirmedAppend(owner, "api", "bad branch")
	action.Payload["worktreeRequestIds"] = []string{prior.ID}
	if _, err := a.Dispatch(t.Context(), action); err == nil || !strings.Contains(err.Error(), "申请") {
		t.Fatalf("stale confirmation was executed: %v", err)
	}
	p, err := a.PendingWorktrees(t.Context(), owner)
	if err != nil || len(p) != 1 || p[0].ID != current.ID {
		t.Fatal(p, err)
	}
}

func TestWorktreeWaitNewProposalWhileDesktopIsVerifyingGit(t *testing.T) {
	a, owner := waitFixture(t)
	req := WorktreeProposal{Location: TaskLocation{TaskID: owner.TaskID}, Services: []string{"api:web"}}
	first, err := a.RequestWorktrees(t.Context(), req)
	if err != nil || len(first.Pending) != 1 {
		t.Fatal(first, err)
	}
	// The desktop has committed the manifest and released the task lock.
	// Its Git verification and receipt write have not finished yet.
	m, err := a.Manifests.Load(owner.Path)
	if err != nil {
		t.Fatal(err)
	}
	m.Services = append(m.Services, domain.ServiceWorkspace{
		GroupServiceID: "api", ModuleID: "web", ServiceName: "api", RepositoryID: "api",
		ModuleName: "web", ModuleSource: domain.TaskModuleConfigured, Branch: "feature/approved",
		DevelopmentTool: domain.DevelopmentToolVisualStudioCode, Health: domain.WorkspaceReady, TagMode: domain.TagBuildCurrentBranch, Warnings: []string{}, PushRemote: "origin",
		WorktreePath: filepath.Join(owner.Path, "api-web"), Strategy: domain.WorkspaceStandardWorktree,
	})
	if err := a.Manifests.Save(owner.Path, m); err != nil {
		t.Fatal(err)
	}
	req.Services = []string{"api:job"}
	second, err := a.RequestWorktrees(t.Context(), req)
	if err != nil || len(second.Pending) != 1 || second.Pending[0].ModuleID != "job" {
		t.Fatal(second, err)
	}
	// Simulate failed verification. A later submission must not lose this outcome.
	if err := a.finishWorktreeAppend(t.Context(), owner, first.Pending, os.ErrPermission); err != nil {
		t.Fatal(err)
	}
	ans, err := a.worktreeReceipt(owner, first.Pending[0].ID)
	if err != nil || ans == nil || ans.Status != "failed" {
		t.Fatalf("lost desktop receipt: %v, %v", ans, err)
	}
	got := awaitProposals(t, a, owner, 1)
	if got[0].ID != second.Pending[0].ID {
		t.Fatal(got)
	}
}
