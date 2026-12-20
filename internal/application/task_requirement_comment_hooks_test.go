package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

func worktreeAppendFixture(t *testing.T) (*App, domain.AppConfig, domain.TaskManifest, string, *taskCommentFixtureRemote) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip(err)
	}
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	a, config, remote := taskCommentFixture(t)
	base := a.Paths.Home
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(base, "missing-git-config"))
	bare := filepath.Join(base, "seed.git")
	source := filepath.Join(base, "source")
	annualLocalGit(t, base, "init", "--bare", "--initial-branch=main", bare)
	annualLocalGit(t, base, "init", "--initial-branch=main", source)
	annualLocalGit(t, source, "commit", "--allow-empty", "-m", "seed")
	annualLocalGit(t, source, "remote", "add", "origin", bare)
	annualLocalGit(t, source, "push", "origin", "main")
	legacy := filepath.Join(base, "legacy-repository")
	annualLocalGit(t, base, "clone", bare, legacy)
	for _, repo := range []struct{ name, path string }{{"api", source}, {"legacy", legacy}} {
		config.Repositories = append(config.Repositories, domain.RepositoryConfig{
			ID: repo.name, Name: repo.name, RootPath: repo.path, GitCommonDirectory: filepath.Join(repo.path, ".git"),
		})
		config.Services = append(config.Services, domain.ServiceConfig{
			ID: repo.name, RepositoryID: repo.name, DisplayName: repo.name, Enabled: true,
			MasterBranch: "origin/main", TestTagBaselineRef: "origin/main", DevelopmentTool: domain.DevelopmentToolVisualStudioCode,
			Modules: []domain.ServiceModuleConfig{{ID: "default", Name: "default", Strategy: domain.WorkspaceStandardWorktree, TagMode: domain.TagBuildCurrentBranch}},
		})
	}
	if err := a.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	manifest := domain.DefaultTaskManifest()
	manifest.FolderName, manifest.TaskDirectoryName = "append-fixture", "append-fixture"
	manifest.CreatedAt, manifest.UpdatedAt = "2026-11-20T08:10:26Z", "2026-11-20T08:10:26Z"
	manifest.RequirementLink = taskCommentFixtureURL
	manifest.FeatureBranch = "feature/base"
	taskPath := filepath.Join(*config.TaskRoot, manifest.TaskDirectoryName)
	saveTaskCommentFixture(t, a, taskPath, manifest)
	return a, config, manifest, taskPath, remote
}

