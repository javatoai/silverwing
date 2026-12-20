package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/process"
)

var ErrWorktreeBranchInUse = errors.New("已在其他工作树检出")

type BranchReuseKey struct {
	RepositoryID     string `json:"repositoryId"`
	Branch           string `json:"branch"`
	StateFingerprint string `json:"stateFingerprint"`
}

var errRemoteBranchMissing = errors.New("远程分支不存在")

type BranchReuseConflict struct {
	Key                     BranchReuseKey           `json:"key"`
	ServiceID               string                   `json:"serviceId"`
	ServiceName             string                   `json:"serviceName"`
	ModuleName              string                   `json:"moduleName"`
	LocalExists             bool                     `json:"localExists"`
	RemoteRefs              []string                 `json:"remoteRefs"`
	OccupiedWorktreePaths   []string                 `json:"occupiedWorktreePaths"`
	LockedWorktreePaths     []string                 `json:"lockedWorktreePaths"`
	Strategy                domain.WorkspaceStrategy `json:"strategy"`
	ReusesRemoteCloneTarget bool                     `json:"reusesRemoteCloneTarget"`
	RequiresForceAttach     bool                     `json:"requiresForceAttach"`
}

type TaskModuleSelection struct {
	ID               string                   `json:"id"`
	Name             string                   `json:"name"`
	Strategy         domain.WorkspaceStrategy `json:"strategy"`
	BaseRef          string                   `json:"baseRef"`
	BaseRemote       string                   `json:"baseRemote"`
	TargetBranch     string                   `json:"targetBranch"`
	Source           domain.TaskModuleSource  `json:"source"`
	TagEnabled       bool                     `json:"tagEnabled"`
	TagMode          domain.TagBuildMode      `json:"tagMode"`
	TagTargetRef     string                   `json:"tagTargetRef"`
	TagMessagePrefix string                   `json:"tagMessagePrefix"`
}

type TaskServiceSelection struct {
	ServiceID string                `json:"serviceId"`
	Modules   []TaskModuleSelection `json:"modules"`
}
type ModuleBaseOverride struct {
	ServiceID    string `json:"serviceId"`
	ModuleID     string `json:"moduleId"`
	BaseRef      string `json:"baseRef"`
	TargetBranch string `json:"targetBranch"`
}

type WorkspaceProvisionRequest struct {
	TaskDirectory            string
	Repository               domain.RepositoryConfig
	Service                  domain.GroupServiceConfig
	RequestedFeatureBranch   string
	ConfirmedBranchReuseKeys []BranchReuseKey
	ModuleBranches           map[string]string
	ModuleSources            map[string]domain.TaskModuleSource
	ModuleDisplayNames       map[string]string
	taskDirectoryOwner       os.FileInfo

	// A new task collects partial workspaces for rollback after all services exit.
	deferWorkspaceRollback bool
}

func (r WorkspaceProvisionRequest) verifyTaskDirectory() error {
	if r.taskDirectoryOwner == nil {
		return nil
	}
	return verifyOwnedTaskDirectory(r.TaskDirectory, r.taskDirectoryOwner)
}

func (r WorkspaceProvisionRequest) prepareTaskDirectory() error {
	if r.taskDirectoryOwner != nil {
		return r.verifyTaskDirectory()
	}
	return os.MkdirAll(r.TaskDirectory, 0o755)
}

type workspaceProvisionCleanupError struct {
	Path  string
	Cause error
}

func (e *workspaceProvisionCleanupError) Error() string {
	return fmt.Sprintf("工作区清理未完成，请检查 %s：%v", e.Path, e.Cause)
}

func (e *workspaceProvisionCleanupError) Unwrap() error { return e.Cause }

func emitProvisionCleanupFailure(onProgress func(TaskCreationProgress), service domain.GroupServiceConfig, module domain.ServiceModuleConfig, err error) {
	var cleanup *workspaceProvisionCleanupError
	if !errors.As(err, &cleanup) {
		return
	}
	event := taskCreationProgressForModule(service, module, TaskCreationPhaseRollback)
	event.Status = TaskCreationProgressFailed
	event.Message = cleanup.Error()
	emitTaskCreationProgress(onProgress, event)
}

func runWorkspaceRollback(onProgress func(TaskCreationProgress), ws domain.ServiceWorkspace, cleanup func() error) error {
	event := taskCreationProgressForWorkspace(ws, TaskCreationPhaseRollback)
	return runTaskCreationProgress(onProgress, event, "正在回滚模块工作区", "模块工作区已回滚", func() error {
		if err := cleanup(); err != nil {
			return &workspaceProvisionCleanupError{Path: ws.WorktreePath, Cause: err}
		}
		return nil
	})
}

type WorkspaceProvisioner interface {
	Strategy() domain.WorkspaceStrategy
	Provision(context.Context, WorkspaceProvisionRequest, func(process.StreamEvent)) ([]domain.ServiceWorkspace, error)
	Rollback(context.Context, WorkspaceProvisionRequest, []domain.ServiceWorkspace) error
}

// WorkspaceProvisionerWithProgress is an optional per-operation capability. The
// legacy provisioner contract remains usable without a progress observer.
type WorkspaceProvisionerWithProgress interface {
	ProvisionWithProgress(context.Context, WorkspaceProvisionRequest, func(process.StreamEvent), func(TaskCreationProgress)) ([]domain.ServiceWorkspace, error)
}

// WorkspaceRollbackWithProgress is an optional rollback observer capability.
// It does not alter the legacy provisioner result contract.
type WorkspaceRollbackWithProgress interface {
	RollbackWithProgress(context.Context, WorkspaceProvisionRequest, []domain.ServiceWorkspace, func(TaskCreationProgress)) error
}

func gitCleanupProgressFailure(operation string, result process.Result) error {
	if result.Successful() {
		return nil
	}
	details := strings.TrimSpace(result.Stderr)
	if details == "" {
		details = strings.TrimSpace(result.Stdout)
	}
	if details == "" {
		return fmt.Errorf("%s未成功，Git 退出码 %d，请检查仓库状态", operation, result.ExitCode)
	}
	return fmt.Errorf("%s未成功，Git 退出码 %d：%s；请检查仓库状态", operation, result.ExitCode, details)
}

type WorkspaceProvisioningService struct {
	byStrategy map[domain.WorkspaceStrategy]WorkspaceProvisioner
}

type completedProvision struct {
	request    WorkspaceProvisionRequest
	workspaces []domain.ServiceWorkspace
}

func NewWorkspaceProvisioningService(git *GitClient, bootstrap *BootstrapService, locks *OperationLocks) *WorkspaceProvisioningService {
	standard := &StandardWorktreeProvisioner{Git: git, Bootstrap: bootstrap, Locks: locks}
	clone := &IndependentCloneProvisioner{Git: git, Bootstrap: bootstrap}
	return NewWorkspaceProvisioningServiceWith([]WorkspaceProvisioner{standard, clone})
}

func NewWorkspaceProvisioningServiceWith(provisioners []WorkspaceProvisioner) *WorkspaceProvisioningService {
	registered := make(map[domain.WorkspaceStrategy]WorkspaceProvisioner, len(provisioners))
	for _, p := range provisioners {
		if p != nil {
			registered[p.Strategy()] = p
		}
	}
	return &WorkspaceProvisioningService{byStrategy: registered}
}

func (s *WorkspaceProvisioningService) Provision(ctx context.Context, request WorkspaceProvisionRequest, onOutput func(process.StreamEvent)) ([]domain.ServiceWorkspace, error) {
	return s.ProvisionWithProgress(ctx, request, onOutput, nil)
}

