package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"silverwing-go/internal/documents"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

func TestTaskProgressInstructionsAcrossMaterialsLocations(t *testing.T) {
	const progressFile = documents.TaskProgressFile
	const heading = "\n## 任务进展记录\n"
	const handWritten = "\r\n## 手写说明\r\n保留原文。\r\n"
	const progressRecord = `{"version":1,"entries":[]}`
	for _, tt := range []struct {
		name   string
		status domain.RequirementMaterialsStatus
	}{
		{"formal", domain.MaterialsReady},
		{"local", domain.MaterialsReady},
		{"failed", domain.MaterialsFailed},
		{"unconfigured", domain.MaterialsNotRequested},
	} {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			paths := storage.NewPaths(filepath.Join(base, "profile"))
			paths.ProfileID = "profile"
			service := NewTaskApplicationService(storage.NewProfileManifestStore(paths),
				NewGitClient(nil, filepath.Join(base, "git-must-not-run")), paths)
			config := domain.DefaultAppConfig()
			root := filepath.Join(base, "tasks")
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			config.TaskRoot = &root
			request := CreateTaskRequest{FolderName: "任务"}
			task := filepath.Join(root, request.FolderName)
			local := documents.LocalTaskMaterials(task)
			owned := local.Owned
			materials := domain.RequirementMaterialsDirectory{Status: tt.status}
			wantLocation := "任务资料目录（可读写，仅保存在当前任务内，不参与需求资料 Git 同步）"
			if tt.name != "local" {
				request.RequirementLink = "https://project.feishu.cn/obt/userstory/detail/123"
			}
			switch tt.name {
			case "formal":
				owned = filepath.Join(base, domain.RequirementsDirectory, "2026", "123-任务", "研发")
				scope, ok := documents.AnnualScope(owned)
				if !ok {
					t.Fatal("formal fixture is outside the annual layout")
				}
				if err := os.Mkdir(scope.Base, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := scope.EnsureLocal(); err != nil {
					t.Fatal(err)
				}
				materials.WriteRoot = &owned
				wantLocation = "本人正式资料目录（可读写）"
			case "failed":
				reason := "测试资料目录暂不可用"
				materials.FailureReason = &reason
				wantLocation = reason
			case "unconfigured":
				wantLocation = ""
			}
			service.RequirementMaterials = func(context.Context, domain.AppConfig, string, string) (domain.RequirementMaterialsDirectory, *string, error) {
				id := "123"
				return materials, &id, nil
			}
			preview, err := service.PreviewAgentInstructions(context.Background(), config, request, materials)
			if err != nil {
				t.Fatal(err)
			}
			if len(preview.Files) != 1 || preview.Files[0].RelativePath != AgentRouterFileName {
				t.Fatalf("unexpected preview files: %v", preview.Files)
			}
			if _, err := os.Lstat(task); !os.IsNotExist(err) {
				t.Fatalf("preview unexpectedly created the task: %v", err)
			}
			manifest, err := service.CreateTask(context.Background(), config, request)
			if err != nil {
				t.Fatal(err)
			}
			if manifest.RequirementMaterials.Status != tt.status {
				t.Fatalf("wrong fixture materials status: %v", manifest.RequirementMaterials.Status)
			}
			router := filepath.Join(task, AgentRouterFileName)
			generated, err := os.ReadFile(router)
			if err != nil {
				t.Fatal(err)
			}
			section := func(content string) string {
				t.Helper()
				_, managed, hasStart := strings.Cut(content, profileRouterStart)
				managed, _, hasEnd := strings.Cut(managed, profileRouterEnd)
				_, progress, hasProgress := strings.Cut(managed, heading)
				if !hasStart || !hasEnd || !hasProgress {
					t.Fatalf("task progress instructions are absent from the managed block: %s", content)
				}
				progress, _, _ = strings.Cut(progress, "\n## ")
				return progress
			}
			previewText := preview.Files[0].Content
			progress := section(string(generated))
			if section(previewText) != progress {
				t.Fatal("preview and generation differ in task progress instructions")
			}
			for _, want := range []string{"sw task progress show --json", "sw task progress update", "--if-revision", "search --type delivery", "sw task progress search", "sw task progress correct", "--request-id", "sw task progress --help", "上下文压缩", "群聊", "当前卡点", "脱敏", "只通过 CLI", "任务根目录", "process.json", "不上传", "--title", "--occurred-at", "decision add", "conclusion add", "--conclusion", "plan add", "blocker add", "Windows 会提示新增事项", "按用户明确要求脱敏"} {
				if !strings.Contains(progress, want) {
					t.Errorf("task progress instructions are missing %q", want)
				}
			}
			for _, text := range []string{previewText, string(generated)} {
				if strings.Contains(text, "任务进展.md") || strings.Contains(text, "任务进展.json") {
					t.Fatal("CLI-managed progress must not direct agents to hand-edit files")
				}
				if !strings.Contains(text, wantLocation) || tt.status == domain.MaterialsReady && !strings.Contains(text, owned) {
					t.Fatalf("missing the %s materials location in AGENTS.md: %s", tt.name, text)
				}
			}
			progressPath := filepath.Join(task, progressFile)
			for _, path := range []string{progressPath, filepath.Join(owned, documents.LegacyTaskProgressFile), filepath.Join(local.Owned, documents.LegacyTaskProgressFile)} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("generation unexpectedly created %s: %v", path, err)
				}
			}
			if err := os.MkdirAll(owned, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(progressPath, []byte(progressRecord), 0o600); err != nil {
				t.Fatal(err)
			}
			oldRouter := strings.Replace(string(generated), heading+progress, "", 1) + handWritten
			if err := os.WriteFile(router, []byte(oldRouter), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := service.RegenerateTaskAgents(context.Background(), config, task); err != nil {
				t.Fatal(err)
			}
			updated, err := os.ReadFile(router)
			if err != nil || !strings.HasSuffix(string(updated), handWritten) || section(string(updated)) != progress {
				t.Fatalf("regeneration changed the handwritten text or failed to restore the rule: %v", err)
			}
			if saved, err := os.ReadFile(progressPath); err != nil || string(saved) != progressRecord {
				t.Fatalf("regeneration changed recorded progress: %q %v", saved, err)
			}
		})
	}
}

