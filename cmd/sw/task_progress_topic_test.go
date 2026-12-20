package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/taskprogress"
)

func TestTaskProgressTopicsCLI(t *testing.T) {
	paths := newTagCLIProfilePaths(t, t.TempDir())
	cfg := domain.DefaultAppConfig()
	cfg.TaskRoot = &paths.Tasks
	if err := storage.NewConfigStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}
	m := domain.DefaultTaskManifest()
	m.FolderName, m.TaskDirectoryName, m.CreatedAt, m.UpdatedAt = "关注", "关注", "2026-12-10T01:02:03Z", "2026-12-10T01:02:03Z"
	task := filepath.Join(paths.Tasks, m.TaskDirectoryName)
	store := storage.NewProfileManifestStore(paths)
	save := func() {
		t.Helper()
		if err := store.Save(task, m); err != nil {
			t.Fatal(err)
		}
	}
	save()
	t.Chdir(task)
	progress := func(a ...string) application.TaskProgressResult {
		t.Helper()
		return taskJSON[application.TaskProgressResult](t, paths.Home, append([]string{"task", "progress"}, a...)...)
	}
	bad := func(a ...string) {
		t.Helper()
		taskCLI(t, paths.Home, exitError, append([]string{"task", "progress"}, a...)...)
	}
	read := func() []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(task, "process.json"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	log := progress("log", "--text", "补录 50851 原文").Recorded
	add := []string{"conclusion", "add", "--title", "联调需补样本", "--occurred-at", "2026-12-17 20:23:54", "--text", "真实调用已完成，待确认", "--request-id", "c"}
	conclusion := progress(add...)
	if conclusion.Topic == nil || conclusion.Topic.Highlight != taskprogress.Conclusion || conclusion.Recorded.Kind != taskprogress.Log {
		t.Fatal(conclusion)
	}
	if retry := progress(add...); !retry.Duplicate || retry.Recorded.ID != conclusion.Recorded.ID {
		t.Fatal(retry)
	}
	add[3] = "不一致的标题"
	bad(add...)
	old := progress("show", "--full")
	original := read()
	if len(old.History) != 2 || len(old.Topics) != 1 || old.CreatedAt != m.CreatedAt || len(old.JournalSHA256) != 64 || bytes.Contains(original, []byte("联调需补样本")) || bytes.Contains(original, []byte("occurred_at")) {
		t.Fatalf("not v1 compatible: %s", original)
	}
	if hits := progress("search", "补样本", "--type", "conclusion"); len(hits.Matches) != 1 || hits.MatchTopics[conclusion.Recorded.ID].Title != "联调需补样本" {
		t.Fatal(hits)
	}
	if hits := progress("search", "50851"); len(hits.Matches) != 1 || hits.Matches[0].ID != log.ID {
		t.Fatal(hits)
	}
	f := filepath.Join(paths.Temp, "topics.json")
	if err := os.MkdirAll(paths.Temp, 0700); err != nil {
		t.Fatal(err)
	}
	org := application.ProgressOrganization{Task: old.Task, CreatedAt: old.CreatedAt, JournalSHA256: old.JournalSHA256, Topics: map[string]taskprogress.Topic{log.ID: {Title: "开始全切观察", OccurredAt: "2026-12-17 20:23"}}}
	write := func() {
		t.Helper()
		b, err := json.Marshal(org)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(f, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	m.LifecycleStatus = domain.TaskArchived
	save()
	bad("log", "--title", "不应写入", "--text", "已归档")
	archive := func() []byte {
		b, err := os.ReadFile(filepath.Join(task, storage.TaskManifestFileName))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := archive()
	org.Topics["missing"] = taskprogress.Topic{Title: "错误 ID"}
	write()
	bad("organize", "--file", f)
	delete(org.Topics, "missing")
	org.JournalSHA256 = "stale"
	write()
	bad("organize", "--file", f)
	if len(progress("show", "--full").Topics) != 1 {
		t.Fatal("partial import")
	}
	org.JournalSHA256 = old.JournalSHA256
	write()
	for range 2 {
		if r := progress("organize", "--file", f); r.Organized != 1 {
			t.Fatal(r)
		}
	}
	if !bytes.Equal(original, read()) || !bytes.Equal(before, archive()) {
		t.Fatal("organizing a task changed history or archive state")
	}
	check := func() {
		t.Helper()
		res := progress("show", "--full")
		if len(res.Topics) != 2 || res.Topics[log.ID].Title != "开始全切观察" || res.Topics[conclusion.Recorded.ID] != *conclusion.Topic || res.Notice != "" {
			t.Fatalf("lost local topics: %+v %s", res.Topics, res.Notice)
		}
	}
	check()
	m.LifecycleStatus = domain.TaskActive
	save()
	check()
	changed := bytes.Replace(original, []byte("50851"), []byte("50852"), 1)
	if err := os.WriteFile(filepath.Join(task, "process.json"), changed, 0600); err != nil {
		t.Fatal(err)
	}
	if r := progress("show", "--full"); !strings.Contains(r.Notice, log.ID) || len(r.Topics) != 1 || len(r.History) != 2 {
		t.Fatal("stale topic attached or original hidden", r.Notice, r.Topics)
	}
	m.CreatedAt = "2026-12-10T01:02:04Z"
	save()
	if r := progress("show", "--full"); len(r.Topics) != 0 {
		t.Fatal("identity leak", r.Topics)
	}
}

func TestInvalidProgressTopicBeforeProfile(t *testing.T) {
	home := filepath.Join(t.TempDir(), "missing")
	for _, args := range [][]string{
		{"log", "--title", " ", "--text", "x"}, {"log", "--title", "多\n行", "--text", "x"}, {"log", "--text", "x", "--occurred-at", "20:23"},
		{"conclusion", "add", "--text", "无标题"}, {"organize"}, {"verify", "add", "--result", "通过", "--detail", "中间步骤", "--conclusion"},
	} {
		taskCLI(t, home, exitUsage, append([]string{"task", "progress"}, args...)...)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("invalid topics opened profile")
	}
}
