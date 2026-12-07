package application

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

func taskBatchFixture(t *testing.T) (*App, domain.AppConfig, string) {
	t.Helper()
	paths := storage.NewPaths(t.TempDir())
	root := t.TempDir()
	app := &App{Paths: paths, Config: storage.NewConfigStore(paths), Manifests: storage.NewManifestStore()}
	config := domain.DefaultAppConfig()
	config.TaskRoot = &root
	config.DefaultWorkspaceToolIDs = []string{}
	if err := app.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	return app, config, root
}

func TestCreateTaskBatchPreflightsSelectedRowsAndSchedulesCommittedTasks(t *testing.T) {
	app, config, root := taskBatchFixture(t)
	config.DefaultWorkspaceToolIDs = []string{"codex"}
	if err := app.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	commentClient := newTaskCommentFixtureRemote()
	app.taskRequirementCommentClient = commentClient
	archived := domain.DefaultTaskManifest()
	archived.FolderName = "archived"
	archived.TaskDirectoryName = "archived"
	archived.RequirementLink = "https://project.feishu.cn/OBT/userstory/detail/301?from=example"
	archived.LifecycleStatus = domain.TaskArchived
	if err := app.Manifests.Save(filepath.Join(root, archived.TaskDirectoryName), archived); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "occupied"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var scheduled, created []string
	var completed []int
	rows := []TaskBatchRow{
		{RequirementLink: " https://project.feishu.cn/obt/userstory/detail/300?x=1， ", FolderName: "Ｇood", FeatureBranch: " feature/300 "},
		{RequirementLink: "http://project.feishu.cn/obt/USERSTORY/detail/301#new", FolderName: "related-archived"},
		{RequirementLink: "https://project.feishu.cn/obt/userstory/detail/302", FolderName: "occupied"},
		{RequirementLink: "https://project.feishu.cn/obt/userstory/detail/303", FolderName: "CON"},
		{RequirementLink: "https://project.feishu.cn/obt/userstory/detail/304", FolderName: "same-name"},
		{RequirementLink: "https://project.feishu.cn/obt/bug/detail/304", FolderName: "Ｓame-name"},
		{RequirementLink: "https://project.feishu.cn/obt/userstory/detail/305", FolderName: "first-copy"},
		{RequirementLink: "http://project.feishu.cn/OBT/USERSTORY/detail/305?other=1", FolderName: "second-copy"},
		{RequirementLink: "invalid", FolderName: "invalid-link"},
		{RequirementLink: "https://project.feishu.cn/rta/userstory/detail/301", FolderName: "same-id-other-space"},
	}
	results, err := app.CreateTaskBatch(t.Context(), TaskBatchCreateRequest{
		ExpectedTaskRoot: root, Rows: rows,
		ScheduleCodexFirstMessage: func(job TaskCodexFirstMessageJob) {
			manifest, err := app.Manifests.Load(job.TaskPath)
			if err != nil || manifest.CreatedAt != job.TaskCreatedAt || job.Run == nil {
				t.Fatalf("Codex handoff was scheduled before commit: %+v, %v", manifest, err)
			}
			scheduled = append(scheduled, job.TaskTitle)
		},
	}, func(event TaskBatchCreateProgress) {
		if event.Total != len(rows) || event.Index != len(completed) || (event.Creation == nil) == (event.Result == nil) {
			t.Fatalf("unexpected progress event: %+v", event)
		}
		if event.Result != nil {
			completed = append(completed, event.Index)
			if event.Result.Err == nil {
				created = append(created, event.Result.Result.Data.FolderName)
			}
		}
	})
	if err != nil || len(results) != len(rows) || len(completed) != len(rows) {
		t.Fatalf("unexpected batch outcome: %+v, %v, completed %v", results, err, completed)
	}
	wantSuccess := []string{"Good", "same-id-other-space"}
	if !reflect.DeepEqual(created, wantSuccess) || !reflect.DeepEqual(scheduled, wantSuccess) {
		t.Fatalf("unexpected created or scheduled rows: %v, %v", created, scheduled)
	}
	for index, expected := range []string{"", "已关联任务", "本地目录已存在", "Windows 保留名", "文件夹名称重复", "文件夹名称重复", "需求链接重复", "需求链接重复", "有效的飞书需求链接", ""} {
		outcome := results[index]
		if outcome.Index != index || (expected == "" && outcome.Err != nil) || (expected != "" && (outcome.Err == nil || !strings.Contains(outcome.Err.Error(), expected))) {
			t.Fatalf("row %d has unexpected outcome: %+v", index, outcome)
		}
		if expected == "" {
			manifest := outcome.Result.Data
			if len(manifest.Services) != 0 || manifest.RequirementLink != outcome.Row.RequirementLink {
				t.Fatalf("row %d lost its requirement or created services: %+v", index, manifest)
			}
			status := app.TaskRequirementCommentSyncStatus(filepath.Join(root, manifest.TaskDirectoryName), manifest.CreatedAt)
			if status.State != "pending" || status.RequirementURL != manifest.RequirementLink {
				t.Fatalf("row %d did not queue comment synchronization: %+v", index, status)
			}
		}
	}
	if !errors.Is(results[1].Err, workspace.ErrRequirementTaskAlreadyAssociated) {
		t.Fatalf("existing association was not identified: %v", results[1].Err)
	}
	if results[0].Result.Data.FeatureBranch != "feature/300" || strings.Contains(results[0].Result.Data.RequirementLink, "，") || len(commentClient.writes) != 0 {
		t.Fatalf("expected normalized row and deferred remote work: %+v", results[0])
	}
}

