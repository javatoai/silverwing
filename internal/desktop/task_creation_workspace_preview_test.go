package desktop

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

func TestTaskCreationWorkspacePreviewLocatesModule(t *testing.T) {
	s, tester := taskCreationCompactFixture(t, 960, false, 2)
	state := s.taskUnit.state.taskCreation
	compactCreationEdit(t, tester, "搜索服务名称、仓库路径或 ID", "hidden-by-search")
	if _, visible := tester.Find("模块名称 · service:api"); visible {
		t.Fatal("search should hide the selected service's configuration")
	}
	if err := tester.Click("定位模块：fixture-service · Worker"); err != nil {
		t.Fatal(err)
	}
	if state.serviceSearch != "" || state.activeServiceID != "service" || state.selectedModuleIDs["service"] != "worker" {
		t.Fatalf("preview did not reveal the filtered clone module: search=%q service=%q module=%q",
			state.serviceSearch, state.activeServiceID, state.selectedModuleIDs["service"])
	}
	viewport, _ := tester.Find("任务服务列表")
	clone, found := tester.Find("克隆分支选择器")
	if !found || clone.Y < viewport.Y || clone.Y+clone.H > viewport.Y+viewport.H {
		t.Fatalf("clone branch picker not in view: picker=%+v viewport=%+v", clone, viewport)
	}

	compactCreationEdit(t, tester, "搜索服务名称、仓库路径或 ID", "fixture")
	if err := tester.Click("定位模块：fixture-service · API"); err != nil {
		t.Fatal(err)
	}
	if _, visible := tester.Find("模块目标分支 · service:api"); state.serviceSearch != "fixture" || state.selectedModuleIDs["service"] != "api" || !visible {
		t.Fatal("locating a visible Worktree module should keep the matching search")
	}
	captureTaskCreationLeft(t, tester, "workspace-preview-module-located")

	state.serviceSearch = ""
	for i := 0; i < 14; i++ {
		service := state.config.Services[0]
		service.ID, service.DisplayName = fmt.Sprintf("extra-%02d", i), fmt.Sprintf("Sample service %02d", i)
		state.config.Services = append(state.config.Services, service)
	}
	tester.Publish()
	tester.Frame()
	viewport, _ = tester.Find("任务服务列表")
	scrollTaskCreationRight(t, tester, viewport, 10000)
	if state.serviceListScroll.Y() <= 0 {
		t.Fatal("right pane should have scrolled past the editable module")
	}
	if err := tester.Click("定位模块：fixture-service · API"); err != nil {
		t.Fatal(err)
	}
	target, found := tester.Find("模块目标分支 · service:api")
	if !found || target.Y < viewport.Y || target.Y+target.H > viewport.Y+viewport.H {
		t.Fatalf("target branch outside right viewport after locating: input=%+v viewport=%+v", target, viewport)
	}
}

func TestTaskCreationFailureShowsReasonAndLocatesModule(t *testing.T) {
	s, tester := taskCreationCompactFixture(t, 960, false, 2)
	state := s.taskUnit.state.taskCreation
	s.selectTaskCreationModule("service", "worker")
	state.creationProgress = newTaskCreationProgressState(s, state, state.progressGeneration)
	progress := state.creationProgress
	progress.mode, progress.signature = "preflight", s.taskCreationSignature()
	reason := "分支已在其他工作树检出：D:/tasks/" + strings.Repeat("local-worktree/", 12) + "service"
	progress.services[0].modules[0].failure = reason
	s.taskCreationActionError(application.Action{Kind: "task.create-preview", Payload: map[string]any{"taskCreateToken": state.token}}, errors.New(reason))
	tester.Publish()
	tester.Frame()
	if tester.HasText("创建前预检失败："+reason) || taskCreationProgressFailureSummary(progress) != "" {
		t.Fatal("preflight should show the module failure only once")
	}
	failure, found := tester.Find(reason)
	if !found || failure.H < 22 {
		t.Fatalf("long module failure should wrap in the progress panel: %+v", failure)
	}
	captureTaskCreationLeft(t, tester, "workspace-preflight-module-failure")
	if err := tester.Click("定位到模块：fixture-service · API"); err != nil {
		t.Fatal(err)
	}
	if _, visible := tester.Find("模块目标分支 · service:api"); state.selectedModuleIDs["service"] != "api" || !visible || !tester.HasText(reason) {
		t.Fatal("locating the failed module should reveal its target without dismissing progress")
	}
}

func TestTaskCreationWorkspacePreviewFollowsDraft(t *testing.T) {
	s, tester := taskCreationCompactFixture(t, 1100, false, 2)
	state := s.taskUnit.state.taskCreation
	s.setTaskCreationServiceSelected("service", false)
	tester.Publish()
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
	if err := tester.Click("develop"); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"API-edited · Worktree", "feature/preview_check", "develop"} {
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
	tester.Publish()
	tester.Frame()
	if tester.HasText("待创建工作区") || !tester.HasText("预检进度") || !tester.HasText("已完成 0/2 个模块") {
		t.Fatal("preflight progress should take the workspace preview's place")
	}

	state.phase = "editing"
	state.creationProgress.finished = true
	state.creationProgress.failure = "预检失败"
	state.creationProgress.signature = s.taskCreationSignature()
	tester.Publish()
	tester.Frame()
	if tester.HasText("待创建工作区") || !tester.HasText("预检未完成") {
		t.Fatal("the relevant preflight result should remain visible")
	}
	state.moduleData["service"]["api"].TargetBranch = "feature/retry-worktree"
	tester.Publish()
	tester.Frame()
	if !tester.HasText("待创建工作区") || !tester.HasText("feature/retry-worktree") {
		t.Fatal("editing after a failed preflight should show the revised workspace list")
	}
}
