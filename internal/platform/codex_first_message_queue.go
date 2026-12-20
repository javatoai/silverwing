package platform

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"silverwing-go/internal/domain"
)

type CodexFirstMessageSubmission uint8

const (
	CodexFirstMessageNotSent CodexFirstMessageSubmission = iota
	CodexFirstMessageUnknown
	CodexFirstMessageQueued
	CodexFirstMessageSent
)

type CodexFirstMessageReceipt struct {
	ClientMessageID string
	Submission      CodexFirstMessageSubmission
}

const (
	codexFirstMessageQueueTimeout   = 12 * time.Second
	codexFirstMessageObserveTimeout = 6 * time.Second
)

// QueueCodexFirstMessage uses a fresh connection and does not resume the
// chat. This leaves dispatch and its live updates with the desktop process.
func (s *Service) QueueCodexFirstMessage(ctx context.Context, cfg domain.AppConfig, command, cwd string, thread CodexFirstThread,
	message string) (CodexFirstMessageReceipt, error) {
	return s.queueCodexFirstMessage(ctx, cfg, command, cwd, thread, message, func(ctx context.Context, operation codexFirstMessageQueueOperation) error {
		return s.withCodexDesktopRPC(ctx, cfg, command, cwd, codexFirstMessageQueueTimeout, operation)
	})
}

