package platform

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	codexFirstTurnFixtureThread  = "6f9000e1-9798-4d40-aea1-1f9961068469"
	codexFirstTurnFixtureProject = "307ddf3a-74c6-41c5-a6cc-7debc3a7aa6e"
	codexFirstTurnFixtureCursor  = "next-page"
)

func codexRPCFirstTurnFixture(mode, cwd, method string, id int, params map[string]any) {
	output := json.NewEncoder(os.Stdout)
	reply := func(result map[string]any) {
		_ = output.Encode(map[string]any{"id": id, "result": result})
	}
	reject := func(code int) {
		_ = output.Encode(map[string]any{"id": id, "error": map[string]any{"code": code, "message": "private fixture token"}})
	}
	project := func(id, path string) map[string]any {
		return map[string]any{"id": id, "roots": []map[string]any{{"path": path}}}
	}
	thread := func() map[string]any {
		return map[string]any{"cwd": cwd, "id": codexFirstTurnFixtureThread, "ephemeral": false, "projectId": codexFirstTurnFixtureProject}
	}
	savedQueue := filepath.Join(os.Getenv("SW_CODEX_RPC_HELPER"), "queued-client-id")
	userMessage := func() map[string]any {
		clientID, _ := os.ReadFile(savedQueue)
		return map[string]any{"type": "userMessage", "id": "user", "clientId": string(clientID)}
	}
	switch method {
	case "initialize":
		home, _ := os.UserHomeDir()
		codexHome := filepath.Join(home, ".codex")
		if mode == "first-turn-other-home" {
			codexHome = filepath.Join(cwd, "other-profile")
		}
		reply(map[string]any{"codexHome": codexHome})
	case "initialized":
	case "account/read":
		account := any(map[string]any{"type": "chatgpt"})
		if mode == "first-turn-no-account" {
			account = nil
		}
		reply(map[string]any{"requiresOpenaiAuth": true, "account": account})
	case "project/list":
		unrelated := project("unrelated-project", filepath.Dir(cwd))
		task := project(codexFirstTurnFixtureProject, cwd+string(filepath.Separator)+".")
		data := []map[string]any{unrelated, task}
		var nextCursor any
		switch mode {
		case "first-turn-no-project":
			data = []map[string]any{unrelated}
		case "first-turn-duplicate-project":
			if params["cursor"] == nil {
				nextCursor = codexFirstTurnFixtureCursor
			} else {
				data = []map[string]any{project("other-project", cwd)}
			}
		case "first-turn-cyclic-project-page":
			nextCursor = codexFirstTurnFixtureCursor
		case "first-turn-project-on-later-page":
			if params["cursor"] == nil {
				data = []map[string]any{unrelated}
				nextCursor = codexFirstTurnFixtureCursor
			}
		case "first-turn-project-list-unavailable":
			reject(-32601)
			return
		case "first-turn-invalid-project-page":
			nextCursor = true
		}
		reply(map[string]any{"data": data, "nextCursor": nextCursor})
	case "thread/start":
		value := thread()
		switch mode {
		case "first-turn-other-cwd":
			value["cwd"] = filepath.Join(cwd, "other")
		case "first-turn-invalid-thread":
			value["id"] = "invalid-thread"
		case "first-turn-thread-other-project":
			value["projectId"] = "other-project"
		case "first-turn-thread-no-project":
			value["projectId"] = nil
		case "first-turn-ephemeral":
			value["ephemeral"] = true
		}
		reply(map[string]any{"cwd": value["cwd"], "thread": value})
	case "thread/name/set":
		if mode == "first-turn-name-unavailable" {
			reject(-32601)
			return
		}
		reply(map[string]any{})
	case "thread/read":
		value := thread()
		status := "notLoaded"
		switch mode {
		case "first-turn-read-other-project":
			value["projectId"] = "other-project"
		case "first-turn-read-other-id":
			value["id"] = "wrong-thread"
		case "first-turn-queue-loaded":
			status = "active"
		}
		value["status"] = map[string]any{"type": status}
		if params["includeTurns"] == true && mode == "first-turn-legacy-items" {
			value["turns"] = []map[string]any{{"items": []map[string]any{userMessage()}}}
		}
		reply(map[string]any{"thread": value})
	case "thread/queue/add":
		switch mode {
		case "first-turn-invalid-params":
			reject(-32602)
			return
		case "first-turn-internal-error":
			reject(-32603)
			return
		}
		clientID := firstString(params, "clientUserMessageId")
		if err := os.WriteFile(savedQueue, []byte(clientID), 0600); err != nil {
			os.Exit(12)
		}
		switch mode {
		case "first-turn-lost-response", "first-turn-queued-lost-response", "first-turn-sent-lost-response":
			_, _ = os.Stderr.WriteString("sensitive stderr detail\n")
			os.Exit(11)
		case "first-turn-invalid-ack":
			clientID = "different-client-id"
		}
		reply(map[string]any{"queuedSubmission": map[string]any{"id": "queue-item", "clientUserMessageId": clientID}})
	case "thread/queue/list":
		items := []map[string]any{{"id": "unrelated-queue-item", "clientUserMessageId": "unrelated"}}
		if mode == "first-turn-queued-lost-response" || mode == "first-turn-invalid-ack" {
			clientID, _ := os.ReadFile(savedQueue)
			items = append(items, map[string]any{"id": "queue-item", "clientUserMessageId": string(clientID)})
		}
		reply(map[string]any{"data": items, "nextCursor": nil})
	case "thread/items/list":
		if mode == "first-turn-legacy-items" {
			reject(-32601)
			return
		}
		items := []map[string]any{{"item": map[string]any{"type": "userMessage", "clientId": "unrelated"}}}
		if mode == "first-turn-sent-lost-response" || mode == "first-turn-queue-ok" {
			items = append(items, map[string]any{"turnId": "turn", "item": userMessage()})
		}
		reply(map[string]any{"data": items, "nextCursor": nil})
	}
}

