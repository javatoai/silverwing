package application

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

func automaticWorktreeFixture(t *testing.T, reuse bool) (*App, WorktreeOwner, domain.AppConfig) {
	t.Helper()
	a, cfg, m, path, _ := worktreeAppendFixture(t)
	cfg.WorktreeAutoApprove, cfg.WorktreeAutoReuse = true, reuse
	if err := a.Config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := a.taskService(cfg).Documents.EnsureTaskDocuments(path, m, cfg); err != nil {
		t.Fatal(err)
	}
	return a, WorktreeOwner{TaskID: m.TaskDirectoryName, Path: path, CreatedAt: m.CreatedAt, Branch: m.FeatureBranch, Requirement: m.RequirementLink}, cfg
}

func TestAutomaticWorktreeCreatesOnlyRequestedModulesWithoutDesktop(t *testing.T) {
	a, owner, cfg := automaticWorktreeFixture(t, false)
	web, job := cfg.Services[0].Modules[0], cfg.Services[0].Modules[0]
	web.ID, web.Name, job.ID, job.Name = "web", "web", "job", "job"
	cfg.Services[0].Modules = []domain.ServiceModuleConfig{web, job}
	if err := a.Config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	loc := TaskLocation{TaskID: owner.TaskID}
	request := func(services ...string) []WorktreeRequestResult {
		t.Helper()
		report, err := a.RequestWorktrees(t.Context(), WorktreeProposal{Location: loc, Services: services, Wait: true, Timeout: 20 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range report.Results {
			if !r.CanEdit || r.Status != "ready" || r.ID == "" || filepath.Dir(r.Path) != owner.Path {
				t.Fatalf("worktree not ready: %+v", r)
			}
		}
		return report.Results
	}
	before := time.Now().Add(-time.Second)
	first := request("api:web", "api:web", "legacy")
	if len(first) != 2 || first[0].Branch != owner.Branch+"-web" || first[1].Branch != owner.Branch {
		t.Fatalf("unexpected requested worktrees: %+v", first)
	}
	replaced := owner
	replaced.CreatedAt = "replacement"
	if updates, err := a.WorktreeAdditions(t.Context(), []WorktreeOwner{owner, replaced}, before); err != nil || len(updates) != 1 || len(updates[owner].Workspaces) != 2 {
		t.Fatalf("desktop updates: %+v %v", updates, err)
	}
	report, err := a.Worktrees(t.Context(), WorktreeQuery{Location: loc, Doctor: true})
	if err != nil || len(report.Worktrees) != 2 || len(report.Pending) != 0 {
		t.Fatalf("unexpected worktrees after approval: %+v, %v", report, err)
	}
	next := request("api:job")
	if len(next) != 1 || next[0].Branch != owner.Branch+"-job" {
		t.Fatalf("failed to append another module: %+v", next)
	}
	data, err := os.ReadFile(filepath.Join(owner.Path, "AGENTS.md"))
	if err != nil || !strings.Contains(string(data), first[0].Branch) || !strings.Contains(string(data), next[0].Branch) {
		t.Fatalf("task guide missing new branches: %v", err)
	}
}

func TestAutomaticWorktreeReuseKeepsBranchTip(t *testing.T) {
	for _, remote := range []bool{false, true} {
		name := "local"
		if remote {
			name = "remote-only"
		}
		t.Run(name, func(t *testing.T) {
			a, owner, cfg := automaticWorktreeFixture(t, true)
			root := cfg.Repositories[0].RootPath
			if remote {
				root = cfg.Repositories[1].RootPath
			}
			annualLocalGit(t, root, "switch", "-c", owner.Branch)
			annualLocalGit(t, root, "commit", "--allow-empty", "-m", "existing task changes")
			want := annualLocalGit(t, root, "rev-parse", "HEAD")
			if remote {
				annualLocalGit(t, root, "push", "origin", owner.Branch)
			}
			annualLocalGit(t, root, "switch", "main")
			loc := TaskLocation{TaskID: owner.TaskID}
			report, err := a.RequestWorktrees(t.Context(), WorktreeProposal{Location: loc, Services: []string{"api"}, Wait: true, Timeout: 10 * time.Second})
			if err != nil || len(report.Results) != 1 || !report.Results[0].CanEdit || report.Results[0].Branch != owner.Branch {
				t.Fatalf("reuse failed: %+v %v", report, err)
			}
			if got := annualLocalGit(t, report.Results[0].Path, "rev-parse", "HEAD"); got != want {
				t.Fatalf("reset existing branch from %s to %s", want, got)
			}
		})
	}
}

func TestAutomaticWorktreeCollisionFallsBackToSameRequest(t *testing.T) {
	for _, mode := range []string{"manual", "reuse-off", "occupied"} {
		t.Run(mode, func(t *testing.T) {
			a, owner, cfg := automaticWorktreeFixture(t, mode != "reuse-off")
			if mode == "manual" {
				cfg.WorktreeAutoApprove = false
				if err := a.Config.Save(cfg); err != nil {
					t.Fatal(err)
				}
			}
			root := cfg.Repositories[0].RootPath
			annualLocalGit(t, root, "branch", owner.Branch)
			if mode == "occupied" {
				annualLocalGit(t, root, "switch", owner.Branch)
			}
			done := startWorktreeWait(t.Context(), a, owner, "api")
			p := awaitProposals(t, a, owner, 1)[0]
			if p.Automatic || (mode != "manual" && p.ReviewReason == "") {
				t.Fatalf("no regular review: %+v", p)
			}
			if mode == "reuse-off" {
				if _, err := a.Dispatch(t.Context(), confirmedAppend(owner, "api", "feature/chosen")); err != nil {
					t.Fatal(err)
				}
				rows := readWaitingReport(t, done)
				if len(rows) != 1 || !rows[0].CanEdit || rows[0].Branch != "feature/chosen" || rows[0].ID != p.ID {
					t.Fatal(rows)
				}
				return
			}
			if err := a.DismissWorktreeRequest(t.Context(), owner, p.ID); err != nil {
				t.Fatal(err)
			}
			rows := readWaitingReport(t, done)
			if len(rows) != 1 || rows[0].Status != "rejected" || rows[0].ID != p.ID || rows[0].CanEdit {
				t.Fatal(rows)
			}
		})
	}
}

func TestWorktreeApprovalAppliesOnlyToNewRequests(t *testing.T) {
	a, owner, cfg := automaticWorktreeFixture(t, true)
	loc := TaskLocation{TaskID: owner.TaskID}
	var launched []WorktreeBatch
	request := func(service string) WorktreeReport {
		t.Helper()
		report, err := a.RequestWorktrees(t.Context(), WorktreeProposal{Location: loc, Services: []string{service}, Launch: func(b WorktreeBatch) error {
			launched = append(launched, b)
			return nil
		}})
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	save := func(enabled bool) {
		t.Helper()
		cfg.WorktreeAutoApprove = enabled
		if err := a.Config.Save(cfg); err != nil {
			t.Fatal(err)
		}
	}
	save(false)
	id := request("api").Pending[0].ID
	save(true)
	if p := request("api").Pending; len(p) != 1 || p[0].ID != id || p[0].Automatic || len(launched) != 0 {
		t.Fatal("new policy approved an existing manual request", p)
	}
	if p := request("legacy").Pending; len(p) != 2 || !p[1].Automatic || len(launched) != 1 {
		t.Fatal(p, launched)
	}
	request("legacy")
	if p := awaitProposals(t, a, owner, 1); p[0].ID != id || len(launched) != 1 {
		t.Fatal("automatic work triggered a review or duplicate job", p, launched)
	}
	save(false)
	if err := a.processWorktreeBatch(t.Context(), launched[0]); err != nil {
		t.Fatal(err)
	}
	save(true)
	if err := a.processWorktreeBatch(t.Context(), launched[0]); err != nil {
		t.Fatal(err)
	}
	p := awaitProposals(t, a, owner, 2)
	if p[1].Automatic || p[1].ReviewReason == "" {
		t.Fatal("revocation must persist even after re-enabling", p)
	}
}

func TestAutomaticWorktreeLaunchFailureReleasesForReview(t *testing.T) {
	a, owner, _ := automaticWorktreeFixture(t, true)
	fail := errors.New("cannot start sw")
	_, err := a.RequestWorktrees(t.Context(), WorktreeProposal{Location: TaskLocation{TaskID: owner.TaskID},
		Services: []string{"api", "legacy"}, Launch: func(WorktreeBatch) error { return fail }})
	if !errors.Is(err, fail) {
		t.Fatal(err)
	}
	rows, err := a.PendingWorktrees(t.Context(), owner)
	if err != nil || len(rows) != 2 || rows[0].ReviewReason == "" || rows[1].ReviewReason == "" {
		t.Fatalf("worker failure left inaccessible requests: %+v %v", rows, err)
	}
}

func TestAutomaticWorktreeTimeoutExplainsManualReview(t *testing.T) {
	a, owner, cfg := automaticWorktreeFixture(t, false)
	annualLocalGit(t, cfg.Repositories[0].RootPath, "branch", owner.Branch)
	out, err := a.RequestWorktrees(t.Context(), WorktreeProposal{Location: TaskLocation{TaskID: owner.TaskID},
		Services: []string{"api"}, Wait: true, Timeout: 1200 * time.Millisecond})
	if err != nil || len(out.Results) != 1 || out.Results[0].Status != "timeout" ||
		!strings.Contains(out.Results[0].Message, "同名分支") || out.Results[0].CanEdit {
		t.Fatalf("lost review reason: %+v %v", out, err)
	}
	if p := awaitProposals(t, a, owner, 1); p[0].ID != out.Results[0].ID {
		t.Fatal("timeout withdrew the pending request")
	}
}

func TestAutomaticWorktreeRespectsGitWriteProtection(t *testing.T) {
	a, owner, cfg := automaticWorktreeFixture(t, true)
	cfg.BlockedGitWriteBranches = append(cfg.BlockedGitWriteBranches, owner.Branch)
	if err := a.Config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	before := annualLocalGit(t, cfg.Repositories[0].RootPath, "worktree", "list", "--porcelain")
	out, err := a.RequestWorktrees(t.Context(), WorktreeProposal{Location: TaskLocation{TaskID: owner.TaskID},
		Services: []string{"api"}, Wait: true, Timeout: 5 * time.Second})
	if err != nil || len(out.Results) != 1 || out.Results[0].Status != "failed" || !strings.Contains(out.Results[0].Message, "写保护") || out.Results[0].CanEdit {
		t.Fatalf("protected branch: %+v %v", out, err)
	}
	if got := annualLocalGit(t, cfg.Repositories[0].RootPath, "worktree", "list", "--porcelain"); got != before {
		t.Fatal("created a worktree on a protected branch")
	}
}

func TestAutomaticWorktreeNeverRecreatesDisappearedReuseTarget(t *testing.T) {
	a, owner, cfg := automaticWorktreeFixture(t, true)
	repo := cfg.Repositories[0].RootPath
	annualLocalGit(t, repo, "branch", owner.Branch)
	manifest, err := a.Manifests.Load(owner.Path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.taskService(cfg).AddRequestedWorktree(t.Context(), cfg, owner.Path, manifest, "api", "default",
		func(_ domain.TaskManifest, conflicts []workspace.BranchReuseConflict) error {
			if len(conflicts) != 1 || !conflicts[0].LocalExists {
				t.Fatalf("missing preflight conflict: %+v", conflicts)
			}
			annualLocalGit(t, repo, "branch", "-d", owner.Branch)
			return nil
		})
	if err == nil || !strings.Contains(err.Error(), "复用状态已变化") {
		t.Fatalf("created a new branch in place of the approved one: %v", err)
	}
	if got := annualLocalGit(t, repo, "branch", "--list", owner.Branch); got != "" {
		t.Fatal("lost reuse target was recreated", got)
	}
}

func TestAutomaticWorktreeDoesNotFollowConfigChanges(t *testing.T) {
	a, owner, cfg := automaticWorktreeFixture(t, true)
	loc := TaskLocation{TaskID: owner.TaskID}
	var batch WorktreeBatch
	req, err := a.RequestWorktrees(t.Context(), WorktreeProposal{Location: loc, Services: []string{"api"},
		Launch: func(b WorktreeBatch) error { batch = b; return nil }})
	if err != nil || len(req.Pending) != 1 || !req.Pending[0].Automatic {
		t.Fatal(req, err)
	}
	cfg.Services[0].MasterBranch = "origin/another-base"
	if err := a.Config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if err := a.processWorktreeBatch(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	got, err := a.Worktrees(t.Context(), WorktreeQuery{Location: loc})
	if err != nil || len(got.Worktrees) != 0 || len(got.Pending) != 1 || got.Pending[0].ID != req.Pending[0].ID ||
		got.Pending[0].Automatic || got.Pending[0].ReviewReason == "" {
		t.Fatalf("service baseline change was not sent for review: %+v %v", got, err)
	}
}
