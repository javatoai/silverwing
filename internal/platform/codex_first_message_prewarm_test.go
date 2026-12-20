package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func waitForCodexPrewarmFixtureEvent(t *testing.T, f codexRPCFixture, method string) codexRPCFixtureEvent {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		for _, event := range f.events(t) {
			if event.Method == method {
				return event
			}
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("prewarmed helper did not receive %s: %v", method, ctx.Err())
		}
	}
}

func TestCodexFirstMessagePrewarmWaitsForSavedChat(t *testing.T) {
	f, cli := prepareCodexFirstTurnFixture(t, "first-turn-queue-ok")
	enqueue, closeWarmup := f.service.PrewarmCodexFirstMessageQueue(t.Context(), f.config, cli, f.cwd)
	defer closeWarmup()
	warm := waitForCodexPrewarmFixtureEvent(t, f, "initialized")

	thread, err := f.service.PrepareCodexFirstThread(t.Context(), f.config, cli, f.cwd, "Prewarm task")
	if err != nil || thread.ThreadID != codexFirstTurnFixtureThread || thread.ProjectID != codexFirstTurnFixtureProject {
		t.Fatalf("prepared chat = %+v, %v", thread, err)
	}
	prepared := f.events(t)
	counts := codexRPCMethodCounts(prepared)
	if counts["$start"] != 2 || counts["thread/name/set"] != 1 || counts["thread/read"] != 0 || counts["thread/queue/add"] != 0 {
		t.Fatalf("helper touched the chat before enqueue was requested: %v", counts)
	}
	creator := prepared[len(prepared)-1]
	if creator.Method != "thread/name/set" || creator.PID == warm.PID {
		t.Fatalf("the prewarmed process must stay independent from the creator: warm=%+v creator=%+v", warm, creator)
	}
	assertCodexRPCFixtureExited(t, creator.PID)

	receipt, err := enqueue(t.Context(), thread, "prewarmed message")
	if err != nil || receipt.Submission != CodexFirstMessageQueued || receipt.ClientMessageID == "" {
		t.Fatalf("queue receipt = %+v, %v", receipt, err)
	}
	if replay, err := enqueue(t.Context(), thread, "duplicate attempt"); err == nil || replay.Submission != CodexFirstMessageNotSent {
		t.Fatalf("reused the enqueue function: %+v, %v", replay, err)
	}
	events := f.events(t)
	counts = codexRPCMethodCounts(events)
	if counts["$start"] != 2 || counts["thread/read"] != 1 || counts["thread/queue/add"] != 1 ||
		counts["thread/resume"] != 0 || counts["turn/start"] != 0 {
		t.Fatalf("handoff did not reuse the prewarmed process exactly once: %v", counts)
	}
	for _, event := range events {
		if (event.Method == "thread/read" || event.Method == "thread/queue/add") &&
			(event.PID != warm.PID || event.Params["threadId"] != thread.ThreadID) {
			t.Fatalf("prewarmed process used a different chat or request: %+v", event)
		}
	}
	assertCodexRPCFixtureExited(t, warm.PID)
}

func TestCodexFirstMessagePrewarmClosesUnusedHelper(t *testing.T) {
	for _, name := range []string{"close", "cancel-parent"} {
		t.Run(name, func(t *testing.T) {
			f, cli := prepareCodexFirstTurnFixture(t, "first-turn-queue-ok")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			_, closeWarmup := f.service.PrewarmCodexFirstMessageQueue(ctx, f.config, cli, f.cwd)
			defer closeWarmup()
			warm := waitForCodexPrewarmFixtureEvent(t, f, "initialized")
			if name == "cancel-parent" {
				cancel()
			}
			closeWarmup()
			assertCodexRPCFixtureExited(t, warm.PID)
			if counts := codexRPCMethodCounts(f.events(t)); counts["$start"] != 1 || counts["thread/read"] != 0 || counts["thread/queue/add"] != 0 {
				t.Fatalf("closing an unused helper touched the chat: %v", counts)
			}
		})
	}
}

func TestCodexFirstMessagePrewarmRejectsCanceledEnqueue(t *testing.T) {
	f, cli := prepareCodexFirstTurnFixture(t, "first-turn-queue-ok")
	enqueue, closeWarmup := f.service.PrewarmCodexFirstMessageQueue(t.Context(), f.config, cli, f.cwd)
	defer closeWarmup()
	warm := waitForCodexPrewarmFixtureEvent(t, f, "initialized")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	thread := CodexFirstThread{ThreadID: codexFirstTurnFixtureThread, ProjectID: codexFirstTurnFixtureProject}
	if receipt, err := enqueue(ctx, thread, "canceled request"); !errors.Is(err, context.Canceled) || receipt.Submission != CodexFirstMessageNotSent {
		t.Fatalf("canceled queue receipt = %+v, %v", receipt, err)
	}
	closeWarmup()
	assertCodexRPCFixtureExited(t, warm.PID)
	if counts := codexRPCMethodCounts(f.events(t)); counts["$start"] != 1 || counts["thread/read"] != 0 || counts["thread/queue/add"] != 0 {
		t.Fatalf("canceled enqueue contacted the chat: %v", counts)
	}
}

