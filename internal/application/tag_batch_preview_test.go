package application

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/delivery"
	"silverwing-go/internal/domain"
)

type desktopTagPreviewFixture struct {
	app          *App
	scope        TagJobScope
	manifest     domain.TaskManifest
	keys         []string
	repo, remote string
	git          func(string, ...string) string
	commit       func(string, string)
}

// Real worktrees share a throwaway local bare remote. No account, code
// host, build platform or production checkout is used.
func newDesktopTagPreviewFixture(t *testing.T, mode domain.TagBuildMode, services ...string) desktopTagPreviewFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "empty.gitconfig"))
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	a, scopes, tasks := tagJobManagerFixture(t, "preview")
	scope := scopes["preview"]
	config, manifest := tasks["preview"].config, tasks["preview"].manifest
	config.Groups = nil
	remote := filepath.Join(root, "remote.git")
	repo := filepath.Join(root, "base")
	localDocumentsGit(t, root, "init", "--bare", remote)
	localDocumentsGit(t, root, "init", "-b", "main", repo)
	git := func(dir string, args ...string) string {
		t.Helper()
		return localDocumentsGit(t, dir, args...)
	}
	commit := func(dir, name string) {
		t.Helper()
		writeLocalDocumentsFixture(t, dir, name, name+"\n")
		git(dir, "add", name)
		git(dir, "commit", "-m", name)
	}
	git(repo, "config", "user.email", "fixture@example.invalid")
	git(repo, "config", "user.name", "Tag Fixture")
	git(repo, "remote", "add", "origin", remote)
	commit(repo, "base.txt")
	base := git(repo, "rev-parse", "HEAD")
	git(repo, "tag", "-a", "1.2.3.beta-1", "-m", "seed")
	commit(repo, "staging.txt")
	git(repo, "push", "origin", "HEAD:refs/heads/staging", "refs/tags/1.2.3.beta-1")
	config.Repositories = []domain.RepositoryConfig{{ID: "repo", Name: "Project", RootPath: repo, GitCommonDirectory: filepath.Join(repo, ".git")}}
	config.Services = nil
	var keys []string
	for _, id := range services {
		branch := "feature/" + id
		path := filepath.Join(scope.TaskPath, id)
		git(repo, "worktree", "add", "-b", branch, path, base)
		commit(path, id+".txt")
		module := domain.ServiceModuleConfig{ID: "default", Name: "default", Strategy: domain.WorkspaceStandardWorktree, TagEnabled: true, TagMode: mode}
		config.Services = append(config.Services, domain.ServiceConfig{ID: id, RepositoryID: "repo", DisplayName: id, MasterBranch: "origin/main", TestTagBaselineRef: "origin/staging", Enabled: true, DevelopmentTool: domain.DevelopmentToolIntelliJIdea, Modules: []domain.ServiceModuleConfig{module}})
		w := domain.ServiceWorkspace{
			RepositoryID: "repo", RepositoryPath: repo, ServiceName: id, WorktreePath: path, GroupServiceID: id,
			ModuleID: module.ID, ModuleName: module.Name, Strategy: module.Strategy, ModuleSource: domain.TaskModuleConfigured,
			DevelopmentTool: domain.DevelopmentToolIntelliJIdea, Health: domain.WorkspaceReady, Branch: branch, PushRemote: "origin",
			TagEnabled: true, TagMode: module.TagMode, TagMessagePrefix: "test",
		}
		if mode == domain.TagBuildMergeToTargetBranch {
			target := "origin/staging"
			w.TagTargetRef = &target
		}
		manifest.Services = append(manifest.Services, w)
		keys = append(keys, id+":default")
	}
	if err := a.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	if err := a.Manifests.Save(scope.TaskPath, manifest); err != nil {
		t.Fatal(err)
	}
	config, err := a.Config.Load()
	if err != nil {
		t.Fatal(err)
	}
	scope.ConfigIdentity = configTagIdentity(config)
	a.tagJobManager().openTask = func(c domain.AppConfig, id string) (tagTaskRunner, error) { return a.gitTagService(c).OpenTagTask(id) }
	return desktopTagPreviewFixture{a, scope, manifest, keys, repo, remote, git, commit}
}

