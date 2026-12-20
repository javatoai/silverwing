package production

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/process"
	"silverwing-go/internal/workspace"
)

const (
	protectedMainReply = "warning: redirecting to https://gitlab.example.test/mp/pay.git/\nremote: GitLab: You are not allowed to push code to protected branches on this project.\n! [remote rejected] HEAD -> master (pre-receive hook declined)"
	mainReviewURL      = "https://gitlab.example.test/mp/pay/-/merge_requests/37"
)

type reviewGit struct {
	Git
	t                *testing.T
	denial, receipt  string
	direct, branches int
	branch, sha      string
	rejectSource     bool
}

func (g *reviewGit) RunContext(ctx context.Context, path string, timeout time.Duration, check, readOnly bool, args ...string) (process.Result, error) {
	if len(args) > 2 && args[0] == "remote" && args[1] == "get-url" {
		return process.Result{Stdout: "http://gitlab.example.test/mp/pay.git\n"}, nil
	}
	if len(args) == 0 || args[0] != "push" {
		return g.Git.RunContext(ctx, path, timeout, check, readOnly, args...)
	}
	sha, ref, _ := strings.Cut(args[len(args)-1], ":")
	if ref == "refs/heads/master" {
		g.direct++
		r := process.Result{ExitCode: 1, Stderr: g.denial}
		return r, &workspace.GitException{Message: "git push", Result: r}
	}
	if !strings.HasPrefix(ref, "refs/heads/sw-production/") {
		return g.Git.RunContext(ctx, path, timeout, check, readOnly, args...)
	}
	g.branches++
	g.sha, g.branch = sha, strings.TrimPrefix(ref, "refs/heads/")
	var actual, options []string
	for n := 0; n < len(args); n++ {
		if args[n] == "-o" {
			n++
			options = append(options, args[n])
		} else {
			actual = append(actual, args[n])
		}
	}
	if !slices.Equal(options, []string{"merge_request.create", "merge_request.target=master", "merge_request.title=合并生产 Tag 2.3.43.1 到 master"}) ||
		!slices.Contains(actual, "--force-with-lease="+ref+":") || !slices.Contains(actual, "--no-follow-tags") {
		g.t.Fatalf("unsafe or wrong review push: %q", args)
	}
	if g.rejectSource {
		return process.Result{ExitCode: 1}, errors.New("source push denied")
	}
	result, err := g.Git.RunContext(ctx, path, timeout, check, readOnly, args...)
	result.Stderr += "\nremote:   " + g.receipt + "  \n"
	return result, err
}

// Git worktrees and all remote refs are real. Only server messages and the
// optional recovery API are simulated, never invoke a logged-in glab.
type reviewRunner struct {
	Runner
	t       *testing.T
	git     *reviewGit
	found   bool
	fail    bool
	methods []string
}

func (r *reviewRunner) Run(ctx context.Context, spec process.Spec) (process.Result, error) {
	if spec.Executable != "glab" {
		return r.Runner.Run(ctx, spec)
	}
	args := spec.Arguments
	if len(args) < 6 || !slices.Equal(args[:4], []string{"api", "--hostname", "gitlab.example.test", "--method"}) || !strings.HasPrefix(args[5], "projects/mp%2Fpay/merge_requests") {
		r.t.Fatalf("wrong GitLab request %v", args)
	}
	r.methods = append(r.methods, args[4])
	if r.fail {
		return process.Result{ExitCode: 1, Stderr: "private diagnostic"}, nil
	}
	item := gitlabReview{WebURL: mainReviewURL, State: "opened", SHA: r.git.sha, Source: r.git.branch, Target: "master", SourceProject: 42, TargetProject: 42}
	reply, _ := json.Marshal(item)
	switch args[4] {
	case "GET":
		u, _ := url.Parse(args[5])
		if u.Query().Get("source_branch") != r.git.branch || u.Query().Get("target_branch") != "master" || u.Query().Get("state") != "opened" {
			r.t.Fatal("unscoped MR lookup")
		}
		if !r.found {
			return process.Result{Stdout: "[]"}, nil
		}
		return process.Result{Stdout: "[" + string(reply) + "]"}, nil
	case "POST":
		if r.found || !slices.Contains(args, "source_branch="+r.git.branch) || !slices.Contains(args, "target_branch=master") {
			r.t.Fatalf("duplicate or wrong MR: %v", args)
		}
		r.found = true
		return process.Result{Stdout: string(reply)}, nil
	default:
		r.t.Fatalf("unexpected GitLab method %v", args)
	}
	return process.Result{}, nil
}