func (s *Service) queueCodexFirstMessage(ctx context.Context, cfg domain.AppConfig, command, cwd string, thread CodexFirstThread,
	message string, run func(context.Context, codexFirstMessageQueueOperation) error) (CodexFirstMessageReceipt, error) {
	receipt := CodexFirstMessageReceipt{ClientMessageID: rand.Text()}
	err := run(ctx, func(ctx context.Context, session *codexRPCSession) error {
		saved, err := session.readCodexFirstThread(ctx, cfg, cwd, thread, false)
		if err != nil {
			return err
		}
		status, _ := saved["status"].(map[string]any)
		if firstString(status, "type") != "notLoaded" {
			return errors.New("Codex 聊天已加载，无法交给桌面端发送首条消息")
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		// The client ID correlates evidence; the queue accepts duplicate IDs.
		// Once writing may have started, recover by reading, never by replaying.
		receipt.Submission = CodexFirstMessageUnknown
		response, err := session.request(ctx, cfg, "thread/queue/add", map[string]any{
			"threadId": thread.ThreadID, "clientUserMessageId": receipt.ClientMessageID,
			"input": []map[string]any{{"type": "text", "text": CodexFirstMessageText(message), "textElements": []any{}}},
		}, codexFirstMessageQueueTimeout)
		if err != nil {
			if isCodexRequestRejected(err) {
				receipt.Submission = CodexFirstMessageNotSent
			}
			return fmt.Errorf("排队 Codex 首条消息：%w", err)
		}
		queued, _ := response["queuedSubmission"].(map[string]any)
		if !matchesCodexQueuedMessage(queued, receipt.ClientMessageID) {
			return errors.New("Codex 未返回与首条消息匹配的排队回执")
		}
		receipt.Submission = CodexFirstMessageQueued
		return nil
	})
	if receipt.Submission != CodexFirstMessageUnknown || ctx.Err() != nil {
		return receipt, err
	}
	submission, recoverErr := s.recoverCodexFirstMessage(ctx, cfg, command, cwd, thread, receipt.ClientMessageID)
	receipt.Submission = submission
	if submission == CodexFirstMessageQueued || submission == CodexFirstMessageSent {
		return receipt, recoverErr
	}
	return receipt, errors.Join(err, recoverErr)
}

func (s *Service) recoverCodexFirstMessage(ctx context.Context, cfg domain.AppConfig, command, cwd string, thread CodexFirstThread,
	clientMessageID string) (CodexFirstMessageSubmission, error) {
	submission := CodexFirstMessageUnknown
	err := s.withCodexDesktopRPC(ctx, cfg, command, cwd, codexFirstMessageObserveTimeout, func(ctx context.Context, session *codexRPCSession) error {
		if _, err := session.readCodexFirstThread(ctx, cfg, cwd, thread, false); err != nil {
			return err
		}
		queue, queueErr := session.request(ctx, cfg, "thread/queue/list", map[string]any{"threadId": thread.ThreadID, "limit": 100}, codexFirstMessageObserveTimeout)
		entries, _ := queue["data"].([]any)
		for _, entry := range entries {
			item, _ := entry.(map[string]any)
			if matchesCodexQueuedMessage(item, clientMessageID) {
				submission = CodexFirstMessageQueued
				return nil
			}
		}
		sent, historyErr := session.hasCodexFirstUserMessage(ctx, cfg, cwd, thread, clientMessageID)
		if sent {
			submission = CodexFirstMessageSent
			return nil
		}
		return errors.Join(queueErr, historyErr)
	})
	return submission, err
}

// ConfirmCodexFirstMessage checks stored history after the desktop is opened.
// Its deadline ends only this observation, never the desktop's turn.
func (s *Service) ConfirmCodexFirstMessage(ctx context.Context, cfg domain.AppConfig, command, cwd string, thread CodexFirstThread,
	clientMessageID string) (bool, error) {
	if clientMessageID == "" {
		return false, errors.New("缺少 Codex 首条消息标识")
	}
	var sent bool
	err := s.withCodexDesktopRPC(ctx, cfg, command, cwd, codexFirstMessageObserveTimeout+2*time.Second, func(ctx context.Context, session *codexRPCSession) error {
		if _, err := session.readCodexFirstThread(ctx, cfg, cwd, thread, false); err != nil {
			return err
		}
		wait, cancel := context.WithTimeout(ctx, codexFirstMessageObserveTimeout)
		defer cancel()
		poll := time.NewTicker(250 * time.Millisecond)
		defer poll.Stop()
		for {
			found, err := session.hasCodexFirstUserMessage(wait, cfg, cwd, thread, clientMessageID)
			switch {
			case found:
				sent = true
				return nil
			case err != nil && !errors.Is(err, context.DeadlineExceeded):
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-wait.Done():
				return nil
			case <-poll.C:
			}
		}
	})
	return sent, err
}

func (s *codexRPCSession) readCodexFirstThread(ctx context.Context, cfg domain.AppConfig, cwd string, thread CodexFirstThread,
	includeTurns bool) (map[string]any, error) {
	if !codexThreadIDPattern.MatchString(thread.ThreadID) || thread.ProjectID == "" {
		return nil, errors.New("Codex 聊天标识或项目标识无效")
	}
	response, err := s.request(ctx, cfg, "thread/read", map[string]any{"threadId": thread.ThreadID, "includeTurns": includeTurns}, codexFirstMessageObserveTimeout)
	if err != nil {
		return nil, fmt.Errorf("读取原 Codex 聊天：%w", err)
	}
	saved, _ := response["thread"].(map[string]any)
	if !thread.matches(saved, cwd) {
		return nil, errors.New("Codex 聊天的标识、目录或所属项目与任务不一致")
	}
	return saved, nil
}

func (s *codexRPCSession) hasCodexFirstUserMessage(ctx context.Context, cfg domain.AppConfig, cwd string, thread CodexFirstThread,
	clientMessageID string) (bool, error) {
	response, err := s.request(ctx, cfg, "thread/items/list", map[string]any{
		"threadId": thread.ThreadID, "sortDirection": "asc", "limit": 50,
	}, codexFirstMessageObserveTimeout)
	if err == nil {
		items, ok := response["data"].([]any)
		if !ok {
			return false, errors.New("Codex 未返回原聊天的消息列表")
		}
		for _, entry := range items {
			wrapper, _ := entry.(map[string]any)
			if matchesCodexUserMessage(wrapper["item"], clientMessageID) {
				return true, nil
			}
		}
		return false, nil
	}
	if !isCodexRequestRejected(err) {
		return false, err
	}

	// Legacy thread stores expose items only through the full thread read.
	saved, err := s.readCodexFirstThread(ctx, cfg, cwd, thread, true)
	if err != nil {
		return false, err
	}
	turns, _ := saved["turns"].([]any)
	for _, entry := range turns {
		turn, _ := entry.(map[string]any)
		items, _ := turn["items"].([]any)
		for _, item := range items {
			if matchesCodexUserMessage(item, clientMessageID) {
				return true, nil
			}
		}
	}
	return false, nil
}

func matchesCodexQueuedMessage(item map[string]any, clientMessageID string) bool {
	return firstString(item, "id") != "" && firstString(item, "clientUserMessageId") == clientMessageID
}

func matchesCodexUserMessage(value any, clientMessageID string) bool {
	item, _ := value.(map[string]any)
	return firstString(item, "type") == "userMessage" && firstString(item, "clientId") == clientMessageID
}

func isCodexRequestRejected(err error) bool {
	var rejected *codexRPCRequestError
	if !errors.As(err, &rejected) {
		return false
	}
	switch rejected.code {
	case -32700, -32600, -32601, -32602:
		return true
	default:
		return false
	}
}
