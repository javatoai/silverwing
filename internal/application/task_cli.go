package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

// TaskCommands never accepts arbitrary checkout paths or branch overrides.
// Only a profile's saved policy can authorize an automatic request.
type TaskCommands interface {
	CurrentTask(context.Context, TaskLocation) (TaskInfo, error)
	TaskServices(context.Context, TaskLocation) (TaskCatalog, error)
	TaskProgress(context.Context, TaskProgressRequest) (TaskProgressResult, error)
	RecordTaskDelivery(context.Context, TaskDeliveryRequest) (TaskProgressResult, error)
	Worktrees(context.Context, WorktreeQuery) (WorktreeReport, error)
	RequestWorktrees(context.Context, WorktreeProposal) (WorktreeReport, error)
}

type TaskLocation struct {
	TaskID    string
	Directory string
}

type TaskInfo struct {
	Task        string `json:"task"`
	Path        string `json:"path"`
	Branch      string `json:"branch,omitempty"`
	Requirement string `json:"requirement,omitempty"`
	Archived    bool   `json:"archived"`
	Worktrees   int    `json:"worktrees"`
}

type TaskCatalog struct {
	Task                string               `json:"task"`
	WorktreeAutoApprove bool                 `json:"worktree_auto_approve"`
	WorktreeAutoReuse   bool                 `json:"worktree_auto_reuse"`
	Services            []TaskCatalogService `json:"services"`
}
type TaskCatalogService struct {
	ReadOnlyPath string              `json:"read_only_path,omitempty"`
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Modules      []TaskCatalogModule `json:"modules"`
}
type TaskCatalogModule struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	InTask bool   `json:"in_task"`
}

type commandTask struct {
	storage.ManifestEntry
	config      domain.AppConfig
	profileHome string
}

func (t commandTask) info() TaskInfo {
	m := t.Manifest
	return TaskInfo{Task: m.TaskDirectoryName, Path: t.Path, Branch: m.FeatureBranch, Requirement: m.RequirementLink,
		Archived: m.LifecycleStatus == domain.TaskArchived, Worktrees: len(m.Services)}
}

// Resolve against the configured task root, never an arbitrary silverwing.json
// encountered while walking up from an untrusted checkout.
func taskIDFromLocation(root string, location TaskLocation) (string, error) {
	if location.TaskID != "" {
		return location.TaskID, nil
	}
	if !filepath.IsAbs(location.Directory) {
		return "", errors.New("请在任务目录运行，或用 --task 指定任务目录名")
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(location.Directory)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", errors.New("当前目录不在 Silverwing 任务中，请用 --task 指定任务目录名")
	}
	id, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	return id, nil
}

