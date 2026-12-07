package codexdesktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// BundledCLI locates the native CLI of the desktop installation. It does not
// consult PATH or run a configured launcher, which may use a different account
// or session store from the desktop app.
func BundledCLI(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, detectionTimeout)
	defer cancel()
	return discoverBundledCLI(ctx)
}

func selectBundledCLI(root string, candidates []string, nativeExecutable func(string) bool) (string, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil || !filepath.IsAbs(root) {
		return "", errors.New("无法确认 Codex 桌面应用的安装目录")
	}
	var found string
	for _, candidate := range candidates {
		path, err := filepath.EvalSymlinks(filepath.Join(root, candidate))
		if err != nil {
			continue
		}
		relative, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(relative) || relative == "." {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || !nativeExecutable(path) {
			continue
		}
		if found != "" && found != path {
			return "", errors.New("Codex 桌面应用中有多个不同的 CLI，无法确认自动发送应使用哪一个")
		}
		found = path
	}
	if found == "" {
		return "", errors.New("未找到 Codex 桌面应用随附的可执行 CLI")
	}
	return found, nil
}
