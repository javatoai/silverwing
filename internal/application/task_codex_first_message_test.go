package application

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/platform"
	"silverwing-go/internal/workspace"
)

type taskCodexFirstMessageFixture struct {
	trustErr                                               error
	registerErr, commandErr, prepareErr, queueErr, openErr error
	afterRegister, afterDiscovery, afterPrepare            func()
	submission                                             platform.CodexFirstMessageSubmission
	confirmed, wake                                        bool
	registeredPath, command, cwd, message                  string
	trustedPath, reusedCommand                             string
	draft, opened                                          string
	calls                                                  []string
}

const fixtureFirstThreadID = "the-returned-thread"

func (f *taskCodexFirstMessageFixture) PretrustCodexTaskProject(_ context.Context, _ domain.AppConfig, taskPath string) (string, error) {
	f.calls = append(f.calls, "trust")
	f.trustedPath = taskPath
	return "desktop-codex", f.trustErr
}

func (f *taskCodexFirstMessageFixture) EnsureCodexLocalProject(_ context.Context, taskPath string) error {
	f.calls = append(f.calls, "register")
	f.registeredPath = taskPath
	if f.afterRegister != nil {
		f.afterRegister()
	}
	return f.registerErr
}

func (f *taskCodexFirstMessageFixture) CodexDesktopFirstTurnCommand(_ context.Context, verifiedCommand string) (string, error) {
	if verifiedCommand == "" || f.commandErr != nil {
		f.calls = append(f.calls, "desktop")
	} else {
		f.reusedCommand = verifiedCommand
	}
	if f.afterDiscovery != nil {
		f.afterDiscovery()
	}
	return "desktop-codex", f.commandErr
}

func (f *taskCodexFirstMessageFixture) PrepareCodexFirstThread(_ context.Context, _ domain.AppConfig, command, cwd, _ string) (platform.CodexFirstThread, error) {
	f.calls = append(f.calls, "prepare")
	f.command, f.cwd = command, cwd
	if f.afterPrepare != nil {
		f.afterPrepare()
	}
	return platform.CodexFirstThread{ThreadID: fixtureFirstThreadID, ProjectID: "project"}, f.prepareErr
}

func (f *taskCodexFirstMessageFixture) PrewarmCodexFirstMessageQueue(_ context.Context, _ domain.AppConfig, command, cwd string) (platform.CodexFirstMessageEnqueue, func()) {
	f.calls = append(f.calls, "prewarm")
	enqueue := func(_ context.Context, thread platform.CodexFirstThread, message string) (platform.CodexFirstMessageReceipt, error) {
		f.calls = append(f.calls, "queue")
		f.message = message
		if command != f.command || cwd != f.cwd || thread.ThreadID != fixtureFirstThreadID || thread.ProjectID != "project" {
			return platform.CodexFirstMessageReceipt{}, errors.New("unexpected chat")
		}
		return platform.CodexFirstMessageReceipt{Submission: f.submission, ClientMessageID: "client-message"}, f.queueErr
	}
	return enqueue, func() { f.calls = append(f.calls, "close-queue") }
}

func (f *taskCodexFirstMessageFixture) ConfirmCodexFirstMessage(_ context.Context, _ domain.AppConfig, _, _ string, thread platform.CodexFirstThread, clientMessageID string) (bool, error) {
	f.calls = append(f.calls, "confirm")
	return f.confirmed && thread.ThreadID == fixtureFirstThreadID && clientMessageID == "client-message", nil
}

func (f *taskCodexFirstMessageFixture) OpenCodexFirstMessageDraft(_ context.Context, cwd, message string) error {
	f.calls = append(f.calls, "draft")
	f.cwd, f.draft = cwd, message
	return f.openErr
}

func (f *taskCodexFirstMessageFixture) BindCodexFirstThread(_ context.Context, _, id string) error {
	f.calls = append(f.calls, "bind")
	if id != fixtureFirstThreadID {
		return errors.New("unexpected chat binding")
	}
	return nil
}

