package supervision

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"silverwing-go/internal/storage"
)

// No HTTP surface or persistent server. The transient local capability is
// rotated on each open. Both ends prove possession before exchanging events.
const endpointFile = "silverwing-review.endpoint"

type endpoint struct {
	Port int
	Key  string
}

func proof(key, nonce string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(nonce))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Service) listen(ctx context.Context) (func(), error) {
	if !filepath.IsAbs(s.opts.CodexHome) || s.opts.Resolve == nil {
		return nil, ErrUnavailable
	}
	file := filepath.Join(s.opts.CodexHome, endpointFile)
	unlock, err := storage.AcquireLock(file + ".lock")
	if err != nil {
		return nil, errors.New("无法启动独立监督，请确认其他 Silverwing 窗口没有启用此功能")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		unlock()
		return nil, err
	}
	ep := endpoint{ln.Addr().(*net.TCPAddr).Port, rand.Text()}
	data, _ := json.Marshal(ep)
	if err := storage.WriteFileAtomic(file, data, 0600); err != nil {
		ln.Close()
		unlock()
		return nil, err
	}
	go func() {
		slots := make(chan struct{}, 32)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				go func() {
					defer func() { <-slots }()
					defer conn.Close()
					stop := context.AfterFunc(ctx, func() { conn.Close() })
					defer stop()
					s.serve(ctx, ep, conn)
				}()
			default:
				conn.Close()
			}
		}
	}()
	return func() { ln.Close(); _ = os.Remove(file); unlock() }, nil
}

func (s *Service) serve(ctx context.Context, ep endpoint, conn net.Conn) {
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	// The authenticated event may contain the full UserPromptSubmit text.
	dec := json.NewDecoder(io.LimitReader(conn, maxHookEventBytes+4096))
	enc := json.NewEncoder(conn)
	var client, signature string
	if dec.Decode(&client) != nil || len(client) > 64 {
		return
	}
	server := rand.Text()
	if enc.Encode([2]string{server, proof(ep.Key, "S"+client)}) != nil || dec.Decode(&signature) != nil ||
		!hmac.Equal([]byte(signature), []byte(proof(ep.Key, "C"+server))) {
		return
	}
	_ = conn.SetDeadline(time.Now().Add(34 * time.Second))
	var event Event
	if dec.Decode(&event) != nil || ctx.Err() != nil {
		return
	}
	// Do not allow a previous window's accepted connection into a new generation.
	reply := s.handle(ctx, event)
	if ctx.Err() == nil {
		_ = enc.Encode(reply)
	}
}

// HookClient has no dependency on the desktop lifecycle and never starts it.
// No file looking up a transcript is ever opened on behalf of a hook.
func HookClient(home string, in io.Reader) string {
	data, err := os.ReadFile(filepath.Join(home, endpointFile))
	var ep endpoint
	if err != nil || len(data) > 256 || json.Unmarshal(data, &ep) != nil || len(ep.Key) < 24 || ep.Port < 1 || ep.Port > 65535 {
		return "{}"
	}
	conn, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(ep.Port)), 300*time.Millisecond)
	if err != nil {
		return "{}"
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	enc := json.NewEncoder(conn)
	enc.SetEscapeHTML(false)
	dec := json.NewDecoder(io.LimitReader(conn, 32<<10))
	nonce := rand.Text()
	var resp [2]string
	if enc.Encode(nonce) != nil || dec.Decode(&resp) != nil || !hmac.Equal([]byte(resp[1]), []byte(proof(ep.Key, "S"+nonce))) ||
		enc.Encode(proof(ep.Key, "C"+resp[0])) != nil {
		return "{}"
	}
	_ = conn.SetDeadline(time.Now().Add(34 * time.Second))
	e, ok := readEvent(in)
	if !ok || enc.Encode(e) != nil {
		return "{}"
	}
	var prompt string
	if dec.Decode(&prompt) != nil || prompt == "" {
		return "{}"
	}
	var output any
	switch e.Kind {
	case "Stop":
		output = map[string]string{"decision": "block", "reason": prompt}
	case "PostToolUse":
		output = map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "PostToolUse", "additionalContext": prompt}}
	default:
		return "{}"
	}
	encoded, _ := json.Marshal(output)
	return string(encoded)
}

func DesktopHome() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".codex")
}

func RunHook() {
	// This helper is also invoked for unrelated chats. Never emit a diagnosis
	// or untrusted text to stderr where another hook could interpret it.
	fmt.Fprintln(os.Stdout, HookClient(DesktopHome(), os.Stdin))
}
