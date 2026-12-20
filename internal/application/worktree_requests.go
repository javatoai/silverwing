package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

type WorktreeProposal struct {
	Location TaskLocation
	Services []string
	Reason   string
	Wait     bool
	Timeout  time.Duration
	// Launch lets sw hand off a persisted batch so returning or cancelling
	// the CLI waiter does not interrupt a Git operation in progress.
	Launch func(WorktreeBatch) error
}

type WorktreeRequest struct {
	ID           string `json:"id"`
	BatchID      string `json:"-"`
	target       string
	ServiceID    string `json:"service_id"`
	Service      string `json:"service"`
	ModuleID     string `json:"module_id"`
	Module       string `json:"module"`
	Reason       string `json:"reason,omitempty"`
	Automatic    bool   `json:"automatic,omitempty"`
	ReviewReason string `json:"review_reason,omitempty"`
	grant        worktreeGrant
}

// A proposal is private to the local profile. It is not part of a manifest,
// AGENTS.md, a service checkout, or the shared requirement-materials repo.
func (a *App) worktreeRequestPath(owner WorktreeOwner) string {
	key := strings.Join([]string{a.Paths.ProfileID, owner.Path, owner.CreatedAt, owner.Branch, owner.Requirement}, "\x00")
	return filepath.Join(a.WorktreeRequestDirectory(), fmt.Sprintf("%x.json", sha256.Sum256([]byte(key))))
}

func (c TaskCatalog) resolve(selector string) (WorktreeRequest, error) {
	name, module, specific := strings.Cut(strings.TrimSpace(selector), ":")
	if name == "" || specific && module == "" {
		return WorktreeRequest{}, errors.New("请指定 --service 服务或服务:模块")
	}
	var items []WorktreeRequest
	matched := ""
	for _, s := range c.Services {
		if name != s.ID && name != s.Name {
			continue
		}
		if matched != "" {
			return WorktreeRequest{}, fmt.Errorf("服务 %q 名称重复，请改用服务 ID", name)
		}
		matched = s.ID
		for _, m := range s.Modules {
			if specific && module != m.ID && module != m.Name {
				continue
			}
			if m.InTask {
				if specific {
					return WorktreeRequest{}, fmt.Errorf("%s 已在当前任务中", selector)
				}
				continue
			}
			items = append(items, WorktreeRequest{ServiceID: s.ID, Service: s.Name, ModuleID: m.ID, Module: m.Name})
		}
	}
	switch len(items) {
	case 0:
		return WorktreeRequest{}, fmt.Errorf("%q 没有可添加的模块，请用 sw task services 核对", selector)
	case 1:
		return items[0], nil
	default:
		return WorktreeRequest{}, fmt.Errorf("%q 有多个可添加模块，请用 --service 服务ID:模块ID 明确指定", selector)
	}
}

// The local batch and identity are private bookkeeping, not CLI fields.
type storedProposal struct {
	WorktreeRequest
	Batch  string        `json:"batch,omitempty"`
	Target string        `json:"target,omitempty"`
	Grant  worktreeGrant `json:"grant,omitzero"`
}

func (a *App) readWorktreeRequests(owner WorktreeOwner) ([]WorktreeRequest, error) {
	path := a.worktreeRequestPath(owner)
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
	var records []storedProposal
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, fmt.Errorf("读取 Worktree 申请失败：%w", err)
	}
	items := make([]WorktreeRequest, 0, len(records))
	for _, p := range records {
		r := p.WorktreeRequest
		r.BatchID, r.target, r.grant = p.Batch, p.Target, p.Grant
		items = append(items, r)
	}
	return items, nil
}

func (a *App) pendingWorktrees(t commandTask) ([]WorktreeRequest, error) {
	if t.Manifest.LifecycleStatus == domain.TaskArchived {
		return nil, nil
	}
	requests, err := a.readWorktreeRequests(t.owner())
	if err != nil || len(requests) == 0 {
		return nil, err
	}
	return a.visibleWorktreeRequests(t, requests)
}

