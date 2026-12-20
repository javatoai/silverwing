package application

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func gitlabFixture(t *testing.T) *App {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
[ "$GLAB_NO_PROMPT" = 1 ] && [ -z "$GLAB_DEBUG_HTTP$GITLAB_TOKEN" ] || exit 2
case "$*" in
 "auth status --all --output json")
 echo '{"hosts":[{"host":"lab.test:8443"},{"host":"gitlab.com"},{"host":"bad@host"}]}'
 exit 1 ;;
 "api --hostname gitlab.com user"|"api --hostname lab.test:8443 user") echo '{"id":12}' ;;
 "api --hostname gitlab.com projects?membership=true&order_by=id&page=1&per_page=50&sort=desc") echo '[]' ;;
 "api --hostname lab.test:8443 projects?membership=true&order_by=id&page="[12]"&per_page=50&search=a%26b+%2B&sort=desc")
 echo '[{"path_with_namespace":"group/sub/project","http_url_to_repo":"https://secret@lab.test:8443/group/sub/project.git?token=secret","ssh_url_to_repo":"git@lab.test:group/sub/project.git"},{"path_with_namespace":"group/sub/ssh","ssh_url_to_repo":"ssh://git@lab.test:2222/group/sub/ssh.git"}]' ;;
 "api --hostname bad.test user") echo '{"id":1}' ;;
 "api --hostname bad.test projects?"*) echo 'not json secret' ;;
 *) echo "$FAILURE secret" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "glab"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("GLAB_DEBUG_HTTP", "1")
	t.Setenv("GITLAB_TOKEN", "secret")
	app, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cmd, _, err := app.repositoryCLI(t.Context(), "glab", "GitLab CLI")
	if err != nil || cmd != filepath.Join(dir, "glab") {
		t.Fatalf("expected mock glab, got %q: %v", cmd, err)
	}
	return app
}

func TestGitLabMissingCLI(t *testing.T) {
	app := gitlabFixture(t)
	_, _, err := app.repositoryCLI(t.Context(), "glab-not-installed-for-test", "GitLab CLI")
	if err == nil || !strings.Contains(err.Error(), "PATH") || !strings.Contains(err.Error(), "Git URL") {
		t.Fatal(err)
	}
}

func TestGitLabRepositories(t *testing.T) {
	app := gitlabFixture(t)
	r, err := app.Dispatch(t.Context(), Action{Kind: "repository.gitlab-hosts"})
	if err != nil || !slices.Equal(r.Data.([]string), []string{"gitlab.com", "lab.test:8443"}) {
		t.Fatal(r.Data, err)
	}
	r, err = app.Dispatch(t.Context(), Action{Kind: "repository.gitlab"})
	if err != nil || len(r.Data.(GitLabPage).Projects) != 0 {
		t.Fatal(r.Data, err)
	}
	for _, n := range []int{1, 2} {
		r, err = app.Dispatch(t.Context(), Action{Kind: "repository.gitlab", Payload: map[string]any{"host": " LAB.test:8443 ", "search": "a&b +", "page": n}})
		if err != nil {
			t.Fatal(err)
		}
		page := r.Data.(GitLabPage)
		if page.Host != "lab.test:8443" || page.Page != n || page.Search != "a&b +" || len(page.Projects) != 2 {
			t.Fatal(page)
		}
		if page.Projects[0] != (GitLabProject{Name: "group/sub/project", HTTPS: "https://lab.test:8443/group/sub/project.git", SSH: "git@lab.test:group/sub/project.git"}) || page.Projects[1].SSH != "ssh://git@lab.test:2222/group/sub/ssh.git" {
			t.Fatal(page)
		}
	}
}

func TestGitLabFailures(t *testing.T) {
	app := gitlabFixture(t)
	for _, tc := range []struct{ host, detail, want string }{
		{"lab.test", "401 Unauthorized", "glab auth login --hostname lab.test"},
		{"lab.test", "403 Forbidden", "权限不足"},
		{"lab.test", "dial tcp: lookup lab.test: no such host", "DNS"},
		{"bad.test", "", "JSON"},
		{"--help", "", "主机名"},
		{"user:secret@host", "", "主机名"},
	} {
		t.Setenv("FAILURE", tc.detail)
		_, err := app.Dispatch(t.Context(), Action{Kind: "repository.gitlab", Payload: map[string]any{"host": tc.host}})
		if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: %v", tc, err)
		}
	}
}