func prepareCodexFirstTurnFixture(t *testing.T, mode string) (codexRPCFixture, string) {
	t.Helper()
	f := newCodexRPCFixture(t)
	command := *f.config.CodexExecutablePath
	if err := os.WriteFile(filepath.Join(f.root, "mode"), []byte(mode), 0600); err != nil {
		t.Fatal(err)
	}
	customCLI := filepath.Join(f.root, "unrelated-cli")
	f.config.CodexExecutablePath = &customCLI
	return f, command
}

func TestCodexFirstTurnPersistsEmptyChatAndQueuesInSeparateProcess(t *testing.T) {
	f, cli := prepareCodexFirstTurnFixture(t, "first-turn-queue-ok")
	t.Setenv("CODEX_SQLITE_HOME", filepath.Join(f.root, "separate-store"))
	t.Setenv("OPENAI_API_KEY", "unrelated-account")
	t.Setenv("OPENAI_BASE_URL", "https://unrelated.example")
	message := "  请查看需求。\n只处理这一个任务。  "
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const title = "示例任务"
	wantThread := CodexFirstThread{ThreadID: codexFirstTurnFixtureThread, ProjectID: codexFirstTurnFixtureProject}

	thread, err := f.service.PrepareCodexFirstThread(ctx, f.config, cli, f.cwd, title)
	if err != nil || thread != wantThread {
		t.Fatalf("created chat = %+v, %v", thread, err)
	}
	prepared := f.events(t)
	assertCodexRPCFixtureExited(t, prepared[0].PID)

	receipt, err := f.service.QueueCodexFirstMessage(ctx, f.config, cli, f.cwd, thread, message)
	if err != nil || receipt.Submission != CodexFirstMessageQueued || receipt.ClientMessageID == "" {
		t.Fatalf("queue receipt = %+v, %v", receipt, err)
	}
	sent, err := f.service.ConfirmCodexFirstMessage(ctx, f.config, cli, f.cwd, thread, receipt.ClientMessageID)
	if err != nil || !sent {
		t.Fatalf("confirmed message = %v, %v", sent, err)
	}

	events := f.events(t)
	methods := make([]string, 0, len(events))
	for _, event := range events {
		methods = append(methods, event.Method)
		if !samePath(event.CWD, f.cwd) || event.Home != "" || event.SQLiteHome != "" ||
			event.HasAPIKey || event.HasEndpointOverride || !strings.Contains(event.Proxy, "127.0.0.1:12345") {
			t.Fatalf("desktop scope or environment changed: %+v", event)
		}
	}
	wantMethods := []string{"$start", "initialize", "initialized", "account/read", "project/list", "thread/start", "thread/name/set",
		"$start", "initialize", "initialized", "thread/read", "thread/queue/add",
		"$start", "initialize", "initialized", "thread/read", "thread/items/list"}
	if !reflect.DeepEqual(methods, wantMethods) {
		t.Fatalf("methods = %v, want %v", methods, wantMethods)
	}
	if events[0].PID == events[7].PID || events[7].PID == events[12].PID {
		t.Fatal("creating, queuing and confirming must use separate processes")
	}
	if events[3].Params["refreshToken"] != false {
		t.Fatalf("auth check requested token refresh: %+v", events[3])
	}
	wantStart := map[string]any{"projectId": wantThread.ProjectID, "cwd": f.cwd, "ephemeral": false}
	if !reflect.DeepEqual(events[5].Params, wantStart) {
		t.Fatalf("thread/start altered desktop defaults: %+v", events[5].Params)
	}
	if events[6].Params["threadId"] != wantThread.ThreadID || events[6].Params["name"] != title {
		t.Fatalf("persisted the wrong empty chat: %+v", events[6].Params)
	}
	submit := events[11].Params
	wantInput := []any{map[string]any{"type": "text", "text": message, "textElements": []any{}}}
	if submit["threadId"] != wantThread.ThreadID || submit["clientUserMessageId"] != receipt.ClientMessageID ||
		!reflect.DeepEqual(submit["input"], wantInput) {
		t.Fatalf("queued the wrong chat or changed the message: %+v", submit)
	}
	assertCodexRPCFixtureExited(t, events[7].PID)
	assertCodexRPCFixtureExited(t, events[12].PID)
}

