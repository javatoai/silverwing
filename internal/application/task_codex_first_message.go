package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/platform"
	"silverwing-go/internal/workspace"
)

type TaskCodexFirstMessageJob struct {
	TaskTitle, TaskPath, TaskCreatedAt string
	Run                                func(ctx context.Context, onQueued func()) (TaskCodexFirstMessageResult, error)
}

type TaskCodexFirstMessageResult struct {
	Message string
	Reopen  func(context.Context) error
}

type taskCodexFirstMessageClient interface {
	EnsureCodexLocalProject(ctx context.Context, taskPath string) error
	CodexDesktopFirstTurnCommand(context.Context) (string, error)
	PrepareCodexFirstThread(context.Context, domain.AppConfig, string, string, string) (platform.CodexFirstThread, error)
	QueueCodexFirstMessage(context.Context, domain.AppConfig, string, string, platform.CodexFirstThread, string) (platform.CodexFirstMessageReceipt, error)
	ConfirmCodexFirstMessage(context.Context, domain.AppConfig, string, string, platform.CodexFirstThread, string) (bool, error)
	OpenCodexFirstMessageDraft(context.Context, string, string) error
	BindCodexFirstThread(context.Context, string, string) error
	OpenCodexFirstThread(context.Context, string, string, bool) error
}

func separateCodexFirstMessageTool(ids []string) ([]string, bool) {
	remaining := ids[:0]
	schedule := false
	for _, id := range ids {
		if strings.TrimSpace(id) == "codex" {
			schedule = true
			continue
		}
		remaining = append(remaining, id)
	}
	return remaining, schedule
}

func (a *App) taskCodexFirstMessageJob(config domain.AppConfig, taskPath string, manifest domain.TaskManifest) TaskCodexFirstMessageJob {
	message := config.EffectiveCodexFirstMessage()
	var started atomic.Bool
	return TaskCodexFirstMessageJob{
		TaskTitle: manifest.FolderName, TaskPath: taskPath, TaskCreatedAt: manifest.CreatedAt,
		Run: func(ctx context.Context, onQueued func()) (TaskCodexFirstMessageResult, error) {
			if !started.CompareAndSwap(false, true) {
				return TaskCodexFirstMessageResult{}, errors.New("本次任务的 Codex 首条消息已处理")
			}
			return a.sendTaskCodexFirstMessage(ctx, config, taskPath, manifest, message, onQueued)
		},
	}
}

