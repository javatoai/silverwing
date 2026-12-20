package application

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/documents"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/taskprogress"
)

func TestTaskProgressHiddenOnlyInOwnMaterials(t *testing.T) {
	a, scope, dir := annualApplicationFixture(t)
	path := filepath.Join(scope.Owned, "任务进展.json")
	write := func(c taskprogress.Change) string {
		t.Helper()
		v, err := a.TaskProgress(t.Context(), TaskProgressRequest{Location: TaskLocation{TaskID: "task"}, Change: &c})
		if err != nil || v.Storage != "local" {
			t.Fatalf("write via CLI: %v %+v", err, v)
		}
		return v.Recorded.ID
	}
	write(taskprogress.Change{Kind: taskprogress.Update, Stage: "开发", Summary: "已完成基础改造", Next: "联调"})
	write(taskprogress.Change{Kind: taskprogress.Blocker, Text: "等待测试环境"})
	id := write(taskprogress.Change{Kind: taskprogress.Decision, Text: "原方案"})
	write(taskprogress.Change{Kind: taskprogress.Correct, Supersedes: id, Text: "新方案"})
	raw, err := os.ReadFile(filepath.Join(dir, "process.json"))
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) documents.Content {
		t.Helper()
		r, err := a.Dispatch(t.Context(), Action{TaskID: "task", Kind: "document.read", Path: name})
		if err != nil {
			t.Fatal(err)
		}
		return r.Data.(documents.Content)
	}
	v, err := a.TaskProgress(t.Context(), TaskProgressRequest{Location: TaskLocation{TaskID: "task"}, Full: true})
	if err != nil || v.View == nil || v.Stage != "开发" || len(v.History) != 4 {
		t.Fatalf("missing progress: %+v %v", v, err)
	}
	for _, text := range []string{"开发", "已完成基础改造", "联调", "等待测试环境", "新方案", "已被修正"} {
		if !strings.Contains(v.ReadingText(), text) {
			t.Errorf("missing %q in %s", text, v.ReadingText())
		}
	}
	// A tracked legacy journal can remain on disk. The browser must not
	// restore a stale selection, expose a preview or return full-text hits.
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"document.read", "document.save", "document.draft", "document.rename"} {
		if _, err := a.Dispatch(t.Context(), Action{TaskID: "task", Kind: kind, Path: path, Text: "{}", Payload: map[string]any{"overwrite": true, "name": "other.json"}}); err == nil {
			t.Fatalf("allowed %s", kind)
		}
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, after) {
		t.Fatal("journal changed")
	}
	for _, name := range []string{filepath.Join(scope.Temporary, "任务进展.json"), filepath.Join(scope.Owned, "process.json"), filepath.Join(scope.Owned, "other.json")} {
		if err := os.WriteFile(name, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		if c := read(name); c.Kind != "json" || c.ReadOnly {
			t.Fatalf("ordinary JSON: %+v", c)
		}
	}
	r, err := a.Dispatch(t.Context(), Action{TaskID: "task", Kind: "document.list"})
	if err != nil {
		t.Fatal(err)
	}
	entries := r.Data.([]documents.Entry)
	found := 0
	for _, d := range entries {
		for _, file := range d.Children {
			if file.Path == path {
				t.Fatal("legacy file visible")
			}
			if file.Name == "process.json" || file.Name == "任务进展.json" {
				found++
			}
		}
	}
	if found != 2 {
		t.Fatal("ordinary file hidden", entries)
	}
	search, err := a.Dispatch(t.Context(), Action{TaskID: "task", Kind: "document.search", Payload: map[string]any{"query": "已完成基础改造"}})
	if err != nil || len(search.Data.(documents.SearchResult).Hits) != 0 {
		t.Fatal("legacy progress was searchable", err)
	}
}