func TestCreateTaskBatchRechecksConcurrentAssociationAndPreservesSingleCreate(t *testing.T) {
	app, _, root := taskBatchFixture(t)
	const first = "https://project.feishu.cn/obt/userstory/detail/500"
	const second = "https://project.feishu.cn/obt/userstory/detail/501"
	inserted := false
	results, err := app.CreateTaskBatch(t.Context(), TaskBatchCreateRequest{
		ExpectedTaskRoot: root,
		Rows:             []TaskBatchRow{{RequirementLink: first, FolderName: "batch-collision"}, {RequirementLink: second, FolderName: "batch-continues"}},
	}, func(event TaskBatchCreateProgress) {
		if event.Index != 0 || event.Creation == nil || inserted {
			return
		}
		inserted = true
		if _, err := app.CreateTask(t.Context(), TaskCreateRequest{CreateTaskRequest: workspace.CreateTaskRequest{
			FolderName: "concurrent-single", RequirementLink: "http://project.feishu.cn/OBT/USERSTORY/detail/500?other=1",
		}}, nil); err != nil {
			t.Fatal(err)
		}
	})
	if err != nil || !inserted || len(results) != 2 || !errors.Is(results[0].Err, workspace.ErrRequirementTaskAlreadyAssociated) || !strings.Contains(results[0].Err.Error(), "concurrent-single") || results[1].Err != nil {
		t.Fatalf("unexpected outcomes after concurrent create: %+v, %v", results, err)
	}
	if _, err := app.CreateTask(t.Context(), TaskCreateRequest{CreateTaskRequest: workspace.CreateTaskRequest{
		FolderName: "single-still-allows-duplicate", RequirementLink: first,
	}}, nil); err != nil {
		t.Fatalf("single creation should retain its original duplicate policy: %v", err)
	}
}

