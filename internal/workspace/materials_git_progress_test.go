package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
)

func TestMaterialsGitKeepsLegacyProgressLocal(t *testing.T) {
	for _, kind := range []string{"managed", "whole"} {
		t.Run(kind, func(t *testing.T) {
			f := newMaterialsGitFixture(t, true)
			scope := f.scope
			if kind == "managed" {
				scope = managedDocumentsTestScope(f, domain.TaskMaterialsRepositoryRole, "master")
				scope.Subdirectory = "研发"
			}
			sync := func() { syncManagedDocumentsTest(t, f, scope) }
			sync()
			const base = "requirements/2026/123-需求/"
			const private = base + "研发/任务进展.json"
			const tracked = base + "研发/remote.md"
			ordinary := []string{tracked, base + "研发/process.json", base + "temp/任务进展.json", base + "产品/任务进展.json", base + "研发/附件/任务进展.json", "requirements/2026/1demo-其他/研发/任务进展.json"}
			for _, name := range ordinary {
				materialsGitTestFile(t, scope.Root, name, "ordinary")
			}
			materialsGitTestFile(t, scope.Root, private, "local")
			sync()
			if paths := materialsGitTestRun(t, f.remote, "ls-tree", "-r", "--name-only", "master", "--", private); paths != "" {
				t.Fatalf("progress leaked to remote: %s", paths)
			}
			if got, err := os.ReadFile(filepath.Join(scope.Root, private)); err != nil || string(got) != "local" {
				t.Fatal("lost local progress", err)
			}
			for _, name := range ordinary {
				if got := materialsGitTestRun(t, f.remote, "show", "master:"+name); got != "ordinary" {
					t.Fatal(name, got)
				}
			}
			head := materialsGitTestRun(t, f.remote, "rev-parse", "master")
			sync()
			if after := materialsGitTestRun(t, f.remote, "rev-parse", "master"); head != after {
				t.Fatal("journal-only change created commit")
			}
			materialsGitTestRun(t, scope.Root, "add", "--", private)
			blocked := func() {
				status, err := f.service.Sync(context.Background(), scope, true, nil)
				if err == nil || !strings.Contains(err.Error(), "进展") || !status.Paused {
					t.Fatalf("private progress should stop upload %v %+v", err, status)
				}
				if after := materialsGitTestRun(t, f.remote, "rev-parse", "master"); head != after {
					t.Fatal("unexpected remote mutation")
				}
			}
			blocked()
			if got := materialsGitTestRun(t, scope.Root, "show", ":"+private); got != "local" {
				t.Fatal("index altered", got)
			}
			materialsGitTestRun(t, scope.Root, "commit", "-m", "local journal")
			materialsGitTestRun(t, scope.Root, "rm", "--", private)
			materialsGitTestRun(t, scope.Root, "commit", "-m", "remove local journal")
			blocked()
		})
	}
}
