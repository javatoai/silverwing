package production

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (s *Service) ensureMerge(b *Batch, target, source, before string, noFF bool) error {
	if b.Intent.Merge != nil {
		return nil
	}
	if source == "" || before == "" {
		return errors.New("合并源或目标提交缺失")
	}
	id := newID()
	root := b.Target.WorktreeRoot
	if root == "" {
		return errors.New("批次缺少隔离工作区目录，请重新确认生产发布目标")
	}
	b.Intent.Merge = &Merge{ID: id, TargetBranch: target, SourceSHA: source, BeforeSHA: before, NoFF: noFF,
		Worktree: filepath.Join(root, b.ID, id), Branch: "sw-production/" + b.ID + "/" + id}
	return s.save(b)
}

// The lease is an atomic expected-ref check, not permission to rewrite history.
// Existing targets must be ancestors of the result. An empty expectation only
// permits creation; a competing branch, even at an ancestor, is rejected.
func (s *Service) pushBranch(ctx context.Context, t Target, branch, before, after string) error {
	if before != "" {
		ok, err := s.ancestor(ctx, t, before, after)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("推送结果未保留原目标历史，不能推送")
		}
	}
	ref := "refs/heads/" + branch
	_, err := s.run(ctx, t.Repository, "push", "--no-follow-tags", "--recurse-submodules=no", "--force-with-lease="+ref+":"+before, t.Remote, after+":"+ref)
	return err
}

func (s *Service) mergeAndPush(ctx context.Context, b *Batch, recovering bool) (string, error) {
	m, t := b.Intent.Merge, b.Target
	if err := s.validateMergeLocation(b, m); err != nil {
		return "", err
	}
	if recovering {
		refs, err := s.remoteRefs(ctx, t, "refs/heads/"+m.TargetBranch)
		if err != nil {
			return "", err
		}
		actual := refs["refs/heads/"+m.TargetBranch]
		if m.AfterSHA != "" && actual == m.AfterSHA {
			s.cleanupWorktree(ctx, b, m)
			return m.AfterSHA, nil
		}
		if m.AfterSHA == "" && actual != m.BeforeSHA {
			// A user may have committed and pushed in the retained IDE worktree.
			if resolved, e := s.resolvedWorktree(ctx, t, m); e == nil && resolved == actual {
				m.AfterSHA = resolved
				if err = s.save(b); err != nil {
					return "", err
				}
				s.cleanupWorktree(ctx, b, m)
				return resolved, nil
			}
		}
		if actual != m.BeforeSHA {
			return "", fmt.Errorf("远端 %s 已变化：预期 %s，实际 %s；已保留操作现场", m.TargetBranch, m.BeforeSHA, actual)
		}
	}
	contained, err := s.ancestor(ctx, t, m.SourceSHA, m.BeforeSHA)
	if err != nil {
		return "", err
	}
	if contained {
		return m.BeforeSHA, nil
	}
	if m.AfterSHA == "" {
		needsMerge := false
		if _, err = os.Lstat(m.Worktree); os.IsNotExist(err) {
			if err = os.MkdirAll(filepath.Dir(m.Worktree), 0o700); err != nil {
				return "", err
			}
			if _, err = s.run(ctx, t.Repository, "worktree", "add", "-b", m.Branch, m.Worktree, m.BeforeSHA); err != nil {
				return "", err
			}
			needsMerge = true
		} else if err != nil {
			return "", err
		} else {
			head, readErr := s.checkedWorktreeHead(ctx, t, m)
			if errors.Is(readErr, errMergeUncommitted) {
				return "", s.conflict(ctx, b, m, "请在 IDE 中解决冲突并完成 merge commit，再校验并继续")
			}
			if readErr != nil {
				return "", readErr
			}
			if head == m.BeforeSHA {
				// An interruption may have happened after worktree creation
				// but before Git started merging. Its checked state is reusable.
				needsMerge = true
			} else {
				m.AfterSHA, err = s.resolvedWorktree(ctx, t, m)
				if err != nil {
					return "", err
				}
			}
		}
		if needsMerge {
			// Trust Git's successful merge in an app-owned worktree. Recovery
			// and manually resolved commits take the identity/parent checks.
			mode := "--no-ff"
			if t.MergeMode == "ff-only" {
				mode = "--ff-only"
			}
			args := []string{"merge", mode, "--no-edit", "--no-autostash", "--no-squash", "--commit"}
			// Baseline synchronization must retain ancestry for subsequent checks.
			squash := t.MergeMode == "squash" && b.Intent.Step == "feature"
			if squash {
				args = []string{"merge", "--squash", "--no-autostash", "--no-commit"}
			} else if b.Intent.Step == "feature" && b.Intent.SourceBranch != "" {
				subject := fmt.Sprintf("Merge branch '%s' into '%s'", b.Intent.SourceBranch, m.TargetBranch)
				args = append(args, "-m", subject)
			}
			_, mergeErr := s.run(ctx, m.Worktree, append(args, m.SourceSHA)...)
			if squash {
				if mergeErr != nil {
					if files, e := s.run(ctx, m.Worktree, "diff", "--name-only", "--diff-filter=U"); e == nil && files != "" {
						return "", s.conflict(ctx, b, m, "压缩合并冲突，请人工解决并提交后再继续")
					}
					return "", mergeErr
				}
				if _, err = s.run(ctx, m.Worktree, "commit", "-m", fmt.Sprintf("Squash %s (%s)", b.Intent.SourceBranch, m.SourceSHA)); err != nil {
					return "", err
				}
			}
			if mergeErr != nil {
				check, checkErr := s.Git.RunContext(ctx, m.Worktree, time.Minute, false, true, "rev-parse", "--verify", "MERGE_HEAD")
				if checkErr == nil && check.ExitCode == 0 {
					return "", s.conflict(ctx, b, m, "合并发生冲突，请在 IDE 中处理并提交")
				}
				return "", mergeErr
			}
			m.AfterSHA, err = s.run(ctx, m.Worktree, "rev-parse", "HEAD")
			if err != nil {
				return "", err
			}
		}
		if err = s.save(b); err != nil {
			return "", err
		}
	}
	if _, err = s.validate(ctx, t); err != nil {
		return "", err
	}
	if err = s.pushBranch(ctx, t, m.TargetBranch, m.BeforeSHA, m.AfterSHA); err != nil {
		if b.Intent.Step == "main" && m.TargetBranch == t.MainBranch && protectedMainDenied(err.Error()) {
			m.ReviewRequired, m.Conflicts = true, nil
		}
		return "", err
	}
	s.cleanupWorktree(ctx, b, m)
	return m.AfterSHA, nil
}

