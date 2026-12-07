package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

type codexFirstMessageCreationBackend struct {
	*asyncLifecycleBackend
	create  application.TaskCreateRequest
	preview application.TaskCreateRequest
}

func (b *codexFirstMessageCreationBackend) CreateTask(_ context.Context, request application.TaskCreateRequest, _ func(workspace.TaskCreationProgress)) (application.OperationResult[domain.TaskManifest], error) {
	b.create = request
	return application.OperationResult[domain.TaskManifest]{}, nil
}

func (b *codexFirstMessageCreationBackend) PreviewTaskCreation(_ context.Context, request application.TaskCreateRequest, _ func(workspace.TaskCreationProgress)) (application.OperationResult[[]workspace.BranchReuseConflict], error) {
	b.preview = request
	return application.OperationResult[[]workspace.BranchReuseConflict]{}, nil
}

func TestTaskCodexFirstMessageSchedulerReachesOnlyTaskCreation(t *testing.T) {
	backend := &codexFirstMessageCreationBackend{}
	schedule := func(application.TaskCodexFirstMessageJob) {}
	for _, kind := range []string{"task.create", "task.create-preview"} {
		_, err := executeTaskOperation(context.Background(), backend, application.Action{Kind: kind}, nil, schedule)
		if err != nil {
			t.Fatal(err)
		}
	}
	if backend.create.ScheduleCodexFirstMessage == nil || backend.preview.ScheduleCodexFirstMessage != nil {
		t.Fatal("only desktop creation should receive the first message callback")
	}
}

func TestTaskCodexFirstMessageProgressAndOpenRetryDoNotResend(t *testing.T) {
	s := newAsyncLifecycleApp(t, nil)
	jobs := &s.taskUnit.state.codexFirstMessages
	t.Cleanup(jobs.lifecycle.Close)
	updates := make(chan func(), 4)
	post := func(update func()) bool {
		updates <- update
		return true
	}
	applyUpdate := func() {
		t.Helper()
		select {
		case update := <-updates:
			update()
		case <-time.After(time.Second):
			t.Fatal("Codex first message did not post a status update")
		}
	}
	started := make(chan struct{})
	opened := make(chan struct{}, 2)
	openResults := make(chan error, 1)
	accepted, confirm := asyncLifecycleGate(t)
	gate, release := asyncLifecycleGate(t)
	job := application.TaskCodexFirstMessageJob{
		TaskTitle: "示例工作区", TaskPath: filepath.Join(s.snapshot.Home, "task"), TaskCreatedAt: "fixture-created",
		Run: func(ctx context.Context, onQueued func()) (application.TaskCodexFirstMessageResult, error) {
			close(started)
			select {
			case <-accepted:
				onQueued()
			case <-ctx.Done():
				return application.TaskCodexFirstMessageResult{}, ctx.Err()
			}
			select {
			case <-gate:
				return application.TaskCodexFirstMessageResult{
					Message: "Codex 首条消息已排队",
					Reopen: func(ctx context.Context) error {
						opened <- struct{}{}
						select {
						case err := <-openResults:
							return err
						case <-ctx.Done():
							return ctx.Err()
						}
					},
				}, errors.New("未能打开原聊天")
			case <-ctx.Done():
				return application.TaskCodexFirstMessageResult{}, ctx.Err()
			}
		},
	}
	home, profile := s.snapshot.Home, s.snapshot.ProfileID
	current := func() bool { return s.snapshot.Home == home && s.snapshot.ProfileID == profile }
	jobs.start(job, home, profile, post, current)
	jobs.start(job, home, profile, post, current)
	awaitAsyncLifecycle(t, started)
	var shown []ui.Toast
	tester := ui.NewTester(func(c *ui.Context) {
		s.renderTaskCodexFirstMessageNotifications(c)
		ui.ToastViewportBase(c, func(_ ui.Element, toasts []ui.Toast) { shown = append([]ui.Toast(nil), toasts...) })
	}, 640, 400)
	if len(shown) != 1 || shown[0].Title != "示例工作区 · 正在登记 Codex 项目，若有提示请确认文件夹…" || shown[0].Timeout != -1 || s.busy {
		t.Fatalf("first message must run once outside the task creation operation: %+v", shown)
	}
	confirm()
	applyUpdate()
	tester.Frame()
	if len(shown) != 1 || shown[0].Title != "示例工作区 · Codex 首条消息已排队，正在打开任务聊天…" || shown[0].Timeout != -1 {
		t.Fatalf("queue acceptance must appear as queued while opening the chat: %+v", shown)
	}
	release()
	applyUpdate()
	tester.Frame()
	if len(shown) != 1 || shown[0].Type != "error" || !strings.Contains(shown[0].Title, "未能打开原聊天") || shown[0].OnAction == nil || shown[0].Action != "打开原聊天" {
		t.Fatalf("failure must offer the original chat only: %+v", shown)
	}
	notice := jobs.notices[0]
	initialLease := notice.lease
	reopen := shown[0].OnAction
	s.snapshot.ProfileID = "another-profile"
	reopen()
	if notice.lease != initialLease {
		t.Fatal("a stale toast opened a chat after the profile changed")
	}
	s.snapshot.ProfileID = profile
	reopen()
	openLease := notice.lease
	reopen()
	if openLease == initialLease || notice.lease != openLease {
		t.Fatal("reopening must have one independent lease")
	}
	awaitAsyncLifecycle(t, opened)
	tester.Frame()
	if len(shown) != 1 || shown[0].Title != "示例工作区 · 正在打开 Codex 原聊天…" || shown[0].OnAction != nil {
		t.Fatalf("an open attempt must replace its previous action with progress: %+v", shown)
	}
	openResults <- errors.New("链接处理器不可用")
	applyUpdate()
	tester.Frame()
	if len(shown) != 1 || !strings.Contains(shown[0].Title, "链接处理器不可用") || shown[0].Action != "打开原聊天" || shown[0].OnAction == nil {
		t.Fatalf("open failure must report its reason and keep the same action: %+v", shown)
	}
	shown[0].OnAction()
	awaitAsyncLifecycle(t, opened)
	openResults <- nil
	applyUpdate()
	tester.Frame()
	if len(shown) != 1 || shown[0].Title != "示例工作区 · 已请求打开 Codex 原聊天" || shown[0].OnAction != nil {
		t.Fatalf("open success must report opening rather than sending: %+v", shown)
	}
}

func TestTaskCodexFirstMessageShutdownCancelsAndDrains(t *testing.T) {
	s := newAsyncLifecycleApp(t, nil)
	jobs := &s.taskUnit.state.codexFirstMessages
	started, cancelled := make(chan struct{}), make(chan struct{})
	jobs.start(application.TaskCodexFirstMessageJob{Run: func(ctx context.Context, _ func()) (application.TaskCodexFirstMessageResult, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return application.TaskCodexFirstMessageResult{}, ctx.Err()
	}}, s.snapshot.Home, s.snapshot.ProfileID, func(func()) bool {
		t.Error("closed window accepted a late first-message callback")
		return false
	}, func() bool { return true })
	awaitAsyncLifecycle(t, started)
	s.taskUnit.stopFeature()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.taskUnit.closeTaskCodexFirstMessages(ctx); err != nil {
		t.Fatal(err)
	}
	awaitAsyncLifecycle(t, cancelled)
}
