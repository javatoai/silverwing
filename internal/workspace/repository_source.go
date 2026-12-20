package workspace

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"silverwing-go/internal/domain"
)

// RepositorySource never carries HTTP userinfo, query strings or fragments.
type RepositorySource struct {
	URL, Key string
	parts    []string
}

var scpAddress = regexp.MustCompile(`^(?:([a-zA-Z0-9_.-]+)@)?([a-zA-Z0-9_.-]+):(.+)$`)
var invalidSource = errors.New("请输入有效的 HTTPS、SSH 或 git@host:owner/repo 地址")

func ParseRepositorySource(raw string) (RepositorySource, error) {
	raw = strings.TrimSpace(raw)
	if strings.ContainsAny(raw, "\\\r\n\x00") {
		return RepositorySource{}, invalidSource
	}
	if m := scpAddress.FindStringSubmatch(raw); m != nil && !strings.Contains(raw, "://") {
		if strings.HasPrefix(raw, "-") || strings.HasPrefix(m[3], ":") || strings.HasPrefix(m[3], "//") {
			return RepositorySource{}, invalidSource
		}
		raw = "ssh://" + strings.SplitN(raw, ":", 2)[0] + "/" + m[3]
		// Keep scp syntax for Git: its path is relative to the SSH home.
		src, err := parseNetworkSource(raw)
		if err != nil {
			return RepositorySource{}, err
		}
		src.URL = strings.SplitN(strings.TrimPrefix(src.URL, "ssh://"), "/", 2)[0] + ":" + strings.SplitN(m[3], "?", 2)[0]
		src.URL = strings.SplitN(src.URL, "#", 2)[0]
		return src, nil
	}
	return parseNetworkSource(raw)
}

func parseNetworkSource(raw string) (RepositorySource, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "ssh") || u.Hostname() == "" || strings.HasPrefix(u.Hostname(), "-") || strings.ContainsAny(u.Path, "\\\r\n\x00") {
		return RepositorySource{}, invalidSource
	}
	if u.Scheme == "https" {
		u.User = nil
	} else if u.User != nil {
		if strings.HasPrefix(u.User.Username(), "-") || strings.ContainsAny(u.User.Username(), "@/ \t\r\n") {
			return RepositorySource{}, invalidSource
		}
		u.User = url.User(u.User.Username())
	}
	u.RawQuery, u.Fragment, u.ForceQuery = "", "", false
	host := strings.ToLower(u.Hostname())
	if p := u.Port(); p != "" && !(u.Scheme == "https" && p == "443" || u.Scheme == "ssh" && p == "22") {
		host += ":" + p
	}
	path := strings.Trim(u.Path, "/")
	if strings.HasSuffix(strings.ToLower(path), ".git") {
		path = path[:len(path)-4]
	}
	parts := strings.Split(path, "/")
	for _, p := range append([]string{host}, parts...) {
		if strings.TrimSpace(p) == "" || p == "." || p == ".." || strings.EqualFold(p, ".git") || strings.IndexFunc(p, unicode.IsControl) >= 0 {
			return RepositorySource{}, invalidSource
		}
	}
	key := strings.ToLower(host + "/" + path)
	if len(parts) == 1 {
		parts = append([]string{"_"}, parts...)
	}
	return RepositorySource{URL: u.String(), Key: key, parts: append([]string{host}, parts...)}, nil
}

// File remotes are accepted only from an existing local Git configuration.
func localRemote(root, raw string) (RepositorySource, error) {
	if strings.HasPrefix(raw, "file://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host != "" || u.User != nil {
			return RepositorySource{}, invalidSource
		}
		raw = filepath.FromSlash(u.Path)
	}
	if !filepath.IsAbs(raw) && strings.Contains(raw, ":") {
		return ParseRepositorySource(raw)
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(root, raw)
	}
	path, err := canonicalPath(raw)
	if err != nil {
		return RepositorySource{}, err
	}
	return RepositorySource{URL: path, Key: "file:" + strings.ToLower(path), parts: []string{"local", filepath.Base(filepath.Dir(path)), strings.TrimSuffix(filepath.Base(path), ".git")}}, nil
}

func RepositoryKey(repo domain.RepositoryConfig) string {
	if repo.OriginURL == nil || *repo.OriginURL == "" {
		return ""
	}
	src, err := localRemote(repo.RootPath, *repo.OriginURL)
	if err != nil {
		return ""
	}
	return src.Key
}

type LocalRepository struct {
	Problem                                     string
	Repository                                  domain.RepositoryConfig
	Kind, Tracking, Submodules, LFS, RemoteName string
	Dirty                                       int
	Empty, UsesLFS                              bool
}