func TestCodexFirstTurnRequiresVerifiedProjectAndPersistentChat(t *testing.T) {
	for _, tc := range []struct {
		mode             string
		wantStart, names int
	}{
		{"first-turn-other-home", 0, 0},
		{"first-turn-no-account", 0, 0},
		{"first-turn-no-project", 0, 0},
		{"first-turn-duplicate-project", 0, 0},
		{"first-turn-cyclic-project-page", 0, 0},
		{"first-turn-project-list-unavailable", 0, 0},
		{"first-turn-invalid-project-page", 0, 0},
		{"first-turn-other-cwd", 1, 0},
		{"first-turn-invalid-thread", 1, 0},
		{"first-turn-thread-other-project", 1, 0},
		{"first-turn-thread-no-project", 1, 0},
		{"first-turn-ephemeral", 1, 0},
		{"first-turn-name-unavailable", 1, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f, cli := prepareCodexFirstTurnFixture(t, tc.mode)
			thread, err := f.service.PrepareCodexFirstThread(t.Context(), f.config, cli, f.cwd, "Task")
			events := f.events(t)
			counts := codexRPCMethodCounts(events)
			if thread != (CodexFirstThread{}) || err == nil || counts["thread/start"] != tc.wantStart ||
				counts["thread/name/set"] != tc.names || counts["thread/queue/add"] != 0 {
				t.Fatalf("invalid chat was accepted: thread=%+v error=%v methods=%v", thread, err, counts)
			}
			assertCodexRPCFixtureExited(t, events[0].PID)
		})
	}
}

