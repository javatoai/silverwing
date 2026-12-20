package codexdesktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"silverwing-go/internal/domain"
)

// A cold launch cannot switch a live client. RestartWithWake additionally
// requires confirmation of the exact running desktop instance.
func (s *Service) StartWithWake(ctx context.Context, useProxy bool) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()
	app, roots, err := s.observe(ctx)
	if err != nil {
		return err
	}
	if len(roots) > 0 {
		return errors.New("Codex 正在运行，请等工作结束后在侧栏选择「重启 Codex」")
	}
	spec, err := s.prepareWakeLaunch(ctx, app, useProxy)
	if err != nil {
		return err
	}
	return s.launch(ctx, spec)
}

func (s *Service) prepareWakeLaunch(ctx context.Context, app AppIdentity, useProxy bool) (LaunchSpec, error) {
	if checker, ok := s.platform.(interface{ checkWakeLaunch(AppIdentity) error }); ok {
		if err := checker.checkWakeLaunch(app); err != nil {
			return LaunchSpec{}, err
		}
	}
	spec, err := newWakeLaunchSpec(app, useProxy)
	if err != nil {
		return LaunchSpec{}, err
	}
	if useProxy {
		if err := s.probeProxy(ctx, spec.Endpoint); err != nil {
			if ctx.Err() != nil {
				return LaunchSpec{}, ctx.Err()
			}
			return LaunchSpec{}, fmt.Errorf("无法连接本机代理 %s，请先启动代理或关闭「用代理启动」", spec.Endpoint)
		}
	}
	return spec, nil
}

func (s *Service) Start(ctx context.Context, cfg domain.AppConfig) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()

	app, roots, err := s.observe(ctx)
	if err != nil || len(roots) != 0 {
		// Another launcher may already have opened the desktop.
		return err
	}
	spec, err := s.prepareLaunch(ctx, app, cfg)
	if err != nil {
		return err
	}
	return s.launch(ctx, spec)
}

func (s *Service) Restart(ctx context.Context, cfg domain.AppConfig, identity string) error {
	return s.restart(ctx, identity, func(ctx context.Context, app AppIdentity) (LaunchSpec, error) {
		return s.prepareLaunch(ctx, app, cfg)
	})
}

func (s *Service) RestartWithWake(ctx context.Context, useProxy bool, identity string) error {
	return s.restart(ctx, identity, func(ctx context.Context, app AppIdentity) (LaunchSpec, error) {
		return s.prepareWakeLaunch(ctx, app, useProxy)
	})
}

func (s *Service) restart(ctx context.Context, identity string, prepare func(context.Context, AppIdentity) (LaunchSpec, error)) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()

	app, roots, err := s.observe(ctx)
	if err != nil {
		return err
	}
	if err := confirmProcesses(app, roots, identity); err != nil {
		return err
	}
	spec, err := prepare(ctx, app)
	if err != nil {
		return err
	}

	// Proxy preflight can outlive the original process. Confirm the same
	// instances are still running before requesting their exit.
	roots, err = s.find(ctx, app)
	if err != nil {
		return err
	}
	if err := confirmProcesses(app, roots, identity); err != nil {
		return err
	}
	remaining, err := s.stop(ctx, app, roots)
	if err == nil && len(remaining) != 0 && spec.Wake {
		return errors.New("Codex 已由其他入口启动，未切换连接")
	}
	if err != nil || len(remaining) != 0 {
		return err
	}
	return s.launch(ctx, spec)
}

func (s *Service) Close(ctx context.Context, identity string) error {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return err
	}
	defer s.release()

	app, roots, err := s.observe(ctx)
	if err != nil {
		return err
	}
	if err := confirmProcesses(app, roots, identity); err != nil {
		return err
	}
	_, err = s.stop(ctx, app, roots)
	return err
}

func (s *Service) stop(ctx context.Context, app AppIdentity, roots []ProcessHandle) ([]ProcessHandle, error) {
	wait, cancel := context.WithTimeout(ctx, s.stopTimeout)
	defer cancel()
	// Windows can confirm the original process objects without rediscovering
	// other processes. Restart still checks for an external launch before starting.
	if verifier, ok := s.platform.(interface {
		stopAndWait(context.Context, AppIdentity, []ProcessHandle) error
	}); ok {
		return nil, verifier.stopAndWait(wait, app, roots)
	}
	if err := s.platform.Stop(wait, app, roots); err != nil {
		return nil, fmt.Errorf("关闭 Codex 桌面端失败：%w", err)
	}
	current, err := s.waitFor(wait, app, func(processes []ProcessHandle) bool {
		for _, original := range roots {
			if slices.ContainsFunc(processes, func(p ProcessHandle) bool { return processInstance(original) == processInstance(p) }) {
				return false
			}
		}
		return true
	})
	if err != nil {
		return nil, fmt.Errorf("未能确认 Codex 桌面端已退出：%w", err)
	}
	return current, nil
}

func (s *Service) launch(ctx context.Context, spec LaunchSpec) error {
	// Observe again immediately before spawning. This includes external
	// launches and launches from Silverwing windows using a different profile.
	roots, err := s.find(ctx, spec.Identity)
	if err == nil && len(roots) != 0 && spec.Wake {
		return errors.New("Codex 已由其他入口启动，未切换连接")
	}
	if err != nil || len(roots) != 0 {
		return err
	}
	if err := s.platform.Start(ctx, spec); err != nil {
		return fmt.Errorf("启动 Codex 桌面端失败：%w", err)
	}

	wait, cancel := context.WithTimeout(ctx, s.startTimeout)
	defer cancel()
	if _, err := s.waitFor(wait, spec.Identity, func(processes []ProcessHandle) bool { return len(processes) != 0 }); err != nil {
		return fmt.Errorf("启动后未能检测到 Codex 桌面进程：%w", err)
	}
	return nil
}

func (s *Service) waitFor(ctx context.Context, app AppIdentity, ready func([]ProcessHandle) bool) ([]ProcessHandle, error) {
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	for {
		roots, err := s.find(ctx, app)
		if err != nil || ready(roots) {
			return roots, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}
