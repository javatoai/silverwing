package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

func TestTaskProgressNotifiesOnlyAfterNewOpenWork(t *testing.T) {
	paths := newTagCLIProfilePaths(t, t.TempDir())
	cfg := domain.DefaultAppConfig()
	cfg.TaskRoot = &paths.Tasks
	if err := storage.NewConfigStore(paths).Save(cfg); err != nil {
		t.Fatal(err)
	}
	m := domain.DefaultTaskManifest()
	m.FolderName, m.TaskDirectoryName, m.CreatedAt, m.UpdatedAt = "通知验证", "通知验证", "2026-12-10T01:02:03Z", "2026-12-10T01:02:03Z"
	dir := filepath.Join(paths.Tasks, m.TaskDirectoryName)
	if err := storage.NewProfileManifestStore(paths).Save(dir, m); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	previous := showProgressNotification
	t.Cleanup(func() { showProgressNotification = previous })
	var got []string
	showProgressNotification = func(ctx context.Context, task, kind, title, id string) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("missing notification timeout")
		}
		if data, err := os.ReadFile(filepath.Join(dir, "process.json")); err != nil || !strings.Contains(string(data), id) {
			t.Fatal("notified before journal save", err)
		}
		got = append(got, task+"/"+kind+"/"+title)
		if kind == "blocker" {
			return errors.New("通知被关闭")
		}
		return nil
	}
	progress := func(a ...string) application.TaskProgressResult {
		t.Helper()
		return taskJSON[application.TaskProgressResult](t, paths.Home, append([]string{"task", "progress"}, a...)...)
	}
	plan := progress("plan", "add", "--text", "第一句。更多详情")
	progress("plan", "add", "--text", "第一句。更多详情")
	block := progress("blocker", "add", "--text", "卡点详情", "--title", "需要验收", "--request-id", "example")
	if !strings.Contains(block.Notice, "通知被关闭") || block.Recorded == nil {
		t.Fatal(block)
	}
	progress("blocker", "add", "--text", "卡点详情", "--title", "需要验收", "--request-id", "example")
	progress("show", "--full")
	progress("plan", "done", "--id", plan.Recorded.ID)
	progress("blocker", "resolve", "--id", block.Recorded.ID)
	progress("log", "--text", "常规进展")
	taskCLI(t, paths.Home, exitError, "task", "progress", "blocker", "add", "--text", "冲突", "--request-id", "example")
	if len(got) != 2 || got[0] != "通知验证/plan/第一句。" || got[1] != "通知验证/blocker/需要验收" {
		t.Fatal(got)
	}
}
