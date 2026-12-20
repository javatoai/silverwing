//go:build !windows

package platform

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"

	"silverwing-go/internal/storage"
)

func registerCLIInstallPath(_ context.Context, installed string) (string, error) {
	if found, err := exec.LookPath("sw"); err == nil && sameCLIBundlePath(found, installed) {
		return "安装目录已在 PATH 中。", nil
	}
	return "", errors.New("请在终端的 PATH 中加入 " + filepath.Dir(installed))
}

func lockCLIBundle(ctx context.Context, installed string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lock := filepath.Join(filepath.Dir(filepath.Dir(installed)), "state", "silverwing", "sw-install.lock")
	if err := checkCLIBundlePath(lock); err != nil {
		return nil, err
	}
	release, err := storage.AcquireLock(lock)
	if errors.Is(err, storage.ErrLockBusy) {
		return nil, errors.New("其他 Silverwing 实例正在安装或卸载 sw，请重试")
	}
	return release, err
}