func TestTaskRequirementCommentSyncRunsAfterWorkspaceAppend(t *testing.T) {
	a, _, manifest, taskPath, remote := worktreeAppendFixture(t)
	firstAppendReturned := make(chan struct{})
	remote.afterWrite = func(ctx context.Context, write taskCommentFixtureWrite) error {
		saved, err := a.Manifests.Load(taskPath)
		if err != nil {
			return err
		}
		if branches := workspace.FormatTaskBranchInfo(saved, false); branches == "" || !strings.Contains(write.input.Body, branches) {
			return fmt.Errorf("comment did not reflect the persisted workspaces: %q vs %q", write.input.Body, branches)
		}
		if write.input.CommentID == "" {
			select {
			case <-firstAppendReturned:
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(5 * time.Second):
				return errors.New("workspace append waited for the comment reply")
			}
		}
		if strings.Contains(write.input.Body, "legacy：feature/legacy") {
			return context.DeadlineExceeded
		}
		return nil
	}
	a.StartTaskRequirementCommentSync()
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	appendAction := func(kind, service, module, branch string) Action {
		source := domain.TaskModuleConfigured
		if module != "default" {
			source = domain.TaskModuleTemporary
		}
		return Action{Kind: kind, TaskID: manifest.TaskDirectoryName, ServiceID: service, Payload: map[string]any{
			"modules": []workspace.TaskModuleSelection{{ID: module, Name: module, Strategy: domain.WorkspaceStandardWorktree,
				BaseRef: "origin/main", BaseRemote: "origin", TargetBranch: branch, Source: source, TagMode: domain.TagBuildCurrentBranch}},
		}}
	}
	if _, err := a.Dispatch(ctx, appendAction("task.services-add-preview", "api", "default", "feature/first")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Dispatch(ctx, appendAction("task.services-add", "unconfigured", "default", "feature/missing")); err == nil {
		t.Fatal("adding an unknown service unexpectedly succeeded")
	}
	if status := a.TaskRequirementCommentSyncStatus(taskPath, manifest.CreatedAt); status.State != "" {
		t.Fatalf("preview or failed append enqueued a comment: %+v", status)
	}
	if facts := deliveryFacts(t, a, manifest); len(facts) != 0 {
		t.Fatalf("preview or failed append recorded: %+v", facts)
	}
	var id string
	wantLines := []string{}
	for index, operation := range []struct{ kind, service, module, branch, commentState string }{
		{"task.services-add", "api", "default", "feature/first", "synced"},
		{"task.modules-add", "api", "follow-up", "feature/module", "synced"},
		{"workspace.add", "legacy", "default", "feature/legacy", "uncertain"},
	} {
		_, err := a.Dispatch(ctx, appendAction(operation.kind, operation.service, operation.module, operation.branch))
		if index == 0 {
			close(firstAppendReturned)
		}
		if err != nil {
			t.Fatalf("%s: %v", operation.kind, err)
		}
		status := awaitTaskCommentFixture(t, a, taskPath, manifest.CreatedAt, "synced", "uncertain", "conflict", "failed")
		if status.State != operation.commentState || status.CommentID == "" || (status.State == "uncertain" && status.Message == "") {
			t.Fatalf("%s did not synchronize its saved workspace: %+v", operation.kind, status)
		}
		wantLines = append(wantLines, operation.service+"："+operation.branch)
		facts := deliveryFacts(t, a, manifest)
		if len(facts) != index+1 || !strings.Contains(facts[index].Text, operation.branch) || !strings.Contains(facts[index].Text, "origin/main") {
			t.Fatalf("%s: expected one new workspace fact with base ref, got %+v", operation.kind, facts)
		}
		writes := remote.written()
		if len(writes) != index+1 || writes[index].id != status.CommentID || writes[index].input.CommentID != id ||
			!strings.Contains(writes[index].input.Body, strings.Join(wantLines, "\n")) || strings.Contains(writes[index].input.Body, "本地任务资料目录") {
			t.Fatalf("%s synchronized an unexpected comment: %+v", operation.kind, writes)
		}
		id = status.CommentID
	}
}

func TestTaskRequirementCommentSyncImportsAutomaticWorktreeChanges(t *testing.T) {
	a, owner, config := automaticWorktreeFixture(t, false)
	remote := a.taskRequirementCommentClient.(*taskCommentFixtureRemote)
	other, otherPath := savedTaskCommentFixture(t, a, config, "unrelated-task")
	// The headless worker shares the profile files with the desktop and has no
	// Meegle client or access to its comment publisher.
	worker := &App{Paths: a.Paths, Config: a.Config, Manifests: a.Manifests, Runner: a.Runner}
	appendService := func(service string) {
		t.Helper()
		report, err := worker.RequestWorktrees(t.Context(), WorktreeProposal{Location: TaskLocation{TaskID: owner.TaskID},
			Services: []string{service}, Wait: true, Timeout: 20 * time.Second})
		if err != nil || len(report.Results) != 1 || !report.Results[0].CanEdit {
			t.Fatalf("worktree append did not finish: %+v, %v", report, err)
		}
	}
	appendService("api")
	if worker.taskRequirementComments != nil || len(remote.written()) != 0 {
		t.Fatal("the headless worker activated the comment publisher")
	}
	a.StartTaskRequirementCommentSync()
	first := awaitTaskCommentFixture(t, a, owner.Path, owner.CreatedAt, "synced")
	if first.CommentID == "" || first.Revision != 1 || a.TaskRequirementCommentSyncStatus(otherPath, other.CreatedAt).State != "" {
		t.Fatalf("startup did not import only the affected task: %+v", first)
	}

	appendService("legacy")
	// An inbox event can arrive after the user disables future approvals.
	config.WorktreeAutoApprove = false
	if err := a.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	a.NotifyWorktreeCommentChanges()
	latest := awaitTaskCommentRevision(t, a, owner.Path, owner.CreatedAt, 2)
	writes := remote.written()
	if latest.CommentID != first.CommentID || len(writes) != 2 || writes[1].input.CommentID != first.CommentID ||
		!strings.Contains(writes[1].input.Body, "api："+owner.Branch+"\nlegacy："+owner.Branch) {
		t.Fatalf("active desktop did not update the existing comment: status=%+v writes=%+v", latest, writes)
	}
	entries, err := os.ReadDir(a.WorktreeRequestDirectory())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), worktreeCommentUpdatePrefix) {
			t.Fatalf("accepted handoff remained in the inbox: %s", entry.Name())
		}
	}
}

