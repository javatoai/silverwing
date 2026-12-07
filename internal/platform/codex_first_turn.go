package platform

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"silverwing-go/internal/codexdesktop"
	"silverwing-go/internal/domain"
)

type CodexFirstThread struct {
	ThreadID  string
	ProjectID string
}

const codexFirstTurnRequestTimeout = 30 * time.Second

// CodexFirstMessageText preserves the configured wording, including whitespace.
func CodexFirstMessageText(message string) string {
	if strings.TrimSpace(message) == "" {
		return domain.DefaultCodexFirstMessage
	}
	return message
}

// PrepareCodexFirstThread saves an empty chat in the desktop session store.
// The creator process has exited before the caller can queue a message.
func (s *Service) PrepareCodexFirstThread(ctx context.Context, cfg domain.AppConfig, command, cwd, title string) (CodexFirstThread, error) {
	var created CodexFirstThread
	err := s.withCodexFirstMessageRPC(ctx, cfg, command, cwd, time.Minute, func(ctx context.Context, session *codexRPCSession) error {
		account, err := session.request(ctx, cfg, "account/read", map[string]any{"refreshToken": false}, codexFirstTurnRequestTimeout)
		if err != nil {
			return fmt.Errorf("检查 Codex 登录状态：%w", err)
		}
		requiresLogin, known := account["requiresOpenaiAuth"].(bool)
		if !known {
			return errors.New("无法确认 Codex 桌面端登录状态")
		}
		accountData, _ := account["account"].(map[string]any)
		if requiresLogin && firstString(accountData, "type") == "" {
			return errors.New("Codex 桌面端尚未登录，请先在桌面端确认账号")
		}
		projectID, err := session.findCodexFirstTurnProject(ctx, cfg, cwd)
		if err != nil {
			return err
		}
		started, err := session.request(ctx, cfg, "thread/start", map[string]any{
			"cwd": cwd, "projectId": projectID, "ephemeral": false,
		}, codexFirstTurnRequestTimeout)
		if err != nil {
			return fmt.Errorf("创建 Codex 聊天失败：%w", err)
		}
		thread, _ := started["thread"].(map[string]any)
		ref := CodexFirstThread{ThreadID: firstString(thread, "id"), ProjectID: projectID}
		if !codexThreadIDPattern.MatchString(ref.ThreadID) || !codexdesktop.SameProjectDirectory(firstString(started, "cwd"), cwd) ||
			!ref.matches(thread, cwd) {
			return errors.New("Codex 未返回归入任务项目且目录匹配的持久聊天")
		}

		// Saving a name materializes an empty chat before any turn is sent.
		if strings.TrimSpace(title) == "" {
			title = filepath.Base(filepath.Clean(cwd))
		}
		if _, err := session.request(ctx, cfg, "thread/name/set", map[string]any{"threadId": ref.ThreadID, "name": title}, codexFirstTurnRequestTimeout); err != nil {
			return fmt.Errorf("保存 Codex 聊天失败：%w", err)
		}
		created = ref
		return nil
	})
	if err != nil {
		return CodexFirstThread{}, err
	}
	return created, nil
}

func (t CodexFirstThread) matches(thread map[string]any, cwd string) bool {
	ephemeral, known := thread["ephemeral"].(bool)
	return known && !ephemeral && firstString(thread, "id") == t.ThreadID &&
		firstString(thread, "projectId") == t.ProjectID && codexdesktop.SameProjectDirectory(firstString(thread, "cwd"), cwd)
}

func (s *Service) withCodexFirstMessageRPC(ctx context.Context, cfg domain.AppConfig, command, cwd string, timeout time.Duration,
	operation func(context.Context, *codexRPCSession) error) error {
	if !filepath.IsAbs(command) || !filepath.IsAbs(cwd) {
		return errors.New("Codex 桌面命令和任务目录必须是绝对路径")
	}
	home, err := codexDesktopHome()
	if err != nil {
		return err
	}
	_, err = s.withCodexRPCCommand(ctx, cfg, command, cwd, timeout, codexRPCSessionOptions{desktopHome: home}, func(ctx context.Context) (any, error) {
		return nil, operation(ctx, ctx.Value(codexRPCSessionKey{}).(*codexRPCSession))
	})
	return err
}
