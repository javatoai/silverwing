package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

func taskCLI(t *testing.T, home string, want int, args ...string) string {
	t.Helper()
	var out, stderr bytes.Buffer
	code := run(context.Background(), append([]string{"--conf-dir", home}, args...), &out, &stderr)
	if code != want {
		t.Fatalf("%q: exit %d, want %d: %s %s", args, code, want, &out, &stderr)
	}
	return out.String() + stderr.String()
}

func taskJSON[T any](t *testing.T, home string, args ...string) T {
	t.Helper()
	text := taskCLI(t, home, 0, append(args, "--json")...)
	var reply struct {
		OK   bool
		Data T
	}
	if err := json.Unmarshal([]byte(text), &reply); err != nil || !reply.OK {
		t.Fatalf("%s: %v", text, err)
	}
	return reply.Data
}

func TestTaskCommandsRejectInvalidRequestsBeforeProfile(t *testing.T) {
	home := filepath.Join(t.TempDir(), "unused")
	for _, args := range [][]string{
		{"search", "--limit", "0"}, {"search", "--limit", "101"}, {"search", "--offset", "-1"},
		{"search", "--since", "2026-02-29"}, {"search", "--since", "2026-02-01", "--until", "2026-01-31"},
		{"search", "--type", "bogus"}, {"search", "one", "two"},
		{"correct", "--text", "new"}, {"correct", "--id", "  ", "--text", "new"},
		{"log", "--text", "new", "--request-id", "  "},
		{"delivery", "uat"}, {"delivery", "uat", "--operation", "../another-task"},
		{"delivery", "dragon", "--approval", "-1"}, {"delivery", "dragon", "--approval", "1", "--ready"},
		{"delivery", "add", "--text", "伪造发布成功"},
	} {
		taskCLI(t, home, exitUsage, append([]string{"task", "progress"}, args...)...)
	}
	for _, args := range [][]string{{"task", "progress", "update"}, {"task", "progress", "plan", "done"}, {"task", "progress", "verify", "add", "--detail", "empty result"}, {"task", "progress", "discussion", "add", "--text", "unknown speaker"}, {"task", "progress", "show", "--task", " "}, {"worktree", "request"}, {"worktree", "request", "--service", "one", "--service", " "}, {"task", "progress", "update", "--clear-next", "--next", "both"}, {"worktree", "add"}, {"task", "current", "--service", "unknown"}} {
		taskCLI(t, home, exitUsage, args...)
	}
	for _, args := range [][]string{{"task", "--help"}, {"task", "progress", "--help"}, {"task", "progress", "delivery", "--help"}, {"worktree", "--help"}} {
		if help := taskCLI(t, home, 0, args...); !strings.Contains(help, "--task") {
			t.Fatal(help)
		}
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("created profile for help/invalid command")
	}
}

