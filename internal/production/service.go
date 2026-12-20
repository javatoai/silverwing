package production

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"silverwing-go/internal/commandruntime"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/executable"
	"silverwing-go/internal/process"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

type Git interface {
	RunContext(context.Context, string, time.Duration, bool, bool, ...string) (process.Result, error)
}

type Runner interface {
	Run(context.Context, process.Spec) (process.Result, error)
}

// ErrProductionBaselineUnavailable indicates that no unique production Tag can be verified.
var ErrProductionBaselineUnavailable = errors.New("无法自动识别生产 Tag")

type Service struct {
	Paths        storage.Paths
	Config       *storage.ConfigStore
	Git          Git
	Genbu        Genbu
	Runner       Runner
	Store        Store
	DiffSessions *workspace.WorkspaceGitDiffSessionManager
	OnTagPushed  func(context.Context, Batch)
	// Called only after the merged branch and its confirmed commit are saved.
	OnFeatureMerged func(context.Context, Batch, MergedBranch)
	// Called under the batch record lock after confirming deletion. It must
	// not reacquire that lock, inspect repositories, or call the platform.
	BeforeBatchDelete func(context.Context, Batch) error
	locks             *workspace.OperationLocks
}

func New(paths storage.Paths, config *storage.ConfigStore, git Git, runner Runner) *Service {
	if client, ok := git.(*workspace.GitClient); ok {
		owned := *client
		owned.RemoveEnvironment = append(append([]string{}, client.RemoveEnvironment...), gitScopeEnvironment...)
		git = &owned
	}
	return &Service{Paths: paths, Config: config, Git: git, Runner: runner, Genbu: NativeGenbu{}, Store: Store{Directory: filepath.Join(paths.Home, "production-releases")}, locks: workspace.NewOperationLocks(paths.Locks)}
}

