package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"silverwing-go/internal/domain"
)

type WorktreeApproval func(domain.TaskManifest, []BranchReuseConflict) error

var ErrWorktreeMissingDefaultBranch = errors.New("任务未设置默认分支，请在人工审核时填写模块目标分支，或设置任务默认分支后重新申请")

// A CLI proposal selects a configured service and module only. Never accept
// branch names, paths, strategies or reuse fingerprints from the requester.
func (s *TaskApplicationService) AddRequestedWorktree(ctx context.Context, cfg domain.AppConfig, path string, task domain.TaskManifest, serviceID, moduleID string, approve WorktreeApproval) (domain.TaskManifest, error) {
	if !cfg.WorktreeAutoApprove || approve == nil {
		return domain.TaskManifest{}, errors.New("工作区申请需要人工确认")
	}
	service, err := findEnabledService(cfg, serviceID)
	if err != nil {
		return domain.TaskManifest{}, err
	}
	module := findModule(service.Modules, moduleID)
	if module == nil || module.ID != moduleID || service.ID != serviceID {
		return domain.TaskManifest{}, errors.New("申请的服务或模块已经变化")
	}
	existing := slices.ContainsFunc(task.Services, func(w domain.ServiceWorkspace) bool { return w.GroupServiceID == serviceID })
	target := defaultTargetBranch(task.FeatureBranch, service.Modules, *module)
	if module.Strategy == domain.WorkspaceIndependentClone {
		target = ""
	} else if target == "" {
		return domain.TaskManifest{}, ErrWorktreeMissingDefaultBranch
	}
	if err := domain.NewGitWritePolicy(cfg.BlockedGitWriteBranches).RequireAllowed(target, "自动添加工作区"); err != nil {
		return domain.TaskManifest{}, err
	}
	selection := configuredModuleSelection(service, *module, service.EffectiveMasterBranch(*module), target)
	req := AddWorkspaceRequest{ServiceID: serviceID, Modules: []TaskModuleSelection{selection}}
	checks, err := CheckAppendWorktreeRemotes(ctx, s.Git, cfg, task, req)
	if err != nil {
		return domain.TaskManifest{}, err
	}
	for _, check := range checks {
		if check.Failure != nil {
			return domain.TaskManifest{}, fmt.Errorf("%s 的基线 %s 检查失败：%w", check.Repository, check.BaseRef, check.Failure)
		}
	}
	return s.addWorkspace(ctx, cfg, path, req, !existing, existing, approve)
}
