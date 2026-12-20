package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

const (
	testSteerThread = "019abc12-4a6e-7138-83b2-782af154f857"
	testSteerTurn   = "turn-synthetic"
	testSteerPrompt = "Silverwing synthetic steer check."
)

func TestSteerMatchesActiveOwnerAndClassifiesDelivery(t *testing.T) {
	root := t.TempDir()
	otherDir := t.TempDir()
	account := map[string]any{
		"account": map[string]any{"type": "chatgpt", "email": "fixture@example.invalid"},
		"userId":  "user-synthetic",
	}
	target := Target{ThreadID: testSteerThread, TurnID: testSteerTurn, Cwd: root, Account: AccountID(account)}
	const (
		initialize = "initialize"
		ready      = "initialized"
		readThread = "thread/read"
		listTurns  = "thread/turns/list"
		readUser   = "account/read"
		steerTurn  = "turn/steer"
	)
	verified := []string{initialize, ready, readThread, listTurns, readUser}
	written := append(slices.Clone(verified), steerTurn)
	cases := []struct {
		name    string
		altered string
		result  any
		methods []string
		err     error
	}{
		{name: "accepted", methods: written},
		{name: "wrong home", altered: initialize, result: map[string]any{"codexHome": otherDir},
			methods: []string{initialize}, err: ErrSteerUnavailable},
		{name: "not loaded in this runtime", altered: readThread, result: testSteerThreadMeta(root, "notLoaded"),
			methods: verified[:3], err: ErrSteerUnavailable},
		{name: "different cwd", altered: readThread, result: testSteerThreadMeta(otherDir, "active"),
			methods: verified[:3], err: ErrSteerUnavailable},
		{name: "waiting on approval", altered: readThread, result: testSteerThreadMeta(root, "active", "waitingOnApproval"),
			methods: verified[:3], err: ErrSteerUnavailable},
		{name: "stale turn", altered: listTurns, result: testSteerTurns("other-turn", "inProgress"),
			methods: verified[:4], err: ErrSteerUnavailable},
		{name: "turn completed", altered: listTurns, result: testSteerTurns(testSteerTurn, "completed"),
			methods: verified[:4], err: ErrSteerUnavailable},
		{name: "anonymous owner", altered: readUser, result: map[string]any{"account": nil},
			methods: verified, err: ErrSteerUnavailable},
		{name: "different account", altered: readUser, result: map[string]any{
			"account": map[string]any{"type": "chatgpt", "email": "fixture@example.invalid"},
			"userId":  "different-user",
		}, methods: verified, err: ErrSteerUnavailable},
		{name: "mismatched acknowledgement", altered: steerTurn, result: map[string]any{"turnId": "other-turn"},
			methods: written, err: ErrSteerUnconfirmed},
		{name: "lost acknowledgement", altered: steerTurn,
			methods: written, err: ErrSteerUnconfirmed},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			socketPath := filepath.Join(root, strconv.Itoa(i)+".sock")
			owner, err := net.Listen("unix", socketPath)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			seen := make(chan []string, 1)
			listening := &http.Server{Handler: websocket.Server{
				Handshake: func(*websocket.Config, *http.Request) error { return nil },
				Handler: func(ws *websocket.Conn) {
					defer ws.Close()
					var methods []string
					defer func() { seen <- methods }()
					for {
						var req struct {
							ID     int            `json:"id"`
							Method string         `json:"method"`
							Params map[string]any `json:"params"`
						}
						if err := websocket.JSON.Receive(ws, &req); err != nil {
							return
						}
						methods = append(methods, req.Method)
						if req.Method == ready {
							continue
						}
						var reply any
						switch req.Method {
						case initialize:
							reply = map[string]any{"codexHome": root}
						case readThread:
							if req.Params["threadId"] != testSteerThread || req.Params["includeTurns"] != false {
								t.Error("thread metadata request was not limited to the target")
							}
							reply = testSteerThreadMeta(root, "active")
						case listTurns:
							if req.Params["threadId"] != testSteerThread || req.Params["itemsView"] != "notLoaded" ||
								req.Params["sortDirection"] != "desc" || req.Params["limit"] != 1.0 {
								t.Error("turn read did not request only the latest turn's metadata")
							}
							reply = testSteerTurns(testSteerTurn, "inProgress")
						case readUser:
							if req.Params["refreshToken"] != false {
								t.Error("account check tried to refresh auth")
							}
							reply = account
						case steerTurn:
							if req.Params["threadId"] != testSteerThread || req.Params["expectedTurnId"] != testSteerTurn {
								t.Error("steer request was not tied to the expected thread and turn")
							}
							input, _ := json.Marshal(req.Params["input"])
							if string(input) != `[{"text":"Silverwing synthetic steer check.","textElements":[],"type":"text"}]` {
								t.Error("steer request contained unexpected text or scope")
							}
							reply = map[string]any{"turnId": testSteerTurn}
						default:
							t.Errorf("unexpected protocol request %q", req.Method)
							return
						}
						if req.Method == tc.altered {
							if tc.result == nil {
								return
							}
							reply = tc.result
						}
						if err := websocket.JSON.Send(ws, map[string]any{"id": req.ID, "result": reply}); err != nil {
							return
						}
					}
				},
			}}
			defer listening.Close()
			go listening.Serve(owner)
			if got := Steer(WithSteerOwnerEndpoint(t.Context(), socketPath, root), target, testSteerPrompt); !errors.Is(got, tc.err) {
				t.Fatalf("Steer returned %v, want %v", got, tc.err)
			}
			select {
			case methods := <-seen:
				if !slices.Equal(methods, tc.methods) {
					t.Errorf("requests %v, want %v", methods, tc.methods)
				}
			case <-time.After(time.Second):
				t.Error("owner connection did not finish")
			}
		})
	}
}

