package desktop

import (
	"encoding/json"
	"slices"
	"testing"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/ui"
)

func TestWorktreeRequestReviewRequiresDesktopConfirmation(t *testing.T) {
	for _, scenario := range []struct {
		mode  string
		dark  bool
		width int
	}{{"services", false, 420}, {"modules", true, 740}} {
		t.Run(scenario.mode, func(t *testing.T) {
			cfg := domain.DefaultAppConfig()
			cfg.Services = []domain.ServiceConfig{{ID: "orders", DisplayName: "订单服务", RepositoryID: "repo", Enabled: true, DevelopmentTool: domain.DevelopmentToolIntelliJIdea, Bootstrap: domain.BootstrapConfig{Commands: []domain.BootstrapCommand{}, CopyRules: []domain.BootstrapCopyRule{}}, MasterBranch: "origin/main",
				Modules: []domain.ServiceModuleConfig{
					{ID: "api", Name: "API", Strategy: domain.WorkspaceStandardWorktree, TagMode: domain.TagBuildMergeToTargetBranch, CustomCommands: []domain.WorkspaceCommandConfig{}},
					{ID: "worker", Name: "Worker", Strategy: domain.WorkspaceStandardWorktree, TagMode: domain.TagBuildMergeToTargetBranch, CustomCommands: []domain.WorkspaceCommandConfig{}},
				}}}
			raw, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			row := task{id: "task", path: t.TempDir(), branch: "feature/test", createdAt: "original", updated: "initial"}
			if scenario.mode == "modules" {
				row.serviceIDs = []string{"orders"}
			}
			s := &app{taskUnit: taskController{state: taskState{tasks: []task{row}}}, inputs: map[string]*string{}}
			s.snapshot.ConfigJSON = string(raw)
			s.settingsUnit.state.configJSON = string(raw)
			r := application.WorktreeRequest{ID: "request", ServiceID: "orders", ModuleID: "worker", Service: "订单服务", Module: "Worker", Reason: "验证订单状态"}
			s.workspaceUnit.state.worktreeInbox = &worktreeInbox{owner: worktreeOwner(row), items: []application.WorktreeRequest{r}}
			tester := ui.NewTester(func() {
				p := setTheme(scenario.dark)
				s.renderWorktreeRequest(p, row, r)
			}, float32(scenario.width), 160)
			if !tester.HasText("验证订单状态") || !tester.HasText("待添加 · 订单服务 / Worker") {
				t.Fatal("missing request details")
			}
			if err := tester.Click("查看申请"); err != nil {
				t.Fatal(err)
			}
			state := s.workspaceUnit.state.workspaceAppend
			if state == nil || state.mode != scenario.mode || !state.open || state.pending || state.previewSignature != "" ||
				!slices.Equal(state.moduleOrder["orders"], []string{"worker"}) || s.busy {
				t.Fatalf("review did not open a single-module draft: %+v, error=%s, task=%+v", state, s.lastError, s.taskUnit.currentTask())
			}
			if scenario.mode == "services" && !state.selectedServices["orders"] {
				t.Fatal("service not selected")
			}
			s.closeTaskAppend(state)
			if len(s.worktreeRequestsFor(row)) != 1 {
				t.Fatal("cancel dismissed proposal")
			}
			s.taskUnit.state.tasks[0].createdAt = "replacement"
			s.reviewWorktreeRequest(row, r)
			if s.workspaceUnit.state.workspaceAppend != nil || len(s.worktreeRequestsFor(s.taskUnit.currentTask())) != 0 {
				t.Fatal("proposal reused for replacement task")
			}
		})
	}
}
