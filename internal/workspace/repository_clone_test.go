package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/domain"
)

func sourceGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

func sourceFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	sourceGit(t, root, "init", "-b", "main")
	sourceGit(t, root, "config", "user.name", "Test")
	sourceGit(t, root, "config", "user.email", "test@example.test")
	sourceGit(t, root, "commit", "--allow-empty", "-m", "seed")
	return root
}

func TestRepositorySourceNormalization(t *testing.T) {
	for _, raw := range []string{"https://secret:password@EXAMPLE.test/Org/Repo.git?token=secret#secret", "git@example.test:org/repo", "ssh://git@example.test:22/org/repo.git/", "https://example.test:443/org/repo"} {
		src, err := ParseRepositorySource(raw)
		if err != nil || src.Key != "example.test/org/repo" || strings.Contains(src.URL, "secret") {
			t.Fatalf("%+v %v", src, err)
		}
	}
	for _, raw := range []string{"https://a/../b", "ssh://a/%2e%2e/b", "https://a/x%2F..%2Fy", "ext::bad", "-oProxyCommand=x:repo", "file:///tmp/repo", "http://a/b", "https://a/x\\y", "git@host:../a"} {
		if _, err := ParseRepositorySource(raw); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestRepositoryDestinationSafety(t *testing.T) {
	for raw, want := range map[string]string{"CON.txt": "_con.txt", "Lpt1": "_lpt1", "my?repo. ": "my_repo", "a:b": "a_b"} {
		if got, e := repositorySegment(raw); e != nil || got != want {
			t.Errorf("%q got %q %v", raw, got, e)
		}
	}
	root := t.TempDir()
	src, _ := ParseRepositorySource("git@host:org/repo")
	dest, err := cloneDestination(root, src)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = cloneDestination(root, src); err == nil {
		t.Fatal("existing directory accepted")
	}
	if err = os.Mkdir(filepath.Join(root, "Other"), 0700); err != nil {
		t.Fatal(err)
	}
	src, _ = ParseRepositorySource("https://other/org/repo")
	if _, err = cloneDestination(root, src); err == nil {
		t.Fatal("case collision")
	}
	if runtime.GOOS != "windows" {
		if err = os.Symlink(t.TempDir(), filepath.Join(root, "alias")); err != nil {
			t.Fatal(err)
		}
		src, _ = ParseRepositorySource("https://alias/org/repo")
		if _, err = cloneDestination(root, src); err == nil {
			t.Fatal("symlink")
		}
	}
}

func TestInspectLocalKinds(t *testing.T) {
	git := NewGitClient(nil, "")
	root := sourceFixture(t)
	linked := filepath.Join(t.TempDir(), "linked")
	sourceGit(t, root, "worktree", "add", "-b", "feature", linked)
	bare := t.TempDir()
	sourceGit(t, bare, "init", "--bare")
	empty := t.TempDir()
	sourceGit(t, empty, "init")
	sub := filepath.Join(root, "sub")
	sourceGit(t, root, "-c", "protocol.file.allow=always", "submodule", "add", sourceFixture(t), "sub")
	for path, kind := range map[string]string{root: "普通仓库", linked: "Linked worktree", bare: "裸仓库", empty: "普通仓库", sub: "子模块"} {
		info, err := git.InspectLocal(t.Context(), path)
		if err != nil || !strings.HasPrefix(info.Kind, kind) || info.Empty != (path == bare || path == empty) {
			t.Errorf("%s: %+v %v", kind, info, err)
		}
	}
}

func TestManagedClonePreservesLocalHistory(t *testing.T) {
	git := NewGitClient(nil, "")
	root := sourceFixture(t)
	sourceGit(t, root, "remote", "add", "origin", "https://token:private@example.test/Team/Project.git")
	sourceGit(t, root, "branch", "side")
	sourceGit(t, root, "tag", "v1")
	sourceGit(t, root, "commit", "--allow-empty", "-m", "local")
	if err := os.WriteFile(filepath.Join(root, "dirty"), []byte("dirty"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := git.InspectLocal(t.Context(), root)
	if err != nil || info.Dirty != 1 {
		t.Fatalf("%+v %v", info, err)
	}
	opt := CloneOptions{Root: t.TempDir(), Local: &info}
	repo, err := git.CloneManaged(t.Context(), opt)
	if err != nil {
		t.Fatal(err)
	}
	if err = git.CheckManaged(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"HEAD", "refs/heads/side", "refs/tags/v1"} {
		if sourceGit(t, root, "rev-parse", ref) != sourceGit(t, repo.RootPath, "rev-parse", ref) {
			t.Fatal(ref)
		}
	}
	if _, err = os.Stat(filepath.Join(repo.RootPath, "dirty")); !os.IsNotExist(err) {
		t.Fatal("dirty file copied")
	}
	if got := sourceGit(t, repo.RootPath, "config", "remote.origin.url"); got != "https://example.test/Team/Project.git" {
		t.Fatal(got)
	}
	if _, err = git.CloneManaged(t.Context(), opt); err == nil {
		t.Fatal("overwrite")
	}
	repo.Direct = true
	if git.CheckManaged(t.Context(), repo) == nil {
		t.Fatal("direct removal allowed")
	}
}

func TestManagedCloneCancelAndFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	root := t.TempDir()
	fake := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(fake, []byte(`#!/bin/sh
case "$*" in
 *clone*) echo "remote: 12%" >&2; sleep 60 & wait ;;
 *) exit 0 ;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	git := NewGitClient(nil, fake)
	src, _ := ParseRepositorySource("https://host/org/repo")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	seen := false
	_, err := git.CloneManaged(ctx, CloneOptions{Root: root, Source: src, Progress: func(s string) {
		if strings.Contains(s, "12%") {
			seen = true
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) || !seen {
		t.Fatalf("%v, progress %v", err, seen)
	}
	files, e := os.ReadDir(filepath.Join(root, "host", "org"))
	if e != nil || len(files) != 0 {
		t.Fatalf("leaked %v %v", files, e)
	}
	for raw, hint := range map[string]string{"authentication failed": "凭据", "proxy error": "代理", "SSL certificate": "证书"} {
		err := cloneFailure(raw + " secret")
		if strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), hint) {
			t.Error(err)
		}
	}
}

func TestManagedCloneLFSPreflightAndSkip(t *testing.T) {
	root := sourceFixture(t)
	sourceGit(t, root, "remote", "add", "origin", "https://example.test/team/lfs.git")
	if err := os.WriteFile(filepath.Join(root, ".gitattributes"), []byte("*.bin filter=lfs diff=lfs merge=lfs -text\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sourceGit(t, root, "add", ".gitattributes")
	sourceGit(t, root, "commit", "-m", "lfs")
	git := NewGitClient(nil, "")
	local, err := git.InspectLocal(t.Context(), root)
	if err != nil || !local.UsesLFS {
		t.Fatal(local.LFS, err)
	}
	opt := CloneOptions{Root: t.TempDir(), Local: &local}
	if strings.Contains(local.LFS, "未安装") {
		if _, err = git.CloneManaged(t.Context(), opt); err == nil || !strings.Contains(err.Error(), "LFS") {
			t.Fatal(err)
		}
	}
	opt.SkipLFS = true
	if _, err = git.CloneManaged(t.Context(), opt); err != nil {
		t.Fatal(err)
	}
}

func TestDirectWorktreeIdentity(t *testing.T) {
	root := sourceFixture(t)
	target := filepath.Join(t.TempDir(), "task")
	sourceGit(t, root, "worktree", "add", "-b", "task", target)
	identity, err := directWorktreeIdentity(target)
	if err != nil {
		t.Fatal(err)
	}
	ws := domain.ServiceWorkspace{DirectWorktreeIdentity: identity}
	if err = requireDirectWorktree(ws, target, root); err != nil {
		t.Fatal(err)
	}
	sourceGit(t, root, "worktree", "move", target, target+"-old")
	sourceGit(t, root, "worktree", "add", "-b", "replacement", target)
	if requireDirectWorktree(ws, target, root) == nil {
		t.Fatal("replacement accepted")
	}
	if err = NewGitClient(nil, "").RemoveWorktree(target, target, true); err == nil {
		t.Fatal("original removed")
	}
}

// Exercise the network URL path without contacting a server. Git's system
// URL rewrite is confined to this test and only file transport is allowed.
func TestManagedURLCloneUsesGitConfiguration(t *testing.T) {
	root := sourceFixture(t)
	config := filepath.Join(t.TempDir(), "gitconfig")
	sourceGit(t, root, "config", "--file", config, "url."+root+".insteadOf", "https://host/owner/project.git")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GIT_DIR", filepath.Join(root, ".git"))
	t.Setenv("GIT_WORK_TREE", root)
	src, err := ParseRepositorySource("https://user:secret@host/owner/project.git?token=abc")
	if err != nil {
		t.Fatal(err)
	}
	git := NewGitClient(nil, "")
	repo, err := git.CloneManaged(t.Context(), CloneOptions{Source: src, Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if repo.OriginURL == nil || *repo.OriginURL != "https://host/owner/project.git" {
		t.Fatal("incorrect origin")
	}
	data, err := os.ReadFile(filepath.Join(repo.GitCommonDirectory, "config"))
	if err != nil || strings.Contains(string(data), "secret") || strings.Contains(string(data), "token=") {
		t.Fatal("invalid managed Git config")
	}
}

func TestGitLabSubgroupDestination(t *testing.T) {
	root := t.TempDir()
	raw := "https://Lab.test/Team/CON/Tools/Proj.git"
	key := RepositoryKey(domain.RepositoryConfig{OriginURL: &raw})
	if key != "lab.test/team/con/tools/proj" {
		t.Fatal(key)
	}
	src, err := ParseRepositorySource("git@lab.test:team/con/tools/proj")
	if err != nil || src.Key != key {
		t.Fatal(src, err)
	}
	dest, err := cloneDestination(root, src)
	resolved, _ := filepath.EvalSymlinks(root)
	if err != nil || dest != filepath.Join(resolved, "lab.test", "team", "_con", "tools", "proj") {
		t.Fatal(dest, err)
	}
	if err = os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	alias, err := ParseRepositorySource("git@lab.test:team/_con/tools/proj")
	if err != nil || alias.Key == key {
		t.Fatal(alias, err)
	}
	if _, err = cloneDestination(root, alias); err == nil {
		t.Fatal("sanitized path collision accepted")
	}
	other, err := ParseRepositorySource("git@lab.test:team/con/other/proj")
	if err != nil || other.Key == key {
		t.Fatal(other, err)
	}
	if d, e := cloneDestination(root, other); e != nil || d == dest {
		t.Fatal(d, e)
	}
	if _, err = ParseRepositorySource("https://lab.test/team/sub/%2e%2e/proj"); err == nil {
		t.Fatal("subgroup traversal accepted")
	}
}
