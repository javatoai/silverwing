package delivery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/process"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

func TestTagPeerRefsSurviveBranchSwitchButWritesStillRequireOriginalBranch(t *testing.T) {
	task, git := tagProgressTaskFixture(t)
	peer := task.task.manifest.Services[0]
	peer.Branch = "feature/approved"
	// The fake Git repository now has feature/synthetic checked out.
	ctx := context.Background()
	path, err := task.peerTagRepository(ctx, peer, canonicalPath(git.common))
	if err != nil || !samePath(path, filepath.Dir(git.common)) {
		t.Fatalf("reading shared tag refs depended on another checkout's branch: %q, %v", path, err)
	}
	if _, err := task.service.validateForMutation(ctx, task.task, peer); err == nil || !strings.Contains(err.Error(), "分支与任务记录不一致") {
		t.Fatalf("write accepted on the wrong branch: %v", err)
	}
	if _, err := task.peerTagRepository(ctx, peer, canonicalPath(filepath.Join(git.common, "other"))); err == nil || !strings.Contains(err.Error(), "Git 身份已变化") {
		t.Fatalf("peer repository identity changed: %v", err)
	}
}

func TestTagQueueSharesEndpointAcrossSingleRetryAndPreflight(t *testing.T) {
	task, git := tagProgressTaskFixture(t)
	// The single job uses a relative URL and the approved batch a different
	// worktree with an absolute URL for the same bare repository.
	remote := filepath.Join(filepath.Dir(task.task.config.Repositories[0].RootPath), "server.git")
	if err := os.Mkdir(remote, 0700); err != nil {
		t.Fatal(err)
	}
	git.common, git.remoteURL = remote, "../server.git"
	item, err := task.Plan(t.Context(), "service:module", "", "")
	if err != nil || item.planFailure != nil {
		t.Fatalf("plan single: %+v, %v", item, err)
	}
	if err := task.service.store.save(t.Context(), task.task.directory, item.Operation); err != nil {
		t.Fatal(err)
	}
	retry, err := task.Plan(t.Context(), "", item.Operation.OperationID, "")
	if err != nil || retry.planFailure != nil {
		t.Fatalf("plan retry: %+v, %v", retry, err)
	}
	git.remoteURL = remote
	key, err := task.service.tagWriteEndpointKey(t.Context(), t.TempDir(), "origin")
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range []TagTaskItem{item, retry} {
		if !slices.Contains(job.Resources, "tag-remote:"+key) {
			t.Fatalf("queue key differs from approved batch %s: %v", key, job.Resources)
		}
	}
	task.task.manifest.Services[0].Strategy = domain.WorkspaceIndependentClone
	git.remoteURL = "../server.git"
	clone, err := task.Plan(t.Context(), "service:module", "", "")
	if err != nil || clone.planFailure != nil || slices.Contains(clone.Resources, "tag-remote:"+key) {
		t.Fatalf("independent clone inherited the main checkout's relative remote: %+v, %v", clone, err)
	}
}

func TestTagPreflightQueueUsesVerifiedRemoteAndPreviewOrder(t *testing.T) {
	b := ApprovedTagBatch{plan: TagBatchPreflight{Items: []TagBatchPreflightItem{
		{OperationID: "first", Pins: tagPlanPins{RemoteKey: "shared", Repository: "clone-a"}},
		{OperationID: "independent", Pins: tagPlanPins{RemoteKey: "other", Repository: "clone-b"}},
		{OperationID: "last", Pins: tagPlanPins{RemoteKey: "shared", Repository: "clone-c"}},
	}}}
	a := TagTaskItem{Resources: []string{"remote:../server.git"}}
	c := TagTaskItem{Resources: []string{"remote:../../server.git"}}
	b.applyQueueConstraints(&a, 0)
	b.applyQueueConstraints(&c, 2)
	if len(a.Resources) != 2 || len(c.Resources) != 2 || a.Resources[1] != "tag-remote:shared" || a.Resources[1] != c.Resources[1] {
		t.Fatalf("different paths to the same remote should be serialized: %v / %v", a.Resources, c.Resources)
	}
	if !reflect.DeepEqual(c.DependsOn, []string{"first"}) || len(b.plan.Items[2].DependsOn) != 0 {
		t.Fatalf("queue order should preserve independent branch semantics: %v / %v", c.DependsOn, b.plan.Items[2].DependsOn)
	}
	// A shared checkout bridges the remote of the first and final jobs.
	b.plan.Items = append(b.plan.Items, TagBatchPreflightItem{OperationID: "bridge", Pins: tagPlanPins{RemoteKey: "second", Repository: "clone-c"}})
	last := TagTaskItem{}
	b.applyQueueConstraints(&last, 3)
	if !slices.Equal(last.DependsOn, []string{"first", "last"}) {
		t.Fatalf("missed a predecessor sharing tags through another checkout: %v", last.DependsOn)
	}
}

