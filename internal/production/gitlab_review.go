package production

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"silverwing-go/internal/process"
)

var (
	reviewProject = regexp.MustCompile(`^([A-Za-z0-9.-]+(?::[0-9]+)?)/([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+)$`)
	reviewPath    = regexp.MustCompile(`^/(.+?)/(?:-/)?merge_requests/([1-9][0-9]*)/?$`)
)

type gitlabProject struct{ host, path string }

func parseReviewProject(endpoint string) (gitlabProject, error) {
	parts := reviewProject.FindStringSubmatch(endpoint)
	if parts == nil || strings.Contains("/"+endpoint+"/", "/../") || strings.Contains("/"+endpoint+"/", "/./") {
		return gitlabProject{}, errors.New("无法识别 GitLab 项目，请检查生产仓库的远端地址")
	}
	return gitlabProject{parts[1], parts[2]}, nil
}

// Accept only a numbered MR for this exact project. In particular, GitLab's
// /merge_requests/new?... suggestion is not a receipt.
func (project gitlabProject) link(output string) string {
	for _, word := range strings.Fields(output) {
		u, err := url.Parse(word)
		if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || !strings.EqualFold(u.Host, project.host) || u.RawQuery != "" || u.Fragment != "" {
			continue
		}
		if parts := reviewPath.FindStringSubmatch(u.Path); parts != nil && parts[1] == project.path {
			return u.String()
		}
	}
	return ""
}

func (s *Service) createMainReview(ctx context.Context, t Target, m *Merge, tag string, exists bool) (string, error) {
	address, err := s.run(ctx, t.Repository, "remote", "get-url", t.Remote)
	if err != nil {
		return "", err
	}
	project, err := parseReviewProject(repositoryEndpoint(t.Repository, address))
	if err != nil {
		return "", err
	}
	title := fmt.Sprintf("合并生产 Tag %s 到 %s", tag, m.TargetBranch)
	if !exists {
		ref := "refs/heads/" + m.Branch
		// An empty lease permits creation only. Never update a branch that
		// somebody else pushed, even if the update would fast-forward.
		r, err := s.Git.RunContext(ctx, t.Repository, 2*time.Minute, true, false,
			"push", "--no-follow-tags", "--recurse-submodules=no", "--force-with-lease="+ref+":",
			"-o", "merge_request.create", "-o", "merge_request.target="+m.TargetBranch,
			"-o", "merge_request.title="+title, t.Remote, m.AfterSHA+":"+ref)
		if err != nil {
			return "", fmt.Errorf("主分支受保护，推送 MR 分支失败：%w", err)
		}
		if link := project.link(r.Stderr + "\n" + r.Stdout); link != "" {
			return link, nil
		}
	}
	// A dropped response or an interrupted save can leave the branch and
	// even the MR on GitLab. Never repush it to trigger another creation.
	return s.recoverMainReview(ctx, t, m, project, title)
}

type gitlabReview struct {
	WebURL        string `json:"web_url"`
	State         string `json:"state"`
	SHA           string `json:"sha"`
	Source        string `json:"source_branch"`
	Target        string `json:"target_branch"`
	SourceProject int64  `json:"source_project_id"`
	TargetProject int64  `json:"target_project_id"`
}

func (r gitlabReview) matches(m *Merge) bool {
	return r.State == "opened" && r.Source == m.Branch && r.Target == m.TargetBranch &&
		r.SHA == m.AfterSHA && r.SourceProject > 0 && r.SourceProject == r.TargetProject
}

// glab is only needed for recovery when the Git push didn't supply a URL.
// Use host-scoped credentials and never surface raw API payloads or tokens.
func (s *Service) reviewAPI(ctx context.Context, project gitlabProject, method, path string, dest any, args ...string) error {
	if s.Runner == nil {
		return errors.New("未配置 glab")
	}
	spec := process.Spec{
		Executable: "glab", Arguments: append([]string{"api", "--hostname", project.host, "--method", method, path}, args...),
		Env:       map[string]string{"NO_COLOR": "1", "GLAB_CHECK_UPDATE": "false", "GIT_TERMINAL_PROMPT": "0"},
		RemoveEnv: []string{"GITLAB_TOKEN", "GITLAB_ACCESS_TOKEN", "OAUTH_TOKEN", "CI_JOB_TOKEN", "GITLAB_API_HOST", "GITLAB_HOST"},
		Timeout:   30 * time.Second, MaxStdoutBytes: 2 << 20, MaxStderrBytes: 8192,
	}
	r, err := s.Runner.Run(ctx, spec)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || !r.Successful() {
		return fmt.Errorf("请确认已安装 glab 并登录 %s，且账号有权访问合并请求", project.host)
	}
	if r.StdoutTruncated || json.Unmarshal([]byte(r.Stdout), dest) != nil {
		return errors.New("GitLab 合并请求回执不完整")
	}
	return nil
}

func (s *Service) recoverMainReview(ctx context.Context, t Target, m *Merge, project gitlabProject, title string) (string, error) {
	path := "projects/" + url.PathEscape(project.path) + "/merge_requests"
	query := url.Values{"state": {"opened"}, "source_branch": {m.Branch}, "target_branch": {m.TargetBranch}}
	var open []gitlabReview
	if err := s.reviewAPI(ctx, project, "GET", path+"?"+query.Encode(), &open); err != nil {
		return "", fmt.Errorf("MR 分支 %s 已推送，尚未取得 MR 链接。%w", m.Branch, err)
	}
	for _, r := range open {
		if link := project.link(r.WebURL); r.matches(m) && link != "" {
			return link, nil
		}
	}
	if open == nil || len(open) != 0 {
		return "", errors.New("GitLab 上的 MR 与本次合并提交不匹配，未重复创建")
	}
	if _, err := s.validate(ctx, t); err != nil {
		return "", err
	}
	source, target := "refs/heads/"+m.Branch, "refs/heads/"+m.TargetBranch
	refs, err := s.remoteRefs(ctx, t, source, target)
	if err != nil {
		return "", err
	}
	if refs[source] != m.AfterSHA || refs[target] != m.BeforeSHA {
		return "", errors.New("MR 源分支或目标分支已变化，未创建 MR")
	}
	var created gitlabReview
	err = s.reviewAPI(ctx, project, "POST", path, &created,
		"--raw-field", "source_branch="+m.Branch, "--raw-field", "target_branch="+m.TargetBranch, "--raw-field", "title="+title)
	if err != nil {
		return "", fmt.Errorf("创建 MR 未取得回执，重试时将先查询已有 MR。%w", err)
	}
	if link := project.link(created.WebURL); created.matches(m) && link != "" {
		return link, nil
	}
	return "", errors.New("GitLab 未返回与本次提交匹配的 MR 链接，请重新检查")
}