func (a *App) visibleWorktreeRequests(t commandTask, requests []WorktreeRequest) ([]WorktreeRequest, error) {
	catalog := t.catalog()
	var pending []WorktreeRequest
	for _, r := range requests {
		// Rehydrate names from the live catalog. Attached, disabled or no
		// longer configured modules cannot be added via a stale proposal.
		current, err := catalog.resolve(r.ServiceID + ":" + r.ModuleID)
		if err != nil || current.ServiceID != r.ServiceID || current.ModuleID != r.ModuleID || r.ID == "" {
			continue
		}
		if r.target != "" && r.target != t.worktreeTarget(r.ServiceID, r.ModuleID) {
			continue
		}
		if result, err := a.worktreeReceipt(t.owner(), r.ID); err != nil {
			return nil, err
		} else if result != nil {
			continue
		}
		current.ID, current.Reason, current.BatchID, current.target = r.ID, r.Reason, r.BatchID, r.target
		current.grant, current.ReviewReason = r.grant, r.ReviewReason
		current.Automatic = r.Automatic && t.authorizedFor(r)
		pending = append(pending, current)
	}
	return pending, nil
}

func checkRequestPath(path string) error {
	for _, p := range []string{filepath.Dir(path), path} {
		info, err := os.Lstat(p)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil || !sameTaskContextPath(real, p) || (p != path && !info.IsDir()) || (p == path && (!info.Mode().IsRegular() || info.Size() > 1<<20)) {
			return fmt.Errorf("Worktree 申请路径异常：%s", p)
		}
	}
	return nil
}

func (a *App) saveWorktreeRequests(ctx context.Context, owner WorktreeOwner, items []WorktreeRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path := a.worktreeRequestPath(owner)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := checkRequestPath(path); err != nil {
		return err
	}
	if len(items) == 0 {
		return storage.RemoveFileIfPresent(path)
	}
	records := make([]storedProposal, 0, len(items))
	for _, p := range items {
		records = append(records, storedProposal{WorktreeRequest: p, Batch: p.BatchID, Target: p.target, Grant: p.grant})
	}
	data, err := json.Marshal(records)
	if err != nil {
		return err
	}
	if len(data) > 1<<20 {
		return errors.New("Worktree 申请过多，请先处理已有申请")
	}
	return storage.WriteFileAtomic(path, data, 0o600)
}

func (a *App) RequestWorktrees(ctx context.Context, req WorktreeProposal) (WorktreeReport, error) {
	if len(req.Services) == 0 {
		return WorktreeReport{}, errors.New("请用 --service 指定至少一个服务")
	}
	reason := strings.TrimSpace(req.Reason)
	if !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > 512 || strings.ContainsRune(reason, 0) {
		return WorktreeReport{}, errors.New("申请原因最多 512 字")
	}
	if req.Wait && req.Timeout < 0 {
		return WorktreeReport{}, errors.New("等待时长必须为正数")
	}
	a.pruneWorktreeReceipts(time.Now())
	var report WorktreeReport
	var owner WorktreeOwner
	var batch WorktreeBatch
	err := a.withCommandTask(ctx, req.Location, func(t commandTask) error {
		// The manifest can already contain a new workspace while the desktop
		// is still checking Git. Preserve its queue entry until the receipt
		// is published, but don't present the module as available again.
		queue, err := a.readWorktreeRequests(t.owner())
		if err != nil {
			return err
		}
		requests, err := a.visibleWorktreeRequests(t, queue)
		if err != nil {
			return err
		}
		catalog := t.catalog()
		batchID := ""
		selected := make(map[string]bool)
		for _, selector := range req.Services {
			item, err := catalog.resolve(selector)
			if err != nil {
				return err
			}
			idx := slices.IndexFunc(requests, func(r WorktreeRequest) bool {
				return r.ServiceID == item.ServiceID && r.ModuleID == item.ModuleID
			})
			if idx < 0 {
				item.ID, item.Reason = rand.Text()[:12], reason
				if batchID == "" {
					batchID = item.ID
				}
				item.BatchID, item.target = batchID, t.worktreeTarget(item.ServiceID, item.ModuleID)
				if t.config.WorktreeAutoApprove {
					item.Automatic = true
					item.grant = worktreeGrant{Scope: t.worktreeApprovalScope(item), Reuse: t.config.WorktreeAutoReuse,
						Until: time.Now().Add(DefaultWorktreeWait).Unix()}
					batch = WorktreeBatch{Home: a.Paths.Home, Task: t.Manifest.TaskDirectoryName, ID: batchID}
				}
				requests = append(requests, item)
				queue = append(queue, item)
			} else {
				item = requests[idx]
			}
			if req.Wait && !selected[item.ID] {
				selected[item.ID] = true
				report.Results = append(report.Results, t.requestResult(item))
			}
		}
		if batchID != "" {
			if err := a.saveWorktreeRequests(ctx, t.owner(), queue); err != nil {
				return err
			}
		}
		owner = t.owner()
		report.Task = owner.TaskID
		if !req.Wait {
			report.Pending = requests
		}
		return nil
	})
	if err != nil {
		return WorktreeReport{}, err
	}
	if batch.ID != "" {
		if req.Launch != nil {
			if err := req.Launch(batch); err != nil {
				finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				review := a.requireWorktreeReview(finish, owner, WorktreeRequest{BatchID: batch.ID}, "sw 自动创建未能启动，请手动确认")
				return WorktreeReport{}, errors.Join(fmt.Errorf("无法启动 sw 自动创建，请在 Silverwing 查看申请：%w", err), review)
			}
		} else {
			if err := a.processWorktreeBatch(ctx, batch); err != nil {
				return WorktreeReport{}, err
			}
			if !req.Wait {
				return a.Worktrees(ctx, WorktreeQuery{Location: req.Location})
			}
		}
	}
	if req.Wait {
		a.waitForWorktrees(ctx, owner, req.Timeout, report.Results)
	}
	return report, nil
}