func newReviewTest(t *testing.T) (*fixture, *reviewGit, *reviewRunner, Preview) {
	t.Helper()
	f := newFixture(t)
	f.advanceProduction()
	f.run(f.remote, "config", "receive.advertisePushOptions", "true")
	g := &reviewGit{Git: f.s.Git, t: t, denial: protectedMainReply, receipt: mainReviewURL}
	r := &reviewRunner{Runner: f.s.Runner, t: t, git: g}
	f.s.Git, f.s.Runner = g, r
	p, err := f.s.Inspect(t.Context(), f.selection)
	if err != nil {
		t.Fatal(err)
	}
	return f, g, r, p
}

func TestProductionMainReviewWaitsForManualMerge(t *testing.T) {
	f, g, r, _ := newReviewTest(t)
	ctx := t.Context()
	original := f.feature("master", "remote-only.txt", "preserved\n", f.base)
	p, err := f.s.Inspect(ctx, f.selection)
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.s.MergeProduction(ctx, "", p)
	m := b.PendingMainReview()
	if err != nil || m == nil || m.ReviewURL != mainReviewURL || b.Phase != "WAITING_MR" || b.MainSHA != "" || b.InitialSHA != "" || len(r.methods) != 0 {
		t.Fatalf("no verified pending MR: %+v phase=%s %v", m, b.Phase, err)
	}
	if f.run(f.remote, "rev-parse", m.Branch) != m.AfterSHA || f.run(f.remote, "rev-parse", "master") != original {
		t.Fatal("unexpected remote commit")
	}
	f.s = New(f.s.Paths, f.s.Config, g, r)
	f.s.Genbu = f.g
	if _, err = f.s.ResumeMainReview(ctx, b.ID, m.ID, ""); err == nil {
		t.Fatal("stale create click accepted")
	}
	if _, err = f.s.ResumeMainReview(ctx, b.ID, "replaced", m.ReviewURL); err == nil {
		t.Fatal("wrong merge accepted")
	}
	waiting, err := f.s.ResumeMainReview(ctx, b.ID, m.ID, m.ReviewURL)
	if err != nil || waiting.Phase != "WAITING_MR" || waiting.PendingMainReview() == nil || waiting.PendingMainReview().ReviewURL != mainReviewURL {
		t.Fatal("pending review not restored", err)
	}
	if _, err = f.s.Create(ctx, p, "2.3.44", b.ID); err == nil {
		t.Fatal("created release before approval")
	}
	other := f.feature("master", "later.txt", "unrelated commit\n", original)
	waiting, err = f.s.Resume(ctx, b.ID)
	if err != nil || waiting.Phase != "WAITING_MR" || waiting.MainSHA != "" {
		t.Fatal("unrelated commit counted as merged", err)
	}
	f.run(f.seed, "fetch", "origin", m.Branch)
	f.run(f.seed, "merge", "--no-ff", "--no-edit", "FETCH_HEAD")
	approved := f.run(f.seed, "rev-parse", "HEAD")
	if approved == m.AfterSHA || approved == other {
		t.Fatal("expected a separate merge commit")
	}
	f.run(f.seed, "push", "origin", "master")
	f.run(f.seed, "push", "origin", "--delete", m.Branch)
	done, err := f.s.ResumeMainReview(ctx, b.ID, m.ID, m.ReviewURL)
	if err != nil || done.MainSHA != approved || done.Phase != "MAIN_READY" || done.Intent != nil || done.InitialSHA != "" || done.ProductionSHA != p.ProductionSHA {
		t.Fatalf("merge not confirmed: %s %s %v", done.Phase, done.Message, err)
	}
	if _, err := os.Stat(m.Worktree); !os.IsNotExist(err) {
		t.Fatal("clean worktree not released")
	}
	if _, err = f.s.ResumeMainReview(ctx, b.ID, m.ID, m.ReviewURL); err == nil {
		t.Fatal("stale check after completion accepted")
	}
	if g.direct != 1 || g.branches != 1 || len(r.methods) != 0 || f.run(f.remote, "branch", "--list", "release/*") != "" {
		t.Fatal("unexpected repeat push, API call or release creation", g.direct, g.branches, r.methods)
	}
}

