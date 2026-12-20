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
	"silverwing-go/internal/dragon"
	"silverwing-go/internal/snowball/dragonapi"
	"silverwing-go/internal/taskprogress"
)

// A delivery receipt is evidence, not a change to the task's summary. Build
// its key from stable operation identities, never from display text or time
// of observation. Only the digest (not the UAT nonce etc.) is persisted.
func deliveryFact(source, text string, keys ...string) taskprogress.Change {
	return taskprogress.Change{Kind: taskprogress.Delivery, Source: source, Text: text, RequestID: deliveryID(source, keys...)}
}

func deliveryID(source string, keys ...string) string {
	id := sha256.Sum256([]byte(source + "\x00" + strings.Join(keys, "\x00")))
	return fmt.Sprintf("sw:%x", id)
}

// Tag and UAT already hold the task lease. Other producers re-acquire it and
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
			if _, err := t.recordVerifiedDelivery(ctx, fact); err != nil {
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

func (a *App) rememberUAT(ctx context.Context, target uatServiceTarget, nonce string, r UATOperationResult) {
	if r.Action != "release" || r.Status != "submitted" || r.Environment != "UAT" || r.Tag == "" || nonce == "" || r.GroupID <= 0 || target.ServiceID == "" {
		return
	}
	a.recordDelivery(ctx, target.TaskPath, target.TaskCreatedAt, true, func(m domain.TaskManifest) []taskprogress.Change {
		for _, w := range m.Services {
			if w.GroupServiceID == target.ServiceID && w.RepositoryID == target.RepositoryID && (target.ModuleID == "" || target.ModuleID == w.ModuleID) {
				text := fmt.Sprintf("%s · %s · 已提交", r.Service, r.Tag)
				if r.Group != "" {
					text += " · " + r.Group
				}
				return []taskprogress.Change{deliveryFact("UAT 发布", text, nonce, target.ServiceID, fmt.Sprint(r.GroupID))}
			}
		}
		return nil
	})
}

func (a *App) rememberDragon(ctx context.Context, store dragonQAStore, r dragonQARecord, approval dragon.Approval) {
	if r.Phase != DragonQAApproved || r.ApprovalID == "" || r.ApprovalID != approval.ID || r.ApprovalURL == "" || r.TaskID != store.task.TaskID {
		return
	}
	a.recordDelivery(ctx, store.task.TaskPath, store.task.TaskCreatedAt, false, func(m domain.TaskManifest) []taskprogress.Change {
		if m.RequirementLink != r.RequirementURL {
			return nil
		}
		services := make([]string, 0, len(r.Services))
		for _, s := range r.Services {
			services = append(services, s.Name)
		}
		text := "已提交 · 审批单 " + r.ApprovalID
		if len(services) > 0 {
			text += " · " + strings.Join(services, "、")
		}
		// The fixed form sends a version policy (currently “最新”), not
		// necessarily the Tag last pushed for this task.
		if apps, err := dragonapi.ResolveApplications(services); err == nil && len(apps) > 0 {
			text += " · 提测版本 " + apps[0].Version
		}
		if approval.Status != "" {
			text += " · " + approval.Status
		}
		return []taskprogress.Change{deliveryFact("青龙提测", text, approval.ID)}
	})
}
