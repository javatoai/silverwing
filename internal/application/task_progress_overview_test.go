package application

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/documents"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/taskprogress"
)

func TestTaskProgressOverviewReadOnlyAcrossTasks(t *testing.T) {
	a, scope, path := annualApplicationFixture(t)
	m, err := a.Manifests.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	shared := TaskProgressTarget{TaskID: m.TaskDirectoryName, Path: path, CreatedAt: m.CreatedAt, Requirement: m.RequirementLink}
	local := func(id string) TaskProgressTarget {
		t.Helper()
		item := domain.DefaultTaskManifest()
		dir := filepath.Join(filepath.Dir(path), id)
		item.TaskDirectoryName, item.FolderName, item.WorkspaceDirectory = id, id, dir
		item.FeatureBranch = "feature/" + id
		item.CreatedAt = "2026-12-14T09:00:00Z"
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := a.Manifests.Save(dir, item); err != nil {
			t.Fatal(err)
		}
		return TaskProgressTarget{TaskID: id, Path: dir, CreatedAt: item.CreatedAt}
	}
	broken, empty, active := local("broken"), local("empty"), local("active")
	write := func(target TaskProgressTarget, change taskprogress.Change) string {
		t.Helper()
		result, err := a.TaskProgress(t.Context(), TaskProgressRequest{Location: TaskLocation{TaskID: target.TaskID}, Change: &change})
		if err != nil {
			t.Fatal(err)
		}
		return result.Recorded.ID
	}
	wait := write(shared, taskprogress.Change{Kind: taskprogress.Blocker, Text: "等待样例"})
	write(active, taskprogress.Change{Kind: taskprogress.Update, Stage: "已开发", Summary: "准备送测", Next: "补充用例"})
	blockerID := write(active, taskprogress.Change{Kind: taskprogress.Blocker, Text: "缺少测试账号"})
	planID := write(active, taskprogress.Change{Kind: taskprogress.Plan, Text: "整理环境配置"})
	offline := scope.Owned + ".offline"
	if err := os.Rename(scope.Owned, offline); err != nil {
		t.Fatal(err)
	}
	write(shared, taskprogress.Change{Kind: taskprogress.Log, Text: "离线记录"})
	fallback, err := a.ReadTaskProgressOverview(t.Context(), []TaskProgressTarget{shared})
	if err != nil || len(fallback) != 1 || fallback[0].Notice != "" || len(fallback[0].Activity) != 2 {
		t.Fatalf("fallback %+v %v", fallback, err)
	}
	if err := os.Rename(offline, scope.Owned); err != nil {
		t.Fatal(err)
	}
	write(shared, taskprogress.Change{Kind: taskprogress.Resolve, Target: wait, Text: "取得样例"})
	m.LifecycleStatus = domain.TaskArchived
	if err := a.Manifests.Save(path, m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken.Path, documents.TaskProgressFile), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	read := func(dir string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, documents.TaskProgressFile))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	previous := read(path)
	moved := active
	moved.CreatedAt = "replacement"
	rows, err := a.ReadTaskProgressOverview(t.Context(), []TaskProgressTarget{broken, shared, moved, empty, active})
	if err != nil || len(rows) != 5 {
		t.Fatalf("got %+v, err %v", rows, err)
	}
	if rows[0].Failure == "" || rows[2].Failure == "" || rows[2].Summary != "" || rows[3].Failure != "" || !rows[3].Updated.IsZero() {
		t.Fatalf("per-task errors and empty tasks: %+v", rows)
	}
	if rows[1].Failure != "" || len(rows[1].Blockers) != 0 || len(rows[1].Activity) != 3 || !strings.Contains(rows[1].Activity[0].Text, "等待样例") || rows[1].Activity[1].Text != "离线记录" {
		t.Fatalf("archived shared task: %+v", rows[1])
	}
	if row := rows[4]; row.Summary != "准备送测" || row.Stage != "已开发" || row.Next != "补充用例" || len(row.Plans) != 1 || len(row.Blockers) != 1 ||
		row.Blockers[0].ID != blockerID || row.Blockers[0].Text != "缺少测试账号" || row.Blockers[0].Recorded.IsZero() ||
		row.Plans[0].ID != planID || row.Plans[0].Text != "整理环境配置" || row.Plans[0].Recorded.IsZero() {
		t.Fatalf("active %+v", row)
	}
	if !bytes.Equal(previous, read(path)) || string(read(broken.Path)) != "{" {
		t.Fatal("overview modified a journal")
	}
	if _, err := os.Stat(filepath.Join(empty.Path, documents.TaskProgressFile)); !os.IsNotExist(err) {
		t.Fatal("reading created a new file")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := a.ReadTaskProgressOverview(ctx, []TaskProgressTarget{active}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestTaskProgressOverviewRetainsOpenWorkOutsideRecentActivity(t *testing.T) {
	j := taskprogress.Journal{Version: 1}
	start := time.Now().Add(-3 * time.Hour)
	add := func(change taskprogress.Change) string {
		t.Helper()
		entry, err := j.Append(change, start.Add(time.Duration(len(j.Entries))*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		return entry.ID
	}
	old := add(taskprogress.Change{Kind: taskprogress.Blocker, Text: "旧卡点"})
	add(taskprogress.Change{Kind: taskprogress.Resolve, Target: old})
	long := "等待环境恢复。" + strings.Repeat("部署中", 90) + "核实配置"
	open := add(taskprogress.Change{Kind: taskprogress.Blocker, Text: long})
	done := add(taskprogress.Change{Kind: taskprogress.Plan, Text: "补充测试"})
	add(taskprogress.Change{Kind: taskprogress.Done, Target: done})
	for i := 0; i < ProgressActivityLimit+2; i++ {
		add(taskprogress.Change{Kind: taskprogress.Log, Text: fmt.Sprint("进度", i)})
	}
	logID := add(taskprogress.Change{Kind: taskprogress.Log, Text: "无效的原话"})
	add(taskprogress.Change{Kind: taskprogress.Correct, Supersedes: logID, Text: "更正后的进展"})
	view := j.Snapshot(true)
	view.Topics = map[string]taskprogress.Topic{open: {Title: "等待环境恢复", OccurredAt: "2026-12-14 15:23"}}
	var row TaskProgressOverviewItem
	row.summarize(&view)
	if len(row.Activity) != ProgressActivityLimit || row.Activity[0].Text != "更正后的进展" || row.Activity[1].Text != fmt.Sprint("进度", ProgressActivityLimit+1) ||
		len(row.Blockers) != 1 || row.Blockers[0].ID != open || row.Blockers[0].Text != long || len(row.Plans) != 0 {
		t.Fatalf("projection: %+v", row)
	}
	item := row.Blockers[0]
	if item.Title != "等待环境恢复" || item.Occurred.Local().Format("2006-01-02 15:04") != "2026-12-14 15:23" ||
		!item.Recorded.Equal(view.Blockers[0].Recorded) {
		t.Fatalf("lost work topic or event time outside the activity limit: %+v", item)
	}
}
