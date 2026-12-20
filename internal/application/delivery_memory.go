package application

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/taskprogress"
)

// A delivery receipt is evidence, not a change to the task's summary. Build
// its key from stable operation identities, never from display text or time
// of observation. Only the digest is persisted.
func deliveryFact(source, text string, keys ...string) taskprogress.Change {
	return taskprogress.Change{Kind: taskprogress.Delivery, Source: source, Text: text, RequestID: deliveryID(source, keys...)}
}

func deliveryID(source string, keys ...string) string {
	id := sha256.Sum256([]byte(source + "\x00" + strings.Join(keys, "\x00")))
	return fmt.Sprintf("sw:%x", id)
}

// Tag already holds the task lease. Other producers re-acquire it and
// check the original identity under the lock. A failed local note must never
// turn a successful remote mutation into a retryable error.
func (a *App) recordDelivery(ctx context.Context, path, created string, locked bool, facts func(domain.TaskManifest) []taskprogress.Change) {
	if path == "" || created == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	loc := TaskLocation{TaskID: filepath.Base(path)}
	apply := func(t commandTask) error {
		if !sameTaskContextPath(t.Path, path) || t.Manifest.CreatedAt != created || t.Manifest.LifecycleStatus == domain.TaskArchived {
			return nil
		}
		for _, fact := range facts(t.Manifest) {
			if _, err := t.progress(ctx, TaskProgressRequest{Change: &fact}); err != nil {
				return err
			}
		}
		return nil
	}
	var err error
	if locked {
		var t commandTask
		t, err = a.loadCommandTask(ctx, loc)
		if err == nil {
			err = apply(t)
		}
	} else {
		err = a.withCommandTask(ctx, loc, apply)
	}
	if err != nil {
		slog.Warn("操作已完成，任务进展未能自动保存", "task", loc.TaskID, "error", err)
	}
}

func readyWorkspace(w domain.ServiceWorkspace) bool {
	return w.Health == domain.WorkspaceReady || w.Health == domain.WorkspaceReadyWithWarnings
}

func containsReadyWorkspace(list []domain.ServiceWorkspace, w domain.ServiceWorkspace) bool {
	return slices.ContainsFunc(list, func(other domain.ServiceWorkspace) bool {
		return readyWorkspace(other) && other.GroupServiceID == w.GroupServiceID && other.ModuleID == w.ModuleID && other.RepositoryID == w.RepositoryID &&
			other.Branch == w.Branch && sameTaskContextPath(other.WorktreePath, w.WorktreePath)
	})
}

func (a *App) rememberWorktrees(ctx context.Context, path string, before []domain.ServiceWorkspace, m domain.TaskManifest) {
	var added []domain.ServiceWorkspace
	for _, w := range m.Services {
		if readyWorkspace(w) && w.Branch != "" && w.WorktreePath != "" && !containsReadyWorkspace(before, w) {
			added = append(added, w)
		}
	}
	if len(added) == 0 {
		return
	}
	a.recordDelivery(ctx, path, m.CreatedAt, false, func(live domain.TaskManifest) []taskprogress.Change {
		if live.RequirementLink != m.RequirementLink || live.FeatureBranch != m.FeatureBranch {
			return nil
		}
		var facts []taskprogress.Change
		for _, w := range added {
			if !containsReadyWorkspace(live.Services, w) {
				continue
			}
			name := w.ServiceName
			if w.ModuleName != "" && w.ModuleName != name {
				name += " / " + w.ModuleName
			}
			text := name + " · " + w.Branch
			if base := value(w.BaseRef); base != "" {
				text += " · 基于 " + base
			}
			facts = append(facts, deliveryFact("添加工作区", text, m.TaskDirectoryName, m.CreatedAt, m.UpdatedAt, w.GroupServiceID, w.ModuleID, w.RepositoryID, w.WorktreePath, w.Branch))
		}
		return facts
	})
}

func (a *App) rememberTestTag(ctx context.Context, path string, m domain.TaskManifest, op domain.TagOperation, commit string) {
	if op.State != domain.TagOperationSuccess || op.OperationID == "" || value(op.Tag) == "" || commit == "" {
		return
	}
	// Parallel service lanes share a single task lease, including when using
	// local-only materials. Serialize their read/merge/write sections as well.
	a.tagMemoryMu.Lock()
	defer a.tagMemoryMu.Unlock()
	a.recordDelivery(ctx, path, m.CreatedAt, true, func(live domain.TaskManifest) []taskprogress.Change {
		if live.RequirementLink != m.RequirementLink || live.FeatureBranch != m.FeatureBranch {
			return nil
		}
		for _, w := range live.Services {
			if w.GroupServiceID == op.GroupServiceID && w.ModuleID == op.ModuleID && w.RepositoryID == op.RepositoryID && w.Branch == op.SourceBranch {
				text := fmt.Sprintf("%s · %s 已推送 · 提交 %s", op.ServiceName, value(op.Tag), commit)
				return []taskprogress.Change{deliveryFact("测试 Tag", text, op.OperationID)}
			}
		}
		return nil
	})
}
