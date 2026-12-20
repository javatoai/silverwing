package application

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
	"silverwing-go/internal/taskprogress"
)

func deliveryTask(t *testing.T) (*App, domain.TaskManifest, string) {
	t.Helper()
	a, _, m, path := taskContextScopeFixture(t)
	base := "origin/master"
	m.Services = []domain.ServiceWorkspace{{GroupServiceID: "s1", ModuleID: "backend", RepositoryID: "repo", ServiceName: "支付", RepositoryPath: filepath.Join(a.Paths.Home, "repo"), WorktreePath: filepath.Join(path, "api"), Branch: m.FeatureBranch, BaseRef: &base, Health: domain.WorkspaceReady, DevelopmentTool: domain.DevelopmentToolIntelliJIdea, Strategy: domain.WorkspaceStandardWorktree, ModuleSource: domain.TaskModuleConfigured, Warnings: []string{}, TagMode: domain.TagBuildCurrentBranch, PushRemote: "origin"}}
	if err := a.Manifests.Save(path, m); err != nil {
		t.Fatal(err)
	}
	return a, m, path
}

func deliveryFacts(t *testing.T, a *App, m domain.TaskManifest) []taskprogress.Entry {
	t.Helper()
	result, err := a.TaskProgress(t.Context(), TaskProgressRequest{Location: TaskLocation{TaskID: m.TaskDirectoryName}, Full: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Revision != "0" {
		t.Fatalf("facts changed summary revision %s", result.Revision)
	}
	return result.History
}

func TestDeliveryMemoryRequiresConfirmedTaskFacts(t *testing.T) {
	a, m, path := deliveryTask(t)
	ctx := t.Context()
	w := m.Services[0]
	tag := "1.2.3.beta-2"
	commit := strings.Repeat("d", 40)
	op := domain.TagOperation{OperationID: "op", GroupServiceID: w.GroupServiceID, ServiceName: w.ServiceName, ModuleID: w.ModuleID, RepositoryID: w.RepositoryID, Tag: &tag, SourceBranch: w.Branch, State: domain.TagOperationLocalTagCreated}
	prod := production.Batch{ID: "batch", Target: production.Target{Selection: production.Selection{ServiceID: "s1"}, RepositoryID: "repo", Repository: w.RepositoryPath, ServiceName: w.ServiceName}, Branches: []production.MergedBranch{{Branch: "feature/other", At: "2026-12-14T12:19:00Z", Commit: commit, SourceSHA: commit}}, Tags: []production.Tag{{Name: "1.2.3", Commit: commit, PushedAt: "2026-12-14T12:30:00Z"}}}
	a.rememberWorktrees(ctx, path, m.Services, m)
	a.rememberTestTag(ctx, path, m, op, commit)
	a.rememberProduction(ctx, prod)
	if got := deliveryFacts(t, a, m); len(got) != 0 {
		t.Fatalf("unconfirmed facts %+v", got)
	}
	op.State = domain.TagOperationSuccess
	prod.Branches[0].Branch = w.Branch
	if err := a.captureProductionMergeOwner(ctx, prod, prod.Branches[0]); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		a.rememberWorktrees(ctx, path, nil, m)
		a.rememberTestTag(ctx, path, m, op, commit)
		a.rememberProduction(ctx, prod)
	}
	got := deliveryFacts(t, a, m)
	if len(got) != 3 {
		t.Fatalf("want 5 facts, got %+v", got)
	}
	joined := ""
	for _, e := range got {
		if e.Kind != taskprogress.Delivery || e.RequestID == "" {
			t.Fatal(e)
		}
		joined += e.Source + " " + e.Text + "\n"
	}
	for _, item := range []string{"支付", "origin/master", "feature/task", "测试 Tag", tag, commit, "生产 Tag", "已推送"} {
		if !strings.Contains(joined, item) {
			t.Fatalf("missing %q in %s", item, joined)
		}
	}
	if strings.Contains(joined, "审批通过") || strings.Contains(joined, "上线成功") || strings.Contains(joined, "nonce") {
		t.Fatal(joined)
	}
}

func TestProductionMemorySkipsReusedAndAmbiguousBranches(t *testing.T) {
	a, m, path := deliveryTask(t)
	w := m.Services[0]
	target := production.Target{Selection: production.Selection{ServiceID: w.GroupServiceID}, RepositoryID: w.RepositoryID, Repository: w.RepositoryPath, ServiceName: w.ServiceName}
	commit := strings.Repeat("a", 40)
	b := production.Batch{ID: "old", Target: target,
		Branches: []production.MergedBranch{{Branch: w.Branch, Commit: commit, At: "2026-09-01T00:00:00Z"}},
		Tags:     []production.Tag{{Name: "1.0.1", Commit: commit, PushedAt: "2026-12-14T12:30:00Z"}}}
	a.rememberProduction(t.Context(), b)
	if got := deliveryFacts(t, a, m); len(got) != 0 {
		t.Fatalf("merge predating task creation was attributed to a new task: %+v", got)
	}
	other := m
	other.TaskDirectoryName, other.FolderName = "other", "Other"
	dir := filepath.Join(filepath.Dir(path), other.TaskDirectoryName)
	w.WorktreePath = filepath.Join(dir, "api")
	other.Services = []domain.ServiceWorkspace{w}
	if err := a.Manifests.Save(dir, other); err != nil {
		t.Fatal(err)
	}
	b.Branches[0].At = "2026-12-14T12:19:00Z"
	a.rememberProduction(t.Context(), b)
	for _, manifest := range []domain.TaskManifest{m, other} {
		if got := deliveryFacts(t, a, manifest); len(got) != 0 {
			t.Fatalf("ambiguous owner: %+v", got)
		}
	}
}

func TestDeliveryMemoryRejectsReplacedTasksAndSerializesTagLanes(t *testing.T) {
	a, m, path := deliveryTask(t)
	w := m.Services[0]
	tag := "1.0.0.beta-1"
	op := domain.TagOperation{OperationID: "op", GroupServiceID: w.GroupServiceID, ServiceName: w.ServiceName, ModuleID: w.ModuleID, RepositoryID: w.RepositoryID, Tag: &tag, SourceBranch: w.Branch, State: domain.TagOperationSuccess}
	stale := m
	stale.CreatedAt = "2026-10-19T00:00:00Z"
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a.rememberTestTag(ctx, path, stale, op, "commit")
	a.rememberWorktrees(ctx, path, nil, stale)
	if entries := deliveryFacts(t, a, m); len(entries) != 0 {
		t.Fatal(entries)
	}
	var g sync.WaitGroup
	for _, id := range []string{"a", "b", "c", "a", "d"} {
		g.Go(func() {
			o := op
			o.OperationID = id
			tName := "1.2.3." + id
			o.Tag = &tName
			a.rememberTestTag(ctx, path, m, o, "commit")
		})
	}
	g.Wait()
	if facts := deliveryFacts(t, a, m); len(facts) != 4 {
		t.Fatal(facts)
	}
}
