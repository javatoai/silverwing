//go:build windows

package desktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/taskprogress"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestTaskProgressTabWindowsLiveJournal(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	backend, err := application.OpenDesktop(home)
	if err != nil {
		t.Fatal(err)
	}
	config := domain.DefaultAppConfig()
	config.TaskRoot = &root
	if err := backend.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	m := domain.DefaultTaskManifest()
	m.TaskDirectoryName, m.FolderName = "progress-test", "任务进展联调"
	m.CreatedAt = "2026-12-14T08:00:00Z"
	m.FeatureBranch = "feature/progress"
	dir := filepath.Join(root, m.TaskDirectoryName)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	m.WorkspaceDirectory = dir
	if err := backend.Manifests.Save(dir, m); err != nil {
		t.Fatal(err)
	}
	cli, err := application.OpenCommands(home)
	if err != nil {
		t.Fatal(err)
	}
	write := func(text string) {
		t.Helper()
		_, err := cli.Tasks.TaskProgress(t.Context(), application.TaskProgressRequest{
			Location: application.TaskLocation{TaskID: m.TaskDirectoryName},
			Change:   &taskprogress.Change{Kind: taskprogress.Log, Text: text},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := backend.SnapshotFor(t.Context(), application.SnapshotRequest{Tasks: true})
	if err != nil || snapshot.Error != "" || len(snapshot.Tasks) != 1 {
		t.Fatalf("tasks %d, snapshot %s, err %v", len(snapshot.Tasks), snapshot.Error, err)
	}
	s := newApp(backend, Options{Page: "tasks", Tab: taskProgressTab, TabExplicit: true, CapturePath: "isolated-progress"})
	s.loading = false
	s.snapshot = snapshot
	s.taskUnit.replaceTasks(projectTasks(snapshot), 0)
	tester := ui.NewTester(func() { s.taskWorkspaceDetail(setTheme(false)) }, 865, 620)
	t.Cleanup(func() {
		s.stopDesktopFeatures()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.materialsUnit.joinMaterialsLiveRefresh(ctx); err != nil {
			t.Error(err)
		}
		if err := s.drainForegroundOperations(); err != nil {
			t.Error(err)
		}
	})
	waitProgressTab(t, tester, s.captureReady)
	if !tester.HasText("暂无进展记录") || tester.HasText("复制任务进展") {
		t.Fatal(tester.Texts())
	}
	journal := filepath.Join(dir, documents.TaskProgressFile)
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatal("viewing an empty task must not create a progress file", err)
	}
	write("提交回归记录")
	waitProgressTab(t, tester, func() bool { return s.captureReady() && tester.HasText("暂无关键进展") })
	if tester.HasText("提交回归记录") {
		t.Fatal("ordinary log leaked into key view")
	}
	navigationClick(t, tester, "全部记录")
	waitProgressTab(t, tester, func() bool { return s.captureReady() && tester.HasText("提交回归记录") })
	tester.Key(ui.Ctrl, ui.KeyF)
	tester.Type("自动更新")
	if !tester.HasText("没有匹配的进展记录") {
		t.Fatal(tester.Texts())
	}
	write("自动更新第二条记录")
	waitProgressTab(t, tester, func() bool { return s.captureReady() && tester.HasText("自动更新第二条记录") })
	if tester.HasText("提交回归记录") || !tester.HasText("1 / 2") {
		t.Fatal("live update discarded search", tester.Texts())
	}

	// While a root is being moved, no open handle can hold that root.
	work := s.progressTab.watches[0]
	barrier := s.pauseMaterialsLiveRefresh(application.Action{Kind: "task.delete"})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	if err := barrier.wait(ctx); err != nil || !materialsLiveRefreshFinished(work) {
		t.Fatal("progress watcher did not leave root", err)
	}
	write("自动更新第三条记录")
	s.resumeMaterialsLiveRefresh(barrier)
	waitProgressTab(t, tester, func() bool { return s.captureReady() && tester.HasText("自动更新第三条记录") })
	if tester.HasText("提交回归记录") || !tester.HasText("2 / 3") {
		t.Fatal(tester.Texts())
	}

	// The same folder name may be reused after a task is deleted.
	m.CreatedAt = "2026-12-15T08:00:00Z"
	if err := backend.Manifests.Save(dir, m); err != nil {
		t.Fatal(err)
	}
	navigationClick(t, tester, "刷新任务进展")
	waitProgressTab(t, tester, s.captureReady)
	if !tester.HasText("任务已变化") || tester.HasText("自动更新第三条记录") || tester.HasText("复制任务进展") {
		t.Fatal("old content survived task replacement", tester.Texts())
	}
}

type countingProgressReader struct {
	*application.App
	reads chan []application.TaskProgressTarget
}

func (b *countingProgressReader) ReadTaskProgressOverview(ctx context.Context, targets []application.TaskProgressTarget) ([]application.TaskProgressOverviewItem, error) {
	select {
	case b.reads <- targets:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return b.App.ReadTaskProgressOverview(ctx, targets)
}

func TestRequirementProgressWindowsLiveCLI(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	desktop, err := application.OpenDesktop(home)
	if err != nil {
		t.Fatal(err)
	}
	cfg := domain.DefaultAppConfig()
	cfg.TaskRoot = &root
	if err := desktop.Config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	s, _, _ := refreshTestFixture(t)
	state := &s.requirementUnit.state
	state.requirementsLoaded, state.requirementsRequested = true, true
	for _, r := range state.requirements {
		m := domain.DefaultTaskManifest()
		m.CreatedAt = "2026-12-15T09:00:00Z"
		m.TaskDirectoryName, m.FolderName, m.RequirementLink = r.ID, r.Title, r.URL
		m.FeatureBranch = "feature/task" + r.ID
		dir := filepath.Join(root, m.TaskDirectoryName)
		m.WorkspaceDirectory = dir
		if err := desktop.Manifests.Save(dir, m); err != nil {
			t.Fatal(err)
		}
		s.updateRequirementReaderBody(s.requirementReader("", r.URL), application.RequirementContent{Body: "## 需求正文", Complete: true})
	}
	snapshot, err := desktop.SnapshotFor(t.Context(), application.SnapshotRequest{Tasks: true})
	if err != nil || len(snapshot.Tasks) != 2 {
		t.Fatal(err, snapshot.Error, len(snapshot.Tasks))
	}
	b := &countingProgressReader{desktop, make(chan []application.TaskProgressTarget, 16)}
	s.backend = b
	s.snapshot = snapshot
	s.taskUnit.replaceTasks(projectTasks(snapshot), 0)
	cli, err := application.OpenCommands(home)
	if err != nil {
		t.Fatal(err)
	}
	v := ui.NewTester(func() {
		p := setTheme(false)
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
			s.renderSidebar(p, func() bool { return true })
			s.replicaRequirements(p)
		})
	}, 1100, 700)
	t.Cleanup(func() {
		s.stopDesktopFeatures()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := s.materialsUnit.joinMaterialsLiveRefresh(ctx); err != nil {
			t.Error(err)
		}
		if err := s.drainForegroundOperations(); err != nil {
			t.Error(err)
		}
	})
	waitProgressTab(t, v, func() bool { return s.progressOverview != nil && s.progressOverview.settled() })
	if len(b.reads) != 1 || len(<-b.reads) != 2 {
		t.Fatal("expected a single shared startup read")
	}
	write := func(kind, text, target string) string {
		t.Helper()
		r, err := cli.Tasks.TaskProgress(t.Context(), application.TaskProgressRequest{Location: application.TaskLocation{TaskID: "101"}, Change: &taskprogress.Change{Kind: kind, Text: text, Target: target}})
		if err != nil {
			t.Fatal(err)
		}
		return r.Recorded.ID
	}
	wait := func(blocked, planned bool) {
		t.Helper()
		waitProgressTab(t, v, func() bool {
			return len(b.reads) > 0 && s.progressOverview.settled() && v.HasText("当前卡点") == blocked && v.HasText("待办事项") == planned && v.HasText("未归档任务待办 1 条") == planned && v.HasExactText("卡点 1 条") == blocked && v.HasExactText("待办 1 条") == planned
		})
		if read := <-b.reads; len(read) != 1 || read[0].TaskID != "101" || len(b.reads) > 0 {
			t.Fatal("unrelated work reloaded", read, len(b.reads))
		}
	}
	blocker := write(taskprogress.Blocker, "正在等待退款反馈", "")
	wait(true, false)
	plan := write(taskprogress.Plan, "确认退款结果", "")
	wait(true, true)
	write(taskprogress.Resolve, "已确认", blocker)
	wait(false, true)
	write(taskprogress.Done, "完成", plan)
	wait(false, false)
}
