package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/process"
)

func boundDocumentsMetadataTestScope(f *materialsGitFixture) MaterialsGitScope {
	return MaterialsGitScope{
		Home: f.service.Paths.Home, Root: f.seed, URL: f.remote, Branch: "master",
		RepositoryRole: domain.ProjectInstructionsRepositoryRole,
		RemoteName:     "origin",
		BindingID:      "0123456789abcdef0123456789abcdef",
	}
}

func documentsMetadataTestField(spec process.Spec) string {
	if slices.Contains(spec.Arguments, "--path-format=absolute") {
		return spec.Arguments[len(spec.Arguments)-1]
	}
	return ""
}

func TestBoundDocumentsSyncRetriesTemporaryMetadataReadFailure(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		beforeWrite bool
	}{
		{"checkout verification", "--git-common-dir", false},
		{"prewrite verification", "--show-toplevel", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMaterialsGitFixture(t, true)
			scope := boundDocumentsMetadataTestScope(f)
			reachedPhase := !tc.beforeWrite
			reads := 0
			f.service.Git.readCommand = func(ctx context.Context, spec process.Spec) (process.Result, error) {
				if reachedPhase && documentsMetadataTestField(spec) == tc.field {
					reads++
					if reads == 1 {
						return process.Result{ExitCode: 128, Stderr: "temporary metadata read failure"}, nil
					}
				}
				return f.service.Git.runProcess(ctx, spec)
			}

			status, err := f.service.Sync(context.Background(), scope, false, func(phase string) {
				if phase == "拉取并合并远端更新" {
					reachedPhase = true
				}
			})
			if err != nil || status.Paused || status.Error != "" || status.LastSuccess == "" || reads < 2 {
				t.Fatalf("temporary metadata failure interrupted sync: %+v, error=%v, reads=%d", status, err, reads)
			}
		})
	}
}

func TestBoundDocumentsSyncKeepsRetryingAfterUnreadableMetadata(t *testing.T) {
	absolutePath := t.TempDir()
	for _, tc := range []struct {
		name, reason string
		result       process.Result
	}{
		{"git failure", "temporary metadata read failure", process.Result{ExitCode: 128, Stderr: "temporary metadata read failure"}},
		{"empty output", "有效的绝对路径", process.Result{Stdout: " \r\n"}},
		{"relative output", "有效的绝对路径", process.Result{Stdout: ".git\n"}},
		{"multiline output", "有效的绝对路径", process.Result{Stdout: absolutePath + "\n" + absolutePath + "\n"}},
		{"NUL in output", "有效的绝对路径", process.Result{Stdout: absolutePath + "\x00invalid\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMaterialsGitFixture(t, true)
			scope := boundDocumentsMetadataTestScope(f)
			const field = "--git-common-dir"
			reads := 0
			f.service.Git.readCommand = func(ctx context.Context, spec process.Spec) (process.Result, error) {
				if documentsMetadataTestField(spec) == field {
					reads++
					return tc.result, nil
				}
				if documentsMetadataTestField(spec) == "" {
					t.Errorf("continued past unreadable metadata: %v", spec.Arguments)
					return process.Result{ExitCode: 128}, nil
				}
				return f.service.Git.runProcess(ctx, spec)
			}

			status, err := f.service.Sync(context.Background(), scope, false, nil)
			if err == nil || status.Paused || !strings.Contains(status.Error, field) || !strings.Contains(status.Error, tc.reason) || reads != 3 {
				t.Fatalf("unreadable metadata should permit another automatic sync: %+v, error=%v, reads=%d", status, err, reads)
			}
			persisted, err := f.service.Status(scope)
			if err != nil || persisted.Paused || persisted.Error != status.Error {
				t.Fatalf("retryable status was not persisted: %+v, error=%v", persisted, err)
			}
			f.service.Git.readCommand = nil
			status, err = f.service.Sync(context.Background(), scope, false, nil)
			if err != nil || status.Paused || status.Error != "" || status.LastSuccess == "" {
				t.Fatalf("automatic sync did not recover after metadata became readable: %+v, error=%v", status, err)
			}
		})
	}
}

func TestBoundDocumentsSyncPausesForDifferentMetadataPath(t *testing.T) {
	f := newMaterialsGitFixture(t, true)
	scope := boundDocumentsMetadataTestScope(f)
	const field = "--absolute-git-dir"
	expected, actual := filepath.Join(scope.Root, ".git"), filepath.Join(t.TempDir(), "fetch first")
	if err := os.Mkdir(actual, 0o755); err != nil {
		t.Fatal(err)
	}
	head := materialsGitTestRun(t, f.remote, "rev-parse", "HEAD")
	reads := 0
	f.service.Git.readCommand = func(ctx context.Context, spec process.Spec) (process.Result, error) {
		switch documentsMetadataTestField(spec) {
		case field:
			reads++
			return process.Result{Stdout: actual + "\n"}, nil
		case "":
			t.Errorf("continued past mismatched metadata: %v", spec.Arguments)
			return process.Result{ExitCode: 128}, nil
		default:
			return f.service.Git.runProcess(ctx, spec)
		}
	}

	status, err := f.service.Sync(context.Background(), scope, false, nil)
	if err == nil || !status.Paused || reads == 0 {
		t.Fatalf("mismatched metadata did not pause sync: %+v, error=%v, reads=%d", status, err, reads)
	}
	diagnostic := filepath.ToSlash(status.Error)
	for _, part := range []string{"Git 元数据目录", "预期路径 " + filepath.ToSlash(expected), "实际路径 " + filepath.ToSlash(actual)} {
		if !strings.Contains(diagnostic, part) {
			t.Errorf("mismatch diagnostic %q lacks %q", diagnostic, part)
		}
	}
	readsAfterPause := reads
	if next, err := f.service.Sync(context.Background(), scope, false, nil); err == nil || !next.Paused || next.Error != status.Error || reads != readsAfterPause {
		t.Fatalf("automatic sync bypassed the mismatch pause: %+v, error=%v, reads=%d", next, err, reads)
	}
	if got := materialsGitTestRun(t, f.remote, "rev-parse", "HEAD"); got != head {
		t.Fatalf("mismatch changed remote HEAD from %s to %s", head, got)
	}
}