func TestTaskProgressInstructionUsesActiveMaterialsClone(t *testing.T) {
	base := t.TempDir()
	paths := storage.NewPaths(filepath.Join(base, "profile"))
	paths.ProfileID = "profile"
	store := storage.NewProfileManifestStore(paths)
	service := NewAgentDocumentService(paths, store)
	root, repo, role := filepath.Join(base, "tasks"), filepath.Join(base, "current"), "研发"
	cfg := domain.DefaultAppConfig()
	cfg.TaskRoot, cfg.RequirementMaterialsRoot, cfg.RequirementMaterialsSubdirectory = &root, &repo, &role
	cfg.MaterialsGitSync = &domain.MaterialsGitSyncSettings{LocalRoot: repo}
	m := domain.DefaultTaskManifest()
	m.TaskDirectoryName, m.FolderName = "test", "test"
	m.CreatedAt, m.UpdatedAt = "2026-12-14T00:00:00Z", "2026-12-14T00:00:00Z"
	task := filepath.Join(root, m.TaskDirectoryName)
	rel := filepath.Join(domain.RequirementsDirectory, "2026", "101-test", role)
	previous, current := filepath.Join(base, "old", rel), filepath.Join(repo, rel)
	if err := os.MkdirAll(current, 0755); err != nil {
		t.Fatal(err)
	}
	m.RequirementMaterials = domain.RequirementMaterialsDirectory{Status: domain.MaterialsReady, WriteRoot: &previous}
	if err := store.Save(task, m); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(task, AgentRouterFileName)
	old := service.RenderPreview(task, m, domain.DefaultAppConfig(), "").Files[0].Content
	if !strings.Contains(old, previous) {
		t.Fatal("wrong fixture")
	}
	if err := os.WriteFile(path, []byte(old+"\n手写内容\n"), 0600); err != nil {
		t.Fatal(err)
	}
	preview, err := service.RenderPreviewChecked(task, m, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RebindProfileTaskDocuments(task, m, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.HasSuffix(string(raw), "手写内容\n") {
		t.Fatal("lost authored text", err)
	}
	for _, content := range []string{preview.Files[0].Content, string(raw)} {
		if !strings.Contains(content, current) || strings.Contains(content, previous) || !strings.Contains(content, "sw task progress show --json") {
			t.Fatalf("incorrect materials clone or CLI guidance: %s", content)
		}
	}
	if *m.RequirementMaterials.WriteRoot != previous {
		t.Fatal("modified original binding")
	}
}