func (f *taskCodexFirstMessageFixture) OpenCodexFirstThread(_ context.Context, cwd, id string, wake bool) error {
	f.calls = append(f.calls, "open")
	f.cwd, f.opened, f.wake = cwd, id, wake
	return f.openErr
}

func TestCreateTaskSchedulesCodexMessageAfterCommit(t *testing.T) {
	app, config, _, _ := taskContextScopeFixture(t)
	const prompt = "先梳理接口，再和我对齐。\n把待确认事项列出来。"
	config.CodexFirstMessage = prompt
	if err := app.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	client := &taskCodexFirstMessageFixture{submission: platform.CodexFirstMessageQueued, confirmed: true}
	app.codexFirstMessageClient = client
	var jobs []TaskCodexFirstMessageJob
	request := TaskCreateRequest{
		CreateTaskRequest: workspace.CreateTaskRequest{FolderName: "新的任务"},
		ScheduleCodexFirstMessage: func(job TaskCodexFirstMessageJob) {
			if _, err := app.Manifests.Load(job.TaskPath); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(job.TaskPath, workspace.AgentRouterFileName)); err != nil {
				t.Fatal(err)
			}
			jobs = append(jobs, job)
		},
	}
	result, err := app.CreateTask(t.Context(), request, nil)
	if err != nil || result.Text != "" || len(jobs) != 1 || len(client.calls) != 0 {
		t.Fatalf("task creation should commit and queue independently: result=%+v err=%v jobs=%d calls=%v", result, err, len(jobs), client.calls)
	}
	job := jobs[0]
	if job.TaskPath != filepath.Join(*config.TaskRoot, result.Data.TaskDirectoryName) || job.TaskCreatedAt != result.Data.CreatedAt {
		t.Fatalf("scheduled job targets another task: %+v", job)
	}
	wantCalls := []string{"trust", "register", "prewarm", "prepare", "queue", "bind", "queued", "open", "confirm", "close-queue"}
	if outcome, err := job.Run(t.Context(), func() {
		client.calls = append(client.calls, "queued")
	}); err != nil || !strings.Contains(outcome.Message, "已发送") || outcome.Reopen != nil || !slices.Equal(client.calls, wantCalls) {
		t.Fatalf("unexpected job result: %q, %v, %v", outcome.Message, err, client.calls)
	}
	if client.trustedPath != job.TaskPath || client.registeredPath != job.TaskPath || client.reusedCommand != "desktop-codex" || client.command != client.reusedCommand || client.cwd != job.TaskPath || client.message != prompt || client.opened != fixtureFirstThreadID || !client.wake {
		t.Fatalf("wrong registration, command, workspace, message, or handoff: %+v", client)
	}
	if _, err := job.Run(t.Context(), nil); err == nil || !slices.Equal(client.calls, wantCalls) {
		t.Fatalf("re-running the same job should never send twice: %v %v", err, client.calls)
	}
	if _, err := app.CreateTask(t.Context(), request, nil); err == nil || len(jobs) != 1 {
		t.Fatalf("failed creation scheduled another job: %v, %d", err, len(jobs))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	request.FolderName = "已取消"
	if _, err := app.CreateTask(ctx, request, nil); !errors.Is(err, context.Canceled) || len(jobs) != 1 {
		t.Fatalf("canceled creation scheduled a job: %v, %d", err, len(jobs))
	}
}