func TestBoundDocumentsSyncStopsMetadataReadsWhenUnsafeToRetry(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"cancellation", context.Canceled},
		{"scope change", ErrMaterialsGitScopeChanged},
		{"cleanup uncertainty", &process.CleanupError{Cause: context.DeadlineExceeded}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMaterialsGitFixture(t, false)
			scope := boundDocumentsMetadataTestScope(f)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			reads := 0
			f.service.Check = func() error {
				if tc.want == ErrMaterialsGitScopeChanged && reads > 0 {
					return ErrMaterialsGitScopeChanged
				}
				return nil
			}
			f.service.Git.readCommand = func(context.Context, process.Spec) (process.Result, error) {
				reads++
				if tc.want == context.Canceled {
					cancel()
				}
				if process.IsCleanupFailure(tc.want) {
					return process.Result{}, tc.want
				}
				return process.Result{ExitCode: 128}, nil
			}

			status, err := f.service.Sync(ctx, scope, false, nil)
			if !errors.Is(err, tc.want) || reads != 1 || status.Paused != process.IsCleanupFailure(tc.want) {
				t.Fatalf("unsafe retry handling: %+v, error=%v, want %v, reads=%d", status, err, tc.want, reads)
			}
		})
	}
}

func TestBoundDocumentsSyncStillRejectsMissingOrLinkedMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		hasGitFile   bool
	}{
		{"missing metadata", "Git 元数据缺失", false},
		{"linked checkout marker", "独立的 Git 仓库", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMaterialsGitFixture(t, false)
			scope := boundDocumentsMetadataTestScope(f)
			scope.Root = f.root
			if tc.hasGitFile {
				if err := os.WriteFile(filepath.Join(scope.Root, ".git"), []byte("gitdir: "+filepath.Join(f.seed, ".git")+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			f.service.Git.readCommand = func(_ context.Context, spec process.Spec) (process.Result, error) {
				t.Errorf("attempted Git read with unsafe metadata: %v", spec.Arguments)
				return process.Result{ExitCode: 128}, nil
			}

			status, err := f.service.Sync(context.Background(), scope, false, nil)
			if err == nil || !status.Paused || !strings.Contains(status.Error, tc.reason) {
				t.Fatalf("unsafe checkout was allowed to continue: %+v, error=%v", status, err)
			}
		})
	}
}

func TestManagedDocumentsSyncRevalidatesLegacyMetadataPause(t *testing.T) {
	const legacyError = "本地 Git 元数据与所选仓库目录不一致"
	for _, tc := range []struct {
		name, savedError string
		wrongPath        bool
	}{
		{"valid checkout clears pause", legacyError, false},
		{"different checkout records detailed pause", legacyError, true},
		{"unrelated pause is preserved", legacyError + "：请手动检查", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMaterialsGitFixture(t, true)
			scope := boundDocumentsMetadataTestScope(f)
			if tc.wrongPath {
				scope.RepositoryRole = domain.TaskMaterialsRepositoryRole
			}
			if err := f.service.save(scope, materialsGitBinding{
				MaterialsGitSyncStatus: MaterialsGitSyncStatus{Paused: true, Error: tc.savedError},
				URL:                    scope.URL,
				Branch:                 scope.Branch,
				StatusURL:              scope.URL,
				StatusBranch:           scope.Branch,
			}); err != nil {
				t.Fatal(err)
			}
			initial, err := f.service.Status(scope)
			if err != nil || initial.Paused != (tc.savedError != legacyError) {
				t.Fatalf("persisted status prevented or incorrectly allowed automatic revalidation: %+v, error=%v", initial, err)
			}
			if tc.wrongPath {
				f.service.Git.readCommand = func(ctx context.Context, spec process.Spec) (process.Result, error) {
					if documentsMetadataTestField(spec) == "--show-toplevel" {
						return process.Result{Stdout: f.root + "\n"}, nil
					}
					return f.service.Git.runProcess(ctx, spec)
				}
			}

			status, err := f.service.Sync(context.Background(), scope, false, nil)
			switch {
			case tc.savedError != legacyError:
				if err == nil || !status.Paused || status.Error != tc.savedError {
					t.Fatalf("unrelated pause changed: %+v, error=%v", status, err)
				}
			case tc.wrongPath:
				if err == nil || !status.Paused || !strings.Contains(status.Error, "工作区根目录") || !strings.Contains(status.Error, f.root) {
					t.Fatalf("legacy pause did not become an actionable mismatch: %+v, error=%v", status, err)
				}
			default:
				if err != nil || status.Paused || status.Error != "" || status.LastSuccess == "" {
					t.Fatalf("legacy pause did not recover automatically: %+v, error=%v", status, err)
				}
			}
			persisted, err := f.service.Status(scope)
			if err != nil || persisted.Paused != status.Paused || persisted.Error != status.Error || persisted.LastSuccess != status.LastSuccess {
				t.Fatalf("legacy pause revalidation was not persisted: %+v, error=%v", persisted, err)
			}
		})
	}
}
