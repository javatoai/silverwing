package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"silverwing-go/internal/codexdesktop"
)

func codexDesktopHome() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", errors.New("无法确定 Codex 桌面端用户目录")
	}
	return filepath.Join(home, ".codex"), nil
}

// EnsureCodexLocalProject opens the desktop's workspace link with an empty
// composer and waits for the desktop to persist the project registration.
func (s *Service) EnsureCodexLocalProject(ctx context.Context, cwd string) error {
	home, err := codexDesktopHome()
	if err != nil {
		return err
	}
	return s.ensureCodexLocalProject(ctx, home, cwd)
}

func (s *Service) ensureCodexLocalProject(ctx context.Context, home, cwd string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cwd, err := codexHandoffDirectory(cwd)
	if err != nil {
		return err
	}
	if registered, err := codexdesktop.HasLocalProject(ctx, home, cwd); registered && err == nil {
		return ctx.Err()
	}
	link, err := BuildCodexOpenURI(cwd, "", true)
	if err != nil {
		return err
	}
	if err := s.activateCodexDeepLink(ctx, link); err != nil {
		return err
	}

	waitCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		registered, readErr := codexdesktop.HasLocalProject(waitCtx, home, cwd)
		if registered && readErr == nil && waitCtx.Err() == nil {
			return nil
		}
		select {
		case <-waitCtx.Done():
			if err := ctx.Err(); err != nil {
				return err
			}
			return errors.Join(fmt.Errorf("未能确认 Codex 已登记本地项目 %s。若 Codex 提示确认项目文件夹，请在桌面端确认", cwd), readErr)
		case <-ticker.C:
		}
	}
}
