package platform

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const chatOtherID = "9de3f823-57f4-4f7c-a5e4-206a14b72db0"

func codexProjectChatFixture(mode, cwd, method string, id int, params map[string]any) {
	if method == "account/read" && mode != "chat-anonymous" {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"id":id,"result":map[string]any{
			"account":map[string]any{"type":"chatgpt","email":"reviewer@example.invalid"},
		}})
		return
	}
	if method != "thread/list" {
		projectMode := "first-turn-project-on-later-page"
		if mode == "chat-unregistered" {
			projectMode = "first-turn-no-project"
		}
		codexRPCFirstTurnFixture(projectMode, cwd, method, id, params)
		return
	}
	row := func() map[string]any {
		return map[string]any{
			"id": codexFirstTurnFixtureThread, "cwd": cwd, "projectId": codexFirstTurnFixtureProject,
			"ephemeral": false, "source": "vscode", "name": "原会话", "updatedAt": 110,
		}
	}
	answer := map[string]any{"data": []any{row()}, "nextCursor": nil}
	if params["cwd"] != nil && mode != "chat-unregistered" {
		answer["data"] = []any{}
		switch mode {
		case "chat-folder-only", "chat-mixed", "chat-wrong-folder":
			item := row()
			item["projectId"], item["name"] = nil, "充值完成标志"
			item["id"], item["updatedAt"] = chatOtherID, 140
			if mode == "chat-wrong-folder" {
				item["cwd"] = filepath.Join(cwd, "sibling")
			}
			answer["data"] = []any{item, item}
		case "chat-folder-error":
			answer["data"] = nil
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"id": id, "result": answer})
		return
	}
	switch mode {
	case "chat-pages":
		if params["cursor"] == nil {
			answer["nextCursor"] = "page-2"
		} else {
			second := row()
			second["id"] = chatOtherID
			second["name"] = nil
			second["preview"] = "最近会话\n跨行标题"
			second["cwd"] = filepath.Join(cwd, "worktree")
			second["updatedAt"] = 130
			answer["data"] = []any{row(), second}
		}
	case "chat-empty", "chat-folder-only":
		answer["data"] = []any{}
	case "chat-unregistered":
		item := row()
		item["projectId"] = nil
		answer["data"] = []any{item}
	case "chat-hidden":
		var hidden []any
		for key, v := range map[string]any{"archived": true, "ephemeral": true, "parentThreadId": "parent", "attachedToThreadId": "attached", "source": map[string]any{"subAgent": "review"}} {
			child := row()
			child[key] = v
			hidden = append(hidden, child)
		}
		answer["data"] = hidden
	case "chat-cyclic":
		answer["nextCursor"] = "cycle"
	case "chat-bad-page":
		if params["cursor"] == nil {
			answer["nextCursor"] = "page-2"
		} else {
			answer["data"] = nil
		}
	case "chat-wrong-project", "chat-invalid-id":
		item := row()
		if mode == "chat-wrong-project" {
			item["projectId"] = "another"
		} else {
			item["id"] = "not-an-id"
		}
		answer["data"] = []any{item}
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"id": id, "result": answer})
}