func TestCreateTaskBatchKeepsCommittedRowsOnCancellation(t *testing.T) {
	app, _, root := taskBatchFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rows := []TaskBatchRow{
		{RequirementLink: "https://project.feishu.cn/obt/userstory/detail/801", FolderName: "completed"},
		{RequirementLink: "https://project.feishu.cn/obt/userstory/detail/802", FolderName: "rolled-back"},
		{RequirementLink: "https://project.feishu.cn/obt/userstory/detail/803", FolderName: "untouched"},
	}
	results, err := app.CreateTaskBatch(ctx, TaskBatchCreateRequest{ExpectedTaskRoot: root, Rows: rows}, func(event TaskBatchCreateProgress) {
		if event.Index == 1 && event.Creation != nil && event.Creation.Phase == workspace.TaskCreationPhaseSavingManifest && event.Creation.Status == workspace.TaskCreationProgressCompleted {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || len(results) != 2 || results[0].Err != nil || !errors.Is(results[1].Err, context.Canceled) {
		t.Fatalf("unexpected cancellation outcome: %+v, %v", results, err)
	}
	if _, err := app.Manifests.Load(filepath.Join(root, rows[0].FolderName)); err != nil {
		t.Fatalf("earlier completed task was lost: %v", err)
	}
	for _, row := range rows[1:] {
		if _, err := os.Lstat(filepath.Join(root, row.FolderName)); !os.IsNotExist(err) {
			t.Fatalf("canceled batch left directory %s: %v", row.FolderName, err)
		}
	}
}

func TestCreateTaskBatchCreatesLegacyRootOnlyForValidRows(t *testing.T) {
	app, config, root := taskBatchFixture(t)
	missing := filepath.Join(root, "new-tasks")
	config.TaskRoot = &missing
	if err := app.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	request := TaskBatchCreateRequest{ExpectedTaskRoot: missing, Rows: []TaskBatchRow{{FolderName: "invalid", RequirementLink: "invalid"}}}
	results, err := app.CreateTaskBatch(t.Context(), request, nil)
	if err != nil || len(results) != 1 || results[0].Err == nil {
		t.Fatalf("invalid-only submission should complete with a row error: %+v, %v", results, err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("invalid-only submission created the root: %v", err)
	}
	request.Rows = append(request.Rows, TaskBatchRow{FolderName: "first-task", RequirementLink: "https://project.feishu.cn/obt/bug/detail/900"})
	results, err = app.CreateTaskBatch(t.Context(), request, nil)
	if err != nil || len(results) != 2 || results[0].Err == nil || results[1].Err != nil {
		t.Fatalf("expected first valid task in a missing legacy root: %+v, %v", results, err)
	}
	if _, err := app.Manifests.Load(filepath.Join(missing, "first-task")); err != nil {
		t.Fatalf("expected durable first task in the new legacy root: %v", err)
	}
}

func TestCreateTaskBatchRejectsUnavailableProfileRoot(t *testing.T) {
	paths := storage.NewPaths(t.TempDir())
	paths.ProfileID = "batch-test-profile"
	app := &App{Paths: paths, Config: storage.NewConfigStore(paths), Manifests: storage.NewProfileManifestStore(paths)}
	config := domain.DefaultAppConfig()
	missing := filepath.Join(t.TempDir(), "missing")
	config.TaskRoot = &missing
	if err := app.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	request := TaskBatchCreateRequest{ExpectedTaskRoot: missing, Rows: []TaskBatchRow{{FolderName: "first-task", RequirementLink: "https://project.feishu.cn/obt/bug/detail/900"}}}
	if results, err := app.CreateTaskBatch(t.Context(), request, nil); !errors.Is(err, workspace.ErrRequirementTaskBatchRootChanged) || len(results) != 0 {
		t.Fatalf("unavailable profile root should fail preflight: %+v, %v", results, err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("preflight created the unavailable profile root: %v", err)
	}
}

func TestCreateTaskBatchStopsOnRootChange(t *testing.T) {
	app, config, root := taskBatchFixture(t)
	rows := []TaskBatchRow{
		{RequirementLink: "https://project.feishu.cn/obt/userstory/detail/901", FolderName: "completed"},
		{RequirementLink: "https://project.feishu.cn/obt/userstory/detail/902", FolderName: "second"},
		{RequirementLink: "https://project.feishu.cn/obt/userstory/detail/903", FolderName: "third"},
	}
	other := t.TempDir()
	if results, err := app.CreateTaskBatch(t.Context(), TaskBatchCreateRequest{ExpectedTaskRoot: other, Rows: rows}, nil); !errors.Is(err, workspace.ErrRequirementTaskBatchRootChanged) || len(results) != 0 {
		t.Fatalf("stale root should fail preflight: %+v, %v", results, err)
	}
	switched := false
	results, err := app.CreateTaskBatch(t.Context(), TaskBatchCreateRequest{ExpectedTaskRoot: root, Rows: rows}, func(event TaskBatchCreateProgress) {
		if event.Index != 1 || switched {
			return
		}
		switched = true
		config.TaskRoot = &other
		if err := app.Config.Save(config); err != nil {
			t.Fatal(err)
		}
	})
	if !errors.Is(err, workspace.ErrRequirementTaskBatchRootChanged) || len(results) != 2 || results[0].Err != nil || results[1].Err == nil {
		t.Fatalf("unexpected config change outcome: %+v, %v", results, err)
	}
	for _, target := range []string{root, other} {
		for _, row := range rows[1:] {
			if _, err := os.Lstat(filepath.Join(target, row.FolderName)); !os.IsNotExist(err) {
				t.Fatalf("batch switched its creation target or continued: %v", err)
			}
		}
	}
}