func TestSteerRequiresScopeAndLocalOwner(t *testing.T) {
	root := t.TempDir()
	target := Target{
		ThreadID: testSteerThread,
		TurnID:   testSteerTurn,
		Cwd:      root,
		Account:  AccountID(map[string]any{"account": map[string]any{"type": "chatgpt", "email": "fixture@example.invalid"}}),
	}
	for _, socketPath := range []string{"ws://192.0.2.1:1234", "relative.sock", filepath.Join(root, "absent.sock")} {
		ctx := WithSteerOwnerEndpoint(t.Context(), socketPath, root)
		if err := Steer(ctx, target, testSteerPrompt); !errors.Is(err, ErrSteerUnavailable) {
			t.Errorf("invalid owner address was not rejected: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Steer(WithSteerOwnerEndpoint(ctx, filepath.Join(root, "owner.sock"), root), target, testSteerPrompt); !errors.Is(err, ErrSteerUnavailable) {
		t.Errorf("canceled attempt was not rejected: %v", err)
	}
}

func TestAccountIDUsesVerifiableAccountIdentity(t *testing.T) {
	account := map[string]any{"type": "chatgpt", "email": " User@Example.Invalid "}
	first := AccountID(map[string]any{"account": account, "userId": "user-synthetic-one"})
	account["email"] = "changed@example.invalid"
	account["planType"] = "pro"
	if got := AccountID(map[string]any{"account": account, "userId": "user-synthetic-one"}); len(got) != 64 || got != first {
		t.Error("canonical user ID should be independent of mutable email and plan")
	}
	if got := AccountID(map[string]any{"account": account, "userId": "user-synthetic-two"}); got == "" || got == first {
		t.Error("identical email did not distinguish canonical users")
	}
	account["workspaceName"] = "Other"
	if got := AccountID(map[string]any{"account": account, "userId": "user-synthetic-one"}); got == "" || got == first {
		t.Error("changed workspace was not detected")
	}
	legacy := AccountID(map[string]any{"account": map[string]any{"type": "chatgpt", "email": " User@Example.Invalid "}})
	if got := AccountID(map[string]any{"account": map[string]any{"type": "chatgpt", "email": "user@example.invalid"}}); len(got) != 64 || got != legacy {
		t.Error("older responses should use normalized email")
	}
	if AccountID(map[string]any{"account": map[string]any{"type": "apiKey"}}) != "" || AccountID(nil) != "" {
		t.Error("unverifiable account returned a fingerprint")
	}
}

func testSteerThreadMeta(cwd, state string, flags ...string) any {
	return map[string]any{"thread": map[string]any{
		"id": testSteerThread, "cwd": cwd, "status": map[string]any{"type": state, "activeFlags": flags},
	}}
}

func testSteerTurns(id, status string) any {
	return map[string]any{"data": []map[string]string{{"id": id, "status": status}}}
}