func (s *WorkspaceProvisioningService) ProvisionWithProgress(ctx context.Context, request WorkspaceProvisionRequest, onOutput func(process.StreamEvent), onProgress func(TaskCreationProgress)) ([]domain.ServiceWorkspace, error) {
	ctx = workspaceBatchContext(ctx)
	checking := TaskCreationProgress{Phase: TaskCreationPhaseChecking, ServiceID: request.Service.ID, ServiceName: request.Service.DisplayName}
	var branches, names map[string]string
	if err := runTaskCreationProgress(onProgress, checking, "正在检查模块配置", "模块配置检查完成", func() error {
		var err error
		branches, err = resolveModuleTargets(request)
		if err != nil {
			return err
		}
		names, err = resolveModuleDisplayNames(request)
		return err
	}); err != nil {
		return nil, err
	}
	var completed []completedProvision
	finish := func(cause error) ([]domain.ServiceWorkspace, error) {
		if cause != nil && !request.deferWorkspaceRollback {
			return rollbackProvisioning(ctx, s, completed, cause, onProgress)
		}
		var result []domain.ServiceWorkspace
		for _, item := range completed {
			result = append(result, item.workspaces...)
		}
		return result, cause
	}
	for _, module := range request.Service.Modules {
		if err := ctx.Err(); err != nil {
			return finish(err)
		}
		moduleRequest := request
		moduleRequest.Service = request.Service
		moduleRequest.Service.Modules = []domain.ServiceModuleConfig{module}
		moduleRequest.ModuleBranches = map[string]string{module.ID: branches[module.ID]}
		moduleRequest.ModuleSources = map[string]domain.TaskModuleSource{}
		if source, ok := request.ModuleSources[module.ID]; ok {
			moduleRequest.ModuleSources[module.ID] = source
		}
		moduleRequest.ModuleDisplayNames = map[string]string{module.ID: names[module.ID]}
		p := s.byStrategy[module.Strategy]
		if p == nil {
			return finish(fmt.Errorf("未注册工作区策略：%s", module.Strategy))
		}
		var workspaces []domain.ServiceWorkspace
		var err error
		if progressProvisioner, ok := p.(WorkspaceProvisionerWithProgress); ok {
			workspaces, err = progressProvisioner.ProvisionWithProgress(ctx, moduleRequest, onOutput, onProgress)
		} else {
			workspaces, err = p.Provision(ctx, moduleRequest, onOutput)
		}
		if err == nil || request.deferWorkspaceRollback {
			completed = append(completed, completedProvision{moduleRequest, workspaces})
		}
		if err != nil {
			return finish(err)
		}
	}
	return finish(nil)
}

func rollbackProvisioning(ctx context.Context, s *WorkspaceProvisioningService, completed []completedProvision, primary error, onProgress func(TaskCreationProgress)) ([]domain.ServiceWorkspace, error) {
	for i := len(completed) - 1; i >= 0; i-- {
		item := completed[i]
		if err := s.RollbackWithProgress(ctx, item.request, item.workspaces, onProgress); err != nil {
			primary = errors.Join(primary, err)
		}
	}
	return nil, primary
}

func (s *WorkspaceProvisioningService) Rollback(ctx context.Context, request WorkspaceProvisionRequest, workspaces []domain.ServiceWorkspace) error {
	return s.RollbackWithProgress(ctx, request, workspaces, nil)
}

func (s *WorkspaceProvisioningService) RollbackWithProgress(ctx context.Context, request WorkspaceProvisionRequest, workspaces []domain.ServiceWorkspace, onProgress func(TaskCreationProgress)) error {
	ctx = context.WithoutCancel(workspaceBatchContext(ctx))
	for i := len(workspaces) - 1; i >= 0; i-- {
		ws := workspaces[i]
		var module *domain.ServiceModuleConfig
		for j := range request.Service.Modules {
			if request.Service.Modules[j].ID == ws.ModuleID {
				module = &request.Service.Modules[j]
				break
			}
		}
		if module == nil {
			return runWorkspaceRollback(onProgress, ws, func() error {
				return fmt.Errorf("回滚请求缺少模块快照：%s", ws.ModuleID)
			})
		}
		r := request
		r.Service = request.Service
		r.Service.Modules = []domain.ServiceModuleConfig{*module}
		if p := s.byStrategy[ws.Strategy]; p != nil {
			if progresser, ok := p.(WorkspaceRollbackWithProgress); ok {
				if err := progresser.RollbackWithProgress(ctx, r, []domain.ServiceWorkspace{ws}, onProgress); err != nil {
					return err
				}
				continue
			}
			if err := runWorkspaceRollback(onProgress, ws, func() error {
				if err := r.verifyTaskDirectory(); err != nil {
					return err
				}
				return p.Rollback(ctx, r, []domain.ServiceWorkspace{ws})
			}); err != nil {
				return err
			}
		} else {
			return runWorkspaceRollback(onProgress, ws, func() error {
				return fmt.Errorf("未注册工作区策略：%s", ws.Strategy)
			})
		}
	}
	return nil
}

func moduleMasterBranch(service domain.GroupServiceConfig, module domain.ServiceModuleConfig) string {
	if module.MasterBranch != nil && strings.TrimSpace(*module.MasterBranch) != "" {
		return strings.TrimSpace(*module.MasterBranch)
	}
	return strings.TrimSpace(service.MasterBranch)
}
func moduleMasterRemote(service domain.GroupServiceConfig, module domain.ServiceModuleConfig) (string, error) {
	ref, err := ParseRemoteBranchRef(moduleMasterBranch(service, module))
	if err != nil {
		return "", err
	}
	return ref.Remote, nil
}
func moduleEffectiveTagTarget(service domain.GroupServiceConfig, module domain.ServiceModuleConfig) string {
	if !module.TagEnabled || module.TagMode != domain.TagBuildMergeToTargetBranch {
		return ""
	}
	if module.TagTargetRef != nil && strings.TrimSpace(*module.TagTargetRef) != "" {
		return *module.TagTargetRef
	}
	return service.TestTagBaselineRef
}
func moduleEffectiveName(module domain.ServiceModuleConfig) string {
	name := strings.TrimSpace(module.Name)
	if name == "" {
		return "default"
	}
	return name
}

func moduleDirectoryName(service domain.GroupServiceConfig, module domain.ServiceModuleConfig) (string, error) {
	serviceName, err := SafeDirectoryName(service.DisplayName)
	if err != nil {
		return "", err
	}
	moduleName := strings.ReplaceAll(moduleEffectiveName(module), "/", "-")
	moduleName, err = SafeDirectoryName(moduleName)
	if err != nil {
		return "", err
	}
	return serviceName + "-" + moduleName, nil
}
func defaultTargetBranch(requested string, modules []domain.ServiceModuleConfig, module domain.ServiceModuleConfig) string {
	if strings.TrimSpace(requested) == "" {
		return ""
	}
	if len(modules) == 1 {
		return strings.TrimSpace(requested)
	}
	return strings.TrimSpace(requested) + "-" + moduleEffectiveName(module)
}

func resolveModuleTargets(request WorkspaceProvisionRequest) (map[string]string, error) {
	targets := map[string]string{}
	for _, module := range request.Service.Modules {
		target := strings.TrimSpace(request.ModuleBranches[module.ID])
		if target == "" && module.Strategy == domain.WorkspaceStandardWorktree {
			target = defaultTargetBranch(request.RequestedFeatureBranch, request.Service.Modules, module)
		}
		targets[module.ID] = target
	}
	seen := map[string]string{}
	for _, module := range request.Service.Modules {
		if module.Strategy != domain.WorkspaceStandardWorktree {
			continue
		}
		target := targets[module.ID]
		if target == "" {
			continue
		}
		key := strings.ToLower(target)
		if previous := seen[key]; previous != "" {
			return nil, fmt.Errorf("同一服务的 Worktree 模块目标分支不能重复：%s", target)
		}
		seen[key] = target
	}
	return targets, nil
}
func resolveModuleDisplayNames(request WorkspaceProvisionRequest) (map[string]string, error) {
	result := map[string]string{}
	for _, module := range request.Service.Modules {
		name := request.ModuleDisplayNames[module.ID]
		if strings.TrimSpace(name) == "" {
			base := moduleMasterBranch(request.Service, module)
			configured := strings.TrimSpace(module.Name)
			if configured == "" || (len(request.Service.Modules) == 1 && configured == "default") {
				if len(request.Service.Modules) == 1 {
					name = request.Service.DisplayName
				} else {
					name = base[strings.LastIndex(base, "/")+1:]
				}
			} else {
				name = configured
			}
		}
		result[module.ID] = name
	}
	return result, nil
}

