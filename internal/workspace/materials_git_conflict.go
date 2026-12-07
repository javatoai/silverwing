package workspace

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"silverwing-go/internal/process"
)

const (
	MaterialsGitConflictUnmerged       = "unmerged"
	MaterialsGitConflictWouldOverwrite = "would-overwrite"

	materialsGitMergeFailure        = "合并远端更新失败，本地修改已保留，请使用 Git 工具处理后重新检查"
	managedMaterialsGitMergeFailure = "合并远端资料失败，本地修改已保留，请处理 Git 冲突后恢复同步"
)

// MaterialsGitConflict describes the repository-relative paths Git could not merge.
type MaterialsGitConflict struct {
	Kind   string   `json:"kind"`
	Paths  []string `json:"paths"`
	Branch string   `json:"branch,omitempty"`
}

type materialsGitConflictError struct {
	error
	conflict *MaterialsGitConflict
}

func (e *materialsGitConflictError) Unwrap() error { return e.error }

func materialsGitConflictFromError(err error) *MaterialsGitConflict {
	var conflict *materialsGitConflictError
	if errors.As(err, &conflict) {
		return conflict.conflict
	}
	return nil
}

func newMaterialsGitConflict(kind, branch string, paths []string) *MaterialsGitConflict {
	var relative []string
	for _, path := range paths {
		if path == "." || !fs.ValidPath(path) || !filepath.IsLocal(filepath.FromSlash(path)) || strings.ContainsRune(path, 0) {
			continue
		}
		relative = append(relative, path)
	}
	if len(relative) == 0 {
		return nil
	}
	slices.Sort(relative)
	return &MaterialsGitConflict{Kind: kind, Paths: slices.Compact(relative), Branch: branch}
}

func (s *MaterialsGitSyncService) readMaterialsGitUnmerged(ctx context.Context, scope MaterialsGitScope) *MaterialsGitConflict {
	result, err := s.managedRead(ctx, scope, "diff", "--cached", "--no-ext-diff", "--no-renames", "--name-only", "--diff-filter=U", "-z", "--")
	if err != nil {
		return nil
	}
	return newMaterialsGitConflict(MaterialsGitConflictUnmerged, scope.Branch, splitGitNUL(result.Stdout))
}

func (s *MaterialsGitSyncService) materialsGitOperationConflict(ctx context.Context, scope MaterialsGitScope, err error) error {
	conflict := s.readMaterialsGitUnmerged(ctx, scope)
	if conflict == nil {
		return err
	}
	branch, _, _ := s.optional(ctx, scope, "symbolic-ref", "--short", "HEAD")
	conflict.Branch = branch
	return &materialsGitConflictError{error: err, conflict: conflict}
}

func (s *MaterialsGitSyncService) materialsGitMergeConflict(ctx context.Context, scope MaterialsGitScope, result process.Result, err error) error {
	var gitErr *GitException
	if result.ExitCode <= 0 || !errors.As(err, &gitErr) || gitErr.Cause != nil || s.checkRemoteScope(ctx) != nil {
		return err
	}
	conflict := s.readMaterialsGitUnmerged(ctx, scope)
	if conflict == nil && !result.StderrTruncated {
		conflict = newMaterialsGitConflict(MaterialsGitConflictWouldOverwrite, scope.Branch, materialsGitOverwritePaths(result.Stderr))
	}
	if conflict == nil {
		return err
	}
	return &materialsGitConflictError{error: err, conflict: conflict}
}

func legacyMaterialsGitConflict(state materialsGitBinding) *MaterialsGitConflict {
	if !strings.HasPrefix(state.Error, materialsGitMergeFailure+"：") && !strings.HasPrefix(state.Error, managedMaterialsGitMergeFailure+"：") {
		return nil
	}
	branch := state.Branch
	if branch == "" {
		branch = state.StatusBranch
	}
	return newMaterialsGitConflict(MaterialsGitConflictWouldOverwrite, branch, materialsGitOverwritePaths(state.Error))
}

func materialsGitOverwritePaths(output string) []string {
	var paths []string
	inPathList := false
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if path, indented := strings.CutPrefix(line, "\t"); inPathList && indented {
			if strings.HasPrefix(path, `"`) {
				if unquoted, err := strconv.Unquote(path); err == nil {
					path = unquoted
				}
			}
			paths = append(paths, path)
			continue
		}
		switch strings.TrimPrefix(line, "error: ") {
		case "Your local changes to the following files would be overwritten by merge:",
			"The following untracked working tree files would be overwritten by merge:":
			inPathList = true
		default:
			inPathList = false
		}
	}
	return paths
}
