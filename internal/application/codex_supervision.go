package application

import (
	"context"
	"os"
	"path/filepath"

	"silverwing-go/internal/codexdesktop"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/supervision"
)

type SupervisionProvider interface {
	NewSupervision(func(supervision.Record)) *supervision.Service
}

func (a *App) NewSupervision(notify func(supervision.Record)) *supervision.Service {
	exe, _ := os.Executable()
	return supervision.New(supervision.Options{
		Directory: a.Paths.Codex, CodexHome: supervision.DesktopHome(), Exe: exe,
		Resolve: a.resolveSupervisedTask, Notify: notify,
	})
}

func (a *App) resolveSupervisedTask(ctx context.Context, cwd, id string) (supervision.Target, error) {
	var zero supervision.Target
	if ctx.Err() != nil || !filepath.IsAbs(cwd) || a.Platform == nil {
		return zero, supervision.ErrUnavailable
	}
	cfg, err := a.Config.Load()
	if err != nil || cfg.TaskRoot == nil || !codexdesktop.SameProjectDirectory(filepath.Dir(filepath.Clean(cwd)), *cfg.TaskRoot) {
		return zero, supervision.ErrUnavailable
	}
	taskID := filepath.Base(cwd)
	manifest, path, err := a.taskByIDInConfig(taskID, cfg)
	if err != nil || manifest.LifecycleStatus == domain.TaskArchived || manifest.CreatedAt == "" || !codexdesktop.SameProjectDirectory(path, cwd) {
		return zero, supervision.ErrUnavailable
	}
	account, relation, err := a.Platform.SupervisionAccount(ctx, cfg, path, id)
	if err != nil && err != supervision.ErrNotIndexed {
		return zero, err
	}
	return supervision.Target{Cwd: cwd, ThreadID: id, Account: account, Profile: a.Paths.ProfileID, Binding: relation,
		TaskID: supervision.TaskKey(taskID, manifest.CreatedAt)}, err
}
