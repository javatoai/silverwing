package application

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

const DefaultWorktreeWait = 10 * time.Minute

type WorktreeRequestResult struct {
	ID        string `json:"id"`
	ServiceID string `json:"service_id"`
	ModuleID  string `json:"module_id"`
	Status    string `json:"status"`
	Path      string `json:"path,omitempty"`
	Branch    string `json:"branch,omitempty"`
	CanEdit   bool   `json:"can_edit"`
	Message   string `json:"message"`
	target    string
}

// Bind the request to the selected repository, not display labels or mutable
// UI preferences. A retargeted service with the same ID needs new approval.
func (t commandTask) worktreeTarget(service, module string) string {
	s, err := t.config.Service(service)
	if err != nil || !s.Enabled {
		return ""
	}
	i := slices.IndexFunc(s.Modules, func(m domain.ServiceModuleConfig) bool { return m.ID == module })
	if i < 0 {
		return ""
	}
	for _, repo := range t.config.Repositories {
		if repo.ID == s.RepositoryID {
			key := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s", value(t.Manifest.RequirementID), repo.ID, repo.RootPath, repo.GitCommonDirectory, s.Modules[i].Strategy)
			return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
		}
	}
	return ""
}

func (t commandTask) requestResult(p WorktreeRequest) WorktreeRequestResult {
	return WorktreeRequestResult{ID: p.ID, ServiceID: p.ServiceID, ModuleID: p.ModuleID, target: t.worktreeTarget(p.ServiceID, p.ModuleID)}
}

func (r *WorktreeRequestResult) finish(status, message string) {
	r.Status, r.Message, r.CanEdit = status, message, status == "ready"
}

func finishWaiting(results []WorktreeRequestResult, status, message string) {
	for i := range results {
		if results[i].Status == "" {
			detail := message
			if (status == "timeout" || status == "cancelled") && results[i].Message != "" {
				detail += "。" + results[i].Message
			}
			results[i].finish(status, detail)
		}
	}
}

// RequestWorktrees releases the task lock before entering this loop. A waiter
// never cancels an application shared with another CLI process.
func (a *App) waitForWorktrees(ctx context.Context, owner WorktreeOwner, timeout time.Duration, results []WorktreeRequestResult) {
	if timeout == 0 {
		timeout = DefaultWorktreeWait
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() {
		var invalid []WorktreeRequestResult
		for _, r := range results {
			if r.Status == "invalidated" {
				invalid = append(invalid, r)
			}
		}
		if len(invalid) > 0 {
			if err := a.invalidateWorktreeRequests(ctx, owner, invalid); err != nil {
				for i := range results {
					if results[i].Status == "invalidated" {
						results[i].Message += "。无法保存回执，" + err.Error()
					}
				}
			}
		}
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				finishWaiting(results, "timeout", "等待超时，未撤回申请")
			} else {
				finishWaiting(results, "cancelled", "已停止等待，未撤回申请")
			}
			return
		case <-tick.C:
			t, err := a.commandTask(ctx, TaskLocation{TaskID: owner.TaskID})
			if ctx.Err() != nil || errors.Is(err, storage.ErrLockBusy) {
				continue
			}
			if _, statErr := os.Stat(owner.Path); err != nil || statErr != nil || !owner.matches(t) || t.Manifest.LifecycleStatus == domain.TaskArchived {
				for i := range results {
					if results[i].Status == "" || results[i].CanEdit {
						results[i].finish("invalidated", "原任务已不可用、归档或身份发生变化")
					}
				}
				return
			}
			if err := a.readWorktreeAnswers(t, results); err != nil {
				finishWaiting(results, "failed", err.Error())
				return
			}
			if slices.ContainsFunc(results, func(r WorktreeRequestResult) bool { return r.Status == "" }) {
				continue
			}
			if a.verifyReadyWorktrees(ctx, owner, t, results) {
				return
			}
		}
	}
}

// A previous module may have changed while another was awaiting approval.
// Keep the first verified answer intact if this recheck is interrupted.
func (a *App) verifyReadyWorktrees(ctx context.Context, owner WorktreeOwner, t commandTask, results []WorktreeRequestResult) bool {
	if !slices.ContainsFunc(results, func(r WorktreeRequestResult) bool { return r.CanEdit }) {
		return true
	}
	checked := slices.Clone(results)
	err := a.diagnoseRequestedWorktrees(ctx, t, checked)
	var live commandTask
	if err == nil {
		live, err = a.commandTask(ctx, TaskLocation{TaskID: owner.TaskID})
	}
	if ctx.Err() != nil || errors.Is(err, storage.ErrLockBusy) {
		for i := range results {
			if results[i].CanEdit {
				results[i].Status, results[i].CanEdit = "", false
			}
		}
		return false
	}
	if err != nil || !owner.matches(live) {
		for i := range results {
			if results[i].CanEdit {
				results[i].finish("invalidated", "核对 Git 期间原任务已不可用或身份发生变化")
			}
		}
		return true
	}
	live.validateWorktreeResults(checked)
	copy(results, checked)
	return true
}

func (a *App) readWorktreeAnswers(t commandTask, results []WorktreeRequestResult) error {
	owner := t.owner()
	// Read the queue first. The desktop publishes a receipt before it removes
	// the ID. A manifest alone is not proof that the append finished.
	queue, err := a.readWorktreeRequests(owner)
	if err != nil {
		return err
	}
	for i := range results {
		r := &results[i]
		if r.Status != "" && !r.CanEdit {
			continue
		}
		if r.target == "" || t.worktreeTarget(r.ServiceID, r.ModuleID) != r.target {
			r.finish("invalidated", "关联需求、服务或仓库配置已变化")
			continue
		}
		if r.CanEdit {
			continue
		}
		answer, err := a.worktreeReceipt(owner, r.ID)
		if err != nil {
			r.finish("failed", err.Error())
			continue
		}
		if answer != nil {
			if answer.ServiceID != r.ServiceID || answer.ModuleID != r.ModuleID {
				r.finish("invalidated", "申请目标不匹配")
				continue
			}
			switch answer.Status {
			case "rejected", "failed", "ready", "invalidated":
				r.Path, r.Branch = answer.Path, answer.Branch
				r.finish(answer.Status, answer.Message)
			default:
				r.finish("failed", "无法识别申请结果")
			}
		} else if index := slices.IndexFunc(queue, func(p WorktreeRequest) bool {
			return p.ID == r.ID && p.ServiceID == r.ServiceID && p.ModuleID == r.ModuleID
		}); index < 0 {
			r.finish("invalidated", "原申请已失效")
		} else {
			// Preserve why sw needs a human if the desktop is closed. Any
			// subsequent receipt replaces this temporary waiting message.
			r.Message = queue[index].ReviewReason
		}
	}
	return nil
}