func branchReuseFingerprint(localSHA string, remoteRefs []string, worktrees []WorktreeRecord) string {
	refs := append([]string(nil), remoteRefs...)
	sort.Slice(refs, func(i, j int) bool { return strings.SplitN(refs[i], "@", 2)[0] < strings.SplitN(refs[j], "@", 2)[0] })
	records := append([]WorktreeRecord(nil), worktrees...)
	sort.Slice(records, func(i, j int) bool { return records[i].Path < records[j].Path })
	remoteParts := make([]string, 0, len(refs))
	for _, ref := range refs {
		remoteParts = append(remoteParts, ref)
	}
	worktreeParts := make([]string, 0, len(records))
	for _, wt := range records {
		worktreeParts = append(worktreeParts, fmt.Sprintf("%s|%t", wt.Path, wt.Locked))
	}
	return fmt.Sprintf("local=%s;remotes=%s;worktrees=%s", localSHA, strings.Join(remoteParts, ","), strings.Join(worktreeParts, ","))
}
func confirmedReuse(request WorkspaceProvisionRequest, key BranchReuseKey) bool {
	for _, c := range request.ConfirmedBranchReuseKeys {
		if c.RepositoryID == key.RepositoryID && c.Branch == key.Branch && (c.StateFingerprint == "" || c.StateFingerprint == key.StateFingerprint) {
			return true
		}
	}
	return false
}

type WorkspaceBranchReuseInspector struct {
	Git   *GitClient
	Locks *OperationLocks
}

func NewWorkspaceBranchReuseInspector(git *GitClient, locks *OperationLocks) *WorkspaceBranchReuseInspector {
	if git == nil {
		git = NewGitClient(nil, "")
	}
	if locks == nil {
		locks = NewOperationLocks("")
	}
	return &WorkspaceBranchReuseInspector{Git: git, Locks: locks}
}
func (i *WorkspaceBranchReuseInspector) Inspect(ctx context.Context, repository domain.RepositoryConfig, service domain.GroupServiceConfig, requestedBranch string, moduleBranches map[string]string) ([]BranchReuseConflict, error) {
	return i.InspectWithProgress(ctx, repository, service, requestedBranch, moduleBranches, nil)
}

func (i *WorkspaceBranchReuseInspector) InspectWithProgress(ctx context.Context, repository domain.RepositoryConfig, service domain.GroupServiceConfig, requestedBranch string, moduleBranches map[string]string, onProgress func(TaskCreationProgress)) ([]BranchReuseConflict, error) {
	ctx = workspaceBatchContext(ctx)
	root, err := filepath.Abs(repository.RootPath)
	if err != nil {
		return nil, err
	}
	common, err := gitCommonDirectoryContext(ctx, i.Git, root)
	if err != nil {
		return nil, err
	}
	var conflicts []BranchReuseConflict
	err = i.Locks.WithRepository(common, func() error {
		top, err := i.Git.TopLevel(root)
		if err != nil {
			return err
		}
		top, _ = canonicalPath(top)
		expected, _ := canonicalPath(root)
		if top != expected {
			return fmt.Errorf("配置的仓库路径已不再是 Git 顶层目录：%s", root)
		}
		actualCommon, err := i.Git.CommonDirectory(root)
		if err != nil {
			return err
		}
		actualCommon, _ = canonicalPath(actualCommon)
		expectedCommon, _ := canonicalPath(repository.GitCommonDirectory)
		if actualCommon != expectedCommon {
			return fmt.Errorf("配置的仓库 Git 身份已变化：%s", root)
		}
		request := WorkspaceProvisionRequest{TaskDirectory: root, Repository: repository, Service: service, RequestedFeatureBranch: requestedBranch, ModuleBranches: moduleBranches}
		targets, err := resolveModuleTargets(request)
		if err != nil {
			return err
		}
		for _, module := range service.Modules {
			if err := ctx.Err(); err != nil {
				return err
			}
			target := targets[module.ID]
			checking := taskCreationProgressForModule(service, module, TaskCreationPhaseChecking)
			var conflict *BranchReuseConflict
			err := runTaskCreationProgress(onProgress, checking, "正在检查模块工作区与远端分支", "模块工作区与远端分支检查完成", func() error {
				refresh := taskCreationProgressForModule(service, module, TaskCreationPhaseRefreshingRemote)
				return runTaskCreationProgress(onProgress, refresh, "正在复核远端分支引用", "远端分支引用复核完成", func() error {
					if module.Strategy == domain.WorkspaceIndependentClone {
						var inspectErr error
						conflict, inspectErr = i.inspectClone(ctx, repository, service, module, target)
						return inspectErr
					}
					var inspectErr error
					conflict, inspectErr = i.inspectWorktree(ctx, repository, service, module, target, root)
					return inspectErr
				})
			})
			if err != nil {
				return err
			}
			if conflict != nil {
				conflicts = append(conflicts, *conflict)
			}
		}
		return nil
	})
	return conflicts, err
}

func (i *WorkspaceBranchReuseInspector) inspectClone(ctx context.Context, repository domain.RepositoryConfig, service domain.GroupServiceConfig, module domain.ServiceModuleConfig, target string) (*BranchReuseConflict, error) {
	base, err := ParseRemoteBranchRef(moduleMasterBranch(service, module))
	if err != nil {
		return nil, err
	}
	if _, err = i.remoteHeadSHA(ctx, repository, base.Remote, base.Branch); errors.Is(err, errRemoteBranchMissing) {
		return nil, fmt.Errorf("远程克隆分支不存在：%s", FormatRemoteBranchRef(base))
	} else if err != nil {
		return nil, err
	}
	if target == "" {
		return nil, nil
	}
	sha, err := i.remoteHeadSHA(ctx, repository, base.Remote, target)
	if errors.Is(err, errRemoteBranchMissing) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &BranchReuseConflict{Key: BranchReuseKey{repository.ID, target, fmt.Sprintf("clone-remote=%s/%s@%s", base.Remote, target, sha)}, ServiceID: service.ID, ServiceName: service.DisplayName, ModuleName: moduleEffectiveName(module), RemoteRefs: []string{base.Remote + "/" + target}, Strategy: domain.WorkspaceIndependentClone, ReusesRemoteCloneTarget: true}, nil
}
func (i *WorkspaceBranchReuseInspector) inspectWorktree(ctx context.Context, repository domain.RepositoryConfig, service domain.GroupServiceConfig, module domain.ServiceModuleConfig, branch, root string) (*BranchReuseConflict, error) {
	if strings.TrimSpace(branch) == "" {
		return nil, fmt.Errorf("Worktree 模块目标分支不能为空：%s", module.Name)
	}
	remote, err := moduleMasterRemote(service, module)
	if err != nil {
		return nil, err
	}
	if err = fetchWorktreeRemote(ctx, i.Git, root, remote); err != nil {
		return nil, err
	}
	local, err := i.Git.RunContext(ctx, root, 2*time.Minute, false, false, "rev-parse", "--verify", "refs/heads/"+branch)
	if err != nil {
		return nil, err
	}
	localSHA := ""
	if local.ExitCode == 0 {
		localSHA = strings.TrimSpace(local.Stdout)
	}
	remoteRef := remote + "/" + branch
	remoteResult, err := i.Git.RunContext(ctx, root, 2*time.Minute, false, false, "rev-parse", "--verify", "refs/remotes/"+remoteRef)
	if err != nil {
		return nil, err
	}
	refs := []string{}
	if remoteResult.ExitCode == 0 {
		refs = append(refs, remoteRef+"@"+strings.TrimSpace(remoteResult.Stdout))
	}
	if localSHA == "" && len(refs) == 0 {
		return nil, nil
	}
	if localSHA != "" {
		all, err := i.Git.Worktrees(root)
		if err != nil {
			return nil, err
		}
		for _, wt := range all {
			if wt.Branch == branch {
				return nil, fmt.Errorf("分支 %s %w：%s", branch, ErrWorktreeBranchInUse, wt.Path)
			}
		}
	}
	display := moduleEffectiveName(module)
	if len(service.Modules) == 1 && display == "default" {
		display = service.DisplayName
	}
	if len(service.Modules) > 1 && display == "default" {
		base := moduleMasterBranch(service, module)
		display = base[strings.LastIndex(base, "/")+1:]
	}
	return &BranchReuseConflict{Key: BranchReuseKey{repository.ID, branch, branchReuseFingerprint(localSHA, refs, nil)}, ServiceID: service.ID, ServiceName: service.DisplayName, ModuleName: display, LocalExists: localSHA != "", RemoteRefs: stripRemoteRefHashes(refs), Strategy: domain.WorkspaceStandardWorktree}, nil
}