func (f desktopTagPreviewFixture) submit(ctx context.Context, id string, selection []string) (TagJobSnapshot, error) {
	return f.app.StartTagJob(ctx, f.scope, Action{Kind: "tag.build", TaskID: f.scope.TaskID, Payload: map[string]any{"selectionKeys": selection, "batch": true, "preflightId": id}})
}

func (f desktopTagPreviewFixture) run(t *testing.T, ctx context.Context, plan TagBatchPreview) TagJobSnapshot {
	t.Helper()
	initial, err := f.submit(ctx, plan.ID, f.keys)
	if err != nil || initial.BatchID != plan.ID {
		t.Fatalf("submit: %+v %v", initial, err)
	}
	var final TagJobSnapshot
	err = f.app.WatchTagJob(ctx, f.scope, initial.ID, 0, func(next TagJobSnapshot) { final = next })
	if err != nil || final.Busy || len(final.Items) != len(f.keys) {
		t.Fatalf("watch: %+v %v", final, err)
	}
	return final
}

func TestDesktopTagBatchSiblingBranchesShareTagNamesAndNarrowFetch(t *testing.T) {
	f := newDesktopTagPreviewFixture(t, domain.TagBuildCurrentBranch, "api", "worker", "queue")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// A version already exists on an unrelated commit. The three branches
	// can only see beta-1 in their history and have no tracking refspec.
	f.git(f.repo, "tag", "-a", "1.2.3.beta-2", "-m", "other")
	f.git(f.repo, "push", "origin", "refs/tags/1.2.3.beta-2")
	f.git(f.repo, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/staging:refs/remotes/origin/staging")
	original := f.git(f.remote, "show-ref")
	preview, err := f.app.PreviewTagBatch(ctx, f.scope, f.keys, "")
	if err != nil || !preview.Ready || len(preview.Items) != 3 || f.git(f.remote, "show-ref") != original {
		t.Fatalf("preview %+v %v", preview, err)
	}
	result := f.run(t, ctx, preview)
	for i, want := range []string{"1.2.3.beta-3", "1.2.3.beta-4", "1.2.3.beta-5"} {
		record := result.Items[i].Record
		if preview.Items[i].EstimatedTag != want || record == nil || record.Tag != want || record.State != "SUCCESS" {
			t.Fatalf("want %s, got %+v, %+v, %s", want, preview.Items[i], record, result.Error)
		}
		w := f.manifest.Services[i]
		if f.git(f.remote, "rev-parse", "refs/tags/"+want+"^{commit}") != f.git(w.WorktreePath, "rev-parse", "HEAD") ||
			f.git(w.WorktreePath, "config", "branch."+w.Branch+".remote") != "origin" ||
			f.git(w.WorktreePath, "config", "branch."+w.Branch+".merge") != "refs/heads/"+w.Branch {
			t.Fatalf("incorrect branch or upstream for %s", want)
		}
	}
}

func TestDesktopTagBatchSharedNamesAcrossCheckoutsAndRemotes(t *testing.T) {
	for _, independent := range []bool{false, true} {
		name := "two-remotes-one-repository"
		if independent {
			name = "two-clones-one-remote"
		}
		t.Run(name, func(t *testing.T) {
			f := newDesktopTagPreviewFixture(t, domain.TagBuildCurrentBranch, "api", "worker")
			worker := &f.manifest.Services[1]
			other := f.remote
			const occupied = "1.2.3.beta-2"
			if independent {
				// The second checkout has an unpushed tag on its own commit.
				clone := filepath.Join(f.scope.TaskPath, "separate-worker")
				f.git(f.scope.TaskPath, "clone", "-b", "staging", f.remote, clone)
				f.git(clone, "config", "user.name", "Tag Fixture")
				f.git(clone, "config", "user.email", "fixture@example.invalid")
				f.git(clone, "checkout", "-b", worker.Branch, "1.2.3.beta-1^{commit}")
				f.commit(clone, "local.txt")
				f.git(clone, "tag", occupied)
				origin := f.git(clone, "remote", "get-url", "origin")
				worker.WorktreePath, worker.OriginURL, worker.Strategy = clone, &origin, domain.WorkspaceIndependentClone
			} else {
				// Only the final fetch makes this name visible to the first item.
				other = filepath.Join(filepath.Dir(f.remote), "second.git")
				f.git(f.repo, "clone", "--bare", f.remote, other)
				f.git(other, "tag", occupied, "1.2.3.beta-1^{commit}")
				f.git(f.repo, "remote", "add", "second", other)
				worker.PushRemote = "second"
			}
			if err := f.app.Manifests.Save(f.scope.TaskPath, f.manifest); err != nil {
				t.Fatal(err)
			}
			firstRefs, secondRefs := f.git(f.remote, "show-ref"), f.git(other, "show-ref")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			preview, err := f.app.PreviewTagBatch(ctx, f.scope, f.keys, "")
			if err != nil || !preview.Ready || len(preview.Items) != 2 || f.git(f.remote, "show-ref") != firstRefs || f.git(other, "show-ref") != secondRefs {
				t.Fatalf("preview changed remote refs or failed: %+v, %v", preview, err)
			}
			result := f.run(t, ctx, preview)
			for i, want := range []string{"1.2.3.beta-3", "1.2.3.beta-4"} {
				row := result.Items[i].Record
				if preview.Items[i].EstimatedTag != want || row == nil || row.State != "SUCCESS" || row.Tag != want {
					t.Fatalf("expected %s, preview %+v result %+v, %s", want, preview.Items[i], row, result.Error)
				}
				remote := []string{f.remote, other}[i]
				if f.git(remote, "rev-parse", "refs/tags/"+want+"^{commit}") != f.git(f.manifest.Services[i].WorktreePath, "rev-parse", "HEAD") {
					t.Fatalf("wrong commit for %s", want)
				}
			}
			if independent && f.git(worker.WorktreePath, "rev-parse", "refs/tags/"+occupied) != f.git(worker.WorktreePath, "rev-parse", "HEAD") {
				t.Fatal("local-only tag changed")
			}
		})
	}
}

func TestDesktopTagBatchAncestorPreservesApprovedVersionLine(t *testing.T) {
	// beta-only histories select the line with the newest tag creation time.
	// The ancestor's tag is created last, after the descendant was previewed.
	t.Setenv("GIT_COMMITTER_DATE", "2025-01-01T10:00:00Z")
	f := newDesktopTagPreviewFixture(t, domain.TagBuildCurrentBranch, "api", "worker")
	ancestor, descendant := f.manifest.Services[0], f.manifest.Services[1]
	t.Setenv("GIT_COMMITTER_DATE", "2025-01-02T10:00:00Z")
	f.git(descendant.WorktreePath, "merge", "--no-edit", ancestor.Branch)
	f.git(descendant.WorktreePath, "tag", "-a", "1.3.1.beta-1", "-m", "worker")
	f.git(f.repo, "push", "origin", "refs/tags/1.3.1.beta-1")
	t.Setenv("GIT_COMMITTER_DATE", "2025-01-03T10:00:00Z")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	preview, err := f.app.PreviewTagBatch(ctx, f.scope, f.keys, "")
	if err != nil || !preview.Ready || len(preview.Items) != 2 {
		t.Fatalf("preview %+v: %v", preview, err)
	}
	result := f.run(t, ctx, preview)
	for i, want := range []string{"1.2.3.beta-2", "1.3.1.beta-2"} {
		record := result.Items[i].Record
		if preview.Items[i].EstimatedTag != want || record == nil || record.Tag != want || record.State != "SUCCESS" {
			t.Fatalf("expected %s before and after the ancestor push, got %+v / %+v (%s)", want, preview.Items[i], record, result.Error)
		}
	}
}

func TestDesktopTagBatchPinnedPreview(t *testing.T) {
	f := newDesktopTagPreviewFixture(t, domain.TagBuildMergeToTargetBranch, "api", "worker")
	a, scope, manifest, keys := f.app, f.scope, f.manifest, f.keys
	repo, remote, git, commit := f.repo, f.remote, f.git, f.commit
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	original := git(remote, "show-ref")
	previewBatch := func() TagBatchPreview {
		t.Helper()
		worktrees := git(repo, "worktree", "list", "--porcelain")
		plan, err := a.PreviewTagBatch(ctx, scope, keys, "")
		if err != nil || !plan.Ready || plan.ID == "" || len(plan.Items) != len(keys) {
			t.Fatalf("preview %+v: %v", plan, err)
		}
		for i, item := range plan.Items {
			if item.SelectionKey != keys[i] || item.EstimatedTag == "" || item.SourceSHA == "" || item.Target != "staging" || item.MergeMode != "MERGE_COMMIT" || item.Worktree != "" {
				t.Fatalf("preview %d: %+v", i, item)
			}
		}
		if refs := git(remote, "show-ref"); refs != original {
			t.Fatalf("preview changed remote refs: %s", refs)
		}
		if after := git(repo, "worktree", "list", "--porcelain"); after != worktrees {
			t.Fatalf("preview changed checkouts: %s -> %s", worktrees, after)
		}
		return plan
	}
	preview := previewBatch()
	if _, err := f.submit(ctx, "", keys); err == nil {
		t.Fatal("allowed unapproved batch")
	}
	if _, err := f.submit(ctx, preview.ID, keys[:1]); err == nil {
		t.Fatal("changed selection accepted")
	}
	commit(manifest.Services[1].WorktreePath, "changed.txt")
	stale := f.run(t, ctx, preview)
	if stale.Error == "" || git(remote, "show-ref") != original || slices.ContainsFunc(stale.Items, func(item TagJobItem) bool { return item.Record != nil }) {
		t.Fatalf("stale second module allowed a write or left a queued row: %+v", stale)
	}
	ready := previewBatch()
	if ready.Items[0].EstimatedTag != "1.2.3.beta-2" || ready.Items[1].EstimatedTag != "1.2.3.beta-3" {
		t.Fatalf("same-repository estimates: %+v", ready.Items)
	}
	// Cause staging of the second journal to fail after the first is durable.
	// No request can be resumed until the whole plan was registered.
	data, err := os.ReadFile(filepath.Join(scope.Home, "tag-preflights", ready.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var plan delivery.TagBatchPreflight
	if err := json.Unmarshal(data, &plan); err != nil || len(plan.Items) != 2 {
		t.Fatalf("read preflight: %v", err)
	}
	journal := func(i int) string {
		return filepath.Join(scope.TaskPath, "tag-operations", plan.Items[i].OperationID+".json")
	}
	if err := os.MkdirAll(journal(1), 0o755); err != nil {
		t.Fatal(err)
	}
	failed := f.run(t, ctx, ready)
	if failed.Error == "" || git(remote, "show-ref") != original {
		t.Fatalf("incomplete batch registration started a push: %+v", failed)
	}
	if _, err := os.Stat(journal(0)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unstarted journal still visible: %v", err)
	}
	if err := os.Remove(journal(1)); err != nil {
		t.Fatal(err)
	}
	result := f.run(t, ctx, ready)
	for i, item := range result.Items {
		if item.Phase != TagJobPhaseCompleted || item.Record == nil || item.Record.Tag == "" || item.Record.BatchID != ready.ID {
			t.Fatalf("approved operation failed: %+v %s", item, result.Error)
		}
		if item.Record.Tag != ready.Items[i].EstimatedTag {
			t.Fatalf("preview %s, pushed %s", ready.Items[i].EstimatedTag, item.Record.Tag)
		}
		if got := git(manifest.Services[i].WorktreePath, "rev-parse", "--abbrev-ref", "@{upstream}"); got != "origin/"+manifest.Services[i].Branch {
			t.Fatalf("wrong tracking branch: %s", got)
		}
		git(remote, "rev-parse", "--verify", "refs/tags/"+item.Record.Tag)
	}
	files := git(remote, "ls-tree", "-r", "--name-only", "refs/heads/staging")
	for _, want := range []string{"api.txt", "worker.txt", "changed.txt", "staging.txt"} {
		if !strings.Contains(files, want) {
			t.Fatalf("missing %s in merged target: %s", want, files)
		}
	}
	if _, err := f.submit(ctx, ready.ID, keys); err == nil {
		t.Fatal("same plan consumed twice")
	}

	// Both workspaces now touch the same line. The conflict must be
	// resolved inside the second temporary checkout, never in either task.
	for _, w := range manifest.Services {
		writeLocalDocumentsFixture(t, w.WorktreePath, "base.txt", w.ServiceName+"\n")
		git(w.WorktreePath, "commit", "-am", "change "+w.ServiceName)
	}
	before := git(remote, "show-ref")
	conflict, err := a.PreviewTagBatch(ctx, scope, keys, "")
	if err != nil || conflict.Ready || len(conflict.Items) != 2 || conflict.Items[0].Error != "" ||
		conflict.Items[1].Worktree == "" || !slices.Contains(conflict.Items[1].ConflictFiles, "base.txt") {
		t.Fatalf("missing conflict: %+v %v", conflict, err)
	}
	if _, err := f.submit(ctx, conflict.ID, keys); err == nil {
		t.Fatal("accepted an unresolved conflict")
	}
	isolated := conflict.Items[1].Worktree
	for _, w := range manifest.Services {
		if isolated == w.WorktreePath || git(w.WorktreePath, "status", "--porcelain") != "" {
			t.Fatalf("modified a task workspace: %s", w.WorktreePath)
		}
	}
	writeLocalDocumentsFixture(t, isolated, "base.txt", "resolved\n")
	git(isolated, "add", "base.txt")
	resolved, err := a.PreviewTagBatch(ctx, scope, keys, conflict.ID)
	if err != nil || !resolved.Ready || resolved.ID != conflict.ID || git(remote, "show-ref") != before {
		t.Fatalf("recheck did not preserve isolation and plan identity: %+v %v", resolved, err)
	}
	completed := f.run(t, ctx, resolved)
	if completed.Error != "" || git(remote, "show", "refs/heads/staging:base.txt") != "resolved" {
		t.Fatalf("resolution was not used: %+v", completed)
	}
	if _, err := os.Stat(isolated); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("verified temporary worktree not removed: %v", err)
	}
}

type tagDependencyTestTask struct {
	*tagJobFakeTask
	firstID string
}

func (f *tagDependencyTestTask) Plan(ctx context.Context, key, id, batch string) (delivery.TagTaskItem, error) {
	item, err := f.tagJobFakeTask.Plan(ctx, key, id, batch)
	switch key {
	case "first":
		f.firstID = item.Operation.OperationID
	case "second":
		item.DependsOn = []string{f.firstID}
	}
	return item, err
}

func TestDesktopTagBatchDependencyWaitsWithoutBlockingIndependentWork(t *testing.T) {
	a, scopes, tasks := tagJobManagerFixture(t, "holder", "batch")
	holder, batch := tasks["holder"], tasks["batch"]
	holder.resources["busy"] = []string{"shared"}
	holder.releases["busy"] = make(chan struct{})
	batch.resources["first"] = []string{"shared", "remote"}
	batch.resources["second"] = []string{"remote"}
	batch.resources["other"] = []string{"independent"}
	batch.releases["first"] = make(chan struct{})
	a.tagJobManager().openTask = func(_ domain.AppConfig, id string) (tagTaskRunner, error) {
		if id == "batch" {
			return &tagDependencyTestTask{tagJobFakeTask: batch}, nil
		}
		return holder, nil
	}
	lock := startTagFixture(t, a, scopes["holder"], "busy")
	receiveTagStart(t, holder)
	job := startTagFixture(t, a, scopes["batch"], "first", "second", "other")
	if got := receiveTagStart(t, batch); got != "tag.build:other" {
		t.Fatalf("expected independent work to start first, got %s", got)
	}
	snap, err := a.TagJobSnapshot(context.Background(), scopes["batch"])
	if err != nil || !snap.Items[0].Queued || !snap.Items[1].Queued {
		t.Fatalf("dependent work started before its predecessor: %+v %v", snap, err)
	}
	close(holder.releases["busy"])
	if got := receiveTagStart(t, batch); got != "tag.build:first" {
		t.Fatalf("unexpected order: %s", got)
	}
	close(batch.releases["first"])
	if got := receiveTagStart(t, batch); got != "tag.build:second" {
		t.Fatalf("unexpected order: %s", got)
	}
	waitTagJob(t, a, scopes["holder"], lock.ID)
	waitTagJob(t, a, scopes["batch"], job.ID)
}
