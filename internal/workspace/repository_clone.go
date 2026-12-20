package workspace

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"silverwing-go/internal/documents"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/process"
)

type CloneOptions struct {
	Root     string
	Local    *LocalRepository
	Source   RepositorySource
	SkipLFS  bool
	Progress func(string)
}

var reservedName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|clock\$|conin\$|conout\$|com[0-9¹²³]|lpt[0-9¹²³])$`)

func repositorySegment(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(name, ". ")
	if name == "" || name == ".git" || len(name) > 200 {
		return "", errors.New("仓库目录名无效或过长")
	}
	base, _, _ := strings.Cut(name, ".")
	if reservedName.MatchString(strings.TrimSpace(base)) {
		name = "_" + name
	}
	return name, nil
}

// Validate each ancestor before descending. Never follow an existing child
// symlink and never let a case-insensitive alias select another checkout.
func cloneDestination(root string, src RepositorySource) (string, error) {
	if !filepath.IsAbs(root) || len(src.parts) < 3 {
		return "", errors.New("请设置绝对路径作为托管仓库根目录")
	}
	for _, segment := range strings.Split(filepath.ToSlash(root), "/") {
		if segment == ".." {
			return "", errors.New("托管根目录不能包含上级目录片段")
		}
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	for i, part := range src.parts {
		name, err := repositorySegment(part)
		if err != nil {
			return "", err
		}
		entries, err := os.ReadDir(parent)
		if err != nil {
			return "", err
		}
		for _, entry := range entries {
			if strings.EqualFold(entry.Name(), name) && (entry.Name() != name || i == len(src.parts)-1) {
				return "", errors.New("托管路径已存在或大小写冲突，请检查目录或更改托管根目录")
			}
		}
		parent = filepath.Join(parent, name)
		if i < len(src.parts)-1 {
			if err := os.Mkdir(parent, 0700); err != nil && !os.IsExist(err) {
				return "", err
			}
			if _, err := documents.DirectoryFingerprint(parent); err != nil {
				return "", err
			}
			if _, err := os.Lstat(filepath.Join(parent, ".git")); !os.IsNotExist(err) {
				return "", errors.New("不能在其他仓库内创建托管仓库")
			}
		}
	}
	return parent, nil
}

func cloneFailure(output string) error {
	text := strings.ToLower(output)
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(text, p) {
				return true
			}
		}
		return false
	}
	switch {
	case has("shallow"):
		return errors.New("来源为浅克隆，请先获取完整历史后重试")
	case has("proxy", "407"):
		return errors.New("代理连接失败，请检查 Git 代理地址、网络和代理凭据")
	case has("certificate", "ssl", "tls", "host key"):
		return errors.New("证书或主机校验失败，请检查系统信任链与 SSH known_hosts")
	case has("lfs", "smudge"):
		return errors.New("LFS 下载失败，请检查 Git LFS 与访问权限，或跳过 LFS 下载")
	case has("authentication", "permission denied", "username", "password", "401", "403", "repository not found", "access denied", "publickey"):
		return errors.New("Git 认证失败或无权访问，请检查仓库地址、系统凭据助手或 SSH 密钥。gh 登录与 Git 认证相互独立")
	case has("no space", "disk full"):
		return errors.New("磁盘空间不足，请释放空间或更改托管目录")
	case has("resolve host", "connect", "timed out"):
		return errors.New("连接失败，请检查网络、DNS 和代理设置")
	default:
		return errors.New("Git 克隆失败，请检查地址、Git 配置及目录权限")
	}
}

var clonePercent = regexp.MustCompile(`\b([0-9]{1,3})%`)

// Check the local object store when available. A network clone does not
// advertise its size, so check free space again before checkout.
func (g *GitClient) checkCloneSpace(ctx context.Context, parent, source string) error {
	const reserve = 64 << 20
	var required uint64 = reserve
	if source != "" {
		result, e := g.RunContext(ctx, source, time.Minute, false, true, "count-objects", "-v")
		if e == nil && result.Successful() {
			for line := range strings.SplitSeq(result.Stdout, "\n") {
				key, value, _ := strings.Cut(line, ": ")
				if key == "size" || key == "size-pack" {
					kib, _ := strconv.ParseUint(strings.TrimSpace(value), 10, 50)
					required += kib << 10
				}
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if free, ok := availableDiskBytes(parent); !ok || free < required {
		return fmt.Errorf("无法确认至少 %d MiB 可用空间，请检查托管目录或释放磁盘空间", (required+(1<<20)-1)>>20)
	}
	return nil
}

func (g *GitClient) CloneManaged(ctx context.Context, opt CloneOptions) (_ domain.RepositoryConfig, cloneErr error) {
	g = g.repositoryImportClient()
	var empty domain.RepositoryConfig
	report := func(message string) {
		if opt.Progress != nil {
			opt.Progress(message)
		}
	}
	report("正在检查磁盘空间与 Git LFS")
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	src := opt.Source
	from := src.URL
	if opt.Local != nil {
		from = opt.Local.Repository.RootPath
		if opt.Local.Repository.OriginURL == nil {
			return empty, errors.New("仅本地仓库请直接使用原目录")
		}
		var err error
		src, err = localRemote(from, *opt.Local.Repository.OriginURL)
		if err != nil {
			return empty, err
		}
	}
	dest, err := cloneDestination(opt.Root, src)
	if err != nil {
		return empty, err
	}
	parent := filepath.Dir(dest)
	localPath := ""
	if opt.Local != nil {
		localPath = from
	}
	if err = g.checkCloneSpace(ctx, parent, localPath); err != nil {
		return empty, err
	}
	lfs, err := g.RunGlobalContext(ctx, time.Minute, false, true, "lfs", "version")
	installed := err == nil && lfs.Successful()
	missing := errors.New("仓库使用 Git LFS，请安装 Git LFS 或勾选跳过 LFS 下载")
	if opt.Local != nil && opt.Local.UsesLFS && !opt.SkipLFS && !installed {
		return empty, missing
	}
	tmp, err := os.MkdirTemp(parent, ".silverwing-clone-")
	if err != nil {
		return empty, err
	}
	defer func() {
		if tmp != "" {
			if e := os.RemoveAll(tmp); e != nil {
				cloneErr = errors.Join(cloneErr, fmt.Errorf("临时目录清理失败：%w", e))
			}
		}
	}()
	// Only fixed messages and numeric percentages cross the process boundary.
	if opt.SkipLFS {
		g.Environment["GIT_LFS_SKIP_SMUDGE"] = "1"
	}
	runInput := func(input []byte, args ...string) error {
		options := []string{"-c", "core.longpaths=true"}
		if opt.SkipLFS && !installed {
			options = append(options, "-c", "filter.lfs.process=", "-c", "filter.lfs.smudge=", "-c", "filter.lfs.required=false")
		}
		spec := g.processSpec(append(options, args...), tmp, 2*time.Hour)
		spec.Stdin = input
		spec.MaxStderrBytes = 2 << 20
		last := ""
		spec.OnOutput = func(event process.StreamEvent) {
			if percent := clonePercent.FindString(event.Text); percent != "" && percent != last {
				last = percent
				report("Git 正在处理 " + percent)
			}
		}
		result, err := g.runProcess(ctx, spec)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || !result.Successful() {
			return cloneFailure(result.Stderr)
		}
		return nil
	}
	run := func(args ...string) error { return runInput(nil, args...) }
	report("正在完整克隆仓库")
	if err = run("clone", "--reject-shallow", "--progress", "--no-local", "--no-checkout", "--origin", "origin", "--", from, "."); err != nil {
		return empty, err
	}
	if opt.Local != nil {
		// A normal clone stores non-current local branches as remote-tracking
		// refs. Materialize them before switching origin to the real remote.
		refs, e := g.RunContext(ctx, tmp, time.Minute, true, true, "for-each-ref", "--format=%(refname) %(objectname)", "refs/remotes/origin/")
		if e != nil {
			return empty, errors.New("读取本地分支失败")
		}
		var updates strings.Builder
		for line := range strings.SplitSeq(refs.Stdout, "\n") {
			ref, sha, ok := strings.Cut(line, " ")
			if !ok || ref == "refs/remotes/origin/HEAD" {
				continue
			}
			fmt.Fprintf(&updates, "update refs/heads/%s %s\n", strings.TrimPrefix(ref, "refs/remotes/origin/"), sha)
		}
		if updates.Len() != 0 {
			if err = runInput([]byte(updates.String()), "update-ref", "--stdin"); err != nil {
				return empty, err
			}
		}
		if err = run("remote", "set-url", "origin", src.URL); err != nil {
			return empty, err
		}
	}
	if !installed && !opt.SkipLFS && g.hasLFS(ctx, tmp) {
		return empty, missing
	}
	if err = g.checkCloneSpace(ctx, parent, ""); err != nil {
		return empty, err
	}
	report("正在检出文件")
	if head, e := g.RunContext(ctx, tmp, time.Minute, false, true, "rev-parse", "--verify", "HEAD"); e != nil {
		return empty, errors.New("无法检查克隆的 HEAD")
	} else if head.Successful() {
		if err = run("reset", "--hard", "HEAD"); err != nil {
			return empty, err
		}
	}
	info, err := g.InspectLocal(ctx, tmp)
	if err != nil {
		return empty, err
	}
	fingerprint, err := documents.DirectoryFingerprint(tmp)
	if err != nil {
		return empty, err
	}
	token := rand.Text()
	if err = os.WriteFile(filepath.Join(tmp, ".git", "silverwing-managed"), []byte(token), 0600); err != nil {
		return empty, err
	}
	if err = ctx.Err(); err != nil {
		return empty, err
	}
	if err = documents.MoveDirectoryNoReplace(tmp, dest); err != nil {
		return empty, fmt.Errorf("无法发布托管仓库，目标必须不存在：%w", err)
	}
	tmp = "" // The published directory now belongs to the registration transaction.
	repo := info.Repository
	repo.RootPath, repo.Name, repo.GitCommonDirectory = dest, filepath.Base(dest), filepath.Join(dest, ".git")
	repo.ID = repositoryID(repo.GitCommonDirectory)
	if opt.Local != nil && opt.Local.Repository.DefaultRemoteBranch != nil {
		repo.DefaultRemoteBranch = opt.Local.Repository.DefaultRemoteBranch
	}
	repo.Direct = false
	repo.ManagedFingerprint = fingerprint + "/" + token
	return repo, nil
}

func (g *GitClient) CheckManaged(ctx context.Context, repo domain.RepositoryConfig) error {
	denied := errors.New("无法确认托管克隆身份或存在其他工作树，拒绝删除")
	if repo.Direct || repo.ManagedFingerprint == "" || repo.GitCommonDirectory != filepath.Join(repo.RootPath, ".git") {
		return denied
	}
	fp, err := documents.DirectoryFingerprint(repo.RootPath)
	if err != nil {
		return denied
	}
	if _, err = documents.DirectoryFingerprint(repo.GitCommonDirectory); err != nil {
		return denied
	}
	marker, err := os.ReadFile(filepath.Join(repo.GitCommonDirectory, "silverwing-managed"))
	if err != nil || fp+"/"+string(marker) != repo.ManagedFingerprint {
		return denied
	}
	trees, err := g.WorktreesContext(ctx, repo.RootPath)
	if err != nil || len(trees) != 1 || !samePath(trees[0].Path, repo.RootPath) {
		return denied
	}
	return nil
}

// Retain system credential and proxy configuration, but never inherit a
// caller's working tree, index, tracing destinations or interactive prompts.
func (g *GitClient) repositoryImportClient() *GitClient {
	client := g.withRemotePrompt(false)
	client.RemoveEnvironment = append(client.RemoveEnvironment, "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_SHALLOW_FILE", "GIT_GRAFT_FILE")
	client.Environment["GIT_SSH_COMMAND"] = "ssh -o BatchMode=yes"
	return client
}
