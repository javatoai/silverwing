package supervision

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"
	"silverwing-go/internal/storage"
)

func TestCheckWakeConnectionNeverTouchesTurns(t *testing.T) {
	home, err := os.MkdirTemp("", "sw-p-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	opts := loopOptions(t)
	opts.CodexHome = home
	s := New(opts)
	defer s.Close()
	ctx := context.Background()
	if !errors.Is(s.CheckWakeConnection(ctx), ErrUnavailable) {
		t.Fatal("disabled check")
	}
	if err = s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(s.CheckWakeConnection(ctx), ErrSteerUnavailable) {
		t.Fatal("accepted missing socket")
	}
	id := "0123456789abcdef01234567"
	marker := filepath.Join(home, "silverwing-desktop.link")
	unlock, err := storage.AcquireLock(marker + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err = os.WriteFile(marker, []byte(id), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "sw-control")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(dir, id+".sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var correct atomic.Bool
	seen := make(chan []string, 2)
	server := http.Server{Handler: websocket.Server{
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler: func(ws *websocket.Conn) {
			defer ws.Close()
			var methods []string
			defer func() { seen <- methods }()
			for {
				var req struct {
					ID     int    `json:"id"`
					Method string `json:"method"`
				}
				if websocket.JSON.Receive(ws, &req) != nil {
					return
				}
				methods = append(methods, req.Method)
				if req.Method == "initialize" {
					address := dir
					if correct.Load() {
						address = home
					}
					_ = websocket.JSON.Send(ws, map[string]any{"id": req.ID, "result": map[string]any{"codexHome": address}})
				}
			}
		},
	}}
	go server.Serve(listener)
	defer server.Close()
	for _, want := range []bool{false, true} {
		correct.Store(want)
		err = s.CheckWakeConnection(ctx)
		if (err == nil) != want || s.WakeConnected() != want {
			t.Fatal("incorrect handshake status", want, err)
		}
		expected := []string{"initialize"}
		if want {
			expected = append(expected, "initialized")
		}
		select {
		case got := <-seen:
			if !slices.Equal(got, expected) {
				t.Fatal("unexpected check methods", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("missing check")
		}
	}
}

func TestSupervisionHookPassesFullGoalToReview(t *testing.T) {
	goal := "  请验证订单号：12345678901234567890\r\n~~~go\n" + strings.Repeat("x < y && z > 0\n", 5000) + "~~~\n  "
	got := make(chan ReviewInput, 1)
	s := testLoop(t, func(_ context.Context, in ReviewInput) (Verdict, error) {
		got <- in
		return Verdict{Decision: "complete"}, nil
	})
	for _, kind := range []string{"UserPromptSubmit", "Stop"} {
		e := eventFor(s, kind)
		e.Prompt = goal
		e.Summary = "执行完成，token=synthetic-private-value"
		data, _ := json.Marshal(e)
		HookClient(s.opts.CodexHome, bytes.NewReader(data))
	}
	select {
	case in := <-got:
		if in.Goal != goal || strings.Contains(in.Summary, "synthetic-private-value") {
			t.Fatal("incorrect hook boundary")
		}
	default:
		t.Fatal("missing review")
	}
}

func TestProviderSelectionSurvivesRestartAndDiscardsStaleVerdict(t *testing.T) {
	started := make(chan struct{})
	s := testLoop(t, func(ctx context.Context, _ ReviewInput) (Verdict, error) {
		close(started)
		<-ctx.Done()
		return syntheticVerdict("旧模型的建议"), nil
	})
	if s.Provider() != ProviderCodex || s.SetProvider("other") == nil {
		t.Fatal("wrong initial provider")
	}
	runEvent(s, eventFor(s, "UserPromptSubmit"))
	reply := make(chan string, 1)
	go func() { reply <- runEvent(s, eventFor(s, "Stop")) }()
	<-started
	if err := s.SetProvider(ProviderDeepSeek); err != nil {
		t.Fatal(err)
	}
	if result := <-reply; result != "" {
		t.Fatal("delivered old verdict")
	}
	s.Close()
	next := New(s.opts)
	defer next.Close()
	if err := next.Start(); err != nil || next.Provider() != ProviderDeepSeek || !next.Enabled() {
		t.Fatal(err, next.Provider())
	}
	if err := next.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := next.SetProvider(ProviderCodex); err != nil || next.Enabled() {
		t.Fatal("selecting reviewer should not enable supervision")
	}
}
