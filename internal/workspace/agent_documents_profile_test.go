package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

const previousProjectRulesPriority = "项目资料中的规则优先于全局规则。"

const requiredTaskRules = "**阅读并遵守任务规则。** 完整阅读本文件"
const explorationAndAlignmentTips = "用户要求先确认口径或计划时，等确认后再改代码"
const worktreeGapTips = "sw worktree request --service"

func assertProfileProjectMaterialsRules(t *testing.T, content, checkoutRoot string) {
	t.Helper()
	rulesPath := filepath.Join(checkoutRoot, domain.ProjectInstructionsDirectory, AgentRouterFileName)
	for _, want := range []string{"- 项目资料规则 `" + rulesPath + "`", "先读与任务相关的项目研发资料", "以用户本地全局规则为准", "资料缺失或过期时", "从实际使用入口验证"} {
		if !strings.Contains(content, want) {
			t.Errorf("missing project guidance %q", want)
		}
	}
	if strings.Contains(content, previousProjectRulesPriority) {
		t.Errorf("router still contains the previous project rules priority: %s", content)
	}
}

func TestProfileTaskDocumentsAndPreviewOmitTaskRules(t *testing.T) {
	paths := storage.NewPaths(t.TempDir())
	paths.ProfileID = "profile"
	service := NewAgentDocumentService(paths, storage.NewProfileManifestStore(paths))
	manifest := domain.DefaultTaskManifest()
	manifest.ProjectInstructionsGitURL = "https://example.invalid/old-project.git"
	manifest.TaskDirectoryName = "task"
	manifest.RequirementLink = "https://project.feishu.cn/obt/userstory/detail/123"
	manifest.AgentContext = &domain.AgentTaskContext{}
	root := t.TempDir()
	task := filepath.Join(root, manifest.TaskDirectoryName)
	if err := os.Mkdir(task, 0o755); err != nil {
		t.Fatal(err)
	}
	config := domain.DefaultAppConfig()
	config.TaskRoot = &root
	config.ProjectInstructionsGitURL = "https://example.invalid/project-materials.git"
	config.ProjectInstructionsGitLocalRoot = filepath.Join(t.TempDir(), "project-checkout")
	notes := "旧版任务专属规则"
	router, err := service.writeTaskDocuments(task, manifest, config, &notes, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(service.TaskNotesFile(task)); !os.IsNotExist(err) {
		t.Fatalf("task rules file should be absent: %v", err)
	}
	content, err := os.ReadFile(router)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{
		manifest.RequirementLink, "## 任务交接（仅 Agent CLI 创建）", ".workspace/HANDOFF.md", "## Worktree 范围",
		"未经明确许可不得新建 Worktree、切换或重命名分支", "sw task services --json", "主仓库和其他本地服务只读", "data.worktree_auto_approve", "data.worktree_auto_reuse", "同名分支转人工确认", "sw task current --json", "sw worktree doctor --json", "--changes", "diagnosis.can_edit", "目录失效或分支不符", "说明缺少什么、原因及受阻改动",
		worktreeGapTips, "--wait --json", "sw worktree list --json", "重新读取本文件", "用户拒绝", "超时",
		explorationAndAlignmentTips,
		requiredTaskRules, "- 全局规则 `" + paths.GlobalAgents + "`",
	} {
		if !strings.Contains(string(content), value) {
			t.Errorf("missing %q in router: %s", value, content)
		}
	}
	assertProfileProjectMaterialsRules(t, string(content), config.ProjectInstructionsGitLocalRoot)
	if strings.Contains(string(content), AgentRulesFileName) || strings.Contains(string(content), "任务专属规则") {
		t.Errorf("router still routes to task rules: %s", content)
	}
	for _, removed := range []string{"## 系统元数据", "任务清单是只读元数据", "存在时，是 Agent CLI 任务的交接记录"} {
		if strings.Contains(string(content), removed) {
			t.Errorf("router still contains %q", removed)
		}
	}
	preview, err := service.RenderPreviewChecked(task, manifest, config, notes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(task, AgentWorkspaceDir, AgentDirectoryName, "TASK-CONTEXT.md")); !os.IsNotExist(err) {
		t.Fatalf("standalone context was generated: %v", err)
	}
	wantRouter := AgentDocumentPreviewFile{RelativePath: AgentRouterFileName, Content: string(content)}
	if len(preview.Files) != 1 || preview.Files[0] != wantRouter {
		t.Fatalf("preview should only contain the generated AGENTS.md: %+v", preview.Files)
	}
	config.ProjectInstructionsGitURL, config.ProjectInstructionsGitLocalRoot = "", ""
	manifest.AgentContext = nil
	withoutProject := service.taskInstructionsBlock(manifest, config)
	if !strings.Contains(withoutProject, paths.GlobalAgents) {
		t.Errorf("missing global rules without project materials: %s", withoutProject)
	}
	if !strings.Contains(withoutProject, requiredTaskRules) || !strings.Contains(withoutProject, explorationAndAlignmentTips) {
		t.Errorf("missing task rules or exploration and alignment tips without project materials: %s", withoutProject)
	}
	if !strings.Contains(withoutProject, worktreeGapTips) || !strings.Contains(withoutProject, "从实际使用入口验证") || !strings.Contains(withoutProject, "当前没有可写工作区") {
		t.Errorf("missing the Worktree gap tips without project materials: %s", withoutProject)
	}
	for _, unexpected := range []string{"- 项目资料规则", "先读与任务相关的项目研发资料", "项目规则与用户本地全局规则冲突", ".workspace/HANDOFF.md"} {
		if strings.Contains(withoutProject, unexpected) {
			t.Errorf("unexpected %q without project materials: %s", unexpected, withoutProject)
		}
	}

	base := "origin/master"
	config.Repositories = []domain.RepositoryConfig{{Name: "do-not-inline-other-repositories", RootPath: t.TempDir()}}
	manifest.Services = []domain.ServiceWorkspace{{
		ModuleName: "app", BaseRef: &base, ServiceName: "example-service", WorktreePath: filepath.Join(task, "example-service"),
		Branch: "feature/example", Strategy: domain.WorkspaceStandardWorktree,
	}}
	withWorktree := service.taskInstructionsBlock(manifest, config)
	if strings.Contains(withWorktree, "do-not-inline-other-repositories") || !strings.Contains(withWorktree, "| example-service | app | `feature/example` | origin/master |") || !strings.Contains(withWorktree, worktreeGapTips) {
		t.Errorf("missing the current Worktree or gap tips in a task with a Worktree: %s", withWorktree)
	}
}

func TestProfileTaskDocumentUpdatesPreserveUserTextAndOldRules(t *testing.T) {
	for _, operation := range []string{"regenerate", "rebind"} {
		t.Run(operation, func(t *testing.T) {
			paths := storage.NewPaths(t.TempDir())
			paths.ProfileID = "profile"
			service := NewAgentDocumentService(paths, storage.NewProfileManifestStore(paths))
			manifest := domain.DefaultTaskManifest()
			manifest.TaskDirectoryName = "task"
			manifest.ProjectInstructionsGitURL = "https://example.invalid/project.git"
			root := t.TempDir()
			config := domain.DefaultAppConfig()
			config.TaskRoot = &root
			config.ProjectInstructionsGitURL = manifest.ProjectInstructionsGitURL
			task := filepath.Join(root, manifest.TaskDirectoryName)
			if err := os.Mkdir(task, 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := service.EnsureTaskDocuments(task, manifest, config); err != nil {
				t.Fatal(err)
			}
			const header = "\ufeff# 我的任务说明\r\n\r\n"
			const tail = "\r\n\r\n## 手写说明\r\n\r\n保留这里的内容。\r\n"
			previousBlock := profileRouterStart + "\n请阅读 `.workspace/agent/TASK-RULES.md`。\n\n规则优先级为任务专属规则、项目指令、全局规则。\n\n" +
				previousProjectRulesPriority + "\n\n" +
				"## 系统元数据\n\n- 任务清单是只读元数据；不要手动改写。\n- `.workspace/HANDOFF.md` 存在时，是 Agent CLI 任务的交接记录。\n\n" + profileRouterEnd
			router := filepath.Join(task, AgentRouterFileName)
			if err := os.WriteFile(router, []byte(header+previousBlock+tail), 0o600); err != nil {
				t.Fatal(err)
			}
			const notes = "旧规则保留\r\n  \r\n"
			rules := service.TaskNotesFile(task)
			if err := os.MkdirAll(filepath.Dir(rules), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(rules, []byte(notes), 0o600); err != nil {
				t.Fatal(err)
			}
			config.ProjectInstructionsGitLocalRoot = filepath.Join(t.TempDir(), "active-project-checkout")
			var err error
			if operation == "regenerate" {
				_, err = service.regenerateTaskDocuments(task, manifest, config)
			} else {
				err = service.RebindProfileTaskDocuments(task, manifest, config)
			}
			if err != nil {
				t.Fatal(err)
			}
			content, err := os.ReadFile(router)
			want := header + service.taskInstructionsBlock(manifest, config) + tail
			if err != nil || string(content) != want || strings.Contains(string(content), AgentRulesFileName) || strings.Contains(string(content), "## 系统元数据") {
				t.Fatalf("managed router or user text differ: %q %v", content, err)
			}
			if !strings.Contains(string(content), requiredTaskRules) || !strings.Contains(string(content), explorationAndAlignmentTips) {
				t.Errorf("missing task rules or exploration and alignment tips in the updated router: %s", content)
			}
			if !strings.Contains(string(content), worktreeGapTips) {
				t.Errorf("missing the Worktree gap tips in the updated router: %s", content)
			}
			assertProfileProjectMaterialsRules(t, string(content), config.ProjectInstructionsGitLocalRoot)
			preserved, err := os.ReadFile(rules)
			if err != nil || string(preserved) != notes {
				t.Fatalf("old rules changed: %q %v", preserved, err)
			}
		})
	}
}

func TestRegenerateProfileRouterReplacesKnownLegacyRules(t *testing.T) {
	const tail = "\r\n<!-- silverwing:materials:start -->\r\n资料目录\r\n<!-- silverwing:materials:end -->\r\n\r\n手写说明\r\n"
	const block = profileRouterStart + "\n最新项目资料和全局规则\n" + profileRouterEnd
	legacy := renderLegacyTaskRouter(`D:\旧配置\agents\global.md`, `D:\旧配置\agents\groups\testing.md`)
	legacy = strings.Replace(legacy, taskScopeRule, legacyTaskScopeRule, 1)
	result, err := replaceGeneratedRouter("\ufeff"+strings.ReplaceAll(legacy, "\n", "\r\n")+tail, block, true)
	want := "\ufeff# 任务说明\r\n\r\n" + strings.ReplaceAll(block, "\n", "\r\n") + "\r\n" + tail
	if err != nil || result != want {
		t.Fatalf("legacy generated rules or user text differ: %q %v", result, err)
	}
}

func TestRegenerateTaskAgentsRejectsBrokenManagedBlocks(t *testing.T) {
	block := profileRouterStart + "\nlatest\n" + profileRouterEnd
	for _, invalid := range []string{
		profileRouterStart,
		profileRouterEnd + "\n" + profileRouterStart,
		block + "\n" + block,
		block + "\n" + materialsCatalogEnd,
		profileRouterStart + "\n" + materialsCatalogStart + "\n" + profileRouterEnd + "\n" + materialsCatalogEnd,
	} {
		if updated, err := replaceGeneratedRouter(invalid, block, true); err == nil || updated != "" {
			t.Fatalf("accepted invalid managed blocks: %q %v", invalid, err)
		}
	}
}
