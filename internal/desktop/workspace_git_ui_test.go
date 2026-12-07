package desktop

import (
	"strings"
	"testing"

	"silverwing-go/internal/application"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/ui"
)

func TestWorkspaceGitSinglePreviewRetainsCommitMessageFocus(t *testing.T) {
	item := application.Workspace{Name: "payment", Path: "C:/tasks/payment/api", Branch: "feature/payment"}
	state := &workspaceGitFlowState{
		Scope: "single", Mode: workspaceGitModeCommit, Open: true, Loading: true, Single: item,
		Messages: map[string]string{}, Previews: map[string]workspace.WorkspaceGitChangePreview{},
	}
	appState := &app{workspaceUnit: workspaceController{state: workspaceState{workspaceGit: &workspaceGitState{flow: state}}}}
	tester := ui.NewTester(func() { appState.renderWorkspaceGitDialogs(setTheme(false)) }, 760, 580)
	if !tester.HasText("正在读取变更预览…") {
		t.Fatal("commit dialog omitted its initial loading text")
	}
	const field = "提交信息 payment"
	if err := tester.Focus(field); err != nil {
		t.Fatal(err)
	}
	tester.Type("支付")
	key := workspaceGitUIKey(item.Path)
	state.Previews[key] = workspace.WorkspaceGitChangePreview{WorkspacePath: item.Path, Files: []string{"api.go"}}
	state.Loading, state.PreviewLoaded = false, true
	state.publish()
	tester.Frame()
	if tester.HasText("正在读取变更预览…") || !tester.Focused(field) {
		t.Fatal("receiving a Git preview left stale loading text or lost the editor focus")
	}
	tester.Type("优化")
	if state.Messages[key] != "支付优化" {
		t.Fatalf("preview hot update lost or reset the commit draft: %q", state.Messages[key])
	}
	tester.Key(0, ui.KeyEscape)
	if appState.currentWorkspaceGitFlow() != nil || tester.HasText("提交") {
		t.Fatal("closing the commit dialog did not release its flow")
	}
}

func TestWorkspaceGitBatchRetainedSelectionAndResults(t *testing.T) {
	changed := application.Workspace{Name: "payment", Path: "C:/tasks/payment/api", Branch: "feature/payment"}
	clean := application.Workspace{Name: "reporting", Path: "C:/tasks/payment/reporting", Branch: "feature/payment"}
	taskFixture := task{id: "payment", workspaces: []application.Workspace{changed, clean}}
	changedKey, cleanKey := workspaceGitUIKey(changed.Path), workspaceGitUIKey(clean.Path)
	state := &workspaceGitFlowState{
		TaskID: taskFixture.id, Scope: "batch", Mode: workspaceGitModeCommitAndPush, Open: true, Loading: true,
		Messages: map[string]string{}, Selected: map[string]bool{changedKey: true},
		Previews: map[string]workspace.WorkspaceGitChangePreview{},
	}
	appState := &app{
		taskUnit:      taskController{state: taskState{selected: 0, tasks: []task{taskFixture}}},
		workspaceUnit: workspaceController{state: workspaceState{workspaceGit: &workspaceGitState{flow: state}}},
	}
	tester := ui.NewTester(func() { appState.renderWorkspaceGitDialogs(setTheme(false)) }, 760, 630)
	state.Previews[changedKey] = workspace.WorkspaceGitChangePreview{WorkspacePath: changed.Path, Files: []string{"api.go"}, DiffStat: "api.go | 1 +"}
	state.Previews[cleanKey] = workspace.WorkspaceGitChangePreview{WorkspacePath: clean.Path}
	state.Loading, state.PreviewLoaded = false, true
	state.publish()
	tester.Frame()
	if !tester.HasText("api.go") {
		t.Fatal("Git preview did not reveal the selected workspace's changed file")
	}
	if err := tester.Focus("提交信息 payment"); err != nil {
		t.Fatal(err)
	}
	tester.Type("保留草稿")
	if err := tester.Click("全不选"); err != nil {
		t.Fatal(err)
	}
	if state.Selected[changedKey] || tester.HasText("api.go") {
		t.Fatal("clearing selection left the old preview visible")
	}
	if err := tester.Click("全选"); err != nil {
		t.Fatal(err)
	}
	if !state.Selected[changedKey] || !state.Selected[cleanKey] || !tester.HasText("无本地变更，仅推送已有提交") {
		t.Fatal("selecting all failed to show the selected clean workspace's push-only status")
	}
	if err := tester.Focus("提交信息 payment"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyRight)
	tester.Type("继续")
	if draft := state.Messages[changedKey]; !strings.Contains(draft, "保留草稿") || !strings.Contains(draft, "继续") {
		t.Fatalf("batch commit draft changed on deselect and reselect: %q", draft)
	}

	result := workspace.WorkspaceGitBatchResult{Items: []workspace.WorkspaceGitBatchItemResult{{
		WorkspacePath: changed.Path, ServiceName: changed.Name, Branch: changed.Branch,
		PushState: workspace.WorkspaceGitFailed, Message: "推送失败",
	}}}
	appState.applyWorkspaceGitFlowResult(application.Action{Kind: "workspace.batch", TaskID: state.TaskID}, application.ActionResult{Data: result})
	tester.Frame()
	if !tester.HasText("批量 Git 操作结果") || !tester.HasText("推送失败") || !tester.HasText("仅重试失败项") || tester.HasText("全选") {
		t.Fatal("retained Git flow did not transition to the batch result")
	}
	if err := tester.Click("复制全部结果"); err != nil {
		t.Fatal(err)
	}
	if copied := tester.Clipboard(); copied != "payment [feature/payment] 推送失败" {
		t.Fatalf("result copy did not use the actual failed workspace: %q", copied)
	}
}