func TestCodexFirstTurnFindsProjectAcrossPages(t *testing.T) {
	f, cli := prepareCodexFirstTurnFixture(t, "first-turn-project-on-later-page")
	thread, err := f.service.PrepareCodexFirstThread(t.Context(), f.config, cli, f.cwd, "")
	if err != nil || thread.ProjectID != codexFirstTurnFixtureProject {
		t.Fatalf("created chat = %+v, %v", thread, err)
	}
	events := f.events(t)
	if len(events) != 8 || events[4].Method != "project/list" || events[5].Method != "project/list" ||
		events[5].Params["cursor"] != codexFirstTurnFixtureCursor || events[6].Method != "thread/start" ||
		events[6].Params["projectId"] != codexFirstTurnFixtureProject || events[7].Params["name"] != filepath.Base(f.cwd) {
		t.Fatalf("wrong project lookup or binding: %+v", events)
	}
}

func TestCodexFirstTurnReconcilesQueueWithoutReplaying(t *testing.T) {
	for _, tc := range []struct {
		mode       string
		submission CodexFirstMessageSubmission
		reconcile  bool
		enqueue    int
	}{
		{"first-turn-invalid-params", CodexFirstMessageNotSent, false, 1},
		{"first-turn-lost-response", CodexFirstMessageUnknown, true, 1},
		{"first-turn-internal-error", CodexFirstMessageUnknown, true, 1},
		{"first-turn-queued-lost-response", CodexFirstMessageQueued, true, 1},
		{"first-turn-sent-lost-response", CodexFirstMessageSent, true, 1},
		{"first-turn-invalid-ack", CodexFirstMessageQueued, true, 1},
		{"first-turn-read-other-project", CodexFirstMessageNotSent, false, 0},
		{"first-turn-read-other-id", CodexFirstMessageNotSent, false, 0},
		{"first-turn-queue-loaded", CodexFirstMessageNotSent, false, 0},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f, cli := prepareCodexFirstTurnFixture(t, tc.mode)
			thread := CodexFirstThread{ThreadID: codexFirstTurnFixtureThread, ProjectID: codexFirstTurnFixtureProject}
			result, err := f.service.QueueCodexFirstMessage(t.Context(), f.config, cli, f.cwd, thread, "test")
			wantError := tc.submission == CodexFirstMessageUnknown || tc.submission == CodexFirstMessageNotSent
			if result.Submission != tc.submission || (err != nil) != wantError {
				t.Fatalf("incorrect queue result: %+v %v", result, err)
			}
			if err != nil && (strings.Contains(err.Error(), "sensitive stderr detail") || strings.Contains(err.Error(), "private fixture token")) {
				t.Fatalf("private output leaked: %v", err)
			}
			events := f.events(t)
			counts := codexRPCMethodCounts(events)
			wantProcesses := 1
			if tc.reconcile {
				wantProcesses++
			}
			if counts["$start"] != wantProcesses || counts["thread/queue/add"] != tc.enqueue ||
				(counts["thread/queue/list"] == 1) != tc.reconcile || counts["turn/start"] != 0 || counts["thread/resume"] != 0 {
				t.Fatalf("queue was replayed or chat started in the temporary process: %v", counts)
			}
			for _, event := range events {
				if event.Method == "$start" {
					assertCodexRPCFixtureExited(t, event.PID)
				}
			}
		})
	}
}

func TestCodexFirstTurnConfirmsLegacyHistory(t *testing.T) {
	f, cli := prepareCodexFirstTurnFixture(t, "first-turn-legacy-items")
	thread := CodexFirstThread{ThreadID: codexFirstTurnFixtureThread, ProjectID: codexFirstTurnFixtureProject}
	receipt, err := f.service.QueueCodexFirstMessage(t.Context(), f.config, cli, f.cwd, thread, "test")
	if err != nil || receipt.Submission != CodexFirstMessageQueued {
		t.Fatalf("queue receipt = %+v, %v", receipt, err)
	}
	sent, err := f.service.ConfirmCodexFirstMessage(t.Context(), f.config, cli, f.cwd, thread, receipt.ClientMessageID)
	if err != nil || !sent {
		t.Fatalf("confirmed message = %v, %v", sent, err)
	}
	events := f.events(t)
	last := events[len(events)-1]
	if last.Method != "thread/read" || last.Params["includeTurns"] != true || last.Params["threadId"] != thread.ThreadID {
		t.Fatalf("incorrect legacy dispatch verification: %+v", last)
	}
}