func (s *Service) validateMergeLocation(b *Batch, m *Merge) error {
	if m == nil || !batchIDPattern.MatchString(m.ID) || !batchIDPattern.MatchString(b.ID) {
		return errors.New("隔离工作区标识无效")
	}
	root := b.Target.WorktreeRoot
	expected := filepath.Join(root, b.ID, m.ID)
	if !filepath.IsAbs(root) || m.Worktree != expected || m.Branch != "sw-production/"+b.ID+"/"+m.ID {
		return errors.New("隔离工作区不属于当前生产操作")
	}
	directories := []string{filepath.Dir(m.Worktree), root}
	if s.Paths.ProfileID != "" {
		directories = append(directories, filepath.Dir(root))
	}
	for _, current := range append(directories, m.Worktree) {
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		real, err := filepath.EvalSymlinks(current)
		if err != nil || !info.IsDir() {
			return errors.New("隔离工作区路径不是有效目录")
		}
		if relative, err := filepath.Rel(current, real); err != nil || relative != "." {
			return errors.New("隔离工作区路径包含重定向")
		}
	}
	return nil
}

var errMergeUncommitted = errors.New("合并尚未提交")

func (s *Service) checkedWorktreeHead(ctx context.Context, t Target, m *Merge) (string, error) {
	common, err := s.run(ctx, m.Worktree, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || filepath.Clean(common) != filepath.Clean(t.CommonDirectory) {
		return "", errors.New("隔离工作区身份已变化")
	}
	branch, err := s.run(ctx, m.Worktree, "symbolic-ref", "--short", "HEAD")
	if err != nil || branch != m.Branch {
		return "", errors.New("隔离工作区分支已变化")
	}
	r, err := s.Git.RunContext(ctx, m.Worktree, time.Minute, false, true, "rev-parse", "--verify", "MERGE_HEAD")
	if err != nil {
		return "", err
	}
	if r.ExitCode == 0 {
		return "", errMergeUncommitted
	}
	status, err := s.run(ctx, m.Worktree, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	if status != "" {
		return "", errors.New("隔离工作区尚未提交干净")
	}
	head, err := s.run(ctx, m.Worktree, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return head, nil
}

func (s *Service) resolvedWorktree(ctx context.Context, t Target, m *Merge) (string, error) {
	head, err := s.checkedWorktreeHead(ctx, t, m)
	if err != nil {
		return "", err
	}
	if t.MergeMode == "ff-only" && head != m.SourceSHA {
		return "", errors.New("仅允许快进到确认的源提交")
	}
	if t.MergeMode == "squash" && m.NoFF {
		parents, e := s.run(ctx, m.Worktree, "show", "-s", "--format=%P", head)
		if e != nil || parents != m.BeforeSHA || len(m.Conflicts) == 0 {
			return "", errors.New("请核对压缩合并的冲突记录和父提交")
		}
		return head, nil
	}
	for _, parent := range []string{m.BeforeSHA, m.SourceSHA} {
		ok, err := s.ancestor(ctx, t, parent, head)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", errors.New("合并结果未包含确认的源和目标提交")
		}
	}
	return head, nil
}

func (s *Service) conflict(ctx context.Context, b *Batch, m *Merge, message string) error {
	files, err := s.run(ctx, m.Worktree, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return err
	}
	m.Conflicts = nil
	if files != "" {
		m.Conflicts = strings.Split(files, "\n")
	}
	b.Phase, b.Message = "CONFLICT", message
	if err := s.save(b); err != nil {
		return err
	}
	return errors.New(message)
}

func (s *Service) cleanupWorktree(ctx context.Context, b *Batch, m *Merge) {
	if _, err := os.Lstat(m.Worktree); os.IsNotExist(err) {
		return
	}
	status, err := s.run(ctx, m.Worktree, "status", "--porcelain", "--untracked-files=all")
	if err == nil && status == "" {
		_, err = s.run(ctx, b.Target.Repository, "worktree", "remove", m.Worktree)
	}
	if err != nil || status != "" {
		b.RetainedWorktrees = append(b.RetainedWorktrees, m.Worktree)
	}
}

func (s *Service) checkFastForward(ctx context.Context, t Target, before, source string) error {
	if t.MergeMode != "ff-only" {
		return nil
	}
	ok, err := s.ancestor(ctx, t, before, source)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("目标分支不能快进到源提交，请人工核对分叉历史")
	}
	return nil
}
