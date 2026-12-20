package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

func memoryTask(t *testing.T) string {
	t.Helper()
	paths := newTagCLIProfilePaths(t, t.TempDir())
	cfg := domain.DefaultAppConfig()
	cfg.TaskRoot = &paths.Tasks
	if err := storage.NewConfigStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}
	m := domain.DefaultTaskManifest()
	m.FolderName, m.TaskDirectoryName = "记忆", "记忆"
	m.CreatedAt, m.UpdatedAt = "2026-12-14T08:00:00Z", "2026-12-14T08:00:00Z"
	dir := filepath.Join(paths.Tasks, m.TaskDirectoryName)
	if err := storage.NewProfileManifestStore(paths).Save(dir, m); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	return paths.Home
}

func TestTaskMemoryRevisionStopsStaleUpdates(t *testing.T) {
	home := memoryTask(t)
	type state struct {
		Revision, Summary, Next string
		Duplicate               bool
	}
	prog := func(args ...string) state {
		return taskJSON[state](t, home, append([]string{"task", "progress"}, args...)...)
	}
	initial := prog("show")
	if initial.Revision == "" {
		t.Fatal("missing initial revision")
	}
	args := []string{"update", "--summary", "初稿", "--request-id", "one", "--if-revision", initial.Revision}
	first := prog(args...)
	if first.Revision == "" || first.Revision == initial.Revision {
		t.Fatal(first)
	}
	prog("log", "--text", "联调记录")
	if v := prog("show"); v.Revision != first.Revision {
		t.Fatal(v)
	}
	second := prog("update", "--next", "等回执", "--if-revision", first.Revision)
	if second.Revision == first.Revision || second.Revision == "" {
		t.Fatal(second)
	}
	if msg := taskCLI(t, home, exitError, "task", "progress", "update", "--if-revision", first.Revision, "--next", "旧会话"); !strings.Contains(msg, "show") {
		t.Fatal(msg)
	}
	if v := prog(args...); !v.Duplicate || v.Revision != second.Revision {
		t.Fatal(v)
	}
	if v := prog("show", "--full"); v.Summary != "初稿" || v.Next != "等回执" || v.Revision != second.Revision {
		t.Fatal(v)
	}
	taskCLI(t, home, exitUsage, "task", "progress", "update", "--if-revision", "", "--stage", "测试")
	taskCLI(t, home, exitUsage, "task", "progress", "log", "--if-revision", second.Revision, "--text", "无关")
}

func TestTaskMemorySearch(t *testing.T) {
	home := memoryTask(t)
	type hits struct {
		Matches []struct {
			ID, Text, Kind, Source string
			SupersededBy           string `json:"superseded_by"`
		}
		NextOffset int `json:"next_offset"`
	}
	search := func(args ...string) hits {
		t.Helper()
		v := taskJSON[hits](t, home, append([]string{"task", "progress", "search"}, args...)...)
		if v.Matches == nil {
			t.Fatal("even an empty search must return an array")
		}
		return v
	}
	record := func(args ...string) string {
		t.Helper()
		return taskJSON[application.TaskProgressResult](t, home, append([]string{"task", "progress"}, args...)...).Recorded.ID
	}
	if v := search("缺失"); len(v.Matches) != 0 {
		t.Fatal(v)
	}
	before := time.Now().Format(time.DateOnly)
	old := record("decision", "add", "--text", "历史退款口径 A")
	current := record("correct", "--id", old, "--text", "退款口径 B", "--source", "群聊[AB]")
	second := record("decision", "add", "--text", "退款超时", "--source", "原消息")
	long := strings.Repeat("举例🙂", 440) + "退款，HTTP[5xx]"
	log := record("log", "--text", long)
	today := time.Now().Format(time.DateOnly)
	page := search("退款", "--type", "decision", "--since", before, "--until", today, "--limit", "1")
	if len(page.Matches) != 1 || page.Matches[0].ID != second || page.NextOffset != 1 {
		t.Fatal(page)
	}
	if v := search("--type", "decision", "--offset", "1", "退款"); len(v.Matches) != 1 || v.Matches[0].ID != current || v.NextOffset != 0 {
		t.Fatal(v)
	}
	if v := search("历史退款", "--include-superseded"); len(v.Matches) != 1 || v.Matches[0].SupersededBy != current {
		t.Fatal(v)
	}
	if v := search("群聊[ab]"); len(v.Matches) != 1 || v.Matches[0].ID != current {
		t.Fatal(v)
	}
	if v := search("http[5XX]"); len(v.Matches) != 1 || v.Matches[0].ID != log || !strings.Contains(v.Matches[0].Text, "HTTP[5xx]") || utf8.RuneCountInString(v.Matches[0].Text) > 300 {
		t.Fatalf("missing matching context %+v", v)
	}
	if v := search("--id", log); len(v.Matches) != 1 || v.Matches[0].Text != long {
		t.Fatal("single record was truncated")
	}
	if v := search("--since", "2099-01-01"); len(v.Matches) != 0 {
		t.Fatal(v)
	}
	if text := taskCLI(t, home, 0, "task", "progress", "search", "--type", "decision"); !strings.Contains(text, "退款口径 B") || strings.Contains(text, "口径 A") {
		t.Fatal(text)
	}
}

