package platform

import (
	"context"
	"errors"
	"sync/atomic"

	"silverwing-go/internal/domain"
)

type CodexFirstMessageEnqueue func(context.Context, CodexFirstThread, string) (CodexFirstMessageReceipt, error)

type codexFirstMessageQueueOperation func(context.Context, *codexRPCSession) error

// PrewarmCodexFirstMessageQueue initializes the connection while a separate
// process creates the chat. Call enqueue only after creation has returned, and
// call close when done, including when no chat was created.
func (s *Service) PrewarmCodexFirstMessageQueue(ctx context.Context, cfg domain.AppConfig, command, cwd string) (CodexFirstMessageEnqueue, func()) {
	warmCtx, cancelWarm := context.WithCancel(ctx)
	requests := make(chan codexFirstMessageQueueOperation)
	done := make(chan struct{})
	var warmErr error
	go func() {
		defer close(done)
		warmErr = s.withCodexDesktopRPC(warmCtx, cfg, command, cwd, codexFirstThreadPrepareTimeout+codexFirstMessageQueueTimeout,
			func(connectionCtx context.Context, session *codexRPCSession) error {
				for {
					select {
					case operation := <-requests:
						return operation(connectionCtx, session)
					case <-connectionCtx.Done():
						return connectionCtx.Err()
					case event, ok := <-session.output:
						if !ok {
							return errCodexRPCNoResponse
						}
						if _, err := session.handleOutput(event); err != nil {
							return err
						}
					}
				}
			})
	}()
	var used atomic.Bool
	enqueue := func(ctx context.Context, thread CodexFirstThread, message string) (CodexFirstMessageReceipt, error) {
		if !used.CompareAndSwap(false, true) {
			return CodexFirstMessageReceipt{}, errors.New("本次 Codex 首条消息已处理")
		}
		if err := warmCtx.Err(); err != nil {
			return CodexFirstMessageReceipt{}, err
		}
		return s.queueCodexFirstMessage(ctx, cfg, command, cwd, thread, message, func(ctx context.Context, operation codexFirstMessageQueueOperation) error {
			queueCtx, cancelQueue := context.WithTimeout(ctx, codexFirstMessageQueueTimeout)
			defer cancelQueue()
			if err := queueCtx.Err(); err != nil {
				return err
			}
			stop := context.AfterFunc(queueCtx, cancelWarm)
			defer stop()
			submit := func(connectionCtx context.Context, session *codexRPCSession) error {
				if err := connectionCtx.Err(); err != nil {
					return err
				}
				operationCtx, cancelOperation := context.WithCancel(queueCtx)
				defer cancelOperation()
				stopOperation := context.AfterFunc(connectionCtx, cancelOperation)
				defer stopOperation()
				return operation(operationCtx, session)
			}
			select {
			case requests <- submit:
				// Join before inspecting the receipt. A failed response after this
				// point goes through the normal readback, never a replay.
				<-done
				return warmErr
			case <-done:
				if err := warmCtx.Err(); err != nil {
					return err
				}
				// The helper exited before it could accept any write.
				return s.withCodexDesktopRPC(queueCtx, cfg, command, cwd, codexFirstMessageQueueTimeout, operation)
			case <-queueCtx.Done():
				return queueCtx.Err()
			}
		})
	}
	return enqueue, func() {
		cancelWarm()
		<-done
	}
}
