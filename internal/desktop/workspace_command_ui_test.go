package desktop

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func TestWorkspaceCommandDialogRetainsOutputAndCancellation(t *testing.T) {
	s := &app{}
	state := &workspaceCommandUIState{
		Token: "invocation-1", Open: true, Status: workspaceCommandRunning, StartedAt: time.Now(),
		Command: domain.WorkspaceCommandConfig{ID: "test", Name: "测试命令", Executable: "mock"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	job := &workspaceCommandJob{
		action: application.Action{Payload: map[string]any{"commandToken": state.Token}},
		ctx:    ctx, cancel: cancel, done: make(chan struct{}),
	}
	if err := s.claimWorkspaceCommandJob(job); err != nil {
		t.Fatal(err)
	}
	s.workspaceUnit.state.workspaceCommand = state
	visible := ui.NewSignal(true)
	tester := ui.NewTester(func() {
		ui.Show(visible, func() { s.renderWorkspaceCommandDialog(desktopPalette) })
	}, 800, 580)
	if copy, ok := tester.AccessNamed("复制输出"); !ok || !copy.Disabled {
		t.Fatalf("empty output copy should be disabled: %+v", copy)
	}
	tester.Key(0, ui.KeyEscape)
	tester.ClickAt(ui.Point{X: 2, Y: 2})
	if !state.Open || !tester.HasText("正在等待命令输出…") {
		t.Fatal("a running command allowed the dialog to close")
	}

	for i := 1; i <= 100; i++ {
		appendWorkspaceCommandEvent(state, "stdout", fmt.Sprintf("output %d", i))
		state.queueWorkspaceCommandLog()
	}
	tester.Advance(35 * time.Millisecond)
	if !tester.HasText("output 100") || state.Scroll.MaxY() <= 0 || state.Scroll.MaxY()-state.Scroll.Y() > 1 {
		t.Fatalf("log didn't follow new output, scroll %v of %v", state.Scroll.Y(), state.Scroll.MaxY())
	}
	log, ok := tester.Find("命令输出")
	if !ok || log.H <= 0 {
		t.Fatal("the output viewport is missing")
	}
	scrollPoint := ui.Point{X: log.X + log.W/2, Y: log.Y + log.H/2}
	tester.Scroll(scrollPoint, 0, -220)
	if state.Scroll.MaxY()-state.Scroll.Y() < 100 {
		t.Fatal("scrolling back did not leave the log tail")
	}
	readingPosition := state.Scroll.Y()
	appendWorkspaceCommandEvent(state, "stderr", "  trailing diagnostic")
	state.queueWorkspaceCommandLog()
	tester.Advance(35 * time.Millisecond)
	if delta := state.Scroll.Y() - readingPosition; delta < -1 || delta > 1 {
		t.Fatalf("new output moved the current reading position by %v", delta)
	}
	if err := tester.Click("复制输出"); err != nil {
		t.Fatal(err)
	}
	if clipboard := tester.Clipboard(); !strings.HasPrefix(clipboard, "output 1\noutput 2\n") || !strings.HasSuffix(clipboard, "\n  trailing diagnostic") {
		t.Fatalf("copy did not preserve raw output: len = %d", len(clipboard))
	}
	visible.Set(false)
	tester.Frame()
	appendWorkspaceCommandEvent(state, "stdout", "while hidden")
	state.queueWorkspaceCommandLog()
	visible.Set(true)
	tester.Frame()
	if delta := state.Scroll.Y() - readingPosition; delta < -1 || delta > 1 {
		t.Fatalf("reopening the dialog moved the current reading position by %v", delta)
	}
	tester.Scroll(scrollPoint, 0, 4000)
	visible.Set(false)
	tester.Frame()
	appendWorkspaceCommandEvent(state, "stdout", "new tail while hidden")
	state.queueWorkspaceCommandLog()
	visible.Set(true)
	tester.Frame()
	if !tester.HasText("new tail while hidden") || state.Scroll.MaxY()-state.Scroll.Y() > 1 {
		t.Fatal("reopening a dialog that was at its tail did not follow background output")
	}

	if err := tester.Click("停止执行"); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != context.Canceled || state.Status != workspaceCommandCancelled || !s.workspaceCommandBusy() || !tester.HasText("已取消") {
		t.Fatal("stop didn't cancel the owned job and retain its slot during cleanup")
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	if state.Open || s.workspaceUnit.state.workspaceCommand != nil || !s.workspaceCommandBusy() {
		t.Fatal("closing a canceled command did not retire only the dialog")
	}
	s.completeWorkspaceCommandJob(job)
	if s.workspaceCommandBusy() {
		t.Fatal("the next shortcut invocation is still blocked after cleanup")
	}
}

func TestWorkspaceCommandResultKeepsExactInvocationOwner(t *testing.T) {
	s := &app{}
	s.snapshot.Home = t.TempDir()
	owner := task{id: "task", path: s.snapshot.Home, createdAt: "created", groupID: "group"}
	workspace := application.Workspace{ID: "workspace", ServiceID: "service", ModuleID: "module", Path: s.snapshot.Home, Branch: "main"}
	owner.workspaces = []application.Workspace{workspace}
	s.taskUnit.state.tasks = []task{owner}
	state := &workspaceCommandUIState{
		Token: "new", Home: s.snapshot.Home, TaskID: owner.id, TaskPath: owner.path,
		TaskCreatedAt: owner.createdAt, TaskGroupID: owner.groupID, Workspace: workspace,
		WorkspaceFingerprint: workspaceCommandFingerprint(owner, workspace),
		Command:              domain.WorkspaceCommandConfig{ID: "same-command"},
		Status:               workspaceCommandRunning,
		StartedAt:            time.Now(),
	}
	s.workspaceUnit.state.workspaceCommand = state
	appendWorkspaceCommandEvent(state, "stdout", "already streamed")
	action := application.Action{
		Kind: "workspace.command", TaskID: owner.id, ServiceID: workspace.ServiceID, ModuleID: workspace.ModuleID, Path: workspace.Path,
		Payload: map[string]any{
			"commandToken": "previous", "commandId": state.Command.ID, "taskPath": owner.path,
			"taskCreatedAt": owner.createdAt, "taskGroupId": owner.groupID, "workspaceId": workspace.ID,
			"workspacePath": workspace.Path, "workspaceBranch": workspace.Branch, "workspaceFingerprint": state.WorkspaceFingerprint,
		},
	}
	result := application.ActionResult{Data: domain.CommandResult{Stdout: "already streamed\n"}}
	s.applyWorkspaceCommandResult(action, result)
	if state.Status != workspaceCommandRunning {
		t.Fatal("an earlier invocation completed the new command")
	}
	action.Payload["commandToken"] = state.Token
	s.applyWorkspaceCommandResult(action, result)
	if state.Status != workspaceCommandSucceeded || len(state.Lines) != 1 {
		t.Fatalf("the matching result did not finish without duplicating stream output, status %q lines %d", state.Status, len(state.Lines))
	}
	state.Status = workspaceCommandRunning
	s.snapshot.Home = t.TempDir()
	s.applyWorkspaceCommandResult(action, result)
	if s.workspaceUnit.state.workspaceCommand != nil || state.Status != workspaceCommandCancelled {
		t.Fatal("a result from a different data directory kept its dialog or updated the outcome")
	}
}