func (g *GitClient) InspectLocal(ctx context.Context, path string) (LocalRepository, error) {
	g = g.repositoryImportClient()
	var info LocalRepository
	if strings.TrimSpace(path) == "" {
		return info, errors.New("请选择 Git 仓库根目录")
	}
	root, err := canonicalPath(path)
	if err != nil {
		return info, err
	}
	read := func(args ...string) (string, bool) {
		r, e := g.RunContext(ctx, root, time.Minute, false, true, args...)
		return strings.TrimSpace(r.Stdout), e == nil && r.Successful()
	}
	bare, ok := read("rev-parse", "--is-bare-repository")
	if !ok {
		return info, errors.New("无法读取 Git 仓库，请检查目录、Git 设置和访问权限")
	}
	common, ok := read("rev-parse", "--path-format=absolute", "--git-common-dir")
	if !ok {
		return info, errors.New("无法读取 Git 公共目录")
	}
	common, err = canonicalPath(common)
	if err != nil {
		return info, err
	}
	repo := domain.RepositoryConfig{ID: repositoryID(common), Name: filepath.Base(root), RootPath: root, GitCommonDirectory: common, Direct: true}
	branch, _ := read("symbolic-ref", "-q", "--short", "HEAD")
	if branch != "" {
		repo.CurrentBranch = &branch
	}
	_, hasHead := read("rev-parse", "--verify", "HEAD")
	info.Empty = !hasHead
	info.Tracking = "无上游"
	if bare == "true" {
		if !samePath(common, root) {
			return info, errors.New("请选择裸仓库根目录")
		}
		info.Kind = "裸仓库"
	} else {
		top, ok := read("rev-parse", "--show-toplevel")
		if !ok || !samePath(top, root) {
			return info, errors.New("请选择 Git 仓库根目录")
		}
		info.Kind = "普通仓库"
		if marker, e := os.Stat(filepath.Join(root, ".git")); e == nil && !marker.IsDir() {
			dir, _ := read("rev-parse", "--absolute-git-dir")
			if !samePath(dir, common) {
				info.Kind = "Linked worktree"
			} else {
				info.Kind = "子模块 / 独立 Git 目录"
			}
		}
		status, ok := read("status", "--porcelain=v2", "--branch", "--untracked-files=all")
		if !ok {
			return info, errors.New("无法读取工作区状态，请检查 Git 和 LFS 配置")
		}
		for line := range strings.SplitSeq(status, "\n") {
			if strings.HasPrefix(line, "# branch.ab ") {
				info.Tracking = "ahead/behind " + strings.TrimPrefix(line, "# branch.ab ")
			}
			if line != "" && !strings.HasPrefix(line, "#") {
				info.Dirty++
			}
		}
	}
	names, ok := read("remote")
	if !ok {
		return info, errors.New("无法读取远端配置")
	}
	for name := range strings.SplitSeq(names, "\n") {
		if info.RemoteName == "" || name == "origin" {
			info.RemoteName = name
		}
	}
	if info.RemoteName != "" {
		raw, ok := read("config", "--get", "remote."+info.RemoteName+".url")
		if !ok || raw == "" {
			return info, errors.New("无法读取远端地址")
		}
		remote, e := localRemote(root, raw)
		if e != nil {
			return info, e
		}
		repo.OriginURL = &remote.URL
		if ref, ok := read("symbolic-ref", "-q", "--short", "refs/remotes/"+info.RemoteName+"/HEAD"); ok {
			b := strings.TrimPrefix(ref, info.RemoteName+"/")
			repo.DefaultRemoteBranch = &b
		}
	}
	info.Submodules = "无"
	if _, ok := read("cat-file", "-e", "HEAD:.gitmodules"); ok {
		info.Submodules = "已配置"
		if bare != "true" {
			if status, ok := read("submodule", "status"); ok {
				n := 0
				for line := range strings.SplitSeq(status, "\n") {
					if strings.HasPrefix(line, "-") {
						n++
					}
				}
				info.Submodules = fmt.Sprintf("%d 个未初始化", n)
			}
		}
	}
	info.UsesLFS = g.hasLFS(ctx, root)
	info.LFS = "未检测到规则"
	if info.UsesLFS {
		info.LFS = "已配置"
	}
	if _, ok := read("lfs", "version"); !ok {
		info.LFS += "，未安装 Git LFS"
	}
	info.Repository = repo
	return info, ctx.Err()
}

func (g *GitClient) hasLFS(ctx context.Context, root string) bool {
	r, err := g.RunContext(ctx, root, time.Minute, false, true, "grep", "-q", "-E", `filter[[:space:]]*=[[:space:]]*lfs`, "HEAD", "--", ".gitattributes", "**/.gitattributes")
	return err == nil && r.Successful()
}