// Other CLI processes and the desktop briefly hold the configuration,
// task or materials lock. Only retry lock acquisition and read-only checks.
// Never repeat a mutation, even if its caller returns a wrapped lock error.
func waitForTaskLock(ctx context.Context, try func() error) error {
	deadline := time.Now().Add(1500 * time.Millisecond)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := try()
		if !errors.Is(err, storage.ErrLockBusy) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("任务或配置正被使用，请稍后重试：%w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (a *App) commandTask(ctx context.Context, loc TaskLocation) (commandTask, error) {
	var task commandTask
	err := waitForTaskLock(ctx, func() error {
		var err error
		task, err = a.loadCommandTask(ctx, loc)
		return err
	})
	return task, err
}

func (a *App) loadCommandTask(ctx context.Context, loc TaskLocation) (commandTask, error) {
	if err := ctx.Err(); err != nil {
		return commandTask{}, err
	}
	cfg, err := a.cliTaskConfig(ctx)
	if err != nil {
		return commandTask{}, err
	}
	return a.loadTaskInConfig(cfg, loc)
}

func (a *App) loadTaskInConfig(cfg domain.AppConfig, loc TaskLocation) (commandTask, error) {
	root := value(cfg.TaskRoot)
	id, err := taskIDFromLocation(root, loc)
	if err != nil {
		return commandTask{}, err
	}
	entry, err := a.Manifests.LoadTask(root, id)
	if err != nil {
		return commandTask{}, fmt.Errorf("读取任务 %q 失败，请核对 --task 和数据目录：%w", id, err)
	}
	if err := workspace.NewTaskOperationLocks(a.Paths).ValidateWorkspaceDirectory(cfg, entry.Path, entry.Manifest); err != nil {
		return commandTask{}, err
	}
	return commandTask{ManifestEntry: entry, config: cfg, profileHome: a.Paths.Home}, nil
}

func (a *App) withCommandTask(ctx context.Context, loc TaskLocation, fn func(commandTask) error) error {
	return a.withLockedTask(ctx, loc, func(live commandTask) error {
		if live.Manifest.LifecycleStatus == domain.TaskArchived {
			return errors.New("任务已归档，只能查询")
		}
		return fn(live)
	})
}

// Re-open under the same task lock used by desktop mutations. Do not redirect
// a command to a replacement task or a newly selected task root. Only the
// profile-local reading index may be organized for an archived task.
func (a *App) withLockedTask(ctx context.Context, loc TaskLocation, fn func(commandTask) error) error {
	t, err := a.commandTask(ctx, loc)
	if err != nil {
		return err
	}
	locks := workspace.NewTaskOperationLocks(a.Paths)
	var result error
	err = waitForTaskLock(ctx, func() error {
		return locks.WithTask(t.Path, func() error {
			live, err := a.loadCommandTask(ctx, loc)
			if err != nil {
				return err
			}
			if !t.owner().matches(live) || value(live.Manifest.RequirementID) != value(t.Manifest.RequirementID) {
				return errors.New("任务身份或需求已变化，请重新查询")
			}
			result = fn(live)
			return nil
		})
	})
	if err != nil {
		return err
	}
	return result
}

func (a *App) CurrentTask(ctx context.Context, loc TaskLocation) (TaskInfo, error) {
	t, err := a.commandTask(ctx, loc)
	return t.info(), err
}

func (t commandTask) catalog() TaskCatalog {
	out := TaskCatalog{Task: t.Manifest.TaskDirectoryName, Services: []TaskCatalogService{}}
	out.WorktreeAutoApprove = t.config.WorktreeAutoApprove
	out.WorktreeAutoReuse = t.config.WorktreeAutoApprove && t.config.WorktreeAutoReuse
	used := map[[2]string]bool{}
	for _, w := range t.Manifest.Services {
		used[[2]string{w.GroupServiceID, w.ModuleID}] = true
	}
	repos := make(map[string]string, len(t.config.Repositories))
	for _, r := range t.config.Repositories {
		repos[r.ID] = r.RootPath
	}
	for _, svc := range t.config.ServiceCatalog() {
		if !svc.Enabled {
			continue
		}
		row := TaskCatalogService{ReadOnlyPath: repos[svc.RepositoryID], ID: svc.ID, Name: svc.DisplayName, Modules: []TaskCatalogModule{}}
		for _, m := range svc.Modules {
			row.Modules = append(row.Modules, TaskCatalogModule{ID: m.ID, Name: m.Name, InTask: used[[2]string{svc.ID, m.ID}]})
		}
		out.Services = append(out.Services, row)
	}
	return out
}

func (a *App) TaskServices(ctx context.Context, loc TaskLocation) (TaskCatalog, error) {
	t, err := a.commandTask(ctx, loc)
	if err != nil {
		return TaskCatalog{}, err
	}
	return t.catalog(), nil
}

type WorktreeQuery struct {
	Location TaskLocation
	Service  string
	Status   bool
	Doctor   bool
	Changes  bool
}

type WorktreeReport struct {
	Task      string                  `json:"task"`
	Archived  bool                    `json:"archived,omitempty"`
	Worktrees []TaskWorktree          `json:"worktrees,omitzero"`
	Pending   []WorktreeRequest       `json:"pending,omitempty"`
	Results   []WorktreeRequestResult `json:"results,omitempty"`
}

type TaskWorktree struct {
	ServiceID string                   `json:"service_id"`
	Service   string                   `json:"service"`
	ModuleID  string                   `json:"module_id"`
	Module    string                   `json:"module"`
	Path      string                   `json:"path"`
	Branch    string                   `json:"branch"`
	Base      string                   `json:"base,omitempty"`
	Strategy  domain.WorkspaceStrategy `json:"strategy"`
	Status    *TaskWorktreeStatus      `json:"status,omitempty"`
	Diagnosis *WorktreeDiagnosis       `json:"diagnosis,omitempty"`
	Changes   []WorktreeFileChange     `json:"changes,omitzero"`
}

type TaskWorktreeStatus struct {
	State   domain.WorkspaceGitHealthState `json:"state"`
	Actual  string                         `json:"actual_branch,omitempty"`
	Changed *int                           `json:"changed_files,omitempty"`
	Push    domain.LocalPushState          `json:"push,omitempty"`
	Ahead   *int                           `json:"ahead,omitempty"`
	Behind  *int                           `json:"behind,omitempty"`
	Message string                         `json:"message,omitempty"`
}

func (a *App) Worktrees(ctx context.Context, query WorktreeQuery) (WorktreeReport, error) {
	t, err := a.commandTask(ctx, query.Location)
	if err != nil {
		return WorktreeReport{}, err
	}
	pending, err := a.pendingWorktrees(t)
	if err != nil {
		return WorktreeReport{}, err
	}
	out := WorktreeReport{Task: t.Manifest.TaskDirectoryName, Worktrees: []TaskWorktree{}, Pending: pending}
	out.Archived = query.Doctor && t.Manifest.LifecycleStatus == domain.TaskArchived
	var selected []domain.ServiceWorkspace
	service, module, hasModule := strings.Cut(query.Service, ":")
	matched := ""
	for _, w := range t.Manifest.Services {
		if query.Service != "" && ((service != w.GroupServiceID && service != w.ServiceName && service != w.RepositoryID) || hasModule && (module == "" || module != w.ModuleID && module != w.ModuleName)) {
			continue
		}
		if query.Service != "" && matched != "" && (matched != w.GroupServiceID || hasModule) {
			return WorktreeReport{}, errors.New("服务或模块匹配不唯一，请使用 ID")
		}
		matched = w.GroupServiceID
		row := TaskWorktree{ServiceID: w.GroupServiceID, Service: w.ServiceName, ModuleID: w.ModuleID, Module: w.ModuleName,
			Path: w.WorktreePath, Branch: w.Branch, Base: value(w.BaseRef), Strategy: w.Strategy}
		selected = append(selected, w)
		out.Worktrees = append(out.Worktrees, row)
	}
	if query.Doctor && query.Service != "" {
		out.Pending = nil
		for _, request := range pending {
			if service != request.ServiceID && service != request.Service && request.ServiceID != matched {
				continue
			}
			if hasModule && (module == "" || module != request.ModuleID && module != request.Module) {
				continue
			}
			if matched != "" && (matched != request.ServiceID || hasModule) {
				return WorktreeReport{}, errors.New("服务或模块匹配不唯一，请使用 ID")
			}
			matched = request.ServiceID
			out.Pending = append(out.Pending, request)
		}
	}
	if query.Service != "" && len(out.Worktrees) == 0 && (!query.Doctor || len(out.Pending) == 0) {
		return WorktreeReport{}, fmt.Errorf("当前任务没有匹配 %q 的 Worktree", query.Service)
	}
	if query.Status || query.Doctor {
		reader := workspace.NewWorkspaceGitStatusReader(a.git(t.config))
		read := func(w domain.ServiceWorkspace) domain.WorkspaceGitHealth { return reader.ReadContext(ctx, w) }
		workers := 1
		if query.Doctor {
			read = reader.NewDiagnosisBatch(ctx)
			workers = 3
		}
		err = checkWorktrees(ctx, selected, workers, func(i int, w domain.ServiceWorkspace) {
			h := inspectTaskWorktree(w, read)
			out.Worktrees[i].applyHealth(w, h, query, out.Archived)
		})
		if err != nil {
			return WorktreeReport{}, err
		}
	}
	return out, nil
}

func inspectTaskWorktree(w domain.ServiceWorkspace, read func(domain.ServiceWorkspace) domain.WorkspaceGitHealth) domain.WorkspaceGitHealth {
	// A replacement link can point to a valid checkout outside this task.
	if info, err := os.Lstat(w.WorktreePath); err == nil {
		real, resolveErr := filepath.EvalSymlinks(w.WorktreePath)
		if !info.IsDir() || resolveErr != nil || !sameTaskContextPath(real, w.WorktreePath) {
			message := "工作区必须是任务内的普通目录"
			return domain.WorkspaceGitHealth{State: domain.WorkspaceGitFailed, Issue: domain.WorkspaceGitIssueIdentityMismatch, Message: &message}
		}
	} else if !os.IsNotExist(err) {
		message := err.Error()
		return domain.WorkspaceGitHealth{State: domain.WorkspaceGitFailed, Issue: domain.WorkspaceGitIssueInspectionFailed, Message: &message}
	}
	return read(w)
}
