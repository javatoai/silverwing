package codexdesktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	localProjectQuery      = "SELECT value FROM settings WHERE scope = 'global' AND key = 'local-projects'"
	maxProjectRegistrySize = 32 << 20
)

type localProject struct {
	RootPaths []string `json:"rootPaths"`
}

// HasLocalProject verifies an exact source directory in the desktop's
// registry. The SQLite store supersedes the legacy JSON snapshot when present.
func HasLocalProject(ctx context.Context, home, cwd string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var projects map[string]localProject
	dbPath := filepath.Join(home, ".codex-global-state.sqlite")
	switch _, err := os.Stat(dbPath); {
	case err == nil:
		data, err := readLocalProjectsSQLite(ctx, dbPath)
		if err != nil {
			return false, fmt.Errorf("读取 Codex 项目登记状态：%w", err)
		}
		if len(data) != 0 {
			if err := json.Unmarshal(data, &projects); err != nil {
				return false, errors.New("无法识别 Codex 项目登记数据")
			}
		}
	case errors.Is(err, os.ErrNotExist):
		file, err := os.Open(filepath.Join(home, ".codex-global-state.json"))
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("读取 Codex 项目登记状态：%w", err)
		}
		defer file.Close()
		var snapshot struct {
			Projects map[string]localProject `json:"local-projects"`
		}
		data, err := io.ReadAll(io.LimitReader(file, maxProjectRegistrySize+1))
		if err != nil || len(data) > maxProjectRegistrySize || json.Unmarshal(data, &snapshot) != nil {
			return false, errors.New("无法读取 Codex 项目登记数据")
		}
		projects = snapshot.Projects
	default:
		return false, fmt.Errorf("检查 Codex 项目登记状态：%w", err)
	}
	for id, project := range projects {
		if id == "" {
			continue
		}
		for _, root := range project.RootPaths {
			if SameProjectDirectory(root, cwd) {
				return true, nil
			}
		}
	}
	return false, nil
}

// SameProjectDirectory compares absolute roots from the desktop and App Server.
func SameProjectDirectory(left, right string) bool {
	return filepath.IsAbs(left) && filepath.IsAbs(right) && projectRootKey(left) == projectRootKey(right)
}

func projectRootKey(path string) string {
	clean := filepath.Clean(path)
	if runtime.GOOS != "windows" {
		return clean
	}
	clean = strings.ToLower(clean)
	if unc, ok := strings.CutPrefix(clean, `\\?\unc\`); ok {
		return `\\` + unc
	}
	return strings.TrimPrefix(clean, `\\?\`)
}
