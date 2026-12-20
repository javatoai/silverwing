package production

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"silverwing-go/internal/domain"
)

// A hook rejection, a stale lease or an authentication error on its own
// never authorizes a second push to a different branch.
func protectedMainDenied(message string) bool {
	for _, line := range strings.Split(strings.ToLower(message), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "remote:"))
		if strings.HasPrefix(line, "gitlab: you are not allowed to push code to protected branches") ||
			strings.HasPrefix(line, "gitlab: you are not allowed to push code to this protected branch") {
			return true
		}
	}
	return false
}

func (b Batch) PendingMainReview() *Merge {
	i := b.Intent
	if i == nil || i.Step != "main" || i.Merge == nil || !i.Merge.ReviewRequired {
		return nil
	}
	return i.Merge
}

// Reconfirmation is appropriate only for a different baseline and before an
// MR exists. The write path also checks the remote source under the lock.
func (b Batch) CanReconfirmMainReview(p Preview) bool {
	m := b.PendingMainReview()
	return m != nil && m.ReviewURL == "" && p.Target == b.Target && p.MainSHA != "" && p.ProductionSHA != "" &&
		(p.MainSHA != m.BeforeSHA || p.ProductionSHA != m.SourceSHA || p.ProductionTag != b.Intent.Preview.ProductionTag)
}

// A click on "检查合并结果" must never restart a push if another window
// has meanwhile completed or replaced this operation.
func (s *Service) ResumeMainReview(ctx context.Context, id, mergeID, reviewURL string) (Batch, error) {
	stale := false
	b, err := s.withBatch(ctx, id, func(b *Batch, c domain.AppConfig) error {
		m := b.PendingMainReview()
		if m == nil || mergeID == "" || m.ID != mergeID || m.ReviewURL != reviewURL {
			stale = true
			return nil
		}
		return s.resume(ctx, b, c)
	})
	if stale && err == nil {
		err = errors.New("主分支合并请求已变化，请刷新后再操作")
	}
	return b, err
}

var reviewCommit = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// A non-empty commit is the only signal that advance may finish this step.
// WAITING_MR deliberately retains the intent and the isolated worktree.
func (s *Service) syncMain(ctx context.Context, b *Batch, c domain.AppConfig, recovering bool, step int) (string, error) {
	m := b.Intent.Merge
	if !m.ReviewRequired {
		sha, err := s.mergeAndPush(ctx, b, recovering)
		if !m.ReviewRequired {
			return sha, err
		}
		b.Message = "主分支受保护，正在创建 MR"
		if err := s.save(b); err != nil {
			return "", err
		}
		if err := s.checkResumedBaseline(ctx, b, c); err != nil {
			return "", err
		}
	}
	if m.ReviewURL != "" {
		b.Message = "正在检查主分支是否已合入生产 Tag"
	} else {
		b.Message = "主分支受保护，正在创建 MR"
	}
	batchProgress(ctx, b, step, "running", b.Message)
	sha, err := s.ensureMainReview(ctx, b, c)
	if err != nil || sha != "" {
		return sha, err
	}
	b.Phase, b.Message = "WAITING_MR", "请将 MR 链接发给有权限的同事，合并后点击「检查合并结果」。"
	if err := s.save(b); err != nil {
		return "", err
	}
	batchProgress(ctx, b, step, "warning", b.Message)
	return "", nil
}

func (s *Service) ensureMainReview(ctx context.Context, b *Batch, c domain.AppConfig) (string, error) {
	m, t, p := b.Intent.Merge, b.Target, b.Intent.Preview
	if err := s.validateMergeLocation(b, m); err != nil {
		return "", err
	}
	if m.TargetBranch != t.MainBranch || m.TargetBranch == m.Branch || m.BeforeSHA != p.MainSHA || m.SourceSHA != p.ProductionSHA ||
		!reviewCommit.MatchString(m.AfterSHA) || !reviewCommit.MatchString(m.SourceSHA) || !reviewCommit.MatchString(m.BeforeSHA) {
		return "", errors.New("MR 的目标分支或合并提交与本次生产基线不匹配")
	}
	mainRef, sourceRef := "refs/heads/"+m.TargetBranch, "refs/heads/"+m.Branch
	refs, err := s.remoteRefs(ctx, t, mainRef, sourceRef)
	if err != nil {
		return "", err
	}
	actual, source := refs[mainRef], refs[sourceRef]
	if actual == "" {
		return "", errors.New("远端主分支不存在，无法核对 MR")
	}
	if actual != m.BeforeSHA {
		if err := s.fetchMissing(ctx, t, refs, mainRef); err != nil {
			return "", err
		}
		kept, err := s.ancestor(ctx, t, m.BeforeSHA, actual)
		if err != nil {
			return "", err
		}
		if !kept {
			return "", errors.New("远端主分支历史已改写，暂停核对 MR")
		}
		included, err := s.ancestor(ctx, t, m.SourceSHA, actual)
		if err != nil {
			return "", err
		}
		if included {
			if _, err := s.validate(ctx, t); err != nil {
				return "", err
			}
			if head, checkErr := s.checkedWorktreeHead(ctx, t, m); checkErr == nil && head == m.AfterSHA {
				s.cleanupWorktree(ctx, b, m)
			} else {
				b.RetainedWorktrees = append(b.RetainedWorktrees, m.Worktree)
			}
			return actual, nil
		}
		if m.ReviewURL == "" && source == "" {
			return "", errors.New("远端主分支已变化，未创建 MR，请重新核对生产基线")
		}
	}
	if source != "" && source != m.AfterSHA {
		return "", fmt.Errorf("远端 MR 分支 %s 的提交已变化，未覆盖该分支", m.Branch)
	}
	if m.ReviewURL != "" {
		if source == "" {
			return "", errors.New("MR 源分支已删除，但主分支尚未包含生产 Tag，请打开 MR 核对合并方式和状态")
		}
		return "", nil
	}
	if err := domain.NewGitWritePolicy(c.BlockedGitWriteBranches).RequireAllowed(m.Branch, "创建生产合并请求"); err != nil {
		return "", err
	}
	head, err := s.resolvedWorktree(ctx, t, m)
	if err != nil {
		return "", err
	}
	if head != m.AfterSHA {
		return "", errors.New("隔离工作区的提交已变化，未推送 MR 分支")
	}
	if _, err := s.validate(ctx, t); err != nil {
		return "", err
	}
	link, err := s.createMainReview(ctx, t, m, p.ProductionTag, source != "")
	if err != nil {
		return "", err
	}
	m.ReviewURL = link
	return "", nil
}
