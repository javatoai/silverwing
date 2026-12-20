package application

import (
	"reflect"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
)

func TestAutomaticWorktreeMissingDefaultBranchReturnsToManualReview(t *testing.T) {
	a, owner, _ := automaticWorktreeFixture(t, false)
	manifest, err := a.Manifests.Load(owner.Path)
	if err != nil {
		t.Fatal(err)
	}
	manifest.FeatureBranch, owner.Branch = "", ""
	if err := a.Manifests.Save(owner.Path, manifest); err != nil {
		t.Fatal(err)
	}
	done := startWorktreeWait(t.Context(), a, owner, "api")
	pending := awaitProposals(t, a, owner, 1)[0]
	if pending.Automatic || !strings.Contains(pending.ReviewReason, "任务未设置默认分支") {
		t.Fatalf("unexpected pending approval: %+v", pending)
	}
	if _, err := a.Dispatch(t.Context(), confirmedAppend(owner, "api", "feature/manual")); err != nil {
		t.Fatal(err)
	}
	answers := readWaitingReport(t, done)
	if len(answers) != 1 || answers[0].ID != pending.ID || answers[0].Branch != "feature/manual" || !answers[0].CanEdit {
		t.Fatalf("manual approval did not settle the original request: %+v", answers)
	}
	latest, err := a.Manifests.Load(owner.Path)
	if err != nil || latest.FeatureBranch != "" || len(latest.Services) != 1 || latest.Services[0].Branch != "feature/manual" {
		t.Fatalf("manual append changed task default: %+v %v", latest, err)
	}

	target := NewTaskTarget(owner.TaskID, owner.Path)
	res, err := a.SetTaskDefaultBranch(t.Context(), target, "feature/future")
	if err != nil || res.Data.FeatureBranch != "feature/future" || !reflect.DeepEqual(latest.Services, res.Data.Services) {
		t.Fatalf("setting default changed existing workspaces: %+v %v", res, err)
	}
	if _, err := a.SetTaskDefaultBranch(t.Context(), target, "feature/replacement"); err == nil {
		t.Fatal("setting the missing default must never overwrite an existing default")
	}
}

func TestTaskDefaultBranchInvalidatesOldWorktreeIdentity(t *testing.T) {
	a, owner, cfg := automaticWorktreeFixture(t, false)
	cfg.WorktreeAutoApprove = false
	if err := a.Config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	manifest, err := a.Manifests.Load(owner.Path)
	if err != nil {
		t.Fatal(err)
	}
	manifest.FeatureBranch, owner.Branch = "", ""
	if err := a.Manifests.Save(owner.Path, manifest); err != nil {
		t.Fatal(err)
	}
	proposal, err := a.RequestWorktrees(t.Context(), WorktreeProposal{
		Location: TaskLocation{TaskID: owner.TaskID}, Services: []string{"api"},
	})
	if err != nil || len(proposal.Pending) != 1 {
		t.Fatalf("expected an old pending proposal: %+v %v", proposal, err)
	}
	if _, err := a.SetTaskDefaultBranch(t.Context(), NewTaskTarget(owner.TaskID, owner.Path), "feature/base"); err != nil {
		t.Fatal(err)
	}
	answer, err := a.worktreeReceipt(owner, proposal.Pending[0].ID)
	if err != nil || answer == nil || answer.Status != "invalidated" || !strings.Contains(answer.Message, "默认分支已变化") {
		t.Fatalf("old request has no invalidation receipt: %+v %v", answer, err)
	}
	owner.Branch = "feature/base"
	fresh, err := a.PendingWorktrees(t.Context(), owner)
	if err != nil || len(fresh) != 0 {
		t.Fatalf("new default silently carried an unapproved request into its scope: %+v %v", fresh, err)
	}
	latest, err := a.Manifests.Load(owner.Path)
	if err != nil || latest.FeatureBranch != owner.Branch || latest.LifecycleStatus != domain.TaskActive {
		t.Fatalf("unexpected task state: %+v %v", latest, err)
	}
}
