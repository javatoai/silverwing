package desktop

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

func TestWorkspaceContextCommandWithoutLogsAndBoundedOutput(t *testing.T) {
	state := &workspaceCommandUIState{TaskID: "t1", Workspace: application.Workspace{ServiceID: "svc", ModuleID: "app", Path: "workdir"},
		Command: domain.WorkspaceCommandConfig{Executable: "go", Arguments: []string{"test", "./..."}, WorkingDirectory: "pkg"},
		Error:   "启动失败", ExitCode: 2, HasExitCode: true}
	text := workspaceFailureContextText(state)
	for _, part := range []string{"go test ./...", "启动失败", "workdir", "pkg", "没有命令输出", "退出码 2"} {
		if !strings.Contains(text, part) {
			t.Fatal(text)
		}
	}
	state.Command.Arguments = []string{"--password", "rawpwd"}
	state.Lines = []workspaceCommandOutputLine{{"err", "second"}, {"err", "Authorization: Bearer abc123"}, {"err", "first"}}
	state.LineStart = 2
	text = workspaceFailureContextText(state)
	if strings.Contains(text, "rawpwd") || strings.Contains(text, "abc123") || !strings.Contains(text, "[err] first\n[err] second") {
		t.Fatal(text)
	}
	state.Lines = make([]workspaceCommandOutputLine, 100)
	for i := range state.Lines {
		state.Lines[i].Text = strings.Repeat("你好", 1300)
	}
	if text = workspaceFailureContextText(state); !utf8.ValidString(text) || len(text) > 18*1024 || !strings.Contains(text, "省略") {
		t.Fatalf("invalid or unbounded log, length %d", len(text))
	}
}

func TestWorkspaceContextOmitsMultilineCredentials(t *testing.T) {
	state := &workspaceCommandUIState{Command: domain.WorkspaceCommandConfig{
		Executable: "db", Arguments: []string{"-p", "testcredential"},
	}, Lines: make([]workspaceCommandOutputLine, 65)}
	state.Lines[0].Text = "-----BEGIN PRIVATE KEY-----"
	state.Lines[64].Text = "keyfragment"
	if got := workspaceFailureContextText(state); strings.Contains(got, "keyfragment") || strings.Contains(got, "testcredential") {
		t.Fatal(got)
	}
	diff := &workspace.WorkspaceFileComparison{Rows: []workspace.WorkspaceFileComparisonRow{
		{NewLine: &workspace.WorkspaceFileComparisonLine{Kind: workspace.PreviewAdded, Text: "keyfragment"}},
		{NewLine: &workspace.WorkspaceFileComparisonLine{Kind: workspace.PreviewContext, Text: "-----END OPENSSH PRIVATE KEY-----"}},
	}}
	if got := workspaceDiffContextText(&workspaceHistoryState{}, diff); strings.Contains(got, "keyfragment") {
		t.Fatal(got)
	}
}

func TestWorkspaceDiffCopyBindsCurrentPopupWithoutUnchangedContent(t *testing.T) {
	state := &workspaceHistoryState{TaskID: "task", ServiceID: "payment", BaselineRef: "origin/master", BaseCommit: "aabbcc", TargetCommit: "ddff00", SelectedPath: "new.go", SelectedOldPath: "old.go", SelectedKind: domain.WorkspaceGitModified}
	diff := &workspace.WorkspaceFileComparison{Rows: []workspace.WorkspaceFileComparisonRow{
		{OldLine: &workspace.WorkspaceFileComparisonLine{Kind: workspace.PreviewContext, Text: "irrelevant"}, NewLine: &workspace.WorkspaceFileComparisonLine{Kind: workspace.PreviewContext, Text: "irrelevant"}},
		{OldLine: &workspace.WorkspaceFileComparisonLine{Kind: workspace.PreviewDeleted, LineNumber: 2, Text: "removed"}, NewLine: &workspace.WorkspaceFileComparisonLine{Kind: workspace.PreviewAdded, LineNumber: 2, Text: "added"}},
		{NewLine: &workspace.WorkspaceFileComparisonLine{Kind: workspace.PreviewAdded, LineNumber: 3, Text: "api_key=raw-key"}},
	}}
	target := newWorkspaceReviewDiffTarget(state, &workspace.WorkspaceGitFilePreview{Comparison: diff}, -1)
	s := &app{}
	tester := ui.NewTester(func() { s.renderWorkspaceReviewDiffTarget(setTheme(false), target) }, 520, 420)
	navigationClick(t, tester, "复制对比上下文")
	text := tester.Clipboard()
	for _, part := range []string{"payment", "origin/master", "aabbcc", "ddff00", "old.go → new.go", "- 2  removed", "+ 2  added"} {
		if !strings.Contains(text, part) {
			t.Fatal(text)
		}
	}
	if strings.Contains(text, "raw-key") || strings.Contains(text, "irrelevant") {
		t.Fatal(text)
	}
}