func TestTaskProgressDesktopImport(t *testing.T) {
	for _, state := range []string{"untracked", "tracked", "conflict", "damaged", "backup-failed", "shared", "tracked-local"} {
		t.Run(state, func(t *testing.T) {
			a, err := OpenDesktop(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			cfg := domain.DefaultAppConfig()
			rootDir, role := t.TempDir(), "研发"
			cfg.TaskRoot, cfg.RequirementMaterialsSubdirectory = &rootDir, &role
			if err := a.Config.Save(cfg); err != nil {
				t.Fatal(err)
			}
			repo := filepath.Join(a.Paths.Home, "materials")
			dir := filepath.Join(rootDir, "task")
			scope, _ := documents.AnnualScope(filepath.Join(repo, "requirements", "2026", "123-需求", role))
			if err := os.MkdirAll(scope.Owned, 0700); err != nil {
				t.Fatal(err)
			}
			m := taskIdentityFixture(t, a, rootDir, "task", "task")
			m.RequirementLink = "https://project.feishu.cn/obt/userstory/detail/123"
			m.RequirementMaterials = domain.RequirementMaterialsDirectory{Status: domain.MaterialsReady, WriteRoot: &scope.Owned}
			m.LifecycleStatus = domain.TaskArchived
			if err := a.Manifests.Save(dir, m); err != nil {
				t.Fatal(err)
			}
			annualLocalGit(t, repo, "init", "-q")
			owned := filepath.Join(scope.Owned, "任务进展.json")
			local := filepath.Join(documents.LocalTaskMaterials(dir).Owned, "任务进展.json")
			root := filepath.Join(dir, "process.json")
			write := func(path string, entries ...taskprogress.Entry) []byte {
				t.Helper()
				data, err := json.Marshal(taskprogress.Journal{Version: 1, Requirement: "123", Entries: entries})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				return data
			}
			entry := func(id, kind, text string, sec int64) taskprogress.Entry {
				return taskprogress.Entry{ID: id, Recorded: time.Unix(sec, 0).UTC(), Change: taskprogress.Change{Kind: kind, Text: text}}
			}
			one := entry("1", taskprogress.Update, "", 1)
			one.Summary = "已核实"
			original := write(owned, one, entry("2", taskprogress.Blocker, "待联调", 2))
			if state == "shared" {
				other := taskIdentityFixture(t, a, rootDir, "other", "other")
				other.RequirementLink = m.RequirementLink
				other.RequirementMaterials = m.RequirementMaterials
				if err := a.Manifests.Save(filepath.Join(rootDir, "other"), other); err != nil {
					t.Fatal(err)
				}
			}
			if state == "tracked" {
				annualLocalGit(t, repo, "add", "--", owned)
			}
			if state == "conflict" {
				one.Summary = "不同的结论"
			}
			offline := write(local, one, entry("3", taskprogress.Plan, "补齐用例", 3))
			if state == "tracked-local" {
				annualLocalGit(t, dir, "init", "-q")
				annualLocalGit(t, dir, "add", "-f", "--", local)
			}
			if state == "backup-failed" {
				if err := os.MkdirAll(a.Paths.Backups, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(a.Paths.Backups, "task-progress"), []byte("保留"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := write(root, entry("4", taskprogress.Log, "本机记录", 4))
			if state == "damaged" {
				before = []byte("{")
				if err := os.WriteFile(root, before, 0600); err != nil {
					t.Fatal(err)
				}
			}
			read := func(path string) []byte {
				t.Helper()
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			for round := range 2 {
				desktop, err := OpenDesktop(a.Paths.Home)
				if err != nil {
					t.Fatal(err)
				}
				snap, err := desktop.SnapshotFor(t.Context(), SnapshotRequest{Tasks: true})
				if err != nil {
					t.Fatal(err)
				}
				if state == "conflict" || state == "damaged" || state == "backup-failed" || state == "shared" {
					if !strings.Contains(snap.Error, "进展") || !bytes.Equal(read(root), before) || !bytes.Equal(read(owned), original) || !bytes.Equal(read(local), offline) {
						t.Fatalf("migration did not protect original journals: %v", snap.Error)
					}
					continue
				}
				if snap.Error != "" {
					t.Fatal(snap.Error)
				}
				target := TaskProgressTarget{TaskID: "task", Path: dir, CreatedAt: m.CreatedAt, Requirement: m.RequirementLink}
				v, err := desktop.ReadTaskProgress(t.Context(), target)
				if err != nil || v.View == nil || v.Storage != "local" || len(v.History) != 4 || v.Summary != "已核实" || len(v.Blockers) != 1 || len(v.Plans) != 1 || v.History[3].Text != "本机记录" {
					t.Fatalf("archived import failed: %+v %v", v.View, err)
				}
				if state == "tracked-local" {
					if !bytes.Equal(read(local), offline) {
						t.Fatal("modified local tracked file")
					}
				} else if _, err := os.Stat(local); !os.IsNotExist(err) {
					t.Fatal("old local file left behind")
				}
				if state != "tracked" {
					if _, err := os.Stat(owned); !os.IsNotExist(err) {
						t.Fatal("old untracked file left behind")
					}
				} else if !bytes.Equal(read(owned), original) {
					t.Fatal("modified a tracked file")
				}
				if state == "tracked" && round == 0 {
					// Remote changes to an old tracked copy must not feed the local task again.
					original = write(owned, one, entry("5", taskprogress.Blocker, "后续外部变更", 5))
				}
				target.Requirement = "https://project.feishu.cn/obt/userstory/detail/456"
				if stale, err := desktop.ReadTaskProgress(t.Context(), target); err == nil || stale.View != nil {
					t.Fatal("stale binding was accepted")
				}
			}
		})
	}
}
