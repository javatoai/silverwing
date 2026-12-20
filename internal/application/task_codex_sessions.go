package application

import (
	"context"
	"errors"
	"slices"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/platform"
)

// TaskCodexTarget identifies the clicked row, which need not be the selected task.
type TaskCodexTarget struct {
	Home, ProfileID, TaskID, Path, CreatedAt string
	Archived                                 bool
}

type TaskCodexSession = platform.CodexProjectThread

type TaskCodexSessions struct {
	Threads []TaskCodexSession
	// Open is scoped to this successful lookup. Only an empty list permits
	// opening the blank composer, with an empty ID.
	Open func(context.Context, string) error
	// New opens only the empty composer. It is never a fallback for a failed
	// lookup, never changes a binding, and never sends an initial message.
	New func(context.Context) error
}

type TaskCodexSessionReader interface {
	ReadTaskCodexSessions(context.Context, TaskCodexTarget) (TaskCodexSessions, error)
}

type codexChatClient interface {
	CodexProjectThreads(context.Context, domain.AppConfig, string) ([]TaskCodexSession, error)
	ActivateCodexChat(context.Context, string, string) error
}

func (a *App) ReadTaskCodexSessions(ctx context.Context, target TaskCodexTarget) (TaskCodexSessions, error) {
	if a.Platform == nil {
		return TaskCodexSessions{}, errors.New("Codex 桌面服务不可用")
	}
	return a.readTaskCodexSessions(ctx, target, a.Platform)
}

func (a *App) taskCodexConfig(ctx context.Context, target TaskCodexTarget) (domain.AppConfig, error) {
	if err := ctx.Err(); err != nil {
		return domain.AppConfig{}, err
	}
	cfg, err := a.Config.Load()
	if err != nil {
		return domain.AppConfig{}, err
	}
	manifest, path, err := a.taskByIDInConfig(target.TaskID, cfg)
	if err != nil {
		return domain.AppConfig{}, err
	}
	if target.Home != a.Paths.Home || target.ProfileID != a.Paths.ProfileID ||
		target.TaskID != manifest.TaskDirectoryName || target.CreatedAt != manifest.CreatedAt ||
		!sameTaskContextPath(target.Path, path) || target.Archived != (manifest.LifecycleStatus == domain.TaskArchived) {
		return domain.AppConfig{}, errors.New("任务目录或身份已变化，请重新选择任务")
	}
	return cfg, nil
}

func (a *App) readTaskCodexSessions(ctx context.Context, target TaskCodexTarget, client codexChatClient) (TaskCodexSessions, error) {
	cfg, err := a.taskCodexConfig(ctx, target)
	if err != nil {
		return TaskCodexSessions{}, err
	}
	threads, err := client.CodexProjectThreads(ctx, cfg, target.Path)
	if err != nil {
		return TaskCodexSessions{}, err
	}
	// Do not grant access to a different chat if the UI changes its copy
	// of the list. A picker can remain open while a chat is archived.
	open := func(ctx context.Context, id string) error {
		contains := func(t TaskCodexSession) bool { return id != "" && t.ID == id }
		if (len(threads) == 0 && id != "") || (len(threads) != 0 && !slices.ContainsFunc(threads, contains)) {
			return errors.New("请选择该任务的 Codex 会话")
		}
		if len(threads) > 1 {
			current, err := client.CodexProjectThreads(ctx, cfg, target.Path)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(current, contains) {
				return errors.New("该会话已归档或移出当前项目，请刷新后重试")
			}
		}
		if _, err := a.taskCodexConfig(ctx, target); err != nil {
			return err
		}
		return client.ActivateCodexChat(ctx, target.Path, id)
	}
	newChat := func(ctx context.Context) error {
		if _, err := a.taskCodexConfig(ctx, target); err != nil {
			return err
		}
		return client.ActivateCodexChat(ctx, target.Path, "")
	}
	return TaskCodexSessions{Threads: slices.Clone(threads), Open: open, New: newChat}, nil
}
