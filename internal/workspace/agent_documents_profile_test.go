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

const scopeAndAlignmentTips = "- **按本轮范围推进。** 以用户最新确认的要求为准，完成最小且可独立验收的改动。优先复用现有实现，保留工作区已有的未提交改动。确需扩大本轮范围时，先说明影响并与用户确认。\n" +
	"- **先对齐口径，再开发。** 本轮需求的业务规则、改动范围或验收标准存在冲突、不一致或尚未明确时，须主动向用户说明分歧、影响和待确认事项，等用户确认后再开始本轮开发。等待确认期间可以阅读资料、核对现状和整理方案。"

const worktreeGapTips = "- **先核对 Worktree 是否齐全。** 如果本轮需要修改代码，而当前任务没有可用的 Worktree，或已有 Worktree 缺少所需代码，请结合需求、项目资料和调用链，评估缺少哪些项目、服务或模块。向用户逐项说明需要添加什么、为什么需要，以及哪些改动因此受阻，并请用户在 Silverwing 的当前任务中添加对应 Worktree。等所需 Worktree 就绪后，再开展依赖它们的代码修改。\n" +
	"- 仅需分析或整理资料时，按现有资料继续。已关联的工作区目录不可用时，请指出具体模块，并提示用户通过 Silverwing 修复工作区。\n" +
	"- 需要移除服务时，请先让用户在 Silverwing 的当前任务中删除对应的 Worktree。"

func assertProfileProjectMaterialsRules(t *testing.T, content, checkoutRoot string) {
	t.Helper()
	rulesPath := filepath.Join(checkoutRoot, domain.ProjectInstructionsDirectory, AgentRouterFileName)
	const instructions = "- **先读资料。** 开始处理任务前，必须阅读项目资料规则文件和与当前任务相关的项目研发资料。分析、实现和验证均须遵循其中的要求。与用户本地全局规则冲突时，以用户本地全局规则为准。\n" +
		"- **遇到资料缺口。** 资料缺失、过期，或按优先级处理后仍有歧义时，指出具体文件、待确认事项和影响。等待确认期间，可以核对已有依据和整理方案，待业务口径确认后再开始开发。\n" +
		"- **按要求验收。** 从任务的实际使用入口验证主流程和关键边界。界面改动核对实际页面，逻辑改动运行相关测试。交付时说明验证结果和仍待验证的事项。"
	if !strings.Contains(content, "- 项目资料规则 `"+rulesPath+"`\n\n"+instructions) {
		t.Errorf("missing project materials rules below the configured path: %s", content)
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
		"必须使用用户提供的 Worktree，切换或重命名其分支以及新建 Worktree 前，均须先询问用户并获得明确许可。",
		worktreeGapTips,
		scopeAndAlignmentTips,
		"必须先阅读并遵守下列规则文件。", "- 全局规则 `" + paths.GlobalAgents + "`",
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
	if !strings.Contains(withoutProject, scopeAndAlignmentTips) {
		t.Errorf("missing the scope and alignment tips without project materials: %s", withoutProject)
	}
	if !strings.Contains(withoutProject, worktreeGapTips) {
		t.Errorf("missing the Worktree gap tips without project materials: %s", withoutProject)
	}
	for _, unexpected := range []string{"- 项目资料规则", "先读资料。", "遇到资料缺口。", "按要求验收。", ".workspace/HANDOFF.md"} {
		if strings.Contains(withoutProject, unexpected) {
			t.Errorf("unexpected %q without project materials: %s", unexpected, withoutProject)
		}
	}

	manifest.Services = []domain.ServiceWorkspace{{
		ServiceName: "example-service", WorktreePath: filepath.Join(task, "example-service"),
		Branch: "feature/example", Strategy: domain.WorkspaceStandardWorktree,
	}}
	withWorktree := service.taskInstructionsBlock(manifest, config)
	if !strings.Contains(withWorktree, "| example-service |") || !strings.Contains(withWorktree, worktreeGapTips) {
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
			if !strings.Contains(string(content), scopeAndAlignmentTips) {
				t.Errorf("missing the scope and alignment tips in the updated router: %s", content)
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
