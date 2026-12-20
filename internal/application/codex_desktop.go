package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"silverwing-go/internal/codexdesktop"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

type CodexDesktopStatus = codexdesktop.Status

type codexDesktopService interface {
	Status(context.Context) CodexDesktopStatus
	Start(context.Context, domain.AppConfig) error
	StartWithWake(context.Context, bool) error
	Restart(context.Context, domain.AppConfig, string) error
	RestartWithWake(context.Context, bool, string) error
	Close(context.Context, string) error
}

// Codex Desktop belongs to the user session. Silverwing windows using different
// data directories still act on that same application.
var nativeCodexDesktop = codexdesktop.New(codexdesktop.NewPlatform())

func (a *App) codexDesktopAction(ctx context.Context, action Action) (ActionResult, error) {
	controller := a.codexDesktop
	if controller == nil {
		controller = nativeCodexDesktop
	}
	if action.Kind == "codex.desktop.status" {
		return ActionResult{Data: controller.Status(ctx)}, nil
	}
	identity := textPayload(action, "identity")
	if action.Kind == "codex.desktop.close" || action.Kind == "codex.desktop.restart" {
		if !boolPayload(action, "confirmed") || identity == "" {
			return ActionResult{}, errors.New("请重新检测并确认 Codex 桌面端操作")
		}
	}
	if a.codexDesktop == nil {
		cache, err := os.UserCacheDir()
		if err != nil {
			return ActionResult{}, fmt.Errorf("无法定位 Codex 桌面端操作锁：%w", err)
		}
		release, err := lockCodexDesktop(cache)
		if err != nil {
			return ActionResult{}, err
		}
		defer release()
	}
	if action.Kind == "codex.desktop.close" {
		return ActionResult{}, controller.Close(ctx, identity)
	}

	if boolPayload(action, "wake") {
		useProxy, provided := action.Payload["wakeProxy"].(bool)
		if action.Kind == "codex.desktop.restart" {
			return ActionResult{}, controller.RestartWithWake(ctx, !provided || useProxy, identity)
		}
		return ActionResult{}, controller.StartWithWake(ctx, !provided || useProxy)
	}
	config, err := a.Config.Load()
	if err != nil {
		return ActionResult{}, err
	}
	if action.Kind == "codex.desktop.restart" {
		return ActionResult{}, controller.Restart(ctx, config, identity)
	}
	return ActionResult{}, controller.Start(ctx, config)
}

// An OS lock serializes mutations across Silverwing processes opened with
// different data directories. Read-only status checks do not acquire it.
func lockCodexDesktop(userCache string) (func(), error) {
	release, err := storage.AcquireLock(filepath.Join(userCache, "silverwing", "locks", "codex-desktop.lock"))
	if errors.Is(err, storage.ErrLockBusy) {
		return nil, fmt.Errorf("另一个 Silverwing 窗口正在操作 Codex，请稍后重试：%w", err)
	}
	if err != nil {
		return nil, fmt.Errorf("无法取得 Codex 桌面端操作锁：%w", err)
	}
	return release, nil
}