func TestCodexFirstMessageCreationRespectsToggles(t *testing.T) {
	cause := errors.New("fixture trust error")
	for _, test := range []struct {
		name      string
		autoSend  bool
		autoTrust bool
		tools     []string
		trustErr  error
		wantCalls []string
	}{
		{name: "switches-off", tools: []string{"codex"}, wantCalls: []string{"open"}},
		{name: "trust-only", autoTrust: true, tools: []string{"codex"}, wantCalls: []string{"trust", "open"}},
		{name: "trust-failed-falls-back", autoTrust: true, tools: []string{"codex"}, trustErr: cause, wantCalls: []string{"trust", "open"}},
		{name: "codex-not-selected", autoSend: true, autoTrust: true, tools: []string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, config, _, _ := taskContextScopeFixture(t)
			config.CodexAutoSendFirstMessage = test.autoSend
			config.CodexAutoTrustNewTaskFolder = test.autoTrust
			config.DefaultWorkspaceToolIDs = test.tools
			if err := app.Config.Save(config); err != nil {
				t.Fatal(err)
			}
			client := &taskCodexFirstMessageFixture{trustErr: test.trustErr}
			app.codexFirstMessageClient = client
			app.Platform = platform.NewServiceWithCodexURIOpener(app.Paths, app.Config, app.Runner, func(_ context.Context, _ string) error {
				client.calls = append(client.calls, "open")
				return nil
			})
			request := TaskCreateRequest{
				CreateTaskRequest:         workspace.CreateTaskRequest{FolderName: "no-first-message"},
				ScheduleCodexFirstMessage: func(TaskCodexFirstMessageJob) { t.Fatal("automatic message should be disabled") },
			}
			result, err := app.CreateTask(t.Context(), request, nil)
			if err != nil || !slices.Equal(client.calls, test.wantCalls) {
				t.Fatalf("normal open should follow the Codex tool selection: calls=%v result=%+v err=%v", client.calls, result, err)
			}
			if test.trustErr == nil && result.Text != "" || test.trustErr != nil && !strings.Contains(result.Text, test.trustErr.Error()) {
				t.Fatalf("unexpected task creation notice: %q", result.Text)
			}
			if slices.Contains(test.wantCalls, "trust") && client.trustedPath != filepath.Join(*config.TaskRoot, result.Data.TaskDirectoryName) {
				t.Fatalf("wrong trusted task path: %q", client.trustedPath)
			}
		})
	}
}

func TestCodexFirstMessageFailureDoesNotResend(t *testing.T) {
	cause := errors.New("fixture error")
	for _, test := range []struct {
		name      string
		client    taskCodexFirstMessageFixture
		wantCalls []string
		wantError string
		reopen    bool
		wake      bool
	}{
		{"registration-failed", taskCodexFirstMessageFixture{registerErr: cause}, []string{"register"}, "登记 Codex 本地项目失败，首条消息未发送", false, false},
		{"unavailable", taskCodexFirstMessageFixture{commandErr: cause}, []string{"register", "desktop", "draft"}, "未入队，已请求打开预填会话", false, false},
		{"prepare-failed", taskCodexFirstMessageFixture{prepareErr: cause}, []string{"register", "desktop", "prewarm", "prepare", "draft", "close-queue"}, "未入队，已请求打开预填会话", false, false},
		{"rejected", taskCodexFirstMessageFixture{queueErr: cause}, []string{"register", "desktop", "prewarm", "prepare", "queue", "draft", "close-queue"}, "未入队，已请求打开预填会话", false, false},
		{"uncertain", taskCodexFirstMessageFixture{submission: platform.CodexFirstMessageUnknown, queueErr: cause}, []string{"register", "desktop", "prewarm", "prepare", "queue", "bind", "close-queue"}, "发送状态未确认", true, false},
		{"opening-failed", taskCodexFirstMessageFixture{submission: platform.CodexFirstMessageQueued, openErr: cause}, []string{"register", "desktop", "prewarm", "prepare", "queue", "bind", "open", "close-queue"}, "未能打开 Codex 原聊天", true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, config, _, _ := taskContextScopeFixture(t)
			config.CodexAutoTrustNewTaskFolder = false
			if err := app.Config.Save(config); err != nil {
				t.Fatal(err)
			}
			app.codexFirstMessageClient = &test.client
			var job TaskCodexFirstMessageJob
			request := TaskCreateRequest{
				CreateTaskRequest:         workspace.CreateTaskRequest{FolderName: "keep-the-task"},
				ScheduleCodexFirstMessage: func(created TaskCodexFirstMessageJob) { job = created },
			}
			if _, err := app.CreateTask(t.Context(), request, nil); err != nil || job.Run == nil {
				t.Fatalf("task creation should succeed before first message handling: %v", err)
			}
			outcome, err := job.Run(t.Context(), nil)
			if !errors.Is(err, cause) || !strings.Contains(err.Error(), test.wantError) || !slices.Equal(test.client.calls, test.wantCalls) || (outcome.Reopen != nil) != test.reopen {
				t.Fatalf("unexpected error path: %v, %v", err, test.client.calls)
			}
			if test.client.draft != "" && !strings.Contains(test.client.draft, config.EffectiveCodexFirstMessage()) {
				t.Fatal("draft lost the effective prompt")
			}
			if test.reopen {
				test.client.openErr = nil
				if err := outcome.Reopen(t.Context()); err != nil ||
					!slices.Equal(test.client.calls, append(slices.Clone(test.wantCalls), "open")) ||
					test.client.opened != fixtureFirstThreadID || test.client.wake != test.wake {
					t.Fatalf("retry must only open the original chat: %v, %+v", err, test.client)
				}
			}
			if _, err := app.Manifests.Load(job.TaskPath); err != nil {
				t.Fatal("task was lost after Codex failure", err)
			}
		})
	}
}