func TestTaskRequirementCommentSyncRecoversAutomaticHandoffWithoutReceipt(t *testing.T) {
	a, config, remote := taskCommentFixture(t)
	manifest, path := savedTaskCommentFixture(t, a, config, "worker-interrupted")
	abandoned, abandonedPath := savedTaskCommentFixture(t, a, config, "worker-rolled-back")
	other, otherPath := savedTaskCommentFixture(t, a, config, "unrelated-task")
	ownerOf := func(manifest domain.TaskManifest, path string) WorktreeOwner {
		return (commandTask{ManifestEntry: storage.ManifestEntry{Path: path, Manifest: manifest}}).owner()
	}
	owner := ownerOf(manifest, path)
	request := WorktreeRequest{ID: "interrupted-fixture", ServiceID: "worker", ModuleID: "default"}
	marker := a.worktreeCommentUpdatePath(worktreeCommentUpdate{Owner: owner, RequestID: request.ID})
	if err := os.MkdirAll(a.WorktreeRequestDirectory(), 0o700); err != nil {
		t.Fatal(err)
	}
	locks := workspace.NewTaskOperationLocks(a.Paths)
	if err := locks.WithTask(abandonedPath, func() error {
		return a.stageWorktreeCommentChange(ownerOf(abandoned, abandonedPath), request, abandoned.Services)
	}); err != nil {
		t.Fatal(err)
	}
	if err := locks.WithTask(path, func() error {
		if err := a.stageWorktreeCommentChange(owner, request, manifest.Services); err != nil {
			return err
		}
		a.enqueueTaskRequirementComment(otherPath, other)
		a.StartTaskRequirementCommentSync()
		awaitTaskCommentRevision(t, a, otherPath, other.CreatedAt, 1)
		// Startup has scanned the inbox, but the automatic worker still holds
		// this task's lock. An unrelated task can continue publishing.
		if _, err := os.Stat(marker); err != nil || len(remote.written()) != 1 {
			t.Fatalf("handoff was consumed before the task lock released: %v, %+v", err, remote.written())
		}
		manifest.Services = append(manifest.Services, taskCommentFixtureService(path, "worker", "feature/recovered"))
		return a.Manifests.Save(path, manifest)
	}); err != nil {
		t.Fatal(err)
	}
	// The worker stopped after saving the task. No receipt or second inbox
	// event is delivered. The desktop retries the local handoff on its own.
	awaitTaskCommentRevision(t, a, path, manifest.CreatedAt, 1)
	writes := remote.written()
	if len(writes) != 2 || !strings.Contains(writes[1].input.Body, "worker：feature/recovered") ||
		a.TaskRequirementCommentSyncStatus(abandonedPath, abandoned.CreatedAt).State != "" {
		t.Fatalf("handoff did not distinguish committed and rolled-back worktrees: %+v", writes)
	}
}

