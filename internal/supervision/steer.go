package supervision

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"silverwing-go/internal/codexdesktop"
)

var (
	// ErrSteerUnavailable means no steer request was sent.
	ErrSteerUnavailable = errors.New("无法确认 Codex 原轮次可以即时续做")
	// A connected owner did not authorize this turn. Never retain a
	// suggestion for a later tool boundary after a negative identity check.
	errSteerIneligible = errors.Join(ErrSteerUnavailable, errors.New("原轮次已变化或当前不能续做"))
	// ErrSteerUnconfirmed means the owner may have accepted the request.
	// A caller must not deliver the same suggestion again on this result.
	ErrSteerUnconfirmed = errors.New("Codex 原轮次的续做回执未确认")
)

const steerTimeout = 6 * time.Second

var steerThreadID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type steerOwnerEndpoint struct {
	socketPath string
	codexHome  string
}

type steerOwnerContextKey struct{}

// WithSteerOwnerEndpoint selects a local app-server control socket and its
// expected Codex home. Use an access-controlled socket of an existing owner.
func WithSteerOwnerEndpoint(ctx context.Context, socketPath, codexHome string) context.Context {
	return context.WithValue(ctx, steerOwnerContextKey{}, steerOwnerEndpoint{socketPath, codexHome})
}

func (s *Service) WakeConnected() bool {
	path := codexdesktop.WakeSocket(s.opts.CodexHome)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx != nil && !s.closed && path != "" && path != s.failedWakeSocket
}

