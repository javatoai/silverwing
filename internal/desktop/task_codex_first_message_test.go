package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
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
			s.refreshDesktop()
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
	target := taskCodexFirstMessageTarget{home: home, profile: profile, post: post, current: current}
	jobs.start(job, target, nil)
	jobs.start(job, target, nil)
	awaitAsyncLifecycle(t, started)
	var shown []ui.Toast
	tester := ui.NewTester(func() {
		var visible []*ui.Toast
		record := func() {
			shown = shown[:0]
			for _, toast := range visible {
				shown = append(shown, *toast)
			}
		}
		ui.ToastViewportBase(func(ui.Element) {}, func(parts ui.ToastParts) {
			toast := parts.Toast
			visible = append(visible, &toast)
			record()
			ui.OnCleanup(func() {
				visible = slices.DeleteFunc(visible, func(item *ui.Toast) bool { return item == &toast })
				record()
			})
			if toast.Action != "" {
				parts.ActionButton().Children(func() { ui.Text(toast.Action) })
			}
		})
		ui.Watch(s.desktopState().changes.Get, func(uint64, uint64) { s.renderTaskCodexFirstMessageNotifications() })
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
	if err := tester.Click("打开原聊天"); err != nil {
		t.Fatal(err)
	}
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
	reopen()
	if notice.lease != openLease {
		t.Fatal("previous toast could retry a later error")
	}
	if err := tester.Click("打开原聊天"); err != nil {
		t.Fatal(err)
	}
	awaitAsyncLifecycle(t, opened)
	openResults <- nil
	applyUpdate()
	tester.Frame()
	if len(shown) != 1 || shown[0].Title != "示例工作区 · 已请求打开 Codex 原聊天" || shown[0].OnAction != nil {
		t.Fatalf("open success must report opening rather than sending: %+v", shown)
	}
}

func TestTaskCodexFirstMessageBatchHandoffIsSequential(t *testing.T) {
	var jobs taskCodexFirstMessageJobs
	t.Cleanup(jobs.lifecycle.Close)
	updates := make(chan func(), 8)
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
			t.Fatal("Codex batch did not post an update")
		}
	}
	target := taskCodexFirstMessageTarget{home: t.TempDir(), profile: "fixture", post: post, current: func() bool { return true }}
	schedule := jobs.batchScheduler(target)
	started := make(chan string, 8)
	waitForStart := func(want string) {
		t.Helper()
		select {
		case name := <-started:
			if name != want {
				t.Fatalf("started %q, want %q", name, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("Codex batch did not start %s", want)
		}
	}
	firstGate, releaseFirst := asyncLifecycleGate(t)
	secondGate, releaseSecond := asyncLifecycleGate(t)
	makeJob := func(name string, gate <-chan struct{}, failure error) application.TaskCodexFirstMessageJob {
		return application.TaskCodexFirstMessageJob{
			TaskTitle: name, TaskPath: filepath.Join(target.home, name), TaskCreatedAt: "fixture-created",
			Run: func(ctx context.Context, _ func()) (application.TaskCodexFirstMessageResult, error) {
				started <- name
				select {
				case <-gate:
					if failure != nil {
						return application.TaskCodexFirstMessageResult{}, failure
					}
					return application.TaskCodexFirstMessageResult{Message: "Codex 首条消息已排队"}, nil
				case <-ctx.Done():
					return application.TaskCodexFirstMessageResult{}, ctx.Err()
				}
			},
		}
	}
	first := makeJob("first", firstGate, errors.New("无法登记项目"))
	second := makeJob("second", secondGate, nil)
	staleTarget := target
	staleTarget.profile = "previous-profile"
	staleCurrent := true
	staleTarget.current = func() bool { return staleCurrent }
	schedule(first)
	applyUpdate()
	waitForStart("first")
	// Both callbacks can return and the window can accept the next job while trust is pending.
	schedule(second)
	schedule(second)
	applyUpdate()
	applyUpdate()
	if !jobs.batchRunning || len(jobs.batchPending) != 1 || len(jobs.notices) != 1 {
		t.Fatalf("expected one active and one pending handoff, got running=%v pending=%d notices=%d", jobs.batchRunning, len(jobs.batchPending), len(jobs.notices))
	}
	jobs.batchScheduler(staleTarget)(makeJob("stale", nil, nil))
	applyUpdate()
	staleCurrent = false

	releaseFirst()
	applyUpdate()
	waitForStart("second")
	if !strings.Contains(jobs.notices[0].failure, "无法登记项目") || jobs.notices[1].progress == "" {
		t.Fatalf("expected the first handoff failure and the second handoff progress, got %+v %+v", jobs.notices[0], jobs.notices[1])
	}
	releaseSecond()
	applyUpdate()
	if jobs.batchRunning || len(jobs.batchPending) != 0 || len(jobs.notices) != 2 || !strings.Contains(jobs.notices[1].message, "Codex 首条消息已排队") {
		t.Fatalf("expected the batch handoff to settle, got running=%v pending=%d notice=%+v", jobs.batchRunning, len(jobs.batchPending), jobs.notices[1])
	}
	jobs.notices = nil // The window can dismiss notices before a repeated callback arrives.
	schedule(first)
	applyUpdate()
	if jobs.batchRunning || len(jobs.notices) != 0 {
		t.Fatal("a repeated callback restarted the same task's first message")
	}
}

func TestTaskCodexFirstMessageShutdownCancelsAndDrains(t *testing.T) {
	s := newAsyncLifecycleApp(t, nil)
	jobs := &s.taskUnit.state.codexFirstMessages
	t.Cleanup(jobs.lifecycle.Close)
	updates := make(chan func(), 4)
	target := taskCodexFirstMessageTarget{home: s.snapshot.Home, profile: s.snapshot.ProfileID, post: func(update func()) bool {
		updates <- update
		return true
	}, current: func() bool { return true }}
	schedule := jobs.batchScheduler(target)
	started, cancelled := make(chan struct{}), make(chan struct{})
	schedule(application.TaskCodexFirstMessageJob{TaskPath: "active", Run: func(ctx context.Context, _ func()) (application.TaskCodexFirstMessageResult, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return application.TaskCodexFirstMessageResult{}, ctx.Err()
	}})
	schedule(application.TaskCodexFirstMessageJob{TaskPath: "pending", Run: func(context.Context, func()) (application.TaskCodexFirstMessageResult, error) {
		t.Error("queued handoff started before the active handoff finished")
		return application.TaskCodexFirstMessageResult{}, nil
	}})
	for range 2 {
		select {
		case update := <-updates:
			update()
		case <-time.After(time.Second):
			t.Fatal("Codex handoff was not scheduled")
		}
	}
	awaitAsyncLifecycle(t, started)
	s.taskUnit.stopFeature()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.taskUnit.closeTaskCodexFirstMessages(ctx); err != nil {
		t.Fatal(err)
	}
	awaitAsyncLifecycle(t, cancelled)
	select {
	case <-updates:
		t.Fatal("closed window accepted a late first-message callback")
	default:
	}
}
