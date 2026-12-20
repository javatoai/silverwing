package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"silverwing-go/internal/process"
	"silverwing-go/internal/workspace"
)

type GitLabProject struct {
	Name  string `json:"path_with_namespace"`
	HTTPS string `json:"http_url_to_repo"`
	SSH   string `json:"ssh_url_to_repo"`
}

type GitLabPage struct {
	Host, Search string
	Page         int
	Projects     []GitLabProject
}

var gitlabHostPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*(:[0-9]{1,5})?$`)

func validGitLabHost(host string) bool {
	if !gitlabHostPattern.MatchString(host) {
		return false
	}
	if _, port, ok := strings.Cut(host, ":"); ok {
		n, _ := strconv.Atoi(port)
		return n > 0 && n <= 65535
	}
	return true
}

func gitlabFailure(host, detail string) error {
	detail = strings.ToLower(detail)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(detail, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("403", "forbidden", "insufficient_scope", "access denied"):
		return errors.New("GitLab 权限不足，请检查 API 读取权限和项目成员资格，或切换到 Git URL")
	case has("401", "unauthorized", "not authenticated", "not logged", "auth login", "no token", "invalid token", "not been authenticated"):
		return fmt.Errorf("GitLab 未登录或登录已失效，请在终端运行 glab auth login --hostname %s 后重试，或切换到 Git URL", host)
	case has("dial", "lookup", "connect", "timeout", "timed out", "deadline", "resolve", "no such host", "tls", "certificate", "network", "502", "503", "504", "404"):
		return errors.New("无法连接 GitLab 实例，请检查主机和端口、DNS、网络、代理及证书，或切换到 Git URL")
	default:
		return fmt.Errorf("无法读取 GitLab，请运行 glab auth status --hostname %s 检查登录和连接，或切换到 Git URL", host)
	}
}

func (a *App) gitlabRepositories(ctx context.Context, action Action) (ActionResult, error) {
	var req struct {
		Host, Search string
		Page         int
	}
	if err := decodePayload(action.Payload, &req); err != nil {
		return ActionResult{}, err
	}
	host := strings.ToLower(strings.TrimSpace(req.Host))
	if host == "" {
		host = "gitlab.com"
	}
	if !validGitLabHost(host) {
		return ActionResult{}, errors.New("请输入 GitLab 主机名和可选端口，例如 gitlab.example.com:8443")
	}
	cmd, env, err := a.repositoryCLI(ctx, "glab", "GitLab CLI")
	if err != nil {
		return ActionResult{}, err
	}
	env["GLAB_NO_PROMPT"] = "1"
	env["GLAB_CHECK_UPDATE"] = "false"
	run := func(args ...string) (process.Result, error) {
		// Use glab's per-host login. Never forward a global credential to a user-entered host.
		result, e := a.Runner.Run(ctx, process.Spec{
			Executable:     cmd,
			Arguments:      args,
			Env:            env,
			RemoveEnv:      []string{"GLAB_DEBUG_HTTP", "GLAB_DEBUG", "GLAB_ENABLE_CI_AUTOLOGIN", "DEBUG", "GITLAB_TOKEN", "GITLAB_ACCESS_TOKEN", "OAUTH_TOKEN", "CI_JOB_TOKEN"},
			Timeout:        30 * time.Second,
			MaxStdoutBytes: 8 << 20,
			MaxStderrBytes: 64 << 10,
		})
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if errors.Is(e, context.DeadlineExceeded) {
			return result, gitlabFailure(host, "timeout")
		}
		if e != nil || !result.Successful() {
			return result, gitlabFailure(host, result.Stderr+" "+result.Stdout)
		}
		if result.StdoutTruncated {
			return result, errors.New("glab 输出过大，请缩小搜索范围或切换到 Git URL")
		}
		return result, nil
	}
	if action.Kind == "repository.gitlab-hosts" {
		r, e := run("auth", "status", "--all", "--output", "json")
		if ctx.Err() != nil {
			return ActionResult{}, ctx.Err()
		}
		// A failed login on one instance can yield a nonzero exit with usable JSON.
		var status struct{ Hosts []struct{ Host string } }
		if json.Unmarshal([]byte(r.Stdout), &status) != nil || len(status.Hosts) == 0 {
			if strings.Contains(r.Stderr, "unknown flag") {
				return ActionResult{}, errors.New("请升级 glab 以列出实例，或手动输入主机并搜索")
			}
			if e != nil {
				return ActionResult{}, e
			}
			return ActionResult{}, errors.New("未发现 GitLab 实例，请手动输入主机并搜索")
		}
		hosts := []string{"gitlab.com"}
		for _, item := range status.Hosts {
			h := strings.ToLower(item.Host)
			if validGitLabHost(h) && !slices.Contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
		return ActionResult{Data: hosts}, nil
	}
	page := GitLabPage{Host: host, Search: strings.TrimSpace(req.Search), Page: max(1, req.Page)}
	// /projects can return public data anonymously. Verify the current user first.
	if page.Page == 1 {
		r, e := run("api", "--hostname", host, "user")
		if e != nil {
			return ActionResult{}, e
		}
		var user struct{ ID int64 }
		if json.Unmarshal([]byte(r.Stdout), &user) != nil || user.ID <= 0 {
			return ActionResult{}, gitlabFailure(host, "unauthorized")
		}
	}
	params := url.Values{
		"membership": {"true"},
		"per_page":   {"50"},
		"page":       {strconv.Itoa(page.Page)},
		"order_by":   {"id"},
		"sort":       {"desc"},
	}
	if page.Search != "" {
		params.Set("search", page.Search)
	}
	r, e := run("api", "--hostname", host, "projects?"+params.Encode())
	if e != nil {
		return ActionResult{}, e
	}
	invalid := errors.New("glab 返回的项目 JSON 或克隆地址无效，请检查实例和 glab 版本，或切换到 Git URL")
	if json.Unmarshal([]byte(r.Stdout), &page.Projects) != nil || page.Projects == nil {
		return ActionResult{}, invalid
	}
	for i := range page.Projects {
		p := &page.Projects[i]
		p.HTTPS = gitlabCloneURL(p.HTTPS)
		p.SSH = gitlabCloneURL(p.SSH)
		if p.Name == "" || (p.HTTPS == "" && p.SSH == "") {
			return ActionResult{}, invalid
		}
	}
	return ActionResult{Data: page}, nil
}

func gitlabCloneURL(raw string) string {
	src, err := workspace.ParseRepositorySource(raw)
	if err != nil {
		return ""
	}
	return src.URL
}