func stripRemoteRefHashes(refs []string) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		out = append(out, ref[:strings.LastIndex(ref, "@")])
	}
	return out
}
func (i *WorkspaceBranchReuseInspector) remoteHeadSHA(ctx context.Context, repository domain.RepositoryConfig, remote, branch string) (string, error) {
	url, err := sourceRemoteURL(i.Git, repository, remote)
	if err != nil {
		return "", err
	}
	result, err := i.Git.RunContext(ctx, repository.RootPath, 5*time.Minute, false, false, "ls-remote", "--exit-code", "--heads", url, "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	if result.ExitCode == 2 {
		return "", errRemoteBranchMissing
	}
	if result.ExitCode != 0 {
		return "", &GitException{Message: fmt.Sprintf("检查远程分支失败：%s/%s", remote, branch), Result: result}
	}
	for _, line := range strings.Split(result.Stdout, "\n") {
		if strings.TrimSpace(line) != "" {
			return strings.TrimSpace(strings.SplitN(line, "\t", 2)[0]), nil
		}
	}
	return "", fmt.Errorf("远程分支不存在：%s/%s", remote, branch)
}

func sourceRemoteURL(git *GitClient, repository domain.RepositoryConfig, remote string) (string, error) {
	url, err := git.RemoteURL(repository.RootPath, remote)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(url) != "" {
		return strings.TrimSpace(url), nil
	}
	if remote == "origin" && repository.OriginURL != nil && strings.TrimSpace(*repository.OriginURL) != "" {
		return strings.TrimSpace(*repository.OriginURL), nil
	}
	return "", fmt.Errorf("仓库未配置可用于独立克隆的远程：%s", remote)
}

type StandardWorktreeProvisioner struct {
	Git       *GitClient
	Bootstrap *BootstrapService
	Locks     *OperationLocks
}

func (p *StandardWorktreeProvisioner) Strategy() domain.WorkspaceStrategy {
	return domain.WorkspaceStandardWorktree
}
func (p *StandardWorktreeProvisioner) Provision(ctx context.Context, request WorkspaceProvisionRequest, onOutput func(process.StreamEvent)) ([]domain.ServiceWorkspace, error) {
	return p.ProvisionWithProgress(ctx, request, onOutput, nil)
}

