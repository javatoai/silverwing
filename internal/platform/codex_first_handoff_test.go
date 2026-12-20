package platform

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"silverwing-go/internal/storage"
)

func TestCodexDesktopFirstTurnCommandReusesVerifiedFile(t *testing.T) {
	command := filepath.Join(t.TempDir(), "codex-fixture")
	if err := os.WriteFile(command, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Service{}
	if resolved, err := s.CodexDesktopFirstTurnCommand(t.Context(), command); err != nil || resolved != command {
		t.Fatalf("verified command was not reused: %q, %v", resolved, err)
	}
}

func TestOpenCodexFirstMessageDraftPreservesDirectoryAndMessage(t *testing.T) {
	var opened string
	s := NewServiceWithCodexURIOpener(storage.NewPaths(t.TempDir()), nil, nil, func(_ context.Context, link string) error {
		opened = link
		return nil
	})
	cwd := filepath.Join(t.TempDir(), "需求 & 工作区")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	message := `核对 #1、+号、% 和 "&path=other"` + "\n保留多行和中文"
	if err := s.OpenCodexFirstMessageDraft(context.Background(), cwd, message); err != nil {
		t.Fatal(err)
	}
	uri, err := url.Parse(opened)
	if err != nil || uri.Scheme != "codex" || uri.Host != "threads" || uri.Path != "/new" || uri.Fragment != "" || len(uri.Query()) != 2 || uri.Query().Get("path") != cwd || uri.Query().Get("prompt") != message {
		t.Fatalf("unexpected draft URI %q, %v", opened, err)
	}
	opened = ""
	for _, invalid := range []string{"relative", filepath.Join(cwd, "missing")} {
		if err := s.OpenCodexFirstMessageDraft(context.Background(), invalid, message); err == nil || opened != "" {
			t.Fatalf("invalid directory activated Codex: %q, %v", opened, err)
		}
	}
}

func TestOpenCodexFirstThreadRetainsBindingOnOpenFailure(t *testing.T) {
	const thread = "11111111-2222-3333-4444-555555555555"
	var opened []string
	activationErr := errors.New("desktop rejected the request")
	s := NewServiceWithCodexURIOpener(storage.NewPaths(t.TempDir()), nil, nil, func(_ context.Context, link string) error {
		opened = append(opened, link)
		if len(opened) == 2 {
			return activationErr
		}
		return nil
	})
	ctx, cwd := context.Background(), t.TempDir()
	if err := s.BindCodexFirstThread(ctx, cwd, thread); err != nil {
		t.Fatal(err)
	}
	if err := s.OpenCodexFirstThread(ctx, cwd, thread, true); !errors.Is(err, activationErr) {
		t.Fatalf("activation failure was lost: %v", err)
	}
	if bound, err := s.BoundCodexThread(cwd); err != nil || bound == nil || *bound != thread {
		t.Fatalf("saved binding = %v, %v", bound, err)
	}
	if err := s.OpenCodexFirstThread(ctx, cwd, thread, true); err != nil {
		t.Fatal(err)
	}
	wake, open := "codex://threads/wake/"+thread, "codex://threads/"+thread
	want := []string{wake, open, wake, open}
	if !slices.Equal(opened, want) {
		t.Fatalf("expected two opens of %q, got %q", want, opened)
	}
}

func TestOpenCodexFirstThreadPreservesConcurrentBinding(t *testing.T) {
	const thread = "11111111-2222-3333-4444-555555555555"
	const existing = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	var links []string
	s := NewServiceWithCodexURIOpener(storage.NewPaths(t.TempDir()), nil, nil, func(_ context.Context, link string) error {
		links = append(links, link)
		return nil
	})
	ctx, cwd := context.Background(), t.TempDir()
	if err := s.setCodexBoundThread(cwd, stringPtr(existing)); err != nil {
		t.Fatal(err)
	}
	if err := s.BindCodexFirstThread(ctx, cwd, thread); err == nil {
		t.Fatal("accepted a conflicting binding")
	}
	if err := s.OpenCodexFirstThread(ctx, cwd, thread, true); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(links, []string{"codex://threads/wake/" + thread, "codex://threads/" + thread}) {
		t.Fatalf("reopen navigated to the wrong chat: %v", links)
	}
	if bound, err := s.BoundCodexThread(cwd); err != nil || bound == nil || *bound != existing {
		t.Fatalf("user binding changed: %v, %v", bound, err)
	}
	other := t.TempDir()
	if err := s.OpenCodexFirstThread(ctx, other, "not-a-uuid", true); err == nil {
		t.Fatal("accepted a malformed chat ID")
	}
	if bound, err := s.BoundCodexThread(other); err != nil || bound != nil {
		t.Fatalf("invalid UUID changed a binding: %v, %v", bound, err)
	}
}
