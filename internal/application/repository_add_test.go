package application

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
)

func TestAddRepositoryLifecycle(t *testing.T) {
	app, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	_, err = app.Config.Update(func(c domain.AppConfig) (domain.AppConfig, error) { c.ManagedRepositoryRoot = root; return c, nil })
	if err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", source}, args...)...)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, out)
		}
	}
	git("init", "-b", "main")
	git("remote", "add", "origin", "https://secret@host/org/repo.git")
	add := func(payload map[string]any) RepositoryBatchResult {
		result, e := app.Dispatch(t.Context(), Action{Kind: "service.add-repositories", Payload: payload})
		if e != nil {
			t.Fatal(e)
		}
		return result.Data.(RepositoryBatchResult)
	}
	local := map[string]any{"paths": []string{source}}
	result := add(local)
	if len(result.Added) != 1 || len(result.Config.Repositories) != 1 || len(result.Config.Services) != 1 {
		t.Fatal(result.Skipped)
	}
	repo := result.Config.Repositories[0]
	id := result.Config.Services[0].ID
	if repo.RootPath != filepath.Join(root, "host", "org", "repo") || repo.ManagedFingerprint == "" || repo.Direct {
		t.Fatal(repo)
	}
	if got := add(map[string]any{"url": "git@HOST:org/repo"}); got.ExistingService != id || len(got.Added) != 0 {
		t.Fatal(got.Skipped)
	}
	for _, name := range []string{"workspace.json", "services.json"} {
		data, e := os.ReadFile(filepath.Join(app.Paths.Config, name))
		if e != nil || strings.Contains(string(data), "secret") {
			t.Fatal(name, e)
		}
	}
	remove := func(deleteManaged bool) error {
		_, e := app.Dispatch(t.Context(), Action{Kind: "service.remove", ServiceID: id, Payload: map[string]any{"deleteManaged": deleteManaged}})
		return e
	}
	if err = remove(true); err != nil {
		t.Fatal(err)
	}
	if _, e := os.Stat(repo.RootPath); !os.IsNotExist(e) {
		t.Fatal("managed clone retained")
	}
	git("remote", "remove", "origin")
	result = add(local)
	if !result.Config.Repositories[0].Direct {
		t.Fatal("missing local-only flag")
	}
	id = result.Config.Services[0].ID
	if remove(true) == nil {
		t.Fatal("direct delete accepted")
	}
	if err = remove(false); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(source, ".git")); err != nil {
		t.Fatal(err)
	}
}

func TestGitHubRepositoryPage(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(`#!/bin/sh
case "$*" in
 "api --hostname github.com user/repos?"*organization_member*"page=2") echo '[{"full_name":"org/project","clone_url":"https://github.com/org/project.git"}]' ;;
 *) exit 1 ;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	app, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	result, err := app.Dispatch(t.Context(), Action{Kind: "repository.github", Payload: map[string]any{"page": 2}})
	if err != nil {
		t.Fatal(err)
	}
	items := result.Data.([]GitHubRepository)
	if len(items) != 1 || items[0].Name != "org/project" {
		t.Fatal(items)
	}
}