func TestCodexFirstMessageQueueAndDraftUseSameText(t *testing.T) {
	const defaultMessage = "必须先完整阅读任务目录的 `AGENTS.md`，并按其中的指导开展分析、实现和验证。请梳理现状与本次需求的差异，列出需要我确认的口径及其影响。口径对齐后，给出修改计划和验证方式。等我明确确认口径和计划后，再开始改代码。"
	const customMessage = "  核对当前需求。\n请列出待确认事项。\n"
	for _, test := range []struct {
		name, configured, want string
	}{
		{name: "empty", want: defaultMessage},
		{name: "whitespace", configured: " \t\n ", want: defaultMessage},
		{name: "custom", configured: customMessage, want: customMessage},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, config, _, _ := taskContextScopeFixture(t)
			config.CodexFirstMessage = test.configured
			if err := app.Config.Save(config); err != nil {
				t.Fatal(err)
			}
			queueErr := errors.New("fixture rejected the queue request")
			client := &taskCodexFirstMessageFixture{queueErr: queueErr}
			app.codexFirstMessageClient = client
			var job TaskCodexFirstMessageJob
			request := TaskCreateRequest{
				CreateTaskRequest:         workspace.CreateTaskRequest{FolderName: "codex-first-message"},
				ScheduleCodexFirstMessage: func(created TaskCodexFirstMessageJob) { job = created },
			}
			if _, err := app.CreateTask(t.Context(), request, nil); err != nil || job.Run == nil {
				t.Fatalf("task creation should schedule the first message: %v", err)
			}
			if _, err := job.Run(t.Context(), nil); !errors.Is(err, queueErr) {
				t.Fatalf("expected queue rejection to open the draft: %v", err)
			}
			if client.message != test.want || client.draft != test.want {
				t.Fatalf("message text differed: queued=%q, draft=%q, want=%q", client.message, client.draft, test.want)
			}
		})
	}
}

func TestCodexFirstMessageTrustFallbackAndOptOut(t *testing.T) {
	for _, test := range []struct {
		name      string
		keepTrust bool
		wantCalls []string
	}{
		{name: "failed-pretrust-uses-registration", keepTrust: true, wantCalls: []string{"trust", "register", "prewarm", "prepare", "queue", "bind", "open", "confirm", "close-queue"}},
		{name: "opted-out-before-queued-job", wantCalls: []string{"register", "desktop", "prewarm", "prepare", "queue", "bind", "open", "confirm", "close-queue"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, config, manifest, taskPath := taskContextScopeFixture(t)
			if err := os.WriteFile(filepath.Join(taskPath, workspace.AgentRouterFileName), []byte("# test task\n"), 0600); err != nil {
				t.Fatal(err)
			}
			config.CodexAutoTrustNewTaskFolder = true
			job := app.taskCodexFirstMessageJob(config, taskPath, manifest)
			config.CodexAutoTrustNewTaskFolder = test.keepTrust
			if err := app.Config.Save(config); err != nil {
				t.Fatal(err)
			}
			cause := errors.New("fixture trust error")
			client := &taskCodexFirstMessageFixture{trustErr: cause, submission: platform.CodexFirstMessageQueued, confirmed: true}
			app.codexFirstMessageClient = client
			outcome, err := job.Run(t.Context(), nil)
			if err != nil || !slices.Equal(client.calls, test.wantCalls) || !strings.Contains(outcome.Message, "已发送") {
				t.Fatalf("unexpected first-message flow: calls=%v message=%q err=%v", client.calls, outcome.Message, err)
			}
			if strings.Contains(outcome.Message, cause.Error()) != test.keepTrust {
				t.Fatalf("unexpected pretrust notice: %q", outcome.Message)
			}
		})
	}
}