func TestProductionMainReviewUpgradesPausedBatch(t *testing.T) {
	f, g, _, p := newReviewTest(t)
	ctx := t.Context()
	g.denial = "remote: network error\n! [remote rejected] HEAD -> master (pre-receive hook declined)"
	b, err := f.s.MergeProduction(ctx, "", p)
	if err == nil || b.PendingMainReview() != nil || g.branches != 0 || b.Intent == nil || b.Intent.Merge.AfterSHA == "" {
		t.Fatalf("unrelated failure triggered MR %v", err)
	}
	b.Message = "Git 命令失败：git push ...\n" + protectedMainReply
	if err = f.s.Store.Save(&b); err != nil {
		t.Fatal(err)
	}
	b, err = f.s.Store.Load(b.ID)
	m := b.PendingMainReview()
	if err != nil || m == nil || m.ReviewURL != "" || strings.Contains(b.Message, "git push") {
		t.Fatalf("legacy batch unavailable: %+v %v", m, err)
	}
	g.rejectSource = true
	failed, err := f.s.ResumeMainReview(ctx, b.ID, m.ID, "")
	if err == nil || failed.Phase != "PAUSED" || failed.PendingMainReview() == nil || !strings.Contains(failed.Message, "source push denied") {
		t.Fatal("missing source error", err)
	}
	g.rejectSource = false
	b, err = f.s.ResumeMainReview(ctx, b.ID, m.ID, "")
	if err != nil || b.PendingMainReview() == nil || b.PendingMainReview().ReviewURL != mainReviewURL || g.direct != 1 || g.branches != 2 {
		t.Fatal("retry did not reuse protected rejection", err, g.direct, g.branches)
	}
	f.run(f.seed, "fetch", "origin", m.Branch)
	f.run(f.seed, "checkout", "-B", m.Branch, "FETCH_HEAD")
	f.run(f.seed, "commit", "--allow-empty", "-m", "another change")
	f.run(f.seed, "push", "origin", m.Branch)
	b, err = f.s.ResumeMainReview(ctx, b.ID, m.ID, mainReviewURL)
	if err == nil || !strings.Contains(b.Message, "未覆盖") || g.branches != 2 || g.direct != 1 {
		t.Fatal("changed source branch not protected", err)
	}
}

func TestProductionMainReviewRecoversMissingReceipt(t *testing.T) {
	for _, found := range []bool{false, true} {
		t.Run(fmt.Sprint("existing-", found), func(t *testing.T) {
			f, g, r, p := newReviewTest(t)
			g.receipt = "https://gitlab.example.test/mp/pay/-/merge_requests/new?merge_request[source_branch]=other"
			r.found, r.fail = found, true
			b, err := f.s.MergeProduction(t.Context(), "", p)
			if err == nil || b.PendingMainReview() == nil || b.PendingMainReview().ReviewURL != "" || strings.Contains(b.Message, "private diagnostic") {
				t.Fatalf("unconfirmed link shown or diagnostics leaked %v", err)
			}
			r.fail = false
			b, err = f.s.ResumeMainReview(t.Context(), b.ID, b.Intent.Merge.ID, "")
			expected := []string{"GET", "GET"}
			if !found {
				expected = append(expected, "POST")
			}
			if err != nil || b.Phase != "WAITING_MR" || b.PendingMainReview().ReviewURL != mainReviewURL || !slices.Equal(r.methods, expected) || g.direct != 1 || g.branches != 1 {
				t.Fatal("failed to recover without repushing", err, r.methods, g.direct, g.branches)
			}
		})
	}
}