// WorktreeReview is deliberately narrower than TaskCommands. The desktop can
// inspect and dismiss proposals, but still uses its normal add-module form.
type WorktreeReview interface {
	PendingWorktrees(context.Context, WorktreeOwner) ([]WorktreeRequest, error)
	DismissWorktreeRequest(context.Context, WorktreeOwner, string) error
}

type WorktreeOwner struct {
	TaskID, Path, CreatedAt, Branch, Requirement string
}

func (t commandTask) owner() WorktreeOwner {
	m := t.Manifest
	return WorktreeOwner{TaskID: m.TaskDirectoryName, Path: t.Path, CreatedAt: m.CreatedAt, Branch: m.FeatureBranch, Requirement: m.RequirementLink}
}

func (owner WorktreeOwner) matches(t commandTask) bool {
	return owner.TaskID == t.Manifest.TaskDirectoryName && sameTaskContextPath(owner.Path, t.Path) &&
		owner.CreatedAt == t.Manifest.CreatedAt && owner.Branch == t.Manifest.FeatureBranch && owner.Requirement == t.Manifest.RequirementLink
}

func (a *App) PendingWorktrees(ctx context.Context, owner WorktreeOwner) ([]WorktreeRequest, error) {
	// Most tasks have no proposals. Window reactivation should not re-read
	// the entire configuration and manifest for an empty inbox.
	if _, err := os.Lstat(a.worktreeRequestPath(owner)); os.IsNotExist(err) {
		return nil, nil
	}
	t, err := a.commandTask(ctx, TaskLocation{TaskID: owner.TaskID})
	if err != nil {
		return nil, err
	}
	if !owner.matches(t) {
		return nil, errors.New("任务已变化，请刷新后重试")
	}
	items, err := a.pendingWorktrees(t)
	// An automatic request must not flash an approval toast or expose an
	// Ignore button while sw is already creating the workspace.
	return slices.DeleteFunc(items, func(p WorktreeRequest) bool { return p.Automatic }), err
}

func (a *App) DismissWorktreeRequest(ctx context.Context, owner WorktreeOwner, id string) error {
	return a.withCommandTask(ctx, TaskLocation{TaskID: owner.TaskID}, func(t commandTask) error {
		if !owner.matches(t) {
			return errors.New("任务已变化，请刷新后重试")
		}
		pending, err := a.pendingWorktrees(t)
		if err != nil {
			return err
		}
		for _, p := range pending {
			if p.ID == id && !p.Automatic {
				r := t.requestResult(p)
				r.finish("rejected", "用户已忽略申请")
				return a.completeWorktreeRequests(ctx, owner, []WorktreeRequestResult{r})
			}
		}
		return nil
	})
}
