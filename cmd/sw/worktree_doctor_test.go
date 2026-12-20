package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

type doctorReply struct {
	Task      string
	Archived  bool
	Pending   []struct{ ID string }
	Worktrees []struct {
		Path, Branch string
		Changes      []struct{ Path, Status string }
		Status       struct {
			State   string
			Actual  string `json:"actual_branch"`
			Changed *int   `json:"changed_files"`
		}
		Diagnosis struct {
			CanEdit       bool `json:"can_edit"`
			Issue, Advice string
			Conflicts     []string
		}
	}
}

func TestWorktreeDoctorChangesOnlyWhenRequested(t *testing.T) {
	f := newCLIFixture(t, true)
	t.Chdir(f.taskDir)
	root := filepath.Join(f.taskDir, "svc-primary")
	writeFixtureFile(t, filepath.Join(root, "base.txt"), "secret contents")
	writeFixtureFile(t, filepath.Join(root, "新 文档.txt"), "secret contents")
	f.gitRun(t, root, "add", "base.txt")
	args := []string{"worktree", "doctor", "--service", "svc"}
	brief := taskJSON[doctorReply](t, f.confDir, args...)
	if len(brief.Worktrees) != 2 || brief.Worktrees[0].Changes != nil || brief.Worktrees[1].Changes != nil {
		t.Fatal(brief)
	}
	args = append(args, "--changes")
	r := taskJSON[doctorReply](t, f.confDir, args...)
	if len(r.Worktrees) != 2 || r.Worktrees[0].Path != root || len(r.Worktrees[0].Changes) != 2 || r.Worktrees[1].Changes == nil || len(r.Worktrees[1].Changes) != 0 {
		t.Fatal(r)
	}
	files := map[string]string{}
	for _, f := range r.Worktrees[0].Changes {
		files[f.Path] = f.Status
	}
	if files["base.txt"] != "modified" || files["新 文档.txt"] != "untracked" {
		t.Fatal(files)
	}
	text := taskCLI(t, f.confDir, 0, args...)
	if !strings.Contains(text, "新 文档.txt") || strings.Contains(text, "secret contents") {
		t.Fatal(text)
	}
	taskCLI(t, f.confDir, exitUsage, "worktree", "status", "--changes")
}

func TestWorktreeDoctorScopesPendingAndRejectsArchivedOrMissing(t *testing.T) {
	f := newCLIFixture(t, true)
	t.Chdir(f.taskDir)
	store := storage.NewProfileManifestStore(storage.NewPaths(f.confDir))
	m, err := store.Load(f.taskDir)
	if err != nil {
		t.Fatal(err)
	}
	m.Services = m.Services[:1]
	save := func() {
		t.Helper()
		if err := store.Save(f.taskDir, m); err != nil {
			t.Fatal(err)
		}
	}
	save()
	taskCLI(t, f.confDir, 0, "worktree", "request", "--service", "independent")
	doctor := func(selector string) doctorReply {
		t.Helper()
		return taskJSON[doctorReply](t, f.confDir, "worktree", "doctor", "--service", selector)
	}
	if r := doctor("svc"); len(r.Pending) != 0 || len(r.Worktrees) != 1 || !r.Worktrees[0].Diagnosis.CanEdit {
		t.Fatalf("unrelated pending service: %+v", r)
	}
	if r := doctor("independent"); len(r.Pending) != 1 || len(r.Worktrees) != 0 {
		t.Fatalf("pending proposal must not be editable: %+v", r)
	}
	m.LifecycleStatus = domain.TaskArchived
	save()
	if r := doctor("svc"); !r.Archived || r.Worktrees[0].Diagnosis.CanEdit || r.Worktrees[0].Diagnosis.Issue != "ARCHIVED" {
		t.Fatal(r)
	}
	m.LifecycleStatus = domain.TaskActive
	m.Services[0].WorktreePath = filepath.Join(f.taskDir, "missing")
	save()
	if w := doctor("svc").Worktrees[0]; w.Diagnosis.CanEdit || w.Status.Changed != nil || w.Diagnosis.Issue != "MISSING" {
		t.Fatal(w)
	}
}

func TestWorktreeDoctorReportsConflictsAndUnfinishedMerge(t *testing.T) {
	f := newCLIFixture(t, false)
	dir := filepath.Join(f.taskDir, "svc-primary")
	t.Chdir(dir)
	merge := exec.Command(f.git, "-C", dir, "merge", "--no-edit", "staging")
	if data, err := merge.CombinedOutput(); err == nil || f.gitRun(t, dir, "diff", "--name-only", "--diff-filter=U") != "base.txt" {
		t.Fatalf("expected local conflict: %v %s", err, data)
	}
	check := func(wantIssue string, conflicts int) {
		t.Helper()
		w := taskJSON[doctorReply](t, f.confDir, "worktree", "doctor").Worktrees[0]
		if w.Diagnosis.CanEdit || w.Diagnosis.Issue != wantIssue || len(w.Diagnosis.Conflicts) != conflicts || w.Status.Actual != "feature/primary" || w.Status.Changed == nil || *w.Status.Changed != 1 {
			t.Fatalf("missing merge details: %+v", w)
		}
		if conflicts > 0 && w.Diagnosis.Conflicts[0] != "base.txt" {
			t.Fatal(w)
		}
	}
	check("CONFLICT", 1)
	if f.gitRun(t, dir, "diff", "--name-only", "--diff-filter=U") != "base.txt" {
		t.Fatal("doctor changed conflict state")
	}
	writeFixtureFile(t, filepath.Join(dir, "base.txt"), "resolved\n")
	f.gitRun(t, dir, "add", "base.txt")
	check("OPERATION_IN_PROGRESS", 0)
}

func TestWorktreeDoctorSeparatesDirtyFromWrongBranch(t *testing.T) {
	f := newCLIFixture(t, true)
	t.Chdir(f.taskDir)
	primary, extra := filepath.Join(f.taskDir, "svc-primary"), filepath.Join(f.taskDir, "svc-extra")
	edit := filepath.Join(primary, "用户改动.txt")
	writeFixtureFile(t, edit, "保持原样")
	f.gitRun(t, extra, "switch", "-c", "unexpected")
	report := taskJSON[doctorReply](t, f.confDir, "worktree", "doctor", "--service", "svc")
	if len(report.Worktrees) != 2 || report.Task != filepath.Base(f.taskDir) {
		t.Fatalf("service scope: %+v", report)
	}
	a, b := report.Worktrees[0], report.Worktrees[1]
	if !a.Diagnosis.CanEdit || a.Diagnosis.Advice == "" || a.Status.Changed == nil || *a.Status.Changed != 1 || a.Status.Actual != a.Branch || a.Path != primary {
		t.Fatalf("unexpected dirty diagnosis: %+v", a)
	}
	if b.Diagnosis.CanEdit || b.Diagnosis.Issue != "BRANCH_MISMATCH" || b.Diagnosis.Advice == "" || b.Status.Actual != "unexpected" || b.Branch != "feature/extra" {
		t.Fatalf("unexpected mismatch diagnosis: %+v", b)
	}
	text := taskCLI(t, f.confDir, 0, "worktree", "doctor", "--service", "svc:extra")
	if !strings.Contains(text, "不可改") || !strings.Contains(text, "unexpected") || strings.Contains(text, primary) {
		t.Fatal(text)
	}
	if data, err := os.ReadFile(edit); err != nil || string(data) != "保持原样" || f.gitRun(t, extra, "branch", "--show-current") != "unexpected" {
		t.Fatal("doctor must only inspect local Git state")
	}
}
