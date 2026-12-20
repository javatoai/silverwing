package application

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"

	"silverwing-go/internal/domain"
)

type WorktreeFileChange struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

// All selectors have been resolved before any Git process starts. Each worker
// owns one output slot at a time, preserving the task's manifest order.
func checkWorktrees(ctx context.Context, selected []domain.ServiceWorkspace, workers int, check func(int, domain.ServiceWorkspace)) error {
	var group sync.WaitGroup
	var next atomic.Int64
	for range min(workers, len(selected)) {
		group.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= len(selected) {
					return
				}
				check(i, selected[i])
			}
		})
	}
	group.Wait()
	return ctx.Err()
}

func (row *TaskWorktree) applyHealth(w domain.ServiceWorkspace, h domain.WorkspaceGitHealth, query WorktreeQuery, archived bool) {
	row.Status = &TaskWorktreeStatus{State: h.State, Actual: value(h.ActualBranch), Message: value(h.Message)}
	if query.Doctor {
		row.Diagnosis = diagnoseWorktree(w, h, archived)
		if h.ActualBranch != nil {
			row.Status.Changed = &h.DirtyFileCount
			if query.Changes {
				row.Changes = make([]WorktreeFileChange, 0, len(h.DirtyFiles))
				for _, file := range h.DirtyFiles {
					row.Changes = append(row.Changes, WorktreeFileChange{Path: file.Path, Status: strings.ToLower(string(file.Kind))})
				}
			}
		}
		if len(row.Diagnosis.Conflicts) > 0 {
			row.Status.State = domain.WorkspaceGitFailed
		}
	}
	if row.Status.State == domain.WorkspaceGitReady {
		row.Status.Changed = &h.DirtyFileCount
		row.Status.Push = h.PushState
		if h.PushState == domain.LocalPushAhead || h.PushState == domain.LocalPushPushed {
			row.Status.Ahead = &h.UnpushedCommitCount
			row.Status.Behind = &h.BehindCommitCount
		}
	}
}

// CanEdit describes task scope and local Git readiness. It does not grant
// permission to discard edits or change branches.
type WorktreeDiagnosis struct {
	CanEdit   bool     `json:"can_edit"`
	Issue     string   `json:"issue,omitempty"`
	Advice    string   `json:"advice,omitempty"`
	Conflicts []string `json:"conflicts,omitempty"`
}

func diagnoseWorktree(w domain.ServiceWorkspace, h domain.WorkspaceGitHealth, archived bool) *WorktreeDiagnosis {
	d := &WorktreeDiagnosis{}
	for _, file := range h.DirtyFiles {
		if file.Kind == domain.WorkspaceGitConflicted {
			d.Conflicts = append(d.Conflicts, file.Path)
		}
	}
	switch {
	case archived:
		d.Issue, d.Advice = "ARCHIVED", "已归档任务只读。需要继续开发时先在 Silverwing 恢复任务。"
	case len(d.Conflicts) > 0:
		d.Issue, d.Advice = "CONFLICT", "先核对当前分支和未解决的冲突，处理完毕后重新检查。"
	case h.State != domain.WorkspaceGitReady:
		d.Issue = string(h.Issue)
		switch h.Issue {
		case domain.WorkspaceGitIssueMissing:
			d.Advice = "在「任务分支」修复缺失的工作区。"
		case domain.WorkspaceGitIssueBranchMismatch, domain.WorkspaceGitIssueDetachedHead:
			d.Advice = "保留当前改动，在「任务分支」核对并修复分支。"
		case domain.WorkspaceGitIssueNotGit, domain.WorkspaceGitIssueIdentityMismatch:
			d.Advice = "在「任务分支」核对仓库与目录，修复后重新检查。"
		case domain.WorkspaceGitIssueOperationInProgress:
			d.Advice = "先核对进行中的 Git 操作，处理完毕后重新检查。"
		default:
			d.Advice = "检查目录权限和本机 Git 后重新检查。"
		}
	case w.Health != domain.WorkspaceReady && w.Health != domain.WorkspaceReadyWithWarnings:
		d.Issue, d.Advice = "NOT_READY", "在「任务分支」检查工作区创建状态，就绪后重新检查。"
	default:
		d.CanEdit = true
		if h.DirtyFileCount > 0 {
			d.Advice = "先核对差异并保留已有改动。"
		}
	}
	return d
}
