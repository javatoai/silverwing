package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

const worktreeReceiptLifetime = 24 * time.Hour

// Receipts are local to this profile and identity. A selector is not a key:
// a later proposal for the same module must never inherit an earlier answer.
func (a *App) WorktreeRequestDirectory() string {
	return filepath.Join(a.Paths.Home, "worktree-requests")
}

func (a *App) worktreeReceiptPath(owner WorktreeOwner, id string) string {
	key := sha256.Sum256([]byte(a.worktreeRequestPath(owner) + "\x00" + id))
	return filepath.Join(a.WorktreeRequestDirectory(), fmt.Sprintf("result-%x.json", key))
}

func (a *App) worktreeReceipt(owner WorktreeOwner, id string) (*WorktreeRequestResult, error) {
	path := a.worktreeReceiptPath(owner, id)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode().IsRegular() && !info.ModTime().After(time.Now().Add(-worktreeReceiptLifetime)) {
		return nil, nil
	}
	if err := checkRequestPath(path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r WorktreeRequestResult
	if err := json.Unmarshal(data, &r); err != nil || r.ID != id {
		return nil, errors.New("Worktree 申请回执无效")
	}
	return &r, nil
}

// Called while holding the task mutation lock. Persist each answer before
// removing its pending entry, so a reader can always find one or the other.
func (a *App) completeWorktreeRequests(ctx context.Context, owner WorktreeOwner, results []WorktreeRequestResult) error {
	queue, err := a.readWorktreeRequests(owner)
	if err != nil {
		return err
	}
	remaining := queue[:0]
	for _, p := range queue {
		var answer *WorktreeRequestResult
		for i := range results {
			r := &results[i]
			if p.ID == r.ID && p.ServiceID == r.ServiceID && p.ModuleID == r.ModuleID {
				answer = r
				break
			}
		}
		if answer == nil {
			remaining = append(remaining, p)
			continue
		}
		if prev, err := a.worktreeReceipt(owner, p.ID); err != nil {
			return err
		} else if prev != nil {
			continue
		}
		data, err := json.Marshal(answer)
		if err != nil {
			return err
		}
		if err := storage.WriteFileAtomic(a.worktreeReceiptPath(owner, p.ID), data, 0o600); err != nil {
			return err
		}
	}
	if len(remaining) == len(queue) {
		return nil
	}
	return a.saveWorktreeRequests(ctx, owner, remaining)
}

// Archiving or deleting a task deliberately makes withCommandTask unavailable.
// Use the original inbox key and the same lock, never a replacement task's.
func (a *App) invalidateWorktreeRequests(ctx context.Context, owner WorktreeOwner, invalid []WorktreeRequestResult) error {
	return a.invalidateWorktreeRequestsFor(ctx, owner, invalid, "任务已归档或删除")
}

func (a *App) invalidateWorktreeRequestsFor(ctx context.Context, owner WorktreeOwner, invalid []WorktreeRequestResult, reason string) error {
	if _, err := os.Lstat(a.worktreeRequestPath(owner)); os.IsNotExist(err) {
		return nil
	}
	return waitForTaskLock(ctx, func() error {
		return workspace.NewTaskOperationLocks(a.Paths).WithTask(owner.Path, func() error {
			if invalid == nil {
				items, err := a.readWorktreeRequests(owner)
				if err != nil {
					return err
				}
				for _, p := range items {
					r := WorktreeRequestResult{ID: p.ID, ServiceID: p.ServiceID, ModuleID: p.ModuleID}
					r.finish("invalidated", reason)
					invalid = append(invalid, r)
				}
			}
			return a.completeWorktreeRequests(ctx, owner, invalid)
		})
	})
}

// Only remove files of our own naming scheme. Never age out pending requests.
func (a *App) pruneWorktreeReceipts(now time.Time) {
	dir := a.WorktreeRequestDirectory()
	if checkRequestPath(filepath.Join(dir, "probe")) != nil {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		digest := strings.TrimSuffix(strings.TrimPrefix(name, "result-"), ".json")
		if len(digest) != sha256.Size*2 || name != "result-"+digest+".json" {
			continue
		}
		if _, err := hex.DecodeString(digest); err != nil {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && !info.ModTime().After(now.Add(-worktreeReceiptLifetime)) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}
