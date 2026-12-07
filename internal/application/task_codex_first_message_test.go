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
	registerErr, commandErr, prepareErr, queueErr, openErr error
	afterRegister, afterDiscovery                          func()
	submission                                             platform.CodexFirstMessageSubmission
	confirmed, wake                                        bool
	registeredPath, command, cwd, message                  string
	draft, opened                                          string
	calls                                                  []string
}

const fixtureFirstThreadID = "the-returned-thread"

func (f *taskCodexFirstMessageFixture) EnsureCodexLocalProject(_ context.Context, taskPath string) error {
	f.calls = append(f.calls, "register")
	f.registeredPath = taskPath
	if f.afterRegister != nil {
		f.afterRegister()
	}
	return f.registerErr
}

func (f *taskCodexFirstMessageFixture) CodexDesktopFirstTurnCommand(context.Context) (string, error) {
	f.calls = append(f.calls, "desktop")
	if f.afterDiscovery != nil {
		f.afterDiscovery()
	}
	return "desktop-codex", f.commandErr
}

func (f *taskCodexFirstMessageFixture) PrepareCodexFirstThread(_ context.Context, _ domain.AppConfig, command, cwd, _ string) (platform.CodexFirstThread, error) {
	f.calls = append(f.calls, "prepare")
	f.command, f.cwd = command, cwd
	return platform.CodexFirstThread{ThreadID: fixtureFirstThreadID, ProjectID: "project"}, f.prepareErr
}

func (f *taskCodexFirstMessageFixture) QueueCodexFirstMessage(_ context.Context, _ domain.AppConfig, _, _ string, thread platform.CodexFirstThread, message string) (platform.CodexFirstMessageReceipt, error) {
	f.calls = append(f.calls, "queue")
	f.message = message
	if thread.ThreadID != fixtureFirstThreadID || thread.ProjectID != "project" {
		return platform.CodexFirstMessageReceipt{}, errors.New("unexpected chat")
	}
	return platform.CodexFirstMessageReceipt{Submission: f.submission, ClientMessageID: "client-message"}, f.queueErr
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
	wantCalls := []string{"register", "desktop", "prepare", "queue", "bind", "queued", "open", "confirm"}
	if outcome, err := job.Run(t.Context(), func() {
		client.calls = append(client.calls, "queued")
	}); err != nil || !strings.Contains(outcome.Message, "已发送") || outcome.Reopen != nil || !slices.Equal(client.calls, wantCalls) {
		t.Fatalf("unexpected job result: %q, %v, %v", outcome.Message, err, client.calls)
	}
	if client.registeredPath != job.TaskPath || client.command != "desktop-codex" || client.cwd != job.TaskPath || client.message != prompt || client.opened != fixtureFirstThreadID || !client.wake {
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
	for _, test := range []struct {
		name     string
		autoSend bool
		tools    []string
		opened   int
	}{
		{name: "switch-off", tools: []string{"codex"}, opened: 1},
		{name: "codex-not-selected", autoSend: true, tools: []string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, config, _, _ := taskContextScopeFixture(t)
			config.CodexAutoSendFirstMessage = test.autoSend
			config.DefaultWorkspaceToolIDs = test.tools
			if err := app.Config.Save(config); err != nil {
				t.Fatal(err)
			}
			var opened int
			app.Platform = platform.NewServiceWithCodexURIOpener(app.Paths, app.Config, app.Runner, func(_ context.Context, _ string) error {
				opened++
				return nil
			})
			request := TaskCreateRequest{
				CreateTaskRequest:         workspace.CreateTaskRequest{FolderName: "no-first-message"},
				ScheduleCodexFirstMessage: func(TaskCodexFirstMessageJob) { t.Fatal("automatic message should be disabled") },
			}
			if result, err := app.CreateTask(t.Context(), request, nil); err != nil || result.Text != "" || opened != test.opened {
				t.Fatalf("normal open should follow the Codex tool selection: opened=%d result=%+v err=%v", opened, result, err)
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
		{"prepare-failed", taskCodexFirstMessageFixture{prepareErr: cause}, []string{"register", "desktop", "prepare", "draft"}, "未入队，已请求打开预填会话", false, false},
		{"rejected", taskCodexFirstMessageFixture{queueErr: cause}, []string{"register", "desktop", "prepare", "queue", "draft"}, "未入队，已请求打开预填会话", false, false},
		{"uncertain", taskCodexFirstMessageFixture{submission: platform.CodexFirstMessageUnknown, queueErr: cause}, []string{"register", "desktop", "prepare", "queue", "bind"}, "发送状态未确认", true, false},
		{"opening-failed", taskCodexFirstMessageFixture{submission: platform.CodexFirstMessageQueued, openErr: cause}, []string{"register", "desktop", "prepare", "queue", "bind", "open"}, "未能打开 Codex 原聊天", true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, config, _, _ := taskContextScopeFixture(t)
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

func TestCodexFirstMessageRevalidatesTaskBeforeSendOrDraft(t *testing.T) {
	for _, test := range []struct {
		name            string
		duringDiscovery bool
		wantCalls       []string
	}{
		{name: "during-registration", wantCalls: []string{"register"}},
		{name: "during-failed-discovery", duringDiscovery: true, wantCalls: []string{"register", "desktop"}},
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
			client := &taskCodexFirstMessageFixture{afterRegister: archiveTask}
			if test.duringDiscovery {
				client.afterRegister = nil
				client.afterDiscovery = archiveTask
				client.commandErr = errors.New("desktop command unavailable")
			}
			app.codexFirstMessageClient = client
			job := app.taskCodexFirstMessageJob(config, taskPath, manifest)
			if _, err := job.Run(t.Context(), nil); !errors.Is(err, errDesktopTaskContextChanged) || !slices.Equal(client.calls, test.wantCalls) {
				t.Fatalf("task change should stop further Codex calls: err=%v calls=%v", err, client.calls)
			}
		})
	}
}

func TestCodexFirstMessageStopsAfterCancellationDuringRegistration(t *testing.T) {
	app, config, manifest, taskPath := taskContextScopeFixture(t)
	if err := os.WriteFile(filepath.Join(taskPath, workspace.AgentRouterFileName), []byte("# test task\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := &taskCodexFirstMessageFixture{afterRegister: cancel}
	app.codexFirstMessageClient = client
	job := app.taskCodexFirstMessageJob(config, taskPath, manifest)
	if _, err := job.Run(ctx, nil); !errors.Is(err, context.Canceled) || !slices.Equal(client.calls, []string{"register"}) {
		t.Fatalf("cancellation should stop further Codex calls: err=%v calls=%v", err, client.calls)
	}
}