type tagWorkflowFakeGit struct {
	mu                                                         sync.Mutex
	worktree, common, remoteURL, pushURL, ignoredFile          string
	dirty, localTag, remoteTag, failPush, failRemote, conflict bool
	commands                                                   []string
}

func (g *tagWorkflowFakeGit) CommonDirectory(string) (string, error) { return g.common, nil }
func (g *tagWorkflowFakeGit) RunContext(ctx context.Context, _ string, _ time.Duration, _, _ bool, args ...string) (process.Result, error) {
	if err := ctx.Err(); err != nil {
		return process.Result{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	cmd := strings.Join(args, " ")
	g.commands = append(g.commands, cmd)
	result := process.Result{ExitCode: 0}
	switch {
	case cmd == "branch --show-current":
		result.Stdout = "feature/synthetic"
	case cmd == "rev-parse --show-toplevel":
		result.Stdout = g.worktree
	case strings.Contains(cmd, "--git-common-dir"):
		result.Stdout = g.common
	case cmd == "rev-parse --absolute-git-dir":
		result.Stdout = g.common
	case args[0] == "status":
		if g.dirty {
			result.Stdout = " M synthetic.go\n"
		}
	case args[0] == "fetch":
	case args[0] == "merge-base":
		result.ExitCode = 1
	case args[0] == "-c", args[0] == "worktree":
	case args[0] == "merge":
		if g.conflict && strings.Contains(cmd, "--no-commit") {
			result.ExitCode = 1
		}
	case args[0] == "diff":
		if g.conflict && strings.Contains(cmd, "--diff-filter=U") {
			result.Stdout = "synthetic.go\n"
		}
	case cmd == "remote get-url origin", cmd == "remote get-url -- origin", cmd == "remote get-url --push --all -- origin":
		if g.failRemote {
			return result, errors.New("synthetic repository is unavailable")
		}
		result.Stdout = "https://example.invalid/team/synthetic.git"
		if g.remoteURL != "" {
			result.Stdout = g.remoteURL
		}
		if strings.Contains(cmd, "--push") && g.pushURL != "" {
			result.Stdout = g.pushURL
		}
	case args[0] == "log":
		result.Stdout = "abcd synthetic commit\n"
	case args[0] == "for-each-ref":
		result.Stdout = "1 1.2.3.beta-1\n"
	case args[0] == "ls-files":
		result.Stdout = g.ignoredFile
	case args[0] == "rev-parse" && strings.Contains(cmd, "origin/feature/synthetic"):
		result.ExitCode = 1
	case args[0] == "rev-parse" && strings.Contains(cmd, "refs/tags/"):
		if g.localTag {
			result.Stdout = "synthetic-sha"
		} else {
			result.ExitCode = 1
		}
	case args[0] == "rev-parse":
		result.Stdout = "synthetic-sha"
	case args[0] == "tag":
		g.localTag = true
	case args[0] == "ls-remote":
		if g.remoteTag {
			result.Stdout = "synthetic-sha\trefs/tags/1.2.3.beta-2\n"
		}
	case args[0] == "push":
		if strings.Contains(cmd, "refs/tags/") {
			if g.failPush {
				result.ExitCode = 1
				result.Stderr = "synthetic push failure to https://user:fixture-secret@example.invalid/team/synthetic.git"
			} else {
				g.remoteTag = true
			}
		}
	default:
		return process.Result{}, errors.New("unexpected synthetic Git command: " + cmd)
	}
	return result, nil
}

func TestTagJobMergeWorkflowStagesAndTypedConflict(t *testing.T) {
	for _, scenario := range []string{"merge", "conflict", "retained"} {
		t.Run(scenario, func(t *testing.T) {
			task, git := tagProgressTaskFixture(t)
			git.conflict = scenario == "conflict"
			if scenario == "retained" {
				git.ignoredFile = "ignored-test-output\x00"
			}
			target := "origin/synthetic-integration"
			task.task.manifest.Services[0].TagMode = domain.TagBuildMergeToTargetBranch
			task.task.manifest.Services[0].TagTargetRef = &target
			item, err := task.Plan(context.Background(), "service:module", "", "batch")
			if err != nil {
				t.Fatal(err)
			}
			var phases []string
			failure := ""
			operation, _, err := task.Run(context.Background(), "tag.build", item, func(event TagProgress) {
				if event.Phase != "" {
					phases = append(phases, event.Phase)
				}
				if event.FailureKind != "" {
					failure = event.FailureKind
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			if git.conflict {
				if failure != "conflict" || operation.State != domain.TagOperationConflict || len(operation.ConflictFiles) != 1 {
					t.Fatalf("conflict was not typed and persisted: %+v %s", operation, failure)
				}
				return
			}
			want := []string{"checking", "pushing-source", "merging", "pushing-target", "creating-tag", "pushing-tag", "completed"}
			if operation.State != domain.TagOperationSuccess || !reflect.DeepEqual(phases, want) {
				t.Fatalf("merge stages mismatch: %v %+v", phases, operation)
			}
			if scenario == "retained" && operation.PreflightWorktree == "" {
				t.Fatal("successful Tag lost the retained worktree location")
			}
		})
	}
}

func TestTagJobRemoteReadFailureKeepsInitialItemAndFailsWithoutGitWrites(t *testing.T) {
	task, git := tagProgressTaskFixture(t)
	git.failRemote = true
	item, err := task.Plan(context.Background(), "service:module", "", "batch")
	if err != nil || item.Operation.OperationID == "" {
		t.Fatalf("one repository read rejected the entire selection: %v", err)
	}
	operation, _, err := task.Run(context.Background(), "tag.build", item, nil)
	if err == nil || operation.State != domain.TagOperationFailed || operation.OperationID != item.Operation.OperationID {
		t.Fatalf("preflight failure lost its stable record: %+v %v", operation, err)
	}
	stored, readErr := task.service.store.load(task.Directory(), operation.OperationID)
	if readErr != nil || stored.State != domain.TagOperationFailed {
		t.Fatal("failed item was not persisted")
	}
	if len(git.commands) != 1 || git.commands[0] != "remote get-url origin" {
		t.Fatalf("unavailable repository reached a mutation: %v", git.commands)
	}
}

func TestLegacyTagBuildRechecksWriteEndpointBeforeSourcePush(t *testing.T) {
	for _, drift := range []bool{false, true} {
		t.Run(map[bool]string{false: "initial-mismatch", true: "after-preflight"}[drift], func(t *testing.T) {
			task, git := tagProgressTaskFixture(t)
			redirect := "https://example.invalid:444/team/synthetic.git"
			if !drift {
				git.pushURL = redirect
			}
			item, err := task.Plan(context.Background(), "service:module", "", "batch")
			if err != nil {
				t.Fatal(err)
			}
			operation, _, err := task.Run(context.Background(), "tag.build", item, func(event TagProgress) {
				if drift && event.Phase == "pushing-source" {
					git.pushURL = redirect
				}
			})
			if err != nil || operation.State != domain.TagOperationFailed || !strings.Contains(value(operation.Message), "同一个远端") {
				t.Fatalf("legacy build did not reject the write address: %+v %v", operation, err)
			}
			for _, command := range git.commands {
				if strings.HasPrefix(command, "push ") || strings.HasPrefix(command, "tag ") {
					t.Fatalf("legacy build reached a write: %s", command)
				}
			}
		})
	}
}

func TestLegacyTagPartialRetryUsesOriginalEndpoint(t *testing.T) {
	ctx := context.Background()
	task, git := tagProgressTaskFixture(t)
	git.failPush = true
	item, err := task.Plan(ctx, "service:module", "", "batch")
	if err != nil {
		t.Fatal(err)
	}
	op, _, err := task.Run(ctx, "tag.build", item, nil)
	if err != nil || op.State != domain.TagOperationPartial || op.WriteEndpoint == nil {
		t.Fatalf("original write endpoint was not journaled with the partial operation: %+v %v", op, err)
	}
	git.failPush = false
	git.remoteURL = "https://example.invalid/team/another.git"
	before := len(git.commands)
	if _, err := task.service.resumePartial(ctx, task.task, op.OperationID); err == nil || !strings.Contains(err.Error(), "远端仓库配置已变化") {
		t.Fatal("partial retry accepted a different remote", err)
	}
	for _, command := range git.commands[before:] {
		if strings.HasPrefix(command, "push ") || strings.HasPrefix(command, "tag ") {
			t.Fatal("partial retry reached a Git write", command)
		}
	}
}

func tagProgressTaskFixture(t *testing.T) (*TagTask, *tagWorkflowFakeGit) {
	t.Helper()
	root := t.TempDir()
	taskRoot := filepath.Join(root, "tasks")
	directory := filepath.Join(taskRoot, "synthetic-task")
	worktree := filepath.Join(directory, "service")
	common := filepath.Join(root, "repository", ".git")
	for _, path := range []string{worktree, common} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := domain.DefaultAppConfig()
	config.TaskRoot = &taskRoot
	config.Repositories = []domain.RepositoryConfig{{ID: "repository", RootPath: filepath.Dir(common), GitCommonDirectory: common}}
	manifest := domain.DefaultTaskManifest()
	manifest.TaskDirectoryName = "synthetic-task"
	manifest.FolderName = "synthetic-task"
	manifest.Services = []domain.ServiceWorkspace{{RepositoryID: "repository", ServiceName: "synthetic", WorktreePath: worktree, Branch: "feature/synthetic", GroupServiceID: "service", ModuleID: "module", TagEnabled: true, TagMode: domain.TagBuildCurrentBranch, PushRemote: "origin"}}
	git := &tagWorkflowFakeGit{worktree: worktree, common: common}
	paths := storage.NewPaths(filepath.Join(root, "home"))
	service := &Service{git: git, paths: paths, locks: workspace.NewOperationLocks(paths.Locks)}
	return &TagTask{service: service, task: resolvedTask{config: config, directory: directory, manifest: manifest}}, git
}

func TestTagJobRealWorkflowProgressIsDurableAndSourceBytesStayOwned(t *testing.T) {
	task, git := tagProgressTaskFixture(t)
	item, err := task.Plan(context.Background(), "service:module", "", "synthetic-batch")
	if err != nil {
		t.Fatal(err)
	}
	var phases []string
	err = task.WithLock(func() error {
		operation, _, err := task.Run(context.Background(), "tag.build", item, func(event TagProgress) {
			if event.Phase != "" {
				phases = append(phases, event.Phase)
			}
			if event.Operation != nil {
				stored, readErr := task.service.store.load(task.Directory(), event.Operation.OperationID)
				if readErr != nil || !sameTagOperation(stored, *event.Operation) {
					t.Errorf("progress preceded durable write: %v", readErr)
				}
			}
		})
		if operation.OperationID != item.Operation.OperationID || operation.State != domain.TagOperationSuccess {
			t.Errorf("placeholder identity/result changed: %+v %v", operation, err)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"checking", "pushing-source", "creating-tag", "pushing-tag", "completed"}
	if !reflect.DeepEqual(phases, want) {
		t.Fatalf("actual workflow phases=%v", phases)
	}
	if !git.remoteTag {
		t.Fatal("synthetic remote push was not verified")
	}
	for _, cmd := range git.commands {
		if strings.HasPrefix(cmd, "push") && strings.Contains(cmd, "--force") {
			t.Fatal("remote write semantics expanded")
		}
	}
}

func TestTagJobTypedDirtyAndPartialResumeReuseExistingWorkflow(t *testing.T) {
	for _, dirty := range []bool{true, false} {
		t.Run(strings.ToUpper(map[bool]string{true: "dirty", false: "partial"}[dirty]), func(t *testing.T) {
			task, git := tagProgressTaskFixture(t)
			git.dirty, git.failPush = dirty, !dirty
			item, err := task.Plan(context.Background(), "service:module", "", "batch")
			if err != nil {
				t.Fatal(err)
			}
			kind := ""
			var operation domain.TagOperation
			err = task.WithLock(func() error {
				var runErr error
				operation, _, runErr = task.Run(context.Background(), "tag.build", item, func(event TagProgress) {
					if event.FailureKind != "" {
						kind = event.FailureKind
					}
				})
				return runErr
			})
			if err != nil {
				t.Fatal(err)
			}
			if dirty {
				if kind != "uncommitted" || operation.State != domain.TagOperationFailed || git.localTag {
					t.Fatal("dirty tree was not rejected before mutation")
				}
				return
			}
			if operation.State != domain.TagOperationPartial || operation.Tag == nil {
				t.Fatalf("partial result missing: %+v", operation)
			}
			if strings.Contains(value(operation.Message), "fixture-secret") {
				t.Fatal("failed push exposed a credential in the persisted operation")
			}
			git.failPush = false
			retry, err := task.Plan(context.Background(), "", operation.OperationID, "")
			if err != nil {
				t.Fatal(err)
			}
			err = task.WithLock(func() error {
				updated, _, err := task.Run(context.Background(), "tag.retry", retry, nil)
				if updated.State != domain.TagOperationSuccess || value(updated.Tag) != value(operation.Tag) {
					t.Error("partial retry did not recover the same tag")
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTagJobTransitionAndProbeCASKeepFieldOwnership(t *testing.T) {
	task, _ := tagProgressTaskFixture(t)
	item, err := task.Plan(context.Background(), "service:module", "", "batch")
	if err != nil {
		t.Fatal(err)
	}
	operation := item.Operation
	tag := "1.2.3.beta-2"
	operation.Tag = &tag
	operation.State = domain.TagOperationTagPushed
	if err := task.service.store.save(context.Background(), task.Directory(), operation); err != nil {
		t.Fatal(err)
	}
	stale := operation
	if err := task.service.transition(context.Background(), task.Directory(), &operation, domain.TagOperationSuccess, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	_, changed, err := task.service.store.updateIfUnchanged(context.Background(), task.Directory(), stale, func(current domain.TagOperation) domain.TagOperation {
		current.GenbuStatus.Build = domain.GenbuFailed
		return current
	})
	if err != nil || changed {
		t.Fatal("stale query overwrote a newer local phase")
	}
	_, changed, err = task.service.store.updateIfUnchanged(context.Background(), task.Directory(), operation, func(current domain.TagOperation) domain.TagOperation {
		current.GenbuStatus.Build = domain.GenbuBuilding
		return current
	})
	if err != nil || !changed {
		t.Fatal(err)
	}
	if err := task.service.transition(context.Background(), task.Directory(), &operation, domain.TagOperationSuccess, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if operation.GenbuStatus.Build != domain.GenbuBuilding {
		t.Fatal("local progress overwrote accepted Genbu status")
	}
}

func TestTagJobResourceAliasesUseOneRemoteLane(t *testing.T) {
	aliases := []string{"https://example.invalid/team/synthetic.git", "git@example.invalid:team/synthetic.git", "ssh://git@example.invalid/team/synthetic.git"}
	for _, alias := range aliases {
		if got := NormalizeTagRemote(alias); got != "example.invalid/team/synthetic" {
			t.Fatalf("unsafe alias identity %q", got)
		}
	}
}