func digest(value any) string {
	data, _ := json.Marshal(value)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (s *Service) run(ctx context.Context, repository string, args ...string) (string, error) {
	r, err := s.Git.RunContext(ctx, repository, 2*time.Minute, true, false, args...)
	return strings.TrimSpace(r.Stdout), err
}

func (s *Service) gitInput(ctx context.Context, t Target, input string, args ...string) (string, error) {
	c, err := s.Config.Load()
	if err != nil {
		return "", err
	}
	command := ""
	if c.GitExecutablePath != nil {
		command = *c.GitExecutablePath
	}
	spec, err := commandruntime.Prepare(ctx, s.Runner, &c, "", executable.ToolGit, command)
	if err != nil {
		return "", err
	}
	spec.Arguments = append([]string{"-c", "core.longpaths=true", "-C", t.Repository}, args...)
	spec.RemoveEnv = append(spec.RemoveEnv, gitScopeEnvironment...)
	spec.Stdin, spec.Timeout = []byte(input), time.Minute
	r, err := s.Runner.Run(ctx, spec)
	if err != nil {
		return "", err
	}
	if err := r.RequireSuccess(); err != nil {
		return "", err
	}
	return r.Stdout, nil
}

func (s *Service) resolve(ctx context.Context, selection Selection) (Target, domain.AppConfig, error) {
	c, err := s.Config.Load()
	if err != nil {
		return Target{}, c, err
	}
	if !c.TagEnabled {
		return Target{}, c, errors.New("全局 Tag 已关闭")
	}
	selection = Selection{ServiceID: selection.ServiceID}
	service, err := c.Service(selection.ServiceID)
	if err != nil || !service.Enabled {
		return Target{}, c, errors.New("服务已移除或停用")
	}
	var repository *domain.RepositoryConfig
	for _, item := range c.Repositories {
		if item.ID == service.RepositoryID {
			copy := item
			repository = &copy
			break
		}
	}
	if repository == nil {
		return Target{}, c, errors.New("服务仓库配置不存在")
	}
	ref, err := domain.ParseRemoteBranchRef(service.MasterBranch)
	if err != nil {
		return Target{}, c, err
	}
	if strings.HasPrefix(ref.Remote, "-") || strings.HasPrefix(ref.Branch, "-") {
		return Target{}, c, errors.New("主分支配置无效")
	}
	root, err := filepath.Abs(repository.RootPath)
	if err != nil {
		return Target{}, c, err
	}
	if real, e := filepath.EvalSymlinks(root); e == nil {
		root = real
	}
	common, err := s.run(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return Target{}, c, err
	}
	common, err = filepath.Abs(common)
	if err != nil {
		return Target{}, c, err
	}
	if real, e := filepath.EvalSymlinks(common); e == nil {
		common = real
	}
	remoteURL, err := s.run(ctx, root, "remote", "get-url", ref.Remote)
	if err != nil {
		return Target{}, c, err
	}
	pushURLs, err := s.run(ctx, root, "remote", "get-url", "--push", "--all", ref.Remote)
	if err != nil {
		return Target{}, c, err
	}
	if strings.ContainsAny(pushURLs, "\r\n") || repositoryEndpoint(root, remoteURL) != repositoryEndpoint(root, pushURLs) {
		return Target{}, c, errors.New("生产发布要求远端只推送到同一仓库，请核对 fetch／push URL 配置")
	}
	worktreeRoot, err := s.productionWorktreeRoot(c)
	if err != nil {
		return Target{}, c, err
	}
	t := Target{Selection: selection, ServiceName: service.DisplayName, RepositoryID: repository.ID, Repository: root, CommonDirectory: common, WorktreeRoot: worktreeRoot, Remote: ref.Remote, MainBranch: ref.Branch, RemoteIdentity: digest([]string{remoteURL, pushURLs}), GenbuService: service.GenbuServiceName, IDE: string(service.DevelopmentTool)}
	t.ConfigIdentity = digest([]any{s.profileIdentity(), selection, repository.ID, root, common, worktreeRoot, t.Remote, t.MainBranch, t.RemoteIdentity, service.GenbuServiceName, service.GenbuProbeEnabled, service.DevelopmentTool,
		c.GitExecutablePath, c.OptionalCLIs.Genbu, c.CommandProxyURL, c.CommandProxyTargets, c.CommandProxyUsername, c.CommandProxyPassword, c.CommandProxyNoProxy, c.BlockedGitWriteBranches})
	return t, c, nil
}

func (s *Service) profileIdentity() string {
	if s.Paths.ProfileID != "" {
		return s.Paths.ProfileID
	}
	return s.Paths.Home
}

func (s *Service) productionWorktreeRoot(config domain.AppConfig) (string, error) {
	if s.Paths.ProfileID == "" {
		return filepath.Join(s.Paths.Home, "production-worktrees"), nil
	}
	namespace := s.Paths.TaskWorktreeNamespace(config.TaskRoot)
	if namespace == "" {
		return "", errors.New("请配置可用于临时 Git 工作区的任务存放目录")
	}
	return filepath.Join(namespace, "production-worktrees"), nil
}

var gitScopeEnvironment = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_NAMESPACE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"}

func repositoryEndpoint(repository, address string) string {
	if u, err := url.Parse(address); err == nil && u.Host != "" {
		return strings.ToLower(u.Host) + "/" + strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	}
	if at := strings.IndexByte(address, '@'); at >= 0 {
		if colon := strings.IndexByte(address[at+1:], ':'); colon >= 0 {
			return strings.ToLower(address[at+1:at+1+colon]) + "/" + strings.TrimSuffix(strings.Trim(address[at+colon+2:], "/"), ".git")
		}
	}
	if !filepath.IsAbs(address) {
		address = filepath.Join(repository, address)
	}
	if real, err := filepath.EvalSymlinks(address); err == nil {
		address = real
	}
	return filepath.Clean(address)
}

func (s *Service) validate(ctx context.Context, expected Target) (domain.AppConfig, error) {
	t, c, err := s.resolve(ctx, expected.Selection)
	if err != nil {
		return c, err
	}
	if t != expected {
		changes := []string{}
		if t.Selection != expected.Selection || t.ServiceName != expected.ServiceName {
			changes = append(changes, "服务身份")
		}
		if t.RepositoryID != expected.RepositoryID || t.Repository != expected.Repository || t.CommonDirectory != expected.CommonDirectory {
			changes = append(changes, "仓库路径或身份")
		}
		if t.Remote != expected.Remote || t.RemoteIdentity != expected.RemoteIdentity {
			changes = append(changes, "远端地址")
		}
		if t.MainBranch != expected.MainBranch {
			changes = append(changes, "主分支")
		}
		if t.WorktreeRoot != expected.WorktreeRoot {
			changes = append(changes, "隔离工作区目录")
		}
		if t.GenbuService != expected.GenbuService {
			changes = append(changes, "Genbu 服务")
		}
		if t.ConfigIdentity != expected.ConfigIdentity || t.IDE != expected.IDE {
			changes = append(changes, "相关命令、代理、IDE 或写保护配置")
		}
		return c, fmt.Errorf("生产发布目标已变化，操作暂停，请重新核对。\n变化项：%s\n已确认：%s · %s · %s/%s\n当前：%s · %s · %s/%s", strings.Join(changes, "、"), expected.ServiceName, expected.Repository, expected.Remote, expected.MainBranch, t.ServiceName, t.Repository, t.Remote, t.MainBranch)
	}
	return c, ctx.Err()
}

func (s *Service) withTargetLock(ctx context.Context, target Target, operation func(domain.AppConfig) error) error {
	if _, err := s.validate(ctx, target); err != nil {
		return err
	}
	return s.locks.WithRepository(target.CommonDirectory, func() error {
		config, err := s.validate(ctx, target)
		if err != nil {
			return err
		}
		return operation(config)
	})
}

type references map[string]string

func (s *Service) remoteRefs(ctx context.Context, t Target, patterns ...string) (references, error) {
	return s.lsRemote(ctx, t, append([]string{"--heads", "--tags", t.Remote}, patterns...)...)
}

func (s *Service) lsRemote(ctx context.Context, t Target, args ...string) (references, error) {
	out, err := s.run(ctx, t.Repository, append([]string{"ls-remote"}, args...)...)
	if err != nil {
		return nil, err
	}
	refs := references{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		refs[f[1]] = f[0]
	}
	return refs, nil
}

func tagNames(refs references) []string {
	var names []string
	for ref := range refs {
		if strings.HasPrefix(ref, "refs/tags/") && !strings.HasSuffix(ref, "^{}") {
			names = append(names, strings.TrimPrefix(ref, "refs/tags/"))
		}
	}
	sort.Strings(names)
	return names
}

func namespace(t Target) string {
	return "refs/silverwing/production/" + digest([]string{t.CommonDirectory, t.Remote})[:24]
}

func (s *Service) commit(ctx context.Context, t Target, ref string) (string, error) {
	return s.run(ctx, t.Repository, "rev-parse", "--verify", ref+"^{commit}")
}

func (s *Service) ancestor(ctx context.Context, t Target, before, after string) (bool, error) {
	r, err := s.Git.RunContext(ctx, t.Repository, time.Minute, false, true, "merge-base", "--is-ancestor", before, after)
	if err != nil {
		return false, err
	}
	if r.ExitCode != 0 && r.ExitCode != 1 {
		return false, fmt.Errorf("无法检查提交包含关系：%s", r.Stderr)
	}
	return r.ExitCode == 0, nil
}

func (s *Service) Inspect(ctx context.Context, selection Selection) (Preview, error) {
	t, c, err := s.resolve(ctx, selection)
	if err != nil {
		return Preview{}, err
	}
	var p Preview
	err = s.locks.WithRepository(t.CommonDirectory, func() error {
		var e error
		p, e = s.observe(ctx, t, c, "", true)
		return e
	})
	return p, err
}

func (s *Service) soleRemote(ctx context.Context, target Target) string {
	result, err := s.Git.RunContext(ctx, target.Repository, 10*time.Second, true, true, "remote")
	if err == nil && result.ExitCode == 0 && strings.TrimSpace(result.Stdout) == target.Remote {
		return target.Remote
	}
	return ""
}

// A write preparation needs one observation, not the display-only build status
// and baseline diff. All consumers of that preparation reuse these same refs.
func (s *Service) observe(ctx context.Context, t Target, c domain.AppConfig, release string, details bool) (Preview, error) {
	p := Preview{Target: t, ObservedAt: timestamp(), ProductionStatus: unknownStatus()}
	if details {
		p.SoleRemote = s.soleRemote(ctx, t)
	}
	EmitProgress(ctx, Progress{Selection: t.Selection, Step: 1, State: "running", Message: "读取线上版本及远端引用"})
	refs, err := s.remoteRefs(ctx, t)
	if err != nil {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		return p, fmt.Errorf("%w：读取生产 Git 远端引用失败：%s", ErrProductionBaselineUnavailable, commandruntime.Redact(c, err.Error()))
	}
	p.MainSHA = refs["refs/heads/"+t.MainBranch]
	if p.MainSHA == "" {
		return p, errors.New("服务主分支在远端不存在")
	}
	p.Tags = tagNames(refs)
	p.setBranchHeads(refs, release)
	p.ProductionCandidates, err = s.Genbu.Versions(ctx, c, t.GenbuService)
	p.RuntimeAvailable = err == nil
	if err := ctx.Err(); err != nil {
		return p, err
	}
	if err != nil {
		p.ProductionCandidates = nil
		return p, fmt.Errorf("%w：读取 Genbu 线上生产版本失败：%s", ErrProductionBaselineUnavailable, commandruntime.Redact(c, err.Error()))
	}
	switch len(p.ProductionCandidates) {
	case 0:
		return p, fmt.Errorf("%w：Genbu 未发现线上生产版本", ErrProductionBaselineUnavailable)
	case 1:
	default:
		return p, fmt.Errorf("%w：Genbu 发现多个线上生产版本（%s）", ErrProductionBaselineUnavailable, strings.Join(p.ProductionCandidates, "、"))
	}
	tag := p.ProductionCandidates[0]
	tagRef := "refs/tags/" + tag
	if refs[tagRef] == "" {
		return p, fmt.Errorf("%w：线上生产 Tag %s 在远端不存在", ErrProductionBaselineUnavailable, tag)
	}
	required := []string{"refs/heads/" + t.MainBranch, tagRef}
	if p.ReleaseSHA != "" {
		required = append(required, "refs/heads/"+release)
	}
	if err = s.fetchMissing(ctx, t, refs, required...); err != nil {
		return p, err
	}
	productionSHA, err := s.commit(ctx, t, refs[tagRef])
	if err != nil {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		return p, fmt.Errorf("%w：无法读取线上生产 Tag %s 的提交：%s", ErrProductionBaselineUnavailable, tag, commandruntime.Redact(c, err.Error()))
	}
	expected := refs[tagRef+"^{}"]
	if expected == "" {
		expected = refs[tagRef]
	}
	if productionSHA != expected {
		return p, fmt.Errorf("%w：生产 Tag 在读取期间发生变化，请重新检查", ErrProductionBaselineUnavailable)
	}
	p.ProductionTag, p.ProductionSHA = tag, productionSHA
	if _, err = s.commit(ctx, t, p.MainSHA); err != nil {
		return p, errors.New("主分支在读取期间发生变化，请重新检查")
	}
	p.ProductionInMain, err = s.ancestor(ctx, t, p.ProductionSHA, p.MainSHA)
	if err != nil {
		return p, err
	}
	if p.ReleaseSHA != "" {
		p.MainInRelease, err = s.ancestor(ctx, t, p.MainSHA, p.ReleaseSHA)
		if err != nil {
			return p, err
		}
		p.ProductionInRelease = (p.ProductionInMain && p.MainInRelease) || p.ProductionSHA == p.ReleaseSHA
		if !p.ProductionInRelease {
			p.ProductionInRelease, err = s.ancestor(ctx, t, p.ProductionSHA, p.ReleaseSHA)
			if err != nil {
				return p, err
			}
		}
	}
	if suggested, suggestionErr := SuggestedVersion(p); suggestionErr != nil {
		p.Warning = strings.TrimSpace(p.Warning + "\n" + suggestionErr.Error())
	} else {
		p.SuggestedVersion = suggested
	}
	if !details {
		return p, nil
	}
	p.ProductionStatus, err = s.readTagStatus(ctx, c, t.GenbuService, p.ProductionTag)
	p.ProductionStatus = normalizeStatus(p.ProductionStatus)
	if ctx.Err() != nil {
		return p, ctx.Err()
	}
	if err != nil {
		p.Warning = strings.TrimSpace(p.Warning + "\n生产发布状态暂不可用：" + commandruntime.Redact(c, err.Error()))
	}
	productionOnly, err := s.run(ctx, t.Repository, "log", "--oneline", "--max-count=50", p.MainSHA+".."+p.ProductionSHA)
	if err != nil {
		return p, err
	}
	mainOnly, err := s.run(ctx, t.Repository, "log", "--oneline", "--max-count=50", p.ProductionSHA+".."+p.MainSHA)
	if err != nil {
		return p, err
	}
	if productionOnly == "" {
		productionOnly = "无"
	}
	if mainOnly == "" {
		mainOnly = "无"
	}
	p.Commits = "生产 Tag 尚未合入主分支的提交（最多 50 条）：\n" + productionOnly + "\n\n主分支已有提交，全部保留（最多 50 条）：\n" + mainOnly
	p.Diff, err = s.run(ctx, t.Repository, "diff", "--stat", p.MainSHA+"..."+p.ProductionSHA, "--")
	if err == nil {
		EmitProgress(ctx, Progress{Selection: t.Selection, Step: 1, State: "complete", Message: "生产 Tag 与主分支差异已就绪"})
	}
	return p, err
}

func (p *Preview) setBranchHeads(refs references, release string) {
	p.BranchHeads = map[string]string{}
	for ref, sha := range refs {
		if strings.HasPrefix(ref, "refs/heads/") {
			name := strings.TrimPrefix(ref, "refs/heads/")
			p.Branches = append(p.Branches, name)
			p.BranchHeads[name] = sha
		}
	}
	sort.Strings(p.Branches)
	p.ReleaseSHA = p.BranchHeads[release]
}

func (s *Service) save(b *Batch) error { return s.Store.Save(b) }

func (s *Service) savePushed(b *Batch) error {
	if err := s.save(b); err != nil {
		b.Message = "已推送，本地记录保存失败：" + err.Error()
		return fmt.Errorf("已推送，本地记录保存失败：%w", err)
	}
	return nil
}

func (p Preview) hasProductionBaseline() bool {
	return p.RuntimeAvailable && len(p.ProductionCandidates) == 1 && p.ProductionCandidates[0] == p.ProductionTag &&
		p.ProductionTag != "" && p.ProductionSHA != ""
}

func sameProductionBaseline(a, b Preview) bool {
	return a.hasProductionBaseline() && b.hasProductionBaseline() &&
		a.ProductionTag == b.ProductionTag && a.ProductionSHA == b.ProductionSHA
}

func (s *Service) withBatch(ctx context.Context, id string, operation func(*Batch, domain.AppConfig) error) (Batch, error) {
	return s.withRecord(ctx, id, false, operation)
}

func (s *Service) withBatchRecordLock(id string, operation func() error) error {
	if !batchIDPattern.MatchString(id) {
		return errors.New("生产批次标识无效")
	}
	return s.locks.WithTask(filepath.Join(s.Store.Directory, id+".json"), operation)
}

func (s *Service) withRecord(ctx context.Context, id string, allowEnded bool, operation func(*Batch, domain.AppConfig) error) (Batch, error) {
	var b Batch
	err := s.withBatchRecordLock(id, func() error {
		var err error
		b, err = s.Store.Load(id)
		if err != nil {
			return err
		}
		if b.Ended && !allowEnded {
			return errors.New("该生产批次已结束")
		}
		return s.withTargetLock(ctx, b.Target, func(c domain.AppConfig) error {
			err := operation(&b, c)
			if err != nil && b.Intent != nil {
				b.Message = commandruntime.Redact(c, err.Error())
				if !b.Ended && b.Phase != "CONFLICT" && b.Phase != abortingMerge {
					b.Phase = "PAUSED"
				}
				if writeErr := s.save(&b); writeErr != nil {
					return errors.Join(err, fmt.Errorf("保存中断状态失败：%w", writeErr))
				}
			}
			return err
		})
	})
	return b, err
}