func (p *StandardWorktreeProvisioner) ProvisionWithProgress(ctx context.Context, request WorkspaceProvisionRequest, onOutput func(process.StreamEvent), onProgress func(TaskCreationProgress)) ([]domain.ServiceWorkspace, error) {
	ctx = workspaceBatchContext(ctx)
	checking := TaskCreationProgress{Phase: TaskCreationPhaseChecking, ServiceID: request.Service.ID, ServiceName: request.Service.DisplayName}
	root := ""
	common := ""
	if err := runTaskCreationProgress(onProgress, checking, "正在检查仓库路径", "仓库路径检查完成", func() error {
		var err error
		root, err = filepath.Abs(request.Repository.RootPath)
		if err != nil {
			return err
		}
		common, err = gitCommonDirectoryContext(ctx, p.Git, root)
		return err
	}); err != nil {
		return nil, err
	}
	var result []domain.ServiceWorkspace
	err := p.Locks.WithRepository(common, func() error {
		var inner error
		result, inner = p.provisionLocked(ctx, request, root, onOutput, onProgress)
		return inner
	})
	return result, err
}
func (p *StandardWorktreeProvisioner) provisionLocked(ctx context.Context, request WorkspaceProvisionRequest, root string, onOutput func(process.StreamEvent), onProgress func(TaskCreationProgress)) ([]domain.ServiceWorkspace, error) {
	checking := TaskCreationProgress{Phase: TaskCreationPhaseChecking, ServiceID: request.Service.ID, ServiceName: request.Service.DisplayName}
	var branches map[string]string
	if err := runTaskCreationProgress(onProgress, checking, "正在复核仓库身份和模块分支", "仓库身份和模块分支检查完成", func() error {
		top, err := p.Git.TopLevel(root)
		if err != nil {
			return err
		}
		top, _ = canonicalPath(top)
		expected, _ := canonicalPath(root)
		if top != expected {
			return fmt.Errorf("配置的仓库路径已不再是 Git 顶层目录：%s", root)
		}
		common, err := p.Git.CommonDirectory(root)
		if err != nil {
			return err
		}
		common, _ = canonicalPath(common)
		expectedCommon, _ := canonicalPath(request.Repository.GitCommonDirectory)
		if common != expectedCommon {
			return fmt.Errorf("仓库 Git 身份已变化，请先手动刷新并检查配置")
		}
		if err := request.prepareTaskDirectory(); err != nil {
			return err
		}
		branches, err = resolveModuleTargets(request)
		if err != nil {
			return err
		}
		if err := requireNoBranchPathConflicts(values(branches)); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return nil, err
	}
	created := []domain.ServiceWorkspace{}
	for _, module := range request.Service.Modules {
		if err := ctx.Err(); err != nil {
			return rollbackStandardWithProgress(ctx, p, request, created, err, onProgress)
		}
		preparing := taskCreationProgressForModule(request.Service, module, TaskCreationPhasePreparingWorktree)
		emitTaskCreationProgress(onProgress, TaskCreationProgress{Phase: preparing.Phase, Status: TaskCreationProgressStarted, ServiceID: preparing.ServiceID, ServiceName: preparing.ServiceName, ModuleID: preparing.ModuleID, ModuleName: preparing.ModuleName, Message: "正在准备 Worktree"})
		failPreparation := func(cause error) ([]domain.ServiceWorkspace, error) {
			failed := preparing
			failed.Status = TaskCreationProgressFailed
			failed.Message = cause.Error()
			emitTaskCreationProgress(onProgress, failed)
			return rollbackStandardWithProgress(ctx, p, request, created, cause, onProgress)
		}
		branch := branches[module.ID]
		if branch == "" {
			return failPreparation(fmt.Errorf("Worktree 模块目标分支不能为空：%s", module.Name))
		}
		directory, err := moduleDirectoryName(request.Service, module)
		if err != nil {
			return failPreparation(err)
		}
		target := filepath.Clean(filepath.Join(request.TaskDirectory, directory))
		taskAbs, _ := filepath.Abs(request.TaskDirectory)
		targetAbs, _ := filepath.Abs(target)
		if filepath.Dir(targetAbs) != filepath.Clean(taskAbs) {
			return failPreparation(fmt.Errorf("Worktree 必须位于任务目录的直接子级"))
		}
		baseRef := moduleMasterBranch(request.Service, module)
		base, err := ParseRemoteBranchRef(baseRef)
		if err != nil {
			return failPreparation(err)
		}
		baseBranch := normalizeBaseRef(baseRef)
		remoteBaseRef := base.Remote + "/" + baseBranch
		refresh := taskCreationProgressForModule(request.Service, module, TaskCreationPhaseRefreshingRemote)
		err = runTaskCreationProgress(onProgress, refresh, "正在刷新远程主分支", "远程主分支已刷新", func() error {
			if err := fetchWorktreeRemote(ctx, p.Git, root, base.Remote); err != nil {
				return err
			}
			exists, err := p.Git.RefExists(root, "refs/remotes/"+remoteBaseRef)
			if err != nil {
				return err
			}
			if !exists {
				return fmt.Errorf("远程主分支不存在：%s", remoteBaseRef)
			}
			return nil
		})
		if err != nil {
			return failPreparation(err)
		}
		validator := NewBranchReferenceValidator(p.Git)
		if !validator.IsValid(branch) {
			return failPreparation(fmt.Errorf("分支名不合法：%s", branch))
		}
		localResult, err := p.Git.RunContext(ctx, root, 2*time.Minute, false, false, "rev-parse", "--verify", "refs/heads/"+branch)
		if err != nil {
			return failPreparation(err)
		}
		localSHA := ""
		if localResult.ExitCode == 0 {
			localSHA = strings.TrimSpace(localResult.Stdout)
		}
		localExists := localSHA != ""
		remoteRef := base.Remote + "/" + branch
		remoteResult, err := p.Git.RunContext(ctx, root, 2*time.Minute, false, false, "rev-parse", "--verify", "refs/remotes/"+remoteRef)
		if err != nil {
			return failPreparation(err)
		}
		remoteRefs := []string{}
		if remoteResult.ExitCode == 0 {
			remoteRefs = append(remoteRefs, remoteRef+"@"+strings.TrimSpace(remoteResult.Stdout))
		}
		worktrees, err := p.Git.Worktrees(root)
		if err != nil {
			return failPreparation(err)
		}
		if localExists {
			for _, wt := range worktrees {
				if wt.Branch == branch && !samePath(wt.Path, target) {
					return failPreparation(fmt.Errorf("分支 %s %w：%s", branch, ErrWorktreeBranchInUse, wt.Path))
				}
			}
		}
		key := BranchReuseKey{RepositoryID: request.Repository.ID, Branch: branch, StateFingerprint: branchReuseFingerprint(localSHA, remoteRefs, nil)}
		if (localExists || len(remoteRefs) > 0) && !confirmedReuse(request, key) {
			return failPreparation(fmt.Errorf("分支复用状态已变化或尚未确认，请重新预检：%s", branch))
		}
		// An approval to reuse a particular ref must never silently become
		// permission to create a different branch from the baseline.
		if !localExists && len(remoteRefs) == 0 {
			for _, confirmed := range request.ConfirmedBranchReuseKeys {
				if confirmed.RepositoryID == key.RepositoryID && confirmed.Branch == key.Branch && strings.HasPrefix(confirmed.StateFingerprint, "local=") {
					return failPreparation(fmt.Errorf("分支复用状态已变化，请重新预检：%s", branch))
				}
			}
		}
		if err := request.verifyTaskDirectory(); err != nil {
			return failPreparation(err)
		}
		if request.taskDirectoryOwner != nil {
			if _, err := os.Lstat(target); !os.IsNotExist(err) {
				return failPreparation(fmt.Errorf("目标目录已存在或不可检查：%s", target))
			}
			for _, wt := range worktrees {
				if samePath(wt.Path, target) {
					return failPreparation(fmt.Errorf("目标路径已有 Worktree 登记：%s", target))
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return failPreparation(err)
		}
		trackAfterRegistration := request.deferWorkspaceRollback && !localExists && len(remoteRefs) == 0
		switch {
		case localExists:
			err = p.Git.AddExistingWorktree(root, target, branch)
		case len(remoteRefs) > 0:
			err = p.Git.AddTrackedRemoteWorktree(root, target, branch, base.Remote)
		case trackAfterRegistration:
			err = p.Git.addUntrackedWorktree(root, target, branch, remoteBaseRef)
		default:
			err = p.Git.AddWorktree(root, target, branch, remoteBaseRef, base.Remote)
		}
		addErr := err
		if addErr != nil {
			if !request.deferWorkspaceRollback {
				return failPreparation(addErr)
			}
			registered, proofErr := p.worktreeRegisteredAfterFailedAdd(request, target, branch, !localExists)
			if proofErr != nil {
				cleanupErr := &workspaceProvisionCleanupError{Path: target, Cause: proofErr}
				emitProvisionCleanupFailure(onProgress, request.Service, module, cleanupErr)
				return failPreparation(errors.Join(addErr, cleanupErr))
			}
			if !registered {
				return failPreparation(addErr)
			}
		}
		source := domain.TaskModuleConfigured
		if v, ok := request.ModuleSources[module.ID]; ok {
			source = v
		}
		moduleName := request.ModuleDisplayNames[module.ID]
		if moduleName == "" {
			names, _ := resolveModuleDisplayNames(request)
			moduleName = names[module.ID]
		}
		workspace := domain.ServiceWorkspace{RepositoryID: request.Repository.ID, ServiceName: request.Service.DisplayName, RepositoryPath: request.Repository.RootPath, WorktreePath: target, DevelopmentTool: request.Service.DevelopmentTool, Branch: branch, Health: domain.WorkspaceReady, GroupServiceID: request.Service.ID, ModuleID: module.ID, ModuleName: moduleName, Strategy: domain.WorkspaceStandardWorktree, ModuleSource: source, OriginURL: request.Repository.OriginURL, BaseRef: ptr(remoteBaseRef), TargetBranch: ptr(branch), TagEnabled: module.TagEnabled, TagMode: module.TagMode, TagTargetRef: optionalPtr(moduleEffectiveTagTarget(request.Service, module)), TagMessagePrefix: module.TagMessagePrefix, BranchCreatedByTask: !localExists, PushRemote: base.Remote}
		created = append(created, workspace)
		if addErr != nil {
			return failPreparation(addErr)
		}
		if request.Repository.Direct {
			identity, e := directWorktreeIdentity(target)
			if e != nil {
				return failPreparation(e)
			}
			created[len(created)-1].DirectWorktreeIdentity = identity
		}
		if trackAfterRegistration {
			if err := ctx.Err(); err != nil {
				return failPreparation(err)
			}
			if err := p.Git.SetBranchUpstream(root, branch, base.Remote); err != nil {
				return failPreparation(err)
			}
		}
		completedPreparation := preparing
		completedPreparation.Status = TaskCreationProgressCompleted
		completedPreparation.Message = "Worktree 已准备"
		emitTaskCreationProgress(onProgress, completedPreparation)
		initializing := taskCreationProgressForModule(request.Service, module, TaskCreationPhaseInitializingWorkspace)
		emitTaskCreationProgress(onProgress, TaskCreationProgress{Phase: initializing.Phase, Status: TaskCreationProgressStarted, ServiceID: initializing.ServiceID, ServiceName: initializing.ServiceName, ModuleID: initializing.ModuleID, ModuleName: initializing.ModuleName, Message: "正在初始化工作区"})
		var initialized BootstrapResult
		bootstrapErr := request.verifyTaskDirectory()
		if bootstrapErr == nil {
			initialized, bootstrapErr = p.Bootstrap.Initialize(ctx, root, target, request.Service.Bootstrap, onOutput)
		}
		if bootstrapErr != nil {
			failed := initializing
			failed.Status = TaskCreationProgressFailed
			failed.Message = bootstrapErr.Error()
			emitTaskCreationProgress(onProgress, failed)
			return rollbackStandardWithProgress(ctx, p, request, created, bootstrapErr, onProgress)
		}
		initializedEvent := initializing
		initializedEvent.Status = TaskCreationProgressCompleted
		initializedEvent.Message = "工作区初始化已返回"
		if !initialized.Succeeded() {
			initializedEvent.Message = "工作区初始化已返回，存在警告，请查看工作区状态"
		}
		emitTaskCreationProgress(onProgress, initializedEvent)
		workspace = created[len(created)-1]
		workspace.Warnings = initialized.Warnings
		if !initialized.Succeeded() {
			workspace.Health = domain.WorkspaceReadyWithWarnings
		}
		created[len(created)-1] = workspace
	}
	return created, nil
}

func (p *StandardWorktreeProvisioner) worktreeRegisteredAfterFailedAdd(request WorkspaceProvisionRequest, target, branch string, newBranch bool) (bool, error) {
	if request.taskDirectoryOwner == nil {
		return false, errors.New("无法确认任务目录所有权")
	}
	if err := request.verifyTaskDirectory(); err != nil {
		return false, err
	}
	root := request.Repository.RootPath
	worktrees, err := p.Git.Worktrees(root)
	if err != nil {
		return false, err
	}
	for _, wt := range worktrees {
		if !samePath(wt.Path, target) {
			continue
		}
		if wt.Branch != branch {
			return false, fmt.Errorf("目标路径的 Worktree 登记使用了其他分支：%s", wt.Branch)
		}
		if err := p.verifyRollbackWorktree(context.Background(), request, target); err != nil {
			return false, err
		}
		return true, request.verifyTaskDirectory()
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		return false, errors.New("无法确认目标路径的 Worktree 登记")
	}
	if newBranch {
		exists, err := p.Git.RefExists(root, "refs/heads/"+branch)
		if err != nil {
			return false, err
		}
		if exists {
			return false, fmt.Errorf("分支存在但未找到对应的 Worktree 登记：%s", branch)
		}
	}
	return false, request.verifyTaskDirectory()
}

func rollbackStandard(ctx context.Context, p *StandardWorktreeProvisioner, request WorkspaceProvisionRequest, workspaces []domain.ServiceWorkspace, cause error) ([]domain.ServiceWorkspace, error) {
	return rollbackStandardWithProgress(ctx, p, request, workspaces, cause, nil)
}

func rollbackStandardWithProgress(ctx context.Context, p *StandardWorktreeProvisioner, request WorkspaceProvisionRequest, workspaces []domain.ServiceWorkspace, cause error, onProgress func(TaskCreationProgress)) ([]domain.ServiceWorkspace, error) {
	if request.deferWorkspaceRollback {
		return workspaces, cause
	}
	// Compensation must finish after the creating request is cancelled. Each Git
	// cleanup command retains its own timeout.
	ctx = context.WithoutCancel(workspaceBatchContext(ctx))
	if err := p.rollbackWorktreesLocked(ctx, request, workspaces, onProgress); err != nil {
		cause = errors.Join(cause, err)
	}
	return nil, cause
}

func (p *StandardWorktreeProvisioner) Rollback(ctx context.Context, request WorkspaceProvisionRequest, workspaces []domain.ServiceWorkspace) error {
	return p.RollbackWithProgress(ctx, request, workspaces, nil)
}

func (p *StandardWorktreeProvisioner) RollbackWithProgress(ctx context.Context, request WorkspaceProvisionRequest, workspaces []domain.ServiceWorkspace, onProgress func(TaskCreationProgress)) error {
	if len(workspaces) == 0 {
		return nil
	}
	ctx = context.WithoutCancel(workspaceBatchContext(ctx))
	common, err := gitCommonDirectoryContext(ctx, p.Git, request.Repository.RootPath)
	if err == nil && request.taskDirectoryOwner != nil && !samePath(common, request.Repository.GitCommonDirectory) {
		err = fmt.Errorf("仓库 Git 身份已变化：%s", request.Repository.RootPath)
	}
	if err == nil {
		entered := false
		err = p.Locks.WithRepository(common, func() error {
			entered = true
			return p.rollbackWorktreesLocked(ctx, request, workspaces, onProgress)
		})
		if entered {
			return err
		}
	}
	var failures []error
	for i := len(workspaces) - 1; i >= 0; i-- {
		failures = append(failures, runWorkspaceRollback(onProgress, workspaces[i], func() error { return err }))
	}
	return errors.Join(failures...)
}

func (p *StandardWorktreeProvisioner) rollbackWorktreesLocked(ctx context.Context, request WorkspaceProvisionRequest, workspaces []domain.ServiceWorkspace, onProgress func(TaskCreationProgress)) error {
	var failures []error
	for i := len(workspaces) - 1; i >= 0; i-- {
		ws := workspaces[i]
		if err := runWorkspaceRollback(onProgress, ws, func() error {
			return p.rollbackWorktree(ctx, request, ws)
		}); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (p *StandardWorktreeProvisioner) rollbackWorktree(ctx context.Context, request WorkspaceProvisionRequest, ws domain.ServiceWorkspace) error {
	if err := request.verifyTaskDirectory(); err != nil {
		return err
	}
	target, _ := filepath.Abs(ws.WorktreePath)
	task, _ := filepath.Abs(request.TaskDirectory)
	if filepath.Dir(target) != filepath.Clean(task) {
		return fmt.Errorf("拒绝回滚任务目录之外的 Worktree：%s", target)
	}
	if request.taskDirectoryOwner != nil {
		if err := p.verifyRollbackWorktree(ctx, request, target); err != nil {
			return err
		}
	}
	root := request.Repository.RootPath
	cleanupErr := p.Git.RemoveWorktree(root, target, true)
	if !ws.BranchCreatedByTask {
		return cleanupErr
	}
	if err := request.verifyTaskDirectory(); err != nil {
		return errors.Join(cleanupErr, err)
	}
	result, err := p.Git.RunContext(ctx, root, 2*time.Minute, false, false, "branch", "-D", ws.Branch)
	if err != nil {
		return errors.Join(cleanupErr, err)
	}
	return errors.Join(cleanupErr, gitCleanupProgressFailure("删除任务分支 "+ws.Branch, result))
}

func (p *StandardWorktreeProvisioner) verifyRollbackWorktree(ctx context.Context, request WorkspaceProvisionRequest, target string) error {
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		// Git can still remove the registration of a missing checkout.
		return nil
	}
	if err != nil {
		return err
	}
	reparse, err := bootstrapPathIsReparsePoint(target, info)
	if err != nil {
		return err
	}
	marker, markerErr := os.Lstat(filepath.Join(target, ".git"))
	if !info.IsDir() || reparse || markerErr != nil || !marker.Mode().IsRegular() {
		return fmt.Errorf("Worktree 目录或 Git 标记已变化：%s", target)
	}
	common, err := gitCommonDirectoryContext(ctx, p.Git, target)
	if err != nil {
		return err
	}
	if !samePath(common, request.Repository.GitCommonDirectory) {
		return fmt.Errorf("Worktree 已指向其他仓库：%s", target)
	}
	return request.verifyTaskDirectory()
}

type IndependentCloneProvisioner struct {
	Git       *GitClient
	Bootstrap *BootstrapService
}

func (p *IndependentCloneProvisioner) Strategy() domain.WorkspaceStrategy {
	return domain.WorkspaceIndependentClone
}
func (p *IndependentCloneProvisioner) Provision(ctx context.Context, request WorkspaceProvisionRequest, onOutput func(process.StreamEvent)) ([]domain.ServiceWorkspace, error) {
	return p.ProvisionWithProgress(ctx, request, onOutput, nil)
}

func (p *IndependentCloneProvisioner) ProvisionWithProgress(ctx context.Context, request WorkspaceProvisionRequest, onOutput func(process.StreamEvent), onProgress func(TaskCreationProgress)) ([]domain.ServiceWorkspace, error) {
	ctx = workspaceBatchContext(ctx)
	created := []domain.ServiceWorkspace{}
	for _, module := range request.Service.Modules {
		fail := func(cause error) ([]domain.ServiceWorkspace, error) {
			return rollbackClonesWithProgress(request, created, p, cause, onProgress)
		}
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		checking := taskCreationProgressForModule(request.Service, module, TaskCreationPhaseChecking)
		emitTaskCreationProgress(onProgress, TaskCreationProgress{Phase: checking.Phase, Status: TaskCreationProgressStarted, ServiceID: checking.ServiceID, ServiceName: checking.ServiceName, ModuleID: checking.ModuleID, ModuleName: checking.ModuleName, Message: "正在检查克隆配置和目标目录"})
		failChecking := func(cause error) ([]domain.ServiceWorkspace, error) {
			failed := checking
			failed.Status = TaskCreationProgressFailed
			failed.Message = cause.Error()
			emitTaskCreationProgress(onProgress, failed)
			return fail(cause)
		}
		baseValue := moduleMasterBranch(request.Service, module)
		base, err := ParseRemoteBranchRef(baseValue)
		if err != nil {
			return failChecking(err)
		}
		sourceURL, err := sourceRemoteURL(p.Git, request.Repository, base.Remote)
		if err != nil {
			return failChecking(err)
		}
		targetBranch := strings.TrimSpace(request.ModuleBranches[module.ID])
		directory, err := moduleDirectoryName(request.Service, module)
		if err != nil {
			return failChecking(err)
		}
		target := filepath.Clean(filepath.Join(request.TaskDirectory, directory))
		taskAbs, _ := filepath.Abs(request.TaskDirectory)
		targetAbs, _ := filepath.Abs(target)
		if filepath.Dir(targetAbs) != filepath.Clean(taskAbs) {
			return failChecking(fmt.Errorf("独立克隆必须位于任务目录的直接子级"))
		}
		if _, err := os.Lstat(target); err == nil {
			return failChecking(fmt.Errorf("目标目录已存在：%s", target))
		}
		checked := checking
		checked.Status = TaskCreationProgressCompleted
		checked.Message = "克隆配置和目标目录检查完成"
		emitTaskCreationProgress(onProgress, checked)
		targetSHA := ""
		refresh := taskCreationProgressForModule(request.Service, module, TaskCreationPhaseRefreshingRemote)
		err = runTaskCreationProgress(onProgress, refresh, "正在检查远程克隆分支", "远程分支检查完成", func() error {
			if _, err := p.remoteHeadSHA(ctx, request.Repository, base.Remote, base.Branch); errors.Is(err, errRemoteBranchMissing) {
				return fmt.Errorf("远程克隆分支不存在：%s", FormatRemoteBranchRef(base))
			} else if err != nil {
				return err
			}
			if targetBranch != "" {
				targetSHA, err = p.remoteHeadSHA(ctx, request.Repository, base.Remote, targetBranch)
				if errors.Is(err, errRemoteBranchMissing) {
					err = nil
				}
				return err
			}
			return nil
		})
		if err != nil {
			return fail(err)
		}
		ownership := cloneOwnership(request.TaskDirectory, request.Repository.ID, request.Service.ID, module.ID)
		cloning := taskCreationProgressForModule(request.Service, module, TaskCreationPhaseCloningRepository)
		err = runTaskCreationProgress(onProgress, cloning, "正在克隆所选分支", "仓库克隆完成", func() error {
			if targetBranch != "" && targetSHA == "" {
				for _, confirmed := range request.ConfirmedBranchReuseKeys {
					if confirmed.RepositoryID == request.Repository.ID && confirmed.Branch == targetBranch && strings.HasPrefix(confirmed.StateFingerprint, "clone-remote=") {
						return fmt.Errorf("远程目标分支复用状态已变化，请重新预检：%s/%s", base.Remote, targetBranch)
					}
				}
			}
			return request.cloneIntoPlace(ctx, target, ownership, func(staging string) error {
				if targetSHA != "" {
					key := BranchReuseKey{request.Repository.ID, targetBranch, fmt.Sprintf("clone-remote=%s/%s@%s", base.Remote, targetBranch, targetSHA)}
					if !confirmedReuse(request, key) {
						return fmt.Errorf("远程目标分支复用尚未确认或状态已变化，请重新预检：%s/%s", base.Remote, targetBranch)
					}
					if err := p.Git.CloneRepository(ctx, sourceURL, staging, targetBranch); err != nil {
						return err
					}
					head, err := p.Git.Resolve(staging, "HEAD")
					if err != nil {
						return err
					}
					if head != targetSHA {
						return fmt.Errorf("远程目标分支复用状态已变化，请重新预检：%s/%s", base.Remote, targetBranch)
					}
					return nil
				}
				if err := p.Git.CloneRepository(ctx, sourceURL, staging, base.Branch); err != nil {
					return err
				}
				if targetBranch != "" {
					if !NewBranchReferenceValidator(p.Git).IsValid(targetBranch) {
						return fmt.Errorf("目标分支名不合法：%s", targetBranch)
					}
					_, err := p.Git.RunContext(ctx, staging, 5*time.Minute, true, false, "switch", "-c", targetBranch)
					return err
				}
				// A similarly named tag can become the clone candidate if the branch disappears after preflight.
				upstream, err := p.Git.RunContext(ctx, staging, time.Minute, false, true, "rev-parse", "--symbolic-full-name", "--verify", "@{upstream}")
				if err != nil {
					return err
				}
				upstreamRef := strings.TrimSpace(upstream.Stdout)
				if upstream.ExitCode != 0 || !strings.HasPrefix(upstreamRef, "refs/remotes/") || !strings.HasSuffix(upstreamRef, "/"+base.Branch) {
					return fmt.Errorf("克隆未跟踪所选远程分支：%s", FormatRemoteBranchRef(base))
				}
				return nil
			})
		})
		if err != nil {
			emitProvisionCleanupFailure(onProgress, request.Service, module, err)
			return fail(err)
		}
		moduleName := request.ModuleDisplayNames[module.ID]
		if moduleName == "" {
			names, _ := resolveModuleDisplayNames(request)
			moduleName = names[module.ID]
		}
		source := domain.TaskModuleConfigured
		if v, ok := request.ModuleSources[module.ID]; ok {
			source = v
		}
		branch := targetBranch
		if branch == "" {
			branch = base.Branch
		}
		ws := domain.ServiceWorkspace{RepositoryID: request.Repository.ID, ServiceName: request.Service.DisplayName, RepositoryPath: target, WorktreePath: target, DevelopmentTool: request.Service.DevelopmentTool, Branch: branch, Health: domain.WorkspaceReady, GroupServiceID: request.Service.ID, ModuleID: module.ID, ModuleName: moduleName, Strategy: domain.WorkspaceIndependentClone, ModuleSource: source, OriginURL: ptr(sourceURL), BaseRef: ptr(baseValue), TargetBranch: optionalPtr(targetBranch), TagEnabled: module.TagEnabled, TagMode: module.TagMode, TagTargetRef: optionalPtr(moduleEffectiveTagTarget(request.Service, module)), TagMessagePrefix: module.TagMessagePrefix, PushRemote: "origin"}
		created = append(created, ws)
		initializing := taskCreationProgressForModule(request.Service, module, TaskCreationPhaseInitializingWorkspace)
		emitTaskCreationProgress(onProgress, TaskCreationProgress{Phase: initializing.Phase, Status: TaskCreationProgressStarted, ServiceID: initializing.ServiceID, ServiceName: initializing.ServiceName, ModuleID: initializing.ModuleID, ModuleName: initializing.ModuleName, Message: "正在初始化工作区"})
		var initialized BootstrapResult
		bootstrapErr := request.verifyTaskDirectory()
		if bootstrapErr == nil {
			initialized, bootstrapErr = p.Bootstrap.Initialize(ctx, request.Repository.RootPath, target, request.Service.Bootstrap, onOutput)
		}
		if bootstrapErr != nil {
			failed := initializing
			failed.Status = TaskCreationProgressFailed
			failed.Message = bootstrapErr.Error()
			emitTaskCreationProgress(onProgress, failed)
			return rollbackClonesWithProgress(request, created, p, bootstrapErr, onProgress)
		}
		initializedEvent := initializing
		initializedEvent.Status = TaskCreationProgressCompleted
		initializedEvent.Message = "工作区初始化已返回"
		if !initialized.Succeeded() {
			created[len(created)-1].Health = domain.WorkspaceReadyWithWarnings
			initializedEvent.Message = "工作区初始化已返回，存在警告，请查看工作区状态"
		}
		emitTaskCreationProgress(onProgress, initializedEvent)
		created[len(created)-1].Warnings = initialized.Warnings
	}
	return created, nil
}
func (p *IndependentCloneProvisioner) remoteHeadSHA(ctx context.Context, repository domain.RepositoryConfig, remote, branch string) (string, error) {
	url, err := sourceRemoteURL(p.Git, repository, remote)
	if err != nil {
		return "", err
	}
	result, err := p.Git.RunContext(ctx, repository.RootPath, 5*time.Minute, false, false, "ls-remote", "--exit-code", "--heads", url, "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	if result.ExitCode == 2 {
		return "", errRemoteBranchMissing
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("检查远程分支失败：%s/%s", remote, branch)
	}
	if line := nonEmptyLines(result.Stdout); len(line) > 0 {
		return strings.TrimSpace(strings.SplitN(line[0], "\t", 2)[0]), nil
	}
	return "", fmt.Errorf("远程分支不存在：%s/%s", remote, branch)
}
func rollbackClones(request WorkspaceProvisionRequest, workspaces []domain.ServiceWorkspace, p *IndependentCloneProvisioner, cause error) ([]domain.ServiceWorkspace, error) {
	return rollbackClonesWithProgress(request, workspaces, p, cause, nil)
}

func rollbackClonesWithProgress(request WorkspaceProvisionRequest, workspaces []domain.ServiceWorkspace, p *IndependentCloneProvisioner, cause error, onProgress func(TaskCreationProgress)) ([]domain.ServiceWorkspace, error) {
	if request.deferWorkspaceRollback {
		return workspaces, cause
	}
	if err := p.RollbackWithProgress(context.Background(), request, workspaces, onProgress); err != nil {
		cause = errors.Join(cause, err)
	}
	return nil, cause
}

func (p *IndependentCloneProvisioner) Rollback(ctx context.Context, request WorkspaceProvisionRequest, workspaces []domain.ServiceWorkspace) error {
	return p.RollbackWithProgress(ctx, request, workspaces, nil)
}

func (p *IndependentCloneProvisioner) RollbackWithProgress(_ context.Context, request WorkspaceProvisionRequest, workspaces []domain.ServiceWorkspace, onProgress func(TaskCreationProgress)) error {
	var failures []error
	for i := len(workspaces) - 1; i >= 0; i-- {
		ws := workspaces[i]
		if err := runWorkspaceRollback(onProgress, ws, func() error {
			if err := request.verifyTaskDirectory(); err != nil {
				return err
			}
			ownership := cloneOwnership(request.TaskDirectory, request.Repository.ID, request.Service.ID, ws.ModuleID)
			return deleteOwnedClone(request.TaskDirectory, ws.WorktreePath, ownership)
		}); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func normalizeBaseRef(value string) string {
	ref, err := ParseRemoteBranchRef(value)
	if err != nil {
		return strings.TrimSpace(value)
	}
	branch := ref.Branch
	branch = strings.TrimPrefix(branch, "refs/heads/")
	return branch
}
func requireNoBranchPathConflicts(branches []string) error {
	seen := map[string]string{}
	for _, branch := range branches {
		if strings.TrimSpace(branch) == "" {
			continue
		}
		key := strings.ToLower(branch)
		if prior := seen[key]; prior != "" {
			return fmt.Errorf("同一仓库的模块目标分支不能重复：%s", branch)
		}
		seen[key] = branch
	}
	for branch := range seen {
		for i, r := range branch {
			if r == '/' {
				parent := branch[:i]
				if prior := seen[parent]; prior != "" {
					return fmt.Errorf("同一仓库的模块目标分支不能互为父子路径：%s 与 %s", prior, seen[branch])
				}
			}
		}
	}
	return nil
}
func values(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}
func cloneOwnership(taskDirectory, repositoryID, serviceID, moduleID string) string {
	identity := strings.Join([]string{filepath.Clean(taskDirectory), repositoryID, serviceID, moduleID}, "\x00")
	sum := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(sum[:])
}
func cloneMarker(path string) string { return filepath.Join(path, ".git", "silverwing-owner") }
func cloneIntoPlace(taskDirectory, target, ownership string, clone func(staging string) error) error {
	request := WorkspaceProvisionRequest{TaskDirectory: taskDirectory}
	return request.cloneIntoPlace(context.Background(), target, ownership, clone)
}

func (r WorkspaceProvisionRequest) cloneIntoPlace(ctx context.Context, target, ownership string, clone func(staging string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	task, _ := filepath.Abs(r.TaskDirectory)
	targetAbs, _ := filepath.Abs(target)
	if filepath.Dir(targetAbs) != filepath.Clean(task) {
		return fmt.Errorf("独立克隆必须位于任务目录的直接子级")
	}
	if err := r.prepareTaskDirectory(); err != nil {
		return err
	}
	if _, err := os.Lstat(targetAbs); err == nil {
		return fmt.Errorf("目标目录已存在：%s", targetAbs)
	}
	stagingRoot, err := os.MkdirTemp(task, ".silverwing-clone-")
	if err != nil {
		return err
	}
	cleanupStage := func(cause error) error {
		cleanupErr := r.verifyTaskDirectory()
		if cleanupErr == nil {
			cleanupErr = os.RemoveAll(stagingRoot)
		}
		if cleanupErr != nil {
			return errors.Join(cause, &workspaceProvisionCleanupError{Path: stagingRoot, Cause: cleanupErr})
		}
		return cause
	}
	ownerFile := filepath.Join(stagingRoot, ".silverwing-owner")
	if err = os.WriteFile(ownerFile, []byte(ownership), 0o600); err != nil {
		return cleanupStage(err)
	}
	staging := filepath.Join(stagingRoot, "workspace")
	if err = clone(staging); err != nil {
		return cleanupStage(err)
	}
	if err = ctx.Err(); err != nil {
		return cleanupStage(err)
	}
	if err = r.verifyTaskDirectory(); err != nil {
		return cleanupStage(err)
	}
	if err = os.MkdirAll(filepath.Dir(cloneMarker(staging)), 0o755); err != nil {
		return cleanupStage(err)
	}
	if err = os.WriteFile(cloneMarker(staging), []byte(ownership), 0o600); err != nil {
		return cleanupStage(err)
	}
	if err = r.verifyTaskDirectory(); err != nil {
		return cleanupStage(err)
	}
	if _, statErr := os.Lstat(targetAbs); !os.IsNotExist(statErr) {
		return cleanupStage(fmt.Errorf("目标目录已存在或不可检查：%s", targetAbs))
	}
	if err = os.Rename(staging, targetAbs); err != nil {
		return cleanupStage(err)
	}
	_ = os.Remove(ownerFile)
	_ = os.Remove(stagingRoot)
	return nil
}
func requireOwnedClone(target, ownership string) error {
	marker := cloneMarker(target)
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != ownership {
		return fmt.Errorf("独立克隆所有权标记缺失或已变化：%s", target)
	}
	return nil
}
func deleteOwnedClone(taskDirectory, target, ownership string) error {
	task, _ := filepath.Abs(taskDirectory)
	targetAbs, _ := filepath.Abs(target)
	if filepath.Dir(targetAbs) != filepath.Clean(task) {
		return fmt.Errorf("拒绝删除任务目录之外的独立克隆：%s", targetAbs)
	}
	if _, err := os.Lstat(targetAbs); os.IsNotExist(err) {
		return nil
	}
	if err := requireOwnedClone(targetAbs, ownership); err != nil {
		return err
	}
	return os.RemoveAll(targetAbs)
}
func ptr(value string) *string { return &value }
func optionalPtr(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	v := value
	return &v
}