func TestTaskProgressCLI(t *testing.T) {
	root := t.TempDir()
	paths := newTagCLIProfilePaths(t, root)
	cfg := domain.DefaultAppConfig()
	cfg.TaskRoot = &paths.Tasks
	repo, role := filepath.Join(paths.Home, "materials"), "研发"
	cfg.RequirementMaterialsRoot = &repo
	cfg.RequirementMaterialsSubdirectory = &role
	if err := storage.NewConfigStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}
	m := domain.DefaultTaskManifest()
	m.FolderName, m.TaskDirectoryName, m.CreatedAt, m.UpdatedAt = "任务 A", "任务 A", "2026-12-12T00:00:00Z", "2026-12-12T00:00:00Z"
	m.RequirementLink = "https://project.feishu.cn/fixture/userstory/detail/101"
	m.RequirementMaterials.Status = domain.MaterialsFailed
	task := filepath.Join(paths.Tasks, m.TaskDirectoryName)
	store := storage.NewProfileManifestStore(paths)
	save := func() {
		t.Helper()
		if err := store.Save(task, m); err != nil {
			t.Fatal(err)
		}
	}
	save()
	t.Chdir(root)
	taskCLI(t, paths.Home, exitError, "task", "current")
	taskCLI(t, paths.Home, exitError, "task", "current", "--task", "../other")
	if v := taskJSON[application.TaskInfo](t, paths.Home, "task", "current", "--task", m.TaskDirectoryName); v.Path != task {
		t.Fatal(v)
	}
	t.Chdir(task)
	progress := func(args ...string) application.TaskProgressResult {
		t.Helper()
		return taskJSON[application.TaskProgressResult](t, paths.Home, append([]string{"task", "progress"}, args...)...)
	}
	local := documents.LocalTaskMaterials(task)
	localFile := filepath.Join(task, "process.json")
	if v := progress("show"); v.Updated != nil || v.Storage != "local" {
		t.Fatal(v)
	}
	if _, err := os.Stat(local.Root); !os.IsNotExist(err) {
		t.Fatal("show created local materials")
	}
	progress("update", "--stage", "开发", "--next", "联调", "--summary", "已核实流程")
	plan := progress("plan", "add", "--text", "核对结果").Recorded
	block := progress("blocker", "add", "--text", "环境未就绪").Recorded
	progress("discussion", "add", "--speaker", "小张", "--time", "10:00", "--link", "https://example.invalid/chat", "--text", "采用原值")
	if rows := taskJSON[[]map[string]any](t, paths.Home, "task", "progress", "plan", "list"); len(rows) != 1 || rows[0]["id"] != plan.ID {
		t.Fatal(rows)
	}
	progress("plan", "done", "--id", plan.ID)
	progress("blocker", "resolve", "--id", block.ID, "--detail", "已解决")
	progress("decision", "add", "--text", "确认回执", "--source", "需求评论")
	progress("verify", "add", "--result", "通过", "--detail", "仅单测")
	v := progress("show")
	if v.Summary != "已核实流程" || len(v.Recent) != 3 || len(v.Plans) != 0 || len(v.Blockers) != 0 || v.History != nil {
		t.Fatal(v)
	}
	before, err := os.ReadFile(localFile)
	if err != nil {
		t.Fatal(err)
	}
	owned := filepath.Join(repo, domain.RequirementsDirectory, "2026", "101-任务", role)
	if err := os.MkdirAll(owned, 0o755); err != nil {
		t.Fatal(err)
	}
	m.RequirementMaterials = domain.RequirementMaterialsDirectory{Status: domain.MaterialsReady, WriteRoot: &owned}
	save()
	if v := progress("show"); v.Storage != "local" || v.Stage != "开发" || v.Notice != "" {
		t.Fatalf("recovery: %+v", v)
	}
	sharedFile := filepath.Join(owned, "任务进展.json")
	if _, err := os.Stat(sharedFile); !os.IsNotExist(err) {
		t.Fatal("show wrote recovery")
	}
	if retry := progress("verify", "add", "--result", "通过", "--detail", "仅单测"); !retry.Duplicate {
		t.Fatal("lost receipt on recovery")
	}
	if data, err := os.ReadFile(localFile); err != nil || !bytes.Equal(before, data) {
		t.Fatal("retry rewrote the local journal", err)
	}
	progress("log", "--text", "联调完成")
	progress("update", "--stage", "测试")
	v = progress("show", "--full")
	if len(v.History) != 10 || v.Stage != "测试" || v.Next != "联调" {
		t.Fatalf("unexpected history %+v", v)
	}
	if out := taskCLI(t, paths.Home, 0, "task", "progress", "export"); !strings.Contains(out, "联调完成") {
		t.Fatal(out)
	}
	if data, err := os.ReadFile(localFile); err != nil || !bytes.Contains(data, []byte("联调完成")) {
		t.Fatal("local journal did not advance")
	}
	for _, dir := range []string{local.Owned, owned} {
		for _, name := range []string{"process.json", "任务进展.json"} {
			if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				t.Fatal("progress leaked into materials", dir, name)
			}
		}
	}
	progress("update", "--clear-next")
	if v := progress("show"); v.Next != "" || v.Summary != "已核实流程" {
		t.Fatal("clear-next should preserve the summary")
	}
	m.LifecycleStatus = domain.TaskArchived
	save()
	if v := progress("show"); v.Stage != "测试" {
		t.Fatal("archived tasks should remain readable")
	}
	taskCLI(t, paths.Home, exitError, "task", "progress", "log", "--text", "archived")
	taskCLI(t, paths.Home, exitError, "worktree", "request", "--service", "api")
	m.LifecycleStatus = domain.TaskActive
	save()
	writeFixtureFile(t, localFile, "{corrupt")
	taskCLI(t, paths.Home, exitError, "task", "progress", "log", "--text", "new")
	if data, err := os.ReadFile(localFile); err != nil || string(data) != "{corrupt" {
		t.Fatal("overwrote broken data")
	}
}

