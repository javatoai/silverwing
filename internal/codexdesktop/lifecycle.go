package codexdesktop

import (
	"context"
	"fmt"
	"slices"
	"time"

	"silverwing-go/internal/domain"
)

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
	spec, err := s.prepareLaunch(ctx, app, cfg)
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