func (a *App) sendTaskCodexFirstMessage(ctx context.Context, config domain.AppConfig, taskPath string, manifest domain.TaskManifest, message string, onQueued func()) (TaskCodexFirstMessageResult, error) {
	var outcome TaskCodexFirstMessageResult
	client := a.codexFirstMessageClient
	if client == nil && a.Platform != nil {
		client = a.Platform
	}
	if client == nil {
		return outcome, errors.New("Codex 平台服务不可用")
	}
	if err := a.validateCodexFirstMessageTask(ctx, taskPath, manifest); err != nil {
		return outcome, err
	}
	if err := client.EnsureCodexLocalProject(ctx, taskPath); err != nil {
		return outcome, fmt.Errorf("登记 Codex 本地项目失败，首条消息未发送：%w", err)
	}
	if err := a.validateCodexFirstMessageTask(ctx, taskPath, manifest); err != nil {
		return outcome, err
	}
	command, err := client.CodexDesktopFirstTurnCommand(ctx)
	if taskErr := a.validateCodexFirstMessageTask(ctx, taskPath, manifest); taskErr != nil {
		return outcome, taskErr
	}
	var thread platform.CodexFirstThread
	if err == nil {
		thread, err = client.PrepareCodexFirstThread(ctx, config, command, taskPath, manifest.FolderName)
	}
	locks := workspace.NewTaskOperationLocks(a.Paths)
	withCurrentTask := func(ctx context.Context, action func() error) error {
		return locks.WithTask(taskPath, func() error {
			if err := a.validateCodexFirstMessageTask(ctx, taskPath, manifest); err != nil {
				return err
			}
			return action()
		})
	}
	var receipt platform.CodexFirstMessageReceipt
	var handoffErr error
	if err == nil {
		handoffErr = withCurrentTask(ctx, func() error {
			receipt, err = client.QueueCodexFirstMessage(ctx, config, command, taskPath, thread, message)
			if receipt.Submission == platform.CodexFirstMessageNotSent {
				return nil
			}
			return client.BindCodexFirstThread(context.WithoutCancel(ctx), taskPath, thread.ThreadID)
		})
	}
	if receipt.Submission == platform.CodexFirstMessageNotSent {
		if handoffErr != nil {
			return outcome, errors.Join(err, handoffErr)
		}
		openErr := withCurrentTask(ctx, func() error {
			return client.OpenCodexFirstMessageDraft(ctx, taskPath, platform.CodexFirstMessageText(message))
		})
		if openErr != nil {
			return outcome, fmt.Errorf("Codex 首条消息未入队，打开预填会话失败：%w", errors.Join(err, openErr))
		}
		return outcome, errors.Join(errors.New("Codex 首条消息未入队，已请求打开预填会话"), err)
	}
	queued := receipt.Submission == platform.CodexFirstMessageQueued
	reopen := func(ctx context.Context) error {
		return withCurrentTask(ctx, func() error {
			return client.OpenCodexFirstThread(ctx, taskPath, thread.ThreadID, queued)
		})
	}
	outcome.Reopen = reopen
	if handoffErr != nil {
		return outcome, fmt.Errorf("未能保存 Codex 原聊天关联：%w", errors.Join(err, handoffErr))
	}
	if receipt.Submission == platform.CodexFirstMessageUnknown {
		return outcome, errors.Join(errors.New("Codex 首条消息发送状态未确认，请打开原聊天核对"), err)
	}
	if queued && onQueued != nil {
		onQueued()
	}
	if openErr := reopen(ctx); openErr != nil {
		status := "首条消息已发送"
		if queued {
			status = "首条消息已排队"
		}
		return outcome, fmt.Errorf("%s，未能打开 Codex 原聊天：%w", status, errors.Join(openErr, err))
	}
	outcome.Reopen = nil
	sent := receipt.Submission == platform.CodexFirstMessageSent
	if queued {
		sent, _ = client.ConfirmCodexFirstMessage(ctx, config, command, taskPath, thread, receipt.ClientMessageID)
	}
	outcome.Message = "Codex 首条消息已排队，已请求打开原聊天"
	if sent {
		outcome.Message = "Codex 首条消息已发送，已请求打开原聊天"
	}
	return outcome, nil
}

func (a *App) validateCodexFirstMessageTask(ctx context.Context, taskPath string, expected domain.TaskManifest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	config, err := a.Config.Load()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(taskPath) || config.TaskRoot == nil || !sameTaskContextPath(filepath.Dir(taskPath), *config.TaskRoot) {
		return errDesktopTaskContextChanged
	}
	current, err := a.Manifests.Load(taskPath)
	if err != nil {
		return err
	}
	if current.TaskDirectoryName != expected.TaskDirectoryName || filepath.Base(taskPath) != current.TaskDirectoryName ||
		current.CreatedAt != expected.CreatedAt || current.LifecycleStatus == domain.TaskArchived {
		return errDesktopTaskContextChanged
	}
	if err := workspace.NewTaskOperationLocks(a.Paths).ValidateWorkspaceDirectory(config, taskPath, current); err != nil {
		return err
	}
	info, err := os.Lstat(filepath.Join(taskPath, workspace.AgentRouterFileName))
	if err != nil {
		return fmt.Errorf("无法读取任务 AGENTS.md：%w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("任务 AGENTS.md 不是普通文件")
	}
	return nil
}