func TestTaskMemoryCorrectionsAreTraceable(t *testing.T) {
	home := memoryTask(t)
	progress := func(args ...string) application.TaskProgressResult {
		t.Helper()
		return taskJSON[application.TaskProgressResult](t, home, append([]string{"task", "progress"}, args...)...)
	}
	old := progress("decision", "add", "--text", "按旧口径", "--source", "原评论").Recorded
	correct := func(id, text string) string {
		t.Helper()
		return progress("correct", "--id", id, "--text", text, "--source", "确认后的评论").Recorded.ID
	}
	second := correct(old.ID, "第一次修正")
	if correct(old.ID, "第一次修正") != second {
		t.Fatal("retry appended a second correction")
	}
	last := correct(second, "按最终口径")
	taskCLI(t, home, exitError, "task", "progress", "correct", "--id", old.ID, "--text", "过期会话提交")
	taskCLI(t, home, exitError, "task", "progress", "correct", "--id", "unknown", "--text", "没有原文")
	if v := progress("show"); len(v.Recent) != 1 || v.Recent[0].Kind != "decision" || v.Recent[0].ID != last || v.Recent[0].Text != "按最终口径" {
		t.Fatalf("stale decision in digest: %+v", v.Recent)
	}
	var history = taskJSON[struct {
		History []struct {
			ID, Text, Source, Supersedes string
			SupersededBy                 string `json:"superseded_by"`
		}
	}](t, home, "task", "progress", "show", "--full").History
	if len(history) != 3 || history[0].Text != "按旧口径" || history[0].Source != "原评论" || history[0].SupersededBy != second || history[1].SupersededBy != last || history[2].Supersedes != second || history[2].Source != "确认后的评论" {
		t.Fatal(history)
	}
	if export := taskCLI(t, home, 0, "task", "progress", "export"); !strings.Contains(export, "已被修正") || !strings.Contains(export, last) {
		t.Fatal(export)
	}
}

func TestTaskMemoryRetry(t *testing.T) {
	home := memoryTask(t)
	type reply struct {
		Recorded  struct{ ID string }
		Duplicate bool
	}
	record := func(args ...string) reply {
		t.Helper()
		return taskJSON[reply](t, home, append([]string{"task", "progress"}, args...)...)
	}
	first := record("log", "--text", "完成联调")
	record("update", "--next", "回归")
	retry := record("log", "--text", "完成联调")
	if !retry.Duplicate || first.Recorded.ID == "" || first.Recorded.ID != retry.Recorded.ID {
		t.Fatalf("same local event recorded twice: %+v / %+v", first, retry)
	}
	plan := record("plan", "add", "--text", "核对发布记录", "--request-id", "release-1")
	done := record("plan", "done", "--id", plan.Recorded.ID)
	if r := record("plan", "done", "--id", plan.Recorded.ID); !r.Duplicate || r.Recorded.ID != done.Recorded.ID {
		t.Fatal("lost completion receipt")
	}
	if r := record("plan", "add", "--text", "核对发布记录", "--request-id", "release-1"); !r.Duplicate || r.Recorded.ID != plan.Recorded.ID {
		t.Fatal("an explicit retry must not reopen the plan")
	}
	if msg := taskCLI(t, home, exitError, "task", "progress", "plan", "add", "--text", "另一计划", "--request-id", "release-1"); !strings.Contains(msg, "request-id") {
		t.Fatal(msg)
	}
	record("plan", "add", "--text", "核对发布记录", "--request-id", "release-2")
	full := taskJSON[application.TaskProgressResult](t, home, "task", "progress", "show", "--full")
	if len(full.History) != 5 || len(full.Plans) != 1 || full.Plans[0].ID == plan.Recorded.ID {
		t.Fatal(full.History)
	}
}
