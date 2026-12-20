package application

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

// A worker can only resume a batch that is already in this profile's queue.
// No service selection, approval flag or Git options come from the worker.
type WorktreeBatch struct {
	Home, Task, ID string
}

// RunWorktreeBatch opens only the existing local profile, just like sw.
// A worker cannot create a proposal or opt a manual proposal into automation.
func RunWorktreeBatch(ctx context.Context, batch WorktreeBatch) error {
	if !filepath.IsAbs(batch.Home) || batch.Task == "" || batch.ID == "" {
		return errors.New("工作区申请批次无效")
	}
	a, err := openExistingProfile(batch.Home)
	if err != nil {
		return err
	}
	return a.processWorktreeBatch(ctx, batch)
}

type worktreeGrant struct {
	Scope string `json:"scope"`
	Reuse bool   `json:"reuse"`
	Until int64  `json:"until"`
}

func (t commandTask) worktreeApprovalScope(r WorktreeRequest) string {
	service, err := t.config.Service(r.ServiceID)
	if err != nil || !service.Enabled || r.target == "" {
		return ""
	}
	// Include module naming and base refs, which a manual reviewer can edit
	// but a background worker must never silently retarget.
	data, err := json.Marshal(service)
	if err != nil {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s", r.BatchID, r.ID, r.target, r.ModuleID, data)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (t commandTask) authorizedFor(r WorktreeRequest) bool {
	return t.config.WorktreeAutoApprove && t.Manifest.LifecycleStatus == domain.TaskActive &&
		r.grant.Until > time.Now().Unix() && r.grant.Scope != "" &&
		r.target == t.worktreeTarget(r.ServiceID, r.ModuleID) && r.grant.Scope == t.worktreeApprovalScope(r)
}

func (a *App) processWorktreeBatch(ctx context.Context, batch WorktreeBatch) error {
	ctx, cancel := context.WithTimeout(ctx, DefaultWorktreeWait)
	defer cancel()
	loc := TaskLocation{TaskID: batch.Task}
	t, err := a.commandTask(ctx, loc)
	if err != nil {
		return err
	}
	// Serialize sw workers for the same task. The desktop and waiters use
	// their regular task lock, which is free during remote preflight.
	lock := filepath.Join(a.Paths.Locks, "worktree-worker-"+filepath.Base(a.worktreeRequestPath(t.owner()))+".lock")
	for {
		release, err := storage.AcquireLock(lock)
		if err == nil {
			defer release()
			break
		}
		if !errors.Is(err, storage.ErrLockBusy) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	queue, err := a.readWorktreeRequests(t.owner())
	if err != nil {
		return err
	}
	var failures []error
	for _, r := range queue {
		if batch.ID == "" || r.BatchID != batch.ID || !r.Automatic {
			continue
		}
		if err := a.processWorktreeRequest(ctx, t.owner(), r); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

var errWorktreeReview = errors.New("需要在 Silverwing 中确认")

func (a *App) processWorktreeRequest(ctx context.Context, owner WorktreeOwner, r WorktreeRequest) error {
	loc := TaskLocation{TaskID: owner.TaskID}
	t, err := a.commandTask(ctx, loc)
	if err != nil {
		return err
	}
	if !owner.matches(t) || !t.authorizedFor(r) {
		return a.requireWorktreeReview(ctx, owner, r, "任务或自动批准设置已变化")
	}
	service := a.taskService(t.config)
	created, createErr := service.AddRequestedWorktree(ctx, t.config, t.Path, t.Manifest, r.ServiceID, r.ModuleID,
		func(locked domain.TaskManifest, conflicts []workspace.BranchReuseConflict) error {
			// Remote inspection can take seconds. Re-check the saved policy and
			// exact request while holding the same lock as the actual append.
			live, err := a.loadCommandTask(ctx, loc)
			if err != nil {
				return err
			}
			if !owner.matches(live) || live.Manifest.UpdatedAt != locked.UpdatedAt || !live.authorizedFor(r) ||
				!slices.Equal(live.config.BlockedGitWriteBranches, t.config.BlockedGitWriteBranches) {
				return errWorktreeReview
			}
			items, err := a.pendingWorktrees(live)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(items, func(item WorktreeRequest) bool {
				return item.ID == r.ID && item.BatchID == r.BatchID && item.Automatic && item.grant == r.grant &&
					item.ServiceID == r.ServiceID && item.ModuleID == r.ModuleID && item.target == r.target
			}) {
				return errWorktreeReview
			}
			if len(conflicts) > 0 && (!r.grant.Reuse || !live.config.WorktreeAutoReuse) {
				return fmt.Errorf("同名分支已存在，%w", errWorktreeReview)
			}
			for _, conflict := range conflicts {
				if conflict.RequiresForceAttach || len(conflict.LockedWorktreePaths) != 0 || len(conflict.OccupiedWorktreePaths) != 0 {
					return fmt.Errorf("同名分支已被占用，%w", errWorktreeReview)
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := a.stageWorktreeCommentChange(owner, r, locked.Services); err != nil {
				return fmt.Errorf("保存需求评论同步任务失败，%w：%w", errWorktreeReview, err)
			}
			return nil
		})
	if errors.Is(createErr, workspace.ErrWorktreeBranchInUse) {
		return a.requireWorktreeReview(ctx, owner, r, "同名分支已被其他工作区占用，请选择其他分支")
	}
	if errors.Is(createErr, workspace.ErrWorktreeMissingDefaultBranch) {
		return a.requireWorktreeReview(ctx, owner, r, createErr.Error())
	}
	if errors.Is(createErr, errWorktreeReview) {
		if err := a.requireWorktreeReview(ctx, owner, r, createErr.Error()); err != nil {
			return errors.Join(createErr, err)
		}
		return nil
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if createErr == nil {
		a.NotifyWorktreeCommentChanges()
		a.rememberWorktrees(finish, t.Path, t.Manifest.Services, created)
	}
	return a.finishWorktreeAppend(finish, owner, []WorktreeRequest{r}, createErr)
}

func (a *App) requireWorktreeReview(ctx context.Context, owner WorktreeOwner, r WorktreeRequest, reason string) error {
	return a.withCommandTask(ctx, TaskLocation{TaskID: owner.TaskID}, func(t commandTask) error {
		if !owner.matches(t) {
			return errors.New("申请所属任务已变化")
		}
		items, err := a.readWorktreeRequests(owner)
		if err != nil {
			return err
		}
		changed := false
		for i, p := range items {
			if (r.ID == "" || p.ID == r.ID) && p.Automatic && p.BatchID == r.BatchID && r.BatchID != "" {
				items[i].Automatic, items[i].grant, items[i].ReviewReason = false, worktreeGrant{}, reason
				changed = true
			}
		}
		if changed {
			return a.saveWorktreeRequests(ctx, owner, items)
		}
		return nil
	})
}

// WorktreeAdditions runs on inbox changes and refocus. Only read manifests
// written since the previous scan, without refreshing settings or Tag history.
func (a *App) WorktreeAdditions(ctx context.Context, owners []WorktreeOwner, since time.Time) (map[WorktreeOwner]Task, error) {
	changes := make(map[WorktreeOwner]Task)
	var cfg domain.AppConfig
	for _, owner := range owners {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Lstat(filepath.Join(owner.Path, storage.TaskManifestFileName))
		if err != nil || !info.Mode().IsRegular() || info.ModTime().Before(since) {
			continue
		}
		if cfg.TaskRoot == nil {
			cfg, err = a.cliTaskConfig(ctx)
			if err != nil {
				return nil, err
			}
		}
		t, err := a.loadTaskInConfig(cfg, TaskLocation{TaskID: owner.TaskID})
		if err != nil || !owner.matches(t) || t.Manifest.LifecycleStatus != domain.TaskActive {
			continue
		}
		update := Task{Updated: t.Manifest.UpdatedAt}
		update.appendWorkspaces(t.Manifest.Services)
		changes[owner] = update
	}
	return changes, nil
}