func TestCodexFirstMessagePrewarmFallsBackBeforeHandoff(t *testing.T) {
	for _, scenario := range []struct {
		name, mode, lastWarmMethod string
		initialized                int
	}{
		{"initialization-failure", "first-turn-other-home", "initialize", 2},
		{"idle-exit", "first-turn-exit-after-initialized", "initialized", 3},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f, cli := prepareCodexFirstTurnFixture(t, scenario.mode)
			enqueue, closeWarmup := f.service.PrewarmCodexFirstMessageQueue(t.Context(), f.config, cli, f.cwd)
			defer closeWarmup()
			failed := waitForCodexPrewarmFixtureEvent(t, f, scenario.lastWarmMethod)
			// Each process reads its fixture mode on startup, so only the
			// warmed helper fails and the separately started creator works.
			if err := os.WriteFile(filepath.Join(f.root, "mode"), []byte("first-turn-queue-ok"), 0600); err != nil {
				t.Fatal(err)
			}
			thread, err := f.service.PrepareCodexFirstThread(t.Context(), f.config, cli, f.cwd, "Prewarm fallback task")
			if err != nil {
				t.Fatal(err)
			}
			assertCodexRPCFixtureExited(t, failed.PID)

			receipt, err := enqueue(t.Context(), thread, "prewarmed message")
			if err != nil || receipt.Submission != CodexFirstMessageQueued || receipt.ClientMessageID == "" {
				t.Fatalf("fresh helper queue receipt = %+v, %v", receipt, err)
			}
			events := f.events(t)
			counts := codexRPCMethodCounts(events)
			if counts["$start"] != 3 || counts["initialized"] != scenario.initialized || counts["thread/name/set"] != 1 ||
				counts["thread/read"] != 1 || counts["thread/queue/add"] != 1 {
				t.Fatalf("unexpected fallback operations: %v", counts)
			}
			for _, event := range events {
				if event.Method == "thread/queue/add" && event.PID == failed.PID {
					t.Fatal("the failed helper received the message")
				}
				if event.Method == "$start" {
					assertCodexRPCFixtureExited(t, event.PID)
				}
			}
		})
	}
}

func TestCodexFirstMessagePrewarmDoesNotReplayAfterHandoff(t *testing.T) {
	for _, scenario := range []struct {
		mode                         string
		submission                   CodexFirstMessageSubmission
		processes, queueAdds, checks int
	}{
		{"first-turn-read-other-project", CodexFirstMessageNotSent, 1, 0, 0},
		{"first-turn-queued-lost-response", CodexFirstMessageQueued, 2, 1, 1},
	} {
		t.Run(scenario.mode, func(t *testing.T) {
			f, cli := prepareCodexFirstTurnFixture(t, scenario.mode)
			enqueue, closeWarmup := f.service.PrewarmCodexFirstMessageQueue(t.Context(), f.config, cli, f.cwd)
			defer closeWarmup()
			warm := waitForCodexPrewarmFixtureEvent(t, f, "initialized")
			thread := CodexFirstThread{ThreadID: codexFirstTurnFixtureThread, ProjectID: codexFirstTurnFixtureProject}
			receipt, err := enqueue(t.Context(), thread, "prewarmed message")
			if receipt.Submission != scenario.submission || (err != nil) != (scenario.submission == CodexFirstMessageNotSent) {
				t.Fatalf("queue receipt = %+v, %v", receipt, err)
			}
			events := f.events(t)
			counts := codexRPCMethodCounts(events)
			if counts["$start"] != scenario.processes || counts["thread/queue/add"] != scenario.queueAdds ||
				counts["thread/queue/list"] != scenario.checks || counts["thread/resume"] != 0 || counts["turn/start"] != 0 {
				t.Fatalf("handoff retried an operation or started a turn: %v", counts)
			}
			for _, event := range events {
				if event.Method == "thread/queue/add" && event.PID != warm.PID {
					t.Fatalf("receipt recovery tried to send the message: %+v", event)
				}
				if event.Method == "$start" {
					assertCodexRPCFixtureExited(t, event.PID)
				}
			}
		})
	}
}