// CheckWakeConnection performs only the local initialization handshake. It
// never opens a chat or sends input to a turn, even when the check fails.
func (s *Service) CheckWakeConnection(parent context.Context) error {
	s.mu.Lock()
	root := s.ctx
	s.mu.Unlock()
	if root == nil || root.Err() != nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	stop := context.AfterFunc(root, cancel)
	defer stop()
	path := codexdesktop.WakeSocket(s.opts.CodexHome)
	if path == "" {
		return ErrSteerUnavailable
	}
	connected := false
	if socket, err := dialSteerSocket(ctx, path); err == nil {
		rpc := steerRPC{socket: socket}
		connected = rpc.initialize(s.opts.CodexHome)
		socket.close()
	}
	if codexdesktop.WakeSocket(s.opts.CodexHome) != path {
		return ErrSteerUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx != root || root.Err() != nil || parent.Err() != nil {
		return ErrUnavailable
	}
	if !connected || ctx.Err() != nil {
		s.failedWakeSocket = path
		return ErrSteerUnavailable
	}
	s.failedWakeSocket = ""
	return nil
}

// AccountID derives a local fingerprint from the result object of account/read.
// Account types without verifiable identity metadata return an empty string.
func AccountID(result map[string]any) string {
	account, ok := result["account"].(map[string]any)
	if !ok || account["type"] != "chatgpt" {
		return ""
	}
	userID, _ := result["userId"].(string)
	subject := strings.TrimSpace(userID)
	kind := "user"
	if subject == "" {
		email, _ := account["email"].(string)
		subject = strings.ToLower(strings.TrimSpace(email))
		kind = "email"
	}
	if subject == "" {
		return ""
	}
	routing, _ := result["workspaceRouting"].(map[string]any)
	workspace, _ := routing["chatgptAccountId"].(string)
	workspaceKind := "id"
	if workspace == "" {
		workspace, _ = account["workspaceName"].(string)
		workspaceKind = "name"
	}
	identity := sha256.Sum256([]byte(strings.Join(
		[]string{"silverwing-codex-chatgpt-account", kind, subject, workspaceKind, workspace}, "\x00",
	)))
	return hex.EncodeToString(identity[:])
}

// Steer submits input to the verified active turn of an existing local owner.
// Only the running owner can accept the turn ID precondition.
func Steer(ctx context.Context, target Target, prompt string) error {
	if !steerThreadID.MatchString(target.ThreadID) || strings.TrimSpace(target.TurnID) == "" ||
		len(target.Account) != sha256.Size*2 || !filepath.IsAbs(target.Cwd) ||
		strings.TrimSpace(prompt) == "" || !utf8.ValidString(prompt) || len(prompt) > 64<<10 {
		return ErrSteerUnavailable
	}
	owner, ok := steerOwnerForContext(ctx)
	if !ok {
		return ErrSteerUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, steerTimeout)
	defer cancel()
	socket, err := dialSteerSocket(ctx, owner.socketPath)
	if err != nil {
		return ErrSteerUnavailable
	}
	defer socket.close()

	rpc := steerRPC{socket: socket}
	if !rpc.matchesOwner(owner.codexHome, target) || ctx.Err() != nil {
		return errSteerIneligible
	}
	var result struct {
		TurnID string `json:"turnId"`
	}
	err = rpc.request("turn/steer", map[string]any{
		"threadId":       target.ThreadID,
		"expectedTurnId": target.TurnID,
		"input":          []map[string]any{{"type": "text", "text": prompt, "textElements": []any{}}},
	}, &result)
	if err != nil || rpc.accountChanged || result.TurnID != target.TurnID {
		return ErrSteerUnconfirmed
	}
	return nil
}

func steerOwnerForContext(ctx context.Context) (steerOwnerEndpoint, bool) {
	owner, configured := ctx.Value(steerOwnerContextKey{}).(steerOwnerEndpoint)
	if !configured {
		userHome, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(userHome) {
			return steerOwnerEndpoint{}, false
		}
		owner.codexHome = filepath.Join(userHome, ".codex")
		owner.socketPath = codexdesktop.WakeSocket(owner.codexHome)
		if owner.socketPath == "" {
			owner.socketPath = filepath.Join(owner.codexHome, "app-server-control", "app-server-control.sock")
		}
	}
	return owner, filepath.IsAbs(owner.codexHome) && filepath.IsAbs(owner.socketPath)
}

type steerRPC struct {
	socket         *steerSocket
	nextID         int
	accountChanged bool
}

func (r *steerRPC) initialize(expectedHome string) bool {
	var initialized struct {
		CodexHome string `json:"codexHome"`
	}
	if err := r.request("initialize", map[string]any{
		"clientInfo": map[string]string{"name": "silverwing-supervision", "version": "1.0.0"},
	}, &initialized); err != nil || !sameSteerDirectory(initialized.CodexHome, expectedHome) {
		return false
	}
	return r.socket.sendJSON(map[string]string{"method": "initialized"}) == nil
}

func (r *steerRPC) matchesOwner(expectedHome string, target Target) bool {
	if !r.initialize(expectedHome) {
		return false
	}
	var threadMeta struct {
		Thread struct {
			ID        string `json:"id"`
			Cwd       string `json:"cwd"`
			Ephemeral bool   `json:"ephemeral"`
			Status    struct {
				Type        string   `json:"type"`
				ActiveFlags []string `json:"activeFlags"`
			} `json:"status"`
		} `json:"thread"`
	}
	if err := r.request("thread/read", map[string]any{
		"threadId": target.ThreadID, "includeTurns": false,
	}, &threadMeta); err != nil {
		return false
	}
	thread := threadMeta.Thread
	if !strings.EqualFold(thread.ID, target.ThreadID) || !sameSteerDirectory(thread.Cwd, target.Cwd) ||
		thread.Ephemeral || thread.Status.Type != "active" || len(thread.Status.ActiveFlags) != 0 {
		return false
	}
	var turns struct {
		Data []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := r.request("thread/turns/list", map[string]any{
		"threadId": target.ThreadID, "limit": 1, "sortDirection": "desc", "itemsView": "notLoaded",
	}, &turns); err != nil || len(turns.Data) != 1 || turns.Data[0].ID != target.TurnID || turns.Data[0].Status != "inProgress" {
		return false
	}
	var account map[string]any
	r.accountChanged = false
	return r.request("account/read", map[string]bool{"refreshToken": false}, &account) == nil &&
		!r.accountChanged && AccountID(account) == target.Account
}

func (r *steerRPC) request(method string, params, result any) error {
	r.nextID++
	if err := r.socket.sendJSON(map[string]any{"id": r.nextID, "method": method, "params": params}); err != nil {
		return err
	}
	for range 128 {
		reply, err := r.socket.readMessage()
		if err != nil {
			return err
		}
		var envelope struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(reply, &envelope); err != nil {
			return err
		}
		if len(envelope.ID) == 0 && envelope.Method == "account/updated" {
			r.accountChanged = true
		}
		var id int
		if envelope.Method != "" || json.Unmarshal(envelope.ID, &id) != nil || id != r.nextID {
			continue
		}
		if len(envelope.Error) != 0 || len(envelope.Result) == 0 {
			return errSteerProtocol
		}
		return json.Unmarshal(envelope.Result, result)
	}
	return errSteerProtocol
}

func sameSteerDirectory(a, b string) bool {
	if !filepath.IsAbs(a) || !filepath.IsAbs(b) {
		return false
	}
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && infoA.IsDir() && infoB.IsDir() && os.SameFile(infoA, infoB)
}