func TestCodexProjectThreadsUseDesktopAndReadAllPages(t *testing.T) {
	f, cmd := prepareCodexFirstTurnFixture(t, "chat-pages")
	bound := codexFirstTurnFixtureThread
	if err := f.service.setCodexBoundThread(f.cwd, &bound); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_SQLITE_HOME", filepath.Join(f.root, "other-database"))
	list, err := f.service.readCodexProjectThreads(t.Context(), f.config, cmd, f.cwd)
	if err != nil || len(list) != 2 || list[0].ID != chatOtherID || list[0].Bound || list[0].Title != "最近会话 跨行标题" || !list[1].Bound || list[1].UpdatedAt.Unix() != 110 {
		t.Fatalf("threads = %+v err=%v", list, err)
	}
	events := f.events(t)
	counts := codexRPCMethodCounts(events)
	if len(events) == 0 || strings.Join(events[0].Args, " ") != "app-server --stdio --disable plugins" {
		t.Fatal("the chat list helper must skip plugin refresh and its background Git processes")
	}
	if len(events) != 8 || counts["project/list"] != 2 || counts["thread/list"] != 3 || events[6].Params["cursor"] != "page-2" {
		t.Fatal("unexpected RPC calls", counts)
	}
	for _, ev := range events[5:] {
		p := ev.Params
		if p["archived"] != false || p["currentAccountOnly"] != true || p["useStateDbOnly"] != true || p["sortKey"] != "updated_at" || ev.Home != "" || ev.SQLiteHome != "" {
			t.Errorf("unscoped lookup: %+v", ev)
		}
	}
	folder := events[7].Params
	if v, ok := folder["projectId"]; !ok || v != nil || folder["cwd"] != f.cwd || folder["cursor"] != nil ||
		events[5].Params["projectId"] != codexFirstTurnFixtureProject || events[6].Params["projectId"] != codexFirstTurnFixtureProject {
		t.Fatal("incorrect project or unassigned folder filter", folder)
	}
	var link string
	f.service.codexURIOpener = func(_ context.Context, uri string) error { link = uri; return nil }
	if err := f.service.ActivateCodexChat(t.Context(), f.cwd, list[0].ID); err != nil || link != "codex://threads/"+chatOtherID {
		t.Fatalf("open = %q %v", link, err)
	}
	if err := f.service.ActivateCodexChat(t.Context(), f.cwd, ""); err != nil || !strings.HasPrefix(link, "codex://threads/new?path=") || strings.Contains(link, "&") {
		t.Fatalf("composer = %q %v", link, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.service.ActivateCodexChat(ctx, f.cwd, bound); !errors.Is(err, context.Canceled) {
		t.Fatalf("late activation: %v", err)
	}
	got, err := f.service.codexBoundThread(f.cwd)
	if err != nil || got == nil || *got != bound {
		t.Fatal("temporary opening changed binding")
	}
}

func TestCodexProjectThreadsIncludeUnassignedChatsInRegisteredFolder(t *testing.T) {
	for mode, count := range map[string]int{"chat-folder-only": 1, "chat-mixed": 2} {
		t.Run(mode, func(t *testing.T) {
			f, cmd := prepareCodexFirstTurnFixture(t, mode)
			list, err := f.service.readCodexProjectThreads(t.Context(), f.config, cmd, f.cwd)
			if err != nil || len(list) != count || list[0].ID != chatOtherID || list[0].Title != "充值完成标志" {
				t.Fatalf("folder chat not found: %+v %v", list, err)
			}
		})
	}
}

func TestCodexProjectThreadsRejectIncompleteResults(t *testing.T) {
	for _, mode := range []string{"chat-cyclic", "chat-bad-page", "chat-wrong-project", "chat-invalid-id", "chat-wrong-folder", "chat-folder-error", "first-turn-duplicate-project", "first-turn-other-home"} {
		t.Run(mode, func(t *testing.T) {
			f, cmd := prepareCodexFirstTurnFixture(t, mode)
			list, err := f.service.readCodexProjectThreads(t.Context(), f.config, cmd, f.cwd)
			if err == nil || list != nil {
				t.Fatalf("partial data accepted: %+v %v", list, err)
			}
		})
	}
}

func TestCodexProjectThreadsMissingAndHidden(t *testing.T) {
	for _, mode := range []string{"chat-empty", "chat-unregistered", "chat-hidden"} {
		t.Run(mode, func(t *testing.T) {
			f, cmd := prepareCodexFirstTurnFixture(t, mode)
			list, err := f.service.readCodexProjectThreads(t.Context(), f.config, cmd, f.cwd)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "chat-unregistered" {
				events := f.events(t)
				p := events[len(events)-1].Params
				if v, ok := p["projectId"]; !ok || v != nil || p["cwd"] != f.cwd || len(list) != 1 {
					t.Fatal("missing exact directory filter", p)
				}
			} else if len(list) != 0 {
				t.Fatalf("non-interactive chat listed: %+v", list)
			}
		})
	}
}