func TestAutomaticWorktreeCommentHandoffFailureReturnsRequestForReview(t *testing.T) {
	a, owner, _ := automaticWorktreeFixture(t, false)
	var batch WorktreeBatch
	report, err := a.RequestWorktrees(t.Context(), WorktreeProposal{Location: TaskLocation{TaskID: owner.TaskID}, Services: []string{"api"},
		Launch: func(b WorktreeBatch) error { batch = b; return nil }})
	if err != nil || len(report.Pending) != 1 || !report.Pending[0].Automatic || batch.ID == "" {
		t.Fatalf("automatic request was not queued: %+v, %v", report, err)
	}
	marker := a.worktreeCommentUpdatePath(worktreeCommentUpdate{Owner: owner, RequestID: report.Pending[0].ID})
	if err := os.Mkdir(marker, 0o700); err != nil {
		t.Fatal(err)
	}
	worker := &App{Paths: a.Paths, Config: a.Config, Manifests: a.Manifests, Runner: a.Runner}
	if err := worker.processWorktreeBatch(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	rows, err := a.PendingWorktrees(t.Context(), owner)
	if err != nil || len(rows) != 1 || rows[0].ID != report.Pending[0].ID || rows[0].Automatic ||
		!strings.Contains(rows[0].ReviewReason, "保存需求评论同步任务失败") {
		t.Fatalf("local handoff failure was hidden from the original request: %+v, %v", rows, err)
	}
	manifest, err := a.Manifests.Load(owner.Path)
	if err != nil || len(manifest.Services) != 0 {
		t.Fatalf("failed handoff allowed an automatic append: %+v, %v", manifest.Services, err)
	}
}

func TestTaskRequirementCommentSyncUpdatesAfterModuleRecycleAndPartialRestore(t *testing.T) {
	a, _, manifest, path, remote := worktreeAppendFixture(t)
	a.directoryRecycler = &applicationFixtureRecycler{root: a.Paths.Home}
	ctx := t.Context()
	for _, service := range []string{"api", "legacy"} {
		selection := workspace.TaskModuleSelection{ID: "default", Name: "default", Strategy: domain.WorkspaceStandardWorktree,
			BaseRef: "origin/main", BaseRemote: "origin", TargetBranch: "feature/" + service, Source: domain.TaskModuleConfigured, TagMode: domain.TagBuildCurrentBranch}
		_, err := a.Dispatch(ctx, Action{Kind: "task.services-add", TaskID: manifest.TaskDirectoryName, ServiceID: service,
			Payload: map[string]any{"modules": []workspace.TaskModuleSelection{selection}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	current, err := a.Manifests.Load(path)
	if err != nil || len(current.Services) != 2 {
		t.Fatalf("unexpected fixture workspaces: %+v, %v", current.Services, err)
	}
	a.StartTaskRequirementCommentSync()
	first := awaitTaskCommentRevision(t, a, path, manifest.CreatedAt, 1)
	for i, item := range current.Services {
		request := Action{Kind: "workspace.remove-preview", TaskID: manifest.TaskDirectoryName, ServiceID: item.GroupServiceID,
			ModuleID: item.ModuleID, Path: item.WorktreePath}
		result, err := a.Dispatch(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		preview := result.Data.(workspace.WorkspaceModuleRemovalPreview)
		request.Kind = "workspace.remove"
		request.Payload = map[string]any{"preview": preview,
			"confirmation": workspace.WorkspaceModuleRemovalConfirmation{Fingerprint: preview.Fingerprint, AcknowledgeDataLoss: true}}
		if result, err := a.Dispatch(ctx, request); err != nil || !result.Data.(workspace.WorkspaceModuleRemovalResult).DirectoryRecycled {
			t.Fatalf("failed to recycle %s: %+v, %v", item.GroupServiceID, result, err)
		}
		awaitTaskCommentRevision(t, a, path, manifest.CreatedAt, uint64(i)+2)
	}
	writes := remote.written()
	if len(writes) != 3 || strings.Contains(writes[1].input.Body, "feature/api") || !strings.Contains(writes[1].input.Body, "feature/legacy") ||
		writes[2].input.CommentID != first.CommentID || writes[2].input.Body != emptyTaskRequirementComment {
		t.Fatalf("recycle did not remove stale branches from the original comment: %+v", writes)
	}
	firstPath := current.Services[0].WorktreePath
	if err := os.Rename(filepath.Join(a.Paths.Home, "fixture-recycle", filepath.Base(firstPath)), firstPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(current.Services[1].WorktreePath, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RestoreRecycledWorkspaces(ctx, NewTaskTarget(manifest.TaskDirectoryName, path)); err == nil || !strings.Contains(err.Error(), "已恢复 1 个") {
		t.Fatalf("fixture did not produce a partial restore: %v", err)
	}
	awaitTaskCommentRevision(t, a, path, manifest.CreatedAt, 4)
	writes = remote.written()
	if len(writes) != 4 || writes[3].input.CommentID != first.CommentID || !strings.Contains(writes[3].input.Body, "feature/api") ||
		strings.Contains(writes[3].input.Body, "feature/legacy") {
		t.Fatalf("partial restore did not sync only the committed workspace: %+v", writes)
	}
}

func TestTaskRequirementCommentSyncRunsAfterMaterialsRetry(t *testing.T) {
	a, config, remote := taskCommentFixture(t)
	manifest, path := savedTaskCommentFixture(t, a, config, "retry-materials")
	base, role := filepath.Join(a.Paths.Home, "materials"), "owned"
	created, err := domain.ParseSilverWingTime(manifest.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "requirements", fmt.Sprint(created.In(time.Local).Year()), "123-retry-materials")
	if err := os.MkdirAll(filepath.Join(root, role), 0700); err != nil {
		t.Fatal(err)
	}
	config.RequirementMaterialsRoot, config.RequirementMaterialsSubdirectory = &base, &role
	if err := a.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	a.StartTaskRequirementCommentSync()
	a.enqueueTaskRequirementComment(path, manifest)
	first := awaitTaskCommentFixture(t, a, path, manifest.CreatedAt, "synced")
	if first.CommentID == "" {
		t.Fatal("initial branch-only comment was not created")
	}
	result, err := a.RetryTaskMaterials(t.Context(), NewTaskTarget(manifest.TaskDirectoryName, path))
	if err != nil || result.Data.RequirementMaterials.Status != domain.MaterialsReady {
		t.Fatalf("materials retry failed: %+v, %v", result, err)
	}
	updated := awaitTaskCommentFixture(t, a, path, manifest.CreatedAt, "synced")
	writes := remote.written()
	if updated.CommentID != first.CommentID || len(writes) != 2 || writes[1].input.CommentID != first.CommentID ||
		!strings.Contains(writes[1].input.Body, "**本地任务资料目录**") || !strings.Contains(writes[1].input.Body, root) ||
		!strings.Contains(writes[1].input.Body, "api：feature/first") {
		t.Fatalf("materials retry did not update the existing comment with its visible path: %+v", writes)
	}
}
