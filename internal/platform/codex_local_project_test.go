package platform

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"silverwing-go/internal/storage"
)

func TestEnsureCodexLocalProjectWaitsForRegistration(t *testing.T) {
	home := t.TempDir()
	cwd := filepath.Join(t.TempDir(), "需求 & 工作区")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	activated := make(chan string, 2)
	svc := NewServiceWithCodexURIOpener(storage.NewPaths(t.TempDir()), nil, nil, func(_ context.Context, link string) error {
		activated <- link
		return nil
	})
	registration := make(chan error, 1)
	go func() { registration <- svc.ensureCodexLocalProject(ctx, home, cwd) }()
	var opened string
	select {
	case opened = <-activated:
	case err := <-registration:
		t.Fatalf("returned without requesting registration: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-registration:
		t.Fatalf("returned before the project was registered: %v", err)
	default:
	}
	writeCodexProjectSnapshot(t, home, cwd)
	if err := <-registration; err != nil {
		t.Fatal(err)
	}
	link, err := url.Parse(opened)
	if err != nil || link.Scheme != "codex" || link.Host != "threads" || link.Path != "/new" ||
		len(link.Query()) != 1 || link.Query().Get("path") != cwd {
		t.Fatalf("unexpected project registration link %q: %v", opened, err)
	}
	if err := svc.ensureCodexLocalProject(ctx, home, cwd); err != nil || len(activated) != 0 {
		t.Fatalf("existing project opened registration again: %v", err)
	}
}

func TestEnsureCodexLocalProjectRejectsMissingRegistration(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	writeCodexProjectSnapshot(t, home, filepath.Dir(cwd))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc := NewServiceWithCodexURIOpener(storage.NewPaths(t.TempDir()), nil, nil, func(context.Context, string) error {
		cancel()
		return nil
	})
	if err := svc.ensureCodexLocalProject(ctx, home, cwd); !errors.Is(err, context.Canceled) {
		t.Fatalf("ancestor folder or cancelled activation counted as registration: %v", err)
	}
}

func writeCodexProjectSnapshot(t *testing.T, home string, roots ...string) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"local-projects": map[string]any{
		"project-id": map[string]any{"rootPaths": roots},
	}})
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(home, "state.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(home, ".codex-global-state.json")); err != nil {
		t.Fatal(err)
	}
}