func TestProductionMainReviewMessagesAndLinks(t *testing.T) {
	for _, text := range []string{"403 Forbidden", "remote: GitLab: You are not allowed to push code to this project.", "[remote rejected] (pre-receive hook declined)", "non-fast-forward", "permission denied", "fatal: authentication failed", "the remote end hung up unexpectedly"} {
		if protectedMainDenied(text) {
			t.Fatalf("misclassified %q", text)
		}
	}
	if !protectedMainDenied(protectedMainReply) {
		t.Fatal("protected branch rejection missed")
	}
	for _, endpoint := range []string{"git@gitlab.example.test:mp/pay.git", "ssh://git@gitlab.example.test/mp/pay.git", "http://gitlab.example.test/mp/pay.git/"} {
		project, err := parseReviewProject(repositoryEndpoint("", endpoint))
		if err != nil {
			t.Fatal(err)
		}
		if project.link("remote:  "+mainReviewURL+"\r\n") != mainReviewURL {
			t.Fatalf("expected URL for %s", endpoint)
		}
		for _, other := range []string{"file:///mp/pay/-/merge_requests/37", "https://x@gitlab.example.test/mp/pay/-/merge_requests/37", mainReviewURL + "?token=bad", mainReviewURL + "/edit", strings.Replace(mainReviewURL, "mp/pay", "mp/other", 1), strings.Replace(mainReviewURL, ".test", ".test.bad", 1)} {
			if project.link(other) != "" {
				t.Fatalf("accepted %q", other)
			}
		}
	}
}

func TestProductionMainReviewChecksBaselineAndDoesNotAdvanceRelease(t *testing.T) {
	f, g, _, _ := newReviewTest(t)
	ctx := t.Context()
	f.g.versions = []string{"2.3.43"}
	b := f.create()
	before := b.ReleaseSHA
	f.g.versions = []string{"2.3.43.1"}
	_, p, err := f.s.InspectBatch(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, err = f.s.MergeProduction(ctx, b.ID, p)
	m := b.PendingMainReview()
	if err != nil || m == nil || b.Phase != "WAITING_MR" || b.ReleaseSHA != before {
		t.Fatal("release did not pause for MR", err)
	}
	f.g.versions = []string{"2.3.43"}
	if _, err = f.s.ResumeMainReview(ctx, b.ID, m.ID, m.ReviewURL); err == nil || !strings.Contains(err.Error(), "生产基线已变化") {
		t.Fatal("accepted changed production version", err)
	}
	f.g.versions = []string{"2.3.43.1"}
	f.run(f.seed, "fetch", "origin", m.Branch)
	f.run(f.seed, "push", "origin", m.AfterSHA+":refs/heads/master")
	b, err = f.s.ResumeMainReview(ctx, b.ID, m.ID, m.ReviewURL)
	if err != nil || b.Intent != nil || b.Phase != "READY" || b.MainSHA != m.AfterSHA || b.ReleaseSHA != before || b.TagPlan != nil || len(b.Tags) != 0 {
		t.Fatalf("unexpected state after fast-forward: %s, %v", b.Phase, err)
	}
	if f.run(f.remote, "rev-parse", b.ReleaseBranch) != before || g.direct != 1 || g.branches != 1 {
		t.Fatal("changed release or repeated push")
	}
}

func TestProductionMainReviewRejectsChangedBaselineBeforePush(t *testing.T) {
	f, g, _, p := newReviewTest(t)
	ctx := t.Context()
	g.rejectSource = true
	b, err := f.s.MergeProduction(ctx, "", p)
	m := b.PendingMainReview()
	if err == nil || m == nil || b.CanReconfirmMainReview(p) {
		t.Fatal("failed source push did not stay resumable", err)
	}
	f.feature("master", "work.txt", "new target\n", f.base)
	if _, err = f.s.ResumeMainReview(ctx, b.ID, m.ID, ""); err == nil || !strings.Contains(err.Error(), "主分支已变化") || g.branches != 1 {
		t.Fatal("pushed after drift", err)
	}
	_, p, err = f.s.InspectBatch(ctx, b.ID)
	if err != nil || !b.CanReconfirmMainReview(p) {
		t.Fatal("missing reconfirmation", err)
	}
	g.rejectSource = false
	b, err = f.s.MergeProduction(ctx, b.ID, p)
	if err != nil || b.PendingMainReview() == nil || b.PendingMainReview().ID == m.ID || b.PendingMainReview().BeforeSHA != p.MainSHA || b.Phase != "WAITING_MR" {
		t.Fatal("new target confirmation failed", err)
	}
	if _, err = f.s.ResumeMainReview(ctx, b.ID, m.ID, ""); err == nil || g.branches != 2 {
		t.Fatal("old click adopted newer merge", err)
	}
}
