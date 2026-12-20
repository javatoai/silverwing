//go:build windows

package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/documents"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/taskprogress"
)

func TestTaskProgressReaderWindowsAtomicReplace(t *testing.T) {
	home := t.TempDir()
	app, err := application.OpenDesktop(home)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	config := domain.DefaultAppConfig()
	config.TaskRoot = &root
	if err := app.Config.Save(config); err != nil {
		t.Fatal(err)
	}
	m := domain.DefaultTaskManifest()
	m.TaskDirectoryName, m.FolderName = "text-task", "text-task"
	m.CreatedAt = "2026-12-14T08:00:00Z"
	m.FeatureBranch = "feature/reader"
	task := filepath.Join(root, m.TaskDirectoryName)
	if err := os.Mkdir(task, 0700); err != nil {
		t.Fatal(err)
	}
	m.WorkspaceDirectory = task
	scope, err := documents.PrepareLocalTaskMaterials(task)
	if err != nil {
		t.Fatal(err)
	}
	m.RequirementMaterials = domain.RequirementMaterialsDirectory{Status: domain.MaterialsReady, WriteRoot: &scope.Owned}
	if err := app.Manifests.Save(task, m); err != nil {
		t.Fatal(err)
	}
	cli, err := application.OpenCommands(home)
	if err != nil {
		t.Fatal(err)
	}
	appendLog := func(text string) {
		t.Helper()
		_, err := cli.Tasks.TaskProgress(t.Context(), application.TaskProgressRequest{Location: application.TaskLocation{TaskID: m.TaskDirectoryName}, Change: &taskprogress.Change{Kind: taskprogress.Log, Text: text}})
		if err != nil {
			t.Fatal(err)
		}
	}
	appendLog("记录一")
	path := filepath.Join(task, "process.json")
	rel, err := filepath.Rel(task, path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	live := &materialsLiveRefreshState{ctx: ctx, cancel: cancel, done: make(chan struct{}), ready: make(chan struct{}), wake: make(chan struct{}, 1), selected: filepath.ToSlash(rel)}
	notify := make(chan struct{}, 1)
	go live.run(task, func() {
		select {
		case notify <- struct{}{}:
		default:
		}
	})
	defer func() { cancel(); <-live.done }()
	select {
	case <-live.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("watch not ready")
	}
	appendLog("记录二")
	select {
	case <-notify:
	case <-time.After(5 * time.Second):
		t.Fatal("missed CLI atomic write")
	}
	live.mu.Lock()
	touched := live.touched && live.pending && !live.failed
	live.mu.Unlock()
	if !touched {
		t.Fatal("selected progress not marked for reread")
	}
	files, err := documents.OpenTaskFilesScope(task)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	result, err := files.Read(t.Context(), rel)
	if err != nil || !result.Content.ReadOnly || !strings.Contains(result.Content.Text, "记录一") || !strings.Contains(result.Content.Text, "记录二") {
		t.Fatalf("task file preview failed: %+v %v", result, err)
	}
}