func TestWorktreeCLIReadsGitAndKeepsRequestsPending(t *testing.T) {
	f := newCLIFixture(t, true)
	store := storage.NewProfileManifestStore(storage.NewPaths(f.confDir))
	m, err := store.Load(f.taskDir)
	if err != nil {
		t.Fatal(err)
	}
	all := m.Services
	m.Services = m.Services[:1]
	if err := store.Save(f.taskDir, m); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(m.Services[0].WorktreePath, "src")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	t.Chdir(outside)
	taskCLI(t, f.confDir, exitError, "task", "current")
	taskCLI(t, f.confDir, exitError, "task", "current", "--task", "../"+m.TaskDirectoryName)
	if v := taskJSON[application.TaskInfo](t, f.confDir, "task", "current", "--task", m.TaskDirectoryName); v.Path != f.taskDir {
		t.Fatal("explicit lookup went to a different task", v)
	}
	t.Chdir(dir)
	writeFixtureFile(t, filepath.Join(dir, "file.txt"), "user edit")
	if v := taskJSON[application.TaskInfo](t, f.confDir, "task", "current"); v.Path != f.taskDir || v.Worktrees != 1 {
		t.Fatal(v)
	}
	if v := taskJSON[application.TaskCatalog](t, f.confDir, "task", "services"); len(v.Services) != 2 || !v.Services[0].Modules[0].InTask || v.Services[0].Modules[1].InTask {
		t.Fatal(v)
	}
	if v := taskJSON[application.WorktreeReport](t, f.confDir, "worktree", "status"); len(v.Worktrees) != 1 || v.Worktrees[0].Status.Changed == nil || *v.Worktrees[0].Status.Changed != 1 {
		t.Fatalf("%+v", v.Worktrees[0].Status)
	}
	taskCLI(t, f.confDir, exitError, "worktree", "request", "--service", "svc:extra", "--service", "invalid")
	list := func() application.WorktreeReport {
		return taskJSON[application.WorktreeReport](t, f.confDir, "worktree", "list")
	}
	if v := list(); len(v.Pending) != 0 || v.Worktrees[0].Status != nil {
		t.Fatal(v)
	}
	before := f.gitRun(t, f.repository, "worktree", "list", "--porcelain")
	submit := func() application.WorktreeReport {
		return taskJSON[application.WorktreeReport](t, f.confDir, "worktree", "request", "--service", "svc:extra", "--service", "independent", "--reason", "需要核对调用方")
	}
	v := submit()
	if len(v.Pending) != 2 || submit().Pending[0].ID != v.Pending[0].ID || len(list().Pending) != 2 {
		t.Fatal("duplicate proposal")
	}
	if after := f.gitRun(t, f.repository, "worktree", "list", "--porcelain"); before != after {
		t.Fatal("proposal mutated Git")
	}
	if live, err := store.Load(f.taskDir); err != nil || len(live.Services) != 1 {
		t.Fatal("proposal changed task")
	}
	api, err := application.OpenCommands(f.confDir)
	if err != nil {
		t.Fatal(err)
	}
	review := api.Tasks.(application.WorktreeReview)
	owner := application.WorktreeOwner{TaskID: m.TaskDirectoryName, Path: f.taskDir, CreatedAt: m.CreatedAt, Branch: m.FeatureBranch, Requirement: m.RequirementLink}
	if rows, err := review.PendingWorktrees(t.Context(), owner); err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	if err := review.DismissWorktreeRequest(t.Context(), owner, v.Pending[1].ID); err != nil {
		t.Fatal(err)
	}
	if len(list().Pending) != 1 {
		t.Fatal("dismissed wrong request")
	}
	m.Services = all
	if err := store.Save(f.taskDir, m); err != nil {
		t.Fatal(err)
	}
	if len(list().Pending) != 0 {
		t.Fatal("already attached module is still pending")
	}
}
