package application

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/commandruntime"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

type appendWorktreesFunc func(context.Context, domain.AppConfig, string, workspace.AddWorkspaceRequest) (domain.TaskManifest, error)

func appendIncludes(req workspace.AddWorkspaceRequest, p WorktreeRequest) bool {
	matches := func(modules []workspace.TaskModuleSelection) bool {
		return len(modules) == 0 || slices.ContainsFunc(modules, func(m workspace.TaskModuleSelection) bool {
			return p.ModuleID == m.ID && m.Source != domain.TaskModuleTemporary
		})
	}
	if len(req.ServiceSelections) > 0 {
		return slices.ContainsFunc(req.ServiceSelections, func(s workspace.TaskServiceSelection) bool { return s.ServiceID == p.ServiceID && matches(s.Modules) })
	}
	if req.ServiceID == p.ServiceID {
		return matches(req.Modules) && (req.ModuleID == "" || p.ModuleID == req.ModuleID) && req.Source != domain.TaskModuleTemporary
	}
	return slices.Contains(req.ServiceIDs, p.ServiceID)
}

// Snapshot the IDs for the confirmed selection before Git starts. A preview,
// an abandoned form, or a late completion for a previous ID cannot resolve
// a newer request.
func (a *App) appendWithWorktreeReview(ctx context.Context, cfg domain.AppConfig, path string, before domain.TaskManifest, req workspace.AddWorkspaceRequest, expected []string, appendFn appendWorktreesFunc, message string) (ActionResult, error) {
	t := commandTask{ManifestEntry: storage.ManifestEntry{Path: path, Manifest: before}, config: cfg}
	pending, readErr := a.pendingWorktrees(t)
	for _, id := range expected {
		if readErr != nil {
			return ActionResult{}, readErr
		}
		if !slices.ContainsFunc(pending, func(p WorktreeRequest) bool { return p.ID == id }) {
			return ActionResult{}, errors.New("工作区申请已变更或处理，请关闭表单后查看最新申请")
		}
	}
	pending = slices.DeleteFunc(pending, func(p WorktreeRequest) bool { return !appendIncludes(req, p) })
	manifest, err := appendFn(ctx, cfg, path, req)
	if err == nil {
		a.afterWorktreeChange(ctx, path, before.Services, manifest)
	}
	if len(pending) > 0 && !errors.Is(err, storage.ErrLockBusy) {
		// Only the short receipt write needs the task lock. A cancelled UI job
		// must still report the outcome of an actual creation attempt.
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		readErr = a.finishWorktreeAppend(finish, t.owner(), pending, err)
	}
	if readErr != nil {
		warning := fmt.Errorf("Worktree 申请回执更新失败：%w", readErr)
		if err != nil {
			return ActionResult{}, errors.Join(err, warning)
		}
		message += "，" + warning.Error()
	}
	if err != nil {
		return ActionResult{}, err
	}
	return ActionResult{Message: message, Data: manifest}, nil
}

func (a *App) finishWorktreeAppend(ctx context.Context, owner WorktreeOwner, requests []WorktreeRequest, createErr error) error {
	loc := TaskLocation{TaskID: owner.TaskID}
	t, err := a.commandTask(ctx, loc)
	if err != nil {
		return err
	}
	if !owner.matches(t) {
		return errors.New("原任务已变化")
	}
	results := make([]WorktreeRequestResult, len(requests))
	for i, p := range requests {
		r := t.requestResult(p)
		switch {
		case p.target != "" && p.target != r.target:
			r.finish("invalidated", "关联需求、服务或仓库配置已变化")
		case createErr != nil:
			reason, _, _ := strings.Cut(commandruntime.Redact(t.config, createErr.Error()), "\n")
			r.finish("failed", "创建失败，"+reason)
		}
		results[i] = r
	}
	if err := a.diagnoseRequestedWorktrees(ctx, t, results); err != nil {
		return err
	}
	return a.withCommandTask(ctx, loc, func(live commandTask) error {
		if !owner.matches(live) {
			return errors.New("原任务已变化")
		}
		live.validateWorktreeResults(results)
		return a.completeWorktreeRequests(ctx, owner, results)
	})
}

// The Git checks intentionally run without holding the task mutation lock.
// A second snapshot catches an archive, reassignment or removal during Git I/O.
func (t commandTask) validateWorktreeResults(results []WorktreeRequestResult) {
	for i := range results {
		r := &results[i]
		if t.Manifest.LifecycleStatus == domain.TaskArchived || r.target != t.worktreeTarget(r.ServiceID, r.ModuleID) || r.CanEdit && !t.matchesReadyWorkspace(*r) {
			r.finish("invalidated", "任务、工作区或仓库配置已变化")
		}
	}
}

func (t commandTask) matchesReadyWorkspace(r WorktreeRequestResult) bool {
	return slices.ContainsFunc(t.Manifest.Services, func(w domain.ServiceWorkspace) bool {
		return w.GroupServiceID == r.ServiceID && w.ModuleID == r.ModuleID && w.Branch == r.Branch && sameTaskContextPath(w.WorktreePath, r.Path)
	})
}

// Reuse the exact same local Git inspection and editability policy as doctor.
// Look up by both IDs, never by a potentially ambiguous display name.
func (a *App) diagnoseRequestedWorktrees(ctx context.Context, t commandTask, results []WorktreeRequestResult) error {
	var selected []domain.ServiceWorkspace
	var indices []int
	for i := range results {
		r := &results[i]
		if r.Status != "" && !r.CanEdit {
			continue
		}
		idx := slices.IndexFunc(t.Manifest.Services, func(w domain.ServiceWorkspace) bool {
			return w.GroupServiceID == r.ServiceID && w.ModuleID == r.ModuleID
		})
		if idx < 0 {
			r.finish("failed", "任务中没有找到申请的工作区")
			continue
		}
		w := t.Manifest.Services[idx]
		s, err := t.config.Service(r.ServiceID)
		if err != nil || s.RepositoryID != w.RepositoryID || !slices.ContainsFunc(t.config.Repositories, func(repo domain.RepositoryConfig) bool {
			return repo.ID == w.RepositoryID && sameTaskContextPath(repo.RootPath, w.RepositoryPath)
		}) || !filepath.IsAbs(w.WorktreePath) || !sameTaskContextPath(filepath.Dir(w.WorktreePath), t.Path) || w.ModuleSource == domain.TaskModuleTemporary || r.CanEdit && !t.matchesReadyWorkspace(*r) {
			r.finish("failed", "仓库、分支或工作区目录与申请不一致")
			continue
		}
		indices = append(indices, i)
		selected = append(selected, w)
	}
	if len(selected) == 0 {
		return nil
	}
	read := workspace.NewWorkspaceGitStatusReader(a.git(t.config)).NewDiagnosisBatch(ctx)
	return checkWorktrees(ctx, selected, 3, func(i int, w domain.ServiceWorkspace) {
		r := &results[indices[i]]
		h := inspectTaskWorktree(w, read)
		d := diagnoseWorktree(w, h, t.Manifest.LifecycleStatus == domain.TaskArchived)
		r.Path, r.Branch = w.WorktreePath, value(h.ActualBranch)
		if d.CanEdit && r.Branch != "" && r.Branch == w.Branch {
			r.finish("ready", "工作区已就绪。"+d.Advice)
		} else {
			r.finish("failed", strings.TrimSpace(value(h.Message)+" "+d.Advice))
		}
	})
}
