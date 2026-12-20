package supervision

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSteerNativeAppServer(t *testing.T) {
	command := os.Getenv("SILVERWING_STEER_TEST_CODEX_EXE")
	if command == "" {
		t.Skip("set SILVERWING_STEER_TEST_CODEX_EXE to verify against an installed native app-server")
	}
	if !filepath.IsAbs(command) {
		t.Fatal("the native test requires an absolute executable path")
	}
	fixture := t.TempDir()
	held := make(chan struct{})
	woke := make(chan struct{}, 1)
	finish := make(chan struct{})
	var first sync.Once
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/responses") {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case strings.HasSuffix(r.URL.Path, "/accounts/check"):
				_, _ = io.WriteString(w, `{"accounts":[{"id":"silverwing-native-fixture","name":"Synthetic workspace","workspace_backend_origin":"https://chatgpt.com","account_routing_override":"NO_CONSTRAINT"}]}`)
			case strings.HasSuffix(r.URL.Path, "/models"):
				_, _ = io.WriteString(w, `{"models":[]}`)
			default:
				_, _ = io.WriteString(w, `{}`)
			}
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err == nil && strings.Contains(string(body), testSteerPrompt) {
			select {
			case woke <- struct{}{}:
			default:
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := io.WriteString(w, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_fixture\"}}\n\n"); err != nil {
			return
		}
		w.(http.Flusher).Flush()
		first.Do(func() { close(held) })
		select {
		case <-r.Context().Done():
		case <-finish:
		}
	}))
	defer model.Close()
	defer close(finish)
	home := filepath.Join(fixture, "owner")
	cwd := filepath.Join(fixture, "workspace")
	scratch := filepath.Join(fixture, "tmp")
	for _, dir := range []string{home, cwd, scratch} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeNativeSteerFixture(t, home, model.URL)
	// Let the native owner create the control directory with its private ACL.
	socketPath := filepath.Join(fixture, "control", "owner.sock")
	ctx, cancel := context.WithTimeout(t.Context(), 32*time.Second)
	defer cancel()
	proc := exec.CommandContext(ctx, command, "app-server", "--listen", "unix://"+filepath.ToSlash(socketPath))
	proc.Dir = cwd
	proc.Env = []string{
		"CODEX_HOME=" + home, "CODEX_SQLITE_HOME=" + home, "HOME=" + fixture, "USERPROFILE=" + fixture,
		"XDG_CONFIG_HOME=" + fixture, "XDG_DATA_HOME=" + fixture, "APPDATA=" + fixture, "LOCALAPPDATA=" + fixture,
		"TEMP=" + scratch, "TMP=" + scratch, "TMPDIR=" + scratch, "OTEL_SDK_DISABLED=true",
		"OPENAI_BASE_URL=" + model.URL + "/v1",
		"HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1",
		"ALL_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost",
	}
	for _, name := range []string{"SystemRoot", "SystemDrive", "WINDIR"} {
		if value, ok := os.LookupEnv(name); ok {
			proc.Env = append(proc.Env, name+"="+value)
		}
	}
	var stderr strings.Builder
	proc.Stderr = &stderr
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	procDone := make(chan error, 1)
	go func() { procDone <- proc.Wait() }()
	defer func() {
		cancel()
		<-procDone
		if t.Failed() {
			t.Log(stderr.String())
		}
	}()

	socket := waitForNativeSteerSocket(t, ctx, socketPath)
	defer socket.close()
	rpc := steerRPC{socket: socket}
	var initialized struct {
		CodexHome string `json:"codexHome"`
	}
	if err := rpc.request("initialize", map[string]any{
		"clientInfo": map[string]string{"name": "silverwing-supervision-native-test", "version": "1.0.0"},
	}, &initialized); err != nil || !sameSteerDirectory(initialized.CodexHome, home) {
		t.Fatalf("isolated app-server initialization failed: %v", err)
	}
	if err := socket.sendJSON(map[string]string{"method": "initialized"}); err != nil {
		t.Fatal(err)
	}
	var account map[string]any
	if err := rpc.request("account/read", map[string]bool{"refreshToken": false}, &account); err != nil || AccountID(account) == "" {
		t.Fatalf("synthetic account snapshot unavailable: %v", err)
	}
	var created struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := rpc.request("thread/start", map[string]any{
		"cwd": cwd, "ephemeral": false, "sandbox": "read-only", "approvalPolicy": "never",
	}, &created); err != nil || created.Thread.ID == "" {
		t.Fatalf("could not create the synthetic thread: %v", err)
	}
	var started struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err := rpc.request("turn/start", map[string]any{
		"threadId": created.Thread.ID, "input": []map[string]any{
			{"type": "text", "text": "Silverwing synthetic initial turn.", "textElements": []any{}},
		},
	}, &started); err != nil || started.Turn.ID == "" {
		t.Fatalf("could not start the synthetic turn: %v", err)
	}
	select {
	case <-held:
	case <-time.After(8 * time.Second):
		t.Fatal("synthetic model did not receive the test turn")
	}
	steering := WithSteerOwnerEndpoint(ctx, socketPath, home)
	target := Target{ThreadID: created.Thread.ID, TurnID: started.Turn.ID, Cwd: cwd, Account: AccountID(account)}
	stale := target
	stale.TurnID = testSteerTurn
	if err := Steer(steering, stale, testSteerPrompt); !errors.Is(err, ErrSteerUnavailable) {
		t.Fatalf("the native owner did not reject a stale target before delivery: %v", err)
	}
	if err := Steer(steering, target, testSteerPrompt); err != nil {
		t.Fatalf("the native owner did not acknowledge the exact active turn: %v", err)
	}
	// The first response stream is still blocked. An RPC acknowledgement
	// alone does not establish that Codex has issued another model request.
	select {
	case <-woke:
	case <-time.After(8 * time.Second):
		t.Fatal("the accepted steer did not wake the stalled model request")
	}
	fresh := waitForNativeSteerSocket(t, ctx, socketPath)
	defer fresh.close()
	check := steerRPC{socket: fresh}
	if !check.matchesOwner(home, target) {
		t.Fatal("the new model request is not running on the original active turn")
	}
}

