package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
	cmd, env, err := a.repositoryCLI(ctx, "gh", "GitHub CLI")
	if err != nil {
		return ActionResult{}, err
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

func (a *App) repositoryCLI(ctx context.Context, name, product string) (string, map[string]string, error) {
	cmd, env, err := executable.NewResolver(a.Runner).PrepareCommand(ctx, name)
	if err != nil {
		return "", nil, err
	}
	if !filepath.IsAbs(cmd) {
		dirs := []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin"}
		if runtime.GOOS == "windows" {
			dirs = []string{filepath.Join(os.Getenv("ProgramFiles"), product), filepath.Join(os.Getenv("ProgramFiles"), name)}
		} else if home, e := os.UserHomeDir(); e == nil {
			dirs = append(dirs, filepath.Join(home, ".local", "bin"), filepath.Join(home, "go", "bin"))
		}
		for _, dir := range dirs {
			if filepath.IsAbs(dir) {
				if path, e := exec.LookPath(filepath.Join(dir, name)); e == nil {
					cmd = path
					break
				}
			}
		}
	}
	if !filepath.IsAbs(cmd) {
		return "", nil, fmt.Errorf("未找到 %s，请安装 %s，将 %s 加入桌面应用 PATH 并重启，或切换到 Git URL", name, product, name)
	}
	if env == nil {
		env = map[string]string{}
	}
	return cmd, env, nil
}
