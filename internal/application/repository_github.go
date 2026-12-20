package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"silverwing-go/internal/executable"
	"silverwing-go/internal/process"
	"silverwing-go/internal/workspace"
)

type GitHubRepository struct {
	Name string `json:"full_name"`
	URL  string `json:"clone_url"`
}

func (a *App) githubRepositories(ctx context.Context, action Action) (ActionResult, error) {
	var req struct{ Page int }
	if err := decodePayload(action.Payload, &req); err != nil {
		return ActionResult{}, err
	}
	cmd, env, err := executable.NewResolver(a.Runner).PrepareCommand(ctx, "gh")
	if err != nil {
		return ActionResult{}, err
	}
	if !filepath.IsAbs(cmd) {
		candidates := []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh", "/usr/bin/gh"}
		if runtime.GOOS == "windows" {
			candidates = []string{filepath.Join(os.Getenv("ProgramFiles"), "GitHub CLI", "gh.exe")}
		}
		for _, path := range candidates {
			if st, e := os.Stat(path); filepath.IsAbs(path) && e == nil && st.Mode().IsRegular() {
				cmd = path
				break
			}
		}
	}
	if !filepath.IsAbs(cmd) {
		return ActionResult{}, errors.New("未找到 gh，请安装 GitHub CLI，将 gh 加入桌面应用 PATH 并重启，或切换到 Git URL")
	}
	if env == nil {
		env = map[string]string{}
	}
	env["GH_PROMPT_DISABLED"] = "1"
	endpoint := fmt.Sprintf("user/repos?affiliation=owner,collaborator,organization_member&sort=full_name&per_page=50&page=%d", max(1, req.Page))
	result, err := a.Runner.Run(ctx, process.Spec{Executable: cmd, Arguments: []string{"api", "--hostname", "github.com", endpoint}, Env: env, Timeout: 30 * time.Second, MaxStdoutBytes: 8 << 20})
	if ctx.Err() != nil {
		return ActionResult{}, ctx.Err()
	}
	if err != nil || !result.Successful() {
		return ActionResult{}, errors.New("gh 无法读取仓库，请在终端运行 gh auth status 或 gh auth login，检查组织授权和网络，或切换到 Git URL")
	}
	var items []GitHubRepository
	if result.StdoutTruncated || json.Unmarshal([]byte(result.Stdout), &items) != nil {
		return ActionResult{}, errors.New("gh 返回的仓库 JSON 无效，请检查版本或切换到 Git URL")
	}
	for i, item := range items {
		src, e := workspace.ParseRepositorySource(item.URL)
		if e != nil {
			return ActionResult{}, e
		}
		items[i].URL = src.URL
	}
	return ActionResult{Data: items}, nil
}