func waitForNativeSteerSocket(t *testing.T, ctx context.Context, socketPath string) *steerSocket {
	t.Helper()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	for {
		socket, err := dialSteerSocket(ctx, socketPath)
		if err == nil {
			return socket
		}
		select {
		case <-ctx.Done():
			t.Fatal("native app-server did not listen before cancellation")
		case <-timer.C:
			t.Fatalf("native app-server did not initialize its test socket: %v", err)
		case <-poll.C:
		}
	}
}

func writeNativeSteerFixture(t *testing.T, home, mockURL string) {
	t.Helper()
	config := fmt.Sprintf(`model = "gpt-5"
model_provider = "silverwing_fixture"
cli_auth_credentials_store = "file"
web_search = "disabled"
chatgpt_base_url = %q

[model_providers.silverwing_fixture]
name = "Silverwing Synthetic Test"
base_url = %q
wire_api = "responses"
requires_openai_auth = true
`, mockURL+"/backend-api/", mockURL+"/v1")
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	claims, err := json.Marshal(map[string]any{
		"email": "synthetic@example.invalid", "exp": time.Now().Add(time.Hour).Unix(),
		"https://api.openai.com/auth": map[string]string{
			"chatgpt_user_id": "user-silverwing-fixture", "chatgpt_account_id": "silverwing-native-fixture",
			"chatgpt_plan_type": "pro",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	fixtureJWT := encode([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + encode(claims) + "." + encode([]byte("fixture"))
	auth, err := json.Marshal(map[string]any{
		"auth_mode": "chatgpt", "last_refresh": time.Now().UTC().Format(time.RFC3339),
		"tokens": map[string]string{
			"id_token": fixtureJWT, "access_token": fixtureJWT, "refresh_token": "synthetic-placeholder",
			"account_id": "silverwing-native-fixture",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "auth.json"), auth, 0o600); err != nil {
		t.Fatal(err)
	}
}
