package desktop

import (
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

func TestTaskCreationWorkspacePreviewFollowsDraft(t *testing.T) {
	s, tester := taskCreationCompactFixture(t, 1100, false, 2)
	state := s.taskUnit.state.taskCreation
	s.setTaskCreationServiceSelected("service", false)
	tester.Frame()

	const previewLabel = "待创建工作区"
	const selectService = "选择服务：fixture-service"
	if _, ok := tester.Find(previewLabel); ok {
		t.Fatal("empty selection should have no workspace preview")
	}
	if err := tester.Click(selectService); err != nil {
		t.Fatal(err)
	}
	preview, shown := tester.Find(previewLabel)
	branch, hasBranch := tester.Find("任务分支输入")
	services, hasServices := tester.Find("任务服务与模块")
	footer, hasFooter := tester.Find("检查并创建任务")
	if !shown || !hasBranch || !hasServices || !hasFooter ||
		preview.Y < branch.Y+branch.H || preview.X+preview.W > services.X || preview.Y+preview.H > footer.Y {
		t.Fatalf("workspace preview must update below the task branch, left of services and above the footer: preview=%+v branch=%+v services=%+v footer=%+v", preview, branch, services, footer)
	}
	for _, text := range []string{"2 个工作区", "API · Worktree", "Worker · 独立克隆"} {
		if !tester.HasText(text) {
			t.Fatalf("mixed workspace preview missing %q", text)
		}
	}
	if err := tester.Click("配置服务：fixture-service"); err != nil {
		t.Fatal(err)
	}
	compactCreationEdit(t, tester, "模块名称 · service:api", "API-edited")
	compactCreationEdit(t, tester, "模块目标分支 · service:api", "feature/preview_check")
	if err := tester.Click("Worker"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("克隆分支选择器"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("origin/develop"); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"API-edited · Worktree", "feature/preview_check", "origin/develop"} {
		r, found := tester.Find(text)
		if !found || r.X+r.W > services.X || r.Y < preview.Y || r.Y+r.H > footer.Y {
			t.Fatalf("workspace preview missing updated draft text %q in left pane: %+v", text, r)
		}
	}

	viewport, _ := tester.Find("任务服务列表")
	scrollTaskCreationRight(t, tester, viewport, 10000)
	clickTaskCreationVisible(t, tester, "添加临时模块", viewport)
	order := state.moduleOrder["service"]
	if len(order) != 3 {
		t.Fatalf("temporary module was not appended: %v", order)
	}
	temporary := state.moduleData["service"][order[2]]
	if !tester.HasText("3 个工作区") || !tester.HasText(temporary.Name+" · Worktree") {
		t.Fatal("temporary module did not enter the workspace preview")
	}
	payload, err := s.taskCreationPayload()
	if err != nil {
		t.Fatal(err)
	}
	selections := payload["serviceSelections"].([]workspace.TaskServiceSelection)
	if len(selections) != 1 || selections[0].ServiceID != "service" || len(selections[0].Modules) != 3 {
		t.Fatalf("workspace preview count diverged from submission: %+v", selections)
	}
	modules := selections[0].Modules
	if modules[0].Name != "API-edited" || modules[0].TargetBranch != "feature/preview_check" ||
		modules[1].Strategy != domain.WorkspaceIndependentClone || modules[1].BaseRef != "origin/develop" || modules[1].TargetBranch != "" ||
		modules[2].ID != temporary.ID || modules[2].Source != domain.TaskModuleTemporary {
		t.Fatalf("workspace preview data diverged from submission: %+v", modules)
	}
	clickTaskCreationVisible(t, tester, "删除模块 "+temporary.Name, viewport)
	if tester.HasText(temporary.Name+" · Worktree") || !tester.HasText("2 个工作区") {
		t.Fatal("removed temporary module stayed visible")
	}
	if state.phase != "editing" || state.preview != nil || state.preflight != nil || state.creationProgress != nil || state.pendingPreflight {
		t.Fatal("editing the workspace preview started a task operation")
	}
	scrollTaskCreationRight(t, tester, viewport, -10000)
	if err := tester.Click(selectService); err != nil {
		t.Fatal(err)
	}
	if _, ok := tester.Find(previewLabel); ok {
		t.Fatal("unselected service kept a workspace preview")
	}
}

func TestTaskCreationWorkspacePreviewYieldsToProgress(t *testing.T) {
	s, tester := taskCreationCompactFixture(t, 1100, false, 2)
	state := s.taskUnit.state.taskCreation
	if !tester.HasText("待创建工作区") {
		t.Fatal("selected service should have a workspace preview")
	}
	state.phase = "preview"
	state.creationProgress = newTaskCreationProgressState(s, state, state.progressGeneration)
	state.creationProgress.mode = "preflight"
	tester.Frame()
	if tester.HasText("待创建工作区") || !tester.HasText("预检进度") || !tester.HasText("已完成 0/2 个模块") {
		t.Fatal("preflight progress should take the workspace preview's place")
	}

	state.phase = "editing"
	state.creationProgress.finished = true
	state.creationProgress.failure = "预检失败"
	state.creationProgress.signature = s.taskCreationSignature()
	tester.Frame()
	if tester.HasText("待创建工作区") || !tester.HasText("预检未完成") {
		t.Fatal("the relevant preflight result should remain visible")
	}
	state.moduleData["service"]["api"].TargetBranch = "feature/retry-worktree"
	tester.Frame()
	if !tester.HasText("待创建工作区") || !tester.HasText("feature/retry-worktree") {
		t.Fatal("editing after a failed preflight should show the revised workspace list")
	}
}
