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
	"strings"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

const worktreeCommentUpdatePrefix = "comment-sync-"

type worktreeCommentUpdate struct {
	Owner                WorktreeOwner
	RequestID            string
	ServiceID, ModuleID  string
	BeforeBranchesDigest string
}

func (a *App) worktreeCommentUpdatePath(update worktreeCommentUpdate) string {
	id := sha256.Sum256([]byte(a.worktreeRequestPath(update.Owner) + "\x00" + update.RequestID))
	return filepath.Join(a.WorktreeRequestDirectory(), fmt.Sprintf("%s%x.json", worktreeCommentUpdatePrefix, id))
}

func worktreeCommentBranchesDigest(services []domain.ServiceWorkspace) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(taskRequirementCommentBranches(services))))
}

// Stage under the task mutation lock, before Git or the manifest is changed.
// The desktop verifies the saved rows under that same lock before queuing.
func (a *App) stageWorktreeCommentChange(owner WorktreeOwner, request WorktreeRequest, before []domain.ServiceWorkspace) error {
	if domain.ParseFeishuWorkItemLink(strings.TrimSpace(owner.Requirement)) == nil {
		return nil
	}
	update := worktreeCommentUpdate{Owner: owner, RequestID: request.ID, ServiceID: request.ServiceID, ModuleID: request.ModuleID,
		BeforeBranchesDigest: worktreeCommentBranchesDigest(before)}
	path := a.worktreeCommentUpdatePath(update)
	if err := checkRequestPath(path); err != nil {
		return err
	}
	data, err := json.Marshal(update)
	if err != nil {
		return err
	}
	return storage.WriteFileAtomic(path, data, 0o600)
}

// NotifyWorktreeCommentChanges lets the desktop inbox watcher wake the same
// publisher that imports outstanding handoffs at startup.
func (a *App) NotifyWorktreeCommentChanges() {
	if a.taskRequirementCommentClient != nil {
		wakeTaskRequirementCommentSync(a.taskRequirementCommentSync().worktreeWake)
	}
}

func (a *App) readWorktreeCommentUpdate(path string) (worktreeCommentUpdate, bool) {
	var update worktreeCommentUpdate
	if checkRequestPath(path) != nil {
		return update, false
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &update) != nil || update.RequestID == "" || path != a.worktreeCommentUpdatePath(update) {
		return update, false
	}
	owner := update.Owner
	return update, filepath.IsAbs(owner.Path) && filepath.Base(owner.Path) == owner.TaskID && owner.CreatedAt != "" &&
		domain.ParseFeishuWorkItemLink(strings.TrimSpace(owner.Requirement)) != nil
}

func (m *taskRequirementCommentSync) scanWorktreeCommentChanges(ctx context.Context) <-chan time.Time {
	if m.importWorktreeCommentChanges(ctx) {
		// If the worker exited before writing a receipt, the inbox watcher
		// may receive no second event when the OS releases the task lock.
		return time.After(time.Second)
	}
	return nil
}

func (m *taskRequirementCommentSync) importWorktreeCommentChanges(ctx context.Context) bool {
	dir := m.app.WorktreeRequestDirectory()
	if checkRequestPath(filepath.Join(dir, "probe")) != nil {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	byTask := make(map[WorktreeOwner][]string)
	for _, entry := range entries {
		if ctx.Err() != nil {
			return false
		}
		if !strings.HasPrefix(entry.Name(), worktreeCommentUpdatePrefix) || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if update, ok := m.app.readWorktreeCommentUpdate(path); ok {
			byTask[update.Owner] = append(byTask[update.Owner], path)
		}
	}
	if len(byTask) == 0 {
		return false
	}
	config, err := m.app.Config.LoadForPreview(ctx)
	if err != nil || config.TaskRoot == nil {
		return false
	}
	locks := workspace.NewTaskOperationLocks(m.app.Paths)
	busy := false
	for owner, markers := range byTask {
		if ctx.Err() != nil {
			return false
		}
		if !sameTaskContextPath(filepath.Dir(owner.Path), *config.TaskRoot) {
			continue
		}
		err := locks.WithTask(owner.Path, func() error {
			return m.acceptWorktreeCommentChanges(config, owner, markers)
		})
		busy = busy || errors.Is(err, storage.ErrLockBusy)
	}
	return busy
}

func (m *taskRequirementCommentSync) acceptWorktreeCommentChanges(config domain.AppConfig, owner WorktreeOwner, markers []string) error {
	manifest, path, err := m.app.taskByIDInConfig(owner.TaskID, config)
	if err != nil {
		_, statErr := os.Lstat(owner.Path)
		if !os.IsNotExist(statErr) {
			return err
		}
	}
	matches := owner.matches(commandTask{ManifestEntry: storage.ManifestEntry{Path: path, Manifest: manifest}})
	digest := worktreeCommentBranchesDigest(manifest.Services)
	var consumed []string
	changed := false
	for _, marker := range markers {
		// Read again under the lock in case the worker staged the same request again.
		update, ok := m.app.readWorktreeCommentUpdate(marker)
		if !ok || update.Owner != owner {
			continue
		}
		consumed = append(consumed, marker)
		changed = changed || matches && update.matchesCommittedWorktree(manifest.Services, digest)
	}
	if changed {
		if err := m.app.queueTaskRequirementComment(path, manifest, true); err != nil {
			return err
		}
	}
	for _, marker := range consumed {
		// The journal owns accepted jobs. A rolled-back or replaced task has
		// no comment to queue from these markers.
		_ = storage.RemoveFileIfPresent(marker)
	}
	return nil
}

func (u worktreeCommentUpdate) matchesCommittedWorktree(services []domain.ServiceWorkspace, digest string) bool {
	// Earlier markers were written after the manifest committed.
	if u.BeforeBranchesDigest == "" && u.ServiceID == "" && u.ModuleID == "" {
		return true
	}
	return u.BeforeBranchesDigest != digest && slices.ContainsFunc(services, func(item domain.ServiceWorkspace) bool {
		return item.GroupServiceID == u.ServiceID && item.ModuleID == u.ModuleID
	})
}

func (a *App) enqueueChangedWorktreeComment(path string, before []domain.ServiceWorkspace, current domain.TaskManifest) {
	if taskRequirementCommentBranches(before) != taskRequirementCommentBranches(current.Services) {
		a.enqueueTaskRequirementComment(path, current)
	}
}

// Re-read the result even when the caller reports a partial failure. Repairing
// a checkout or rolling back the whole change leaves the visible rows intact.
func (a *App) enqueueCommittedWorktreeComment(config domain.AppConfig, path string, before domain.TaskManifest) {
	current, currentPath, err := a.taskByIDInConfig(before.TaskDirectoryName, config)
	if err == nil && sameTaskContextPath(path, currentPath) && before.CreatedAt == current.CreatedAt &&
		strings.TrimSpace(before.RequirementLink) == strings.TrimSpace(current.RequirementLink) {
		a.enqueueChangedWorktreeComment(path, before.Services, current)
	}
}