func TestCodexFirstMessageRevalidatesTaskBeforeSendOrDraft(t *testing.T) {
	for _, test := range []struct {
		name      string
		wantCalls []string
	}{
		{name: "during-registration", wantCalls: []string{"trust", "register"}},
		{name: "during-failed-discovery", wantCalls: []string{"trust", "register", "desktop"}},
		{name: "during-prepare", wantCalls: []string{"trust", "register", "prewarm", "prepare", "close-queue"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, config, manifest, taskPath := taskContextScopeFixture(t)
			if err := os.WriteFile(filepath.Join(taskPath, workspace.AgentRouterFileName), []byte("# test task\n"), 0600); err != nil {
				t.Fatal(err)
			}
			archiveTask := func() {
				archived := manifest
				archived.LifecycleStatus = domain.TaskArchived
				if err := app.Manifests.Save(taskPath, archived); err != nil {
					t.Fatal(err)
				}
			}
			client := &taskCodexFirstMessageFixture{}
			switch test.name {
			case "during-registration":
				client.afterRegister = archiveTask
			case "during-failed-discovery":
				client.afterDiscovery = archiveTask
				client.commandErr = errors.New("desktop command unavailable")
			case "during-prepare":
				client.afterPrepare = archiveTask
			}
			app.codexFirstMessageClient = client
			job := app.taskCodexFirstMessageJob(config, taskPath, manifest)
			if _, err := job.Run(t.Context(), nil); !errors.Is(err, errDesktopTaskContextChanged) || !slices.Equal(client.calls, test.wantCalls) {
				t.Fatalf("task change should stop further Codex calls: err=%v calls=%v", err, client.calls)
			}
		})
	}
}

func TestCodexFirstMessageStopsAfterCancellation(t *testing.T) {
	for _, test := range []struct {
		name           string
		cancelInClient func(*taskCodexFirstMessageFixture, context.CancelFunc)
		wantCalls      []string
	}{
		{
			name:           "during-registration",
			cancelInClient: func(c *taskCodexFirstMessageFixture, cancel context.CancelFunc) { c.afterRegister = cancel },
			wantCalls:      []string{"trust", "register"},
		},
		{
			name:           "during-prepare",
			cancelInClient: func(c *taskCodexFirstMessageFixture, cancel context.CancelFunc) { c.afterPrepare = cancel },
			wantCalls:      []string{"trust", "register", "prewarm", "prepare", "close-queue"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, config, manifest, taskPath := taskContextScopeFixture(t)
			if err := os.WriteFile(filepath.Join(taskPath, workspace.AgentRouterFileName), []byte("# test task\n"), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			client := &taskCodexFirstMessageFixture{}
			test.cancelInClient(client, cancel)
			app.codexFirstMessageClient = client
			job := app.taskCodexFirstMessageJob(config, taskPath, manifest)
			if _, err := job.Run(ctx, nil); !errors.Is(err, context.Canceled) || !slices.Equal(client.calls, test.wantCalls) {
				t.Fatalf("cancellation should stop further Codex calls: err=%v calls=%v", err, client.calls)
			}
		})
	}
}
