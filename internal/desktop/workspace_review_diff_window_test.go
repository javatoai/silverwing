package desktop

import (
	"strings"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestWorkspaceReviewDiffWindowKeepsIndependentReadingState(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		name := "native"
		if fallback {
			name = "CRLF rows"
		}
		t.Run(name, func(t *testing.T) {
			source := reviewRendererTestState(fallback)
			comparison := source.Preview.Comparison
			line := &comparison.Rows[200]
			line.OldLine.Kind, line.NewLine.Kind = workspace.PreviewDeleted, workspace.PreviewAdded
			line.NewLine.Text += " later"
			comparison.NewContent.Text = strings.Replace(comparison.NewContent.Text, line.OldLine.Text, line.NewLine.Text, 1)
			source.SplitRatio = .7
			target := newWorkspaceReviewDiffTarget(source, source.Preview, workspaceReviewDiffLastHunk)
			s := &app{}
			tester := ui.NewTester(func() { s.renderWorkspaceReviewDiffTarget(setTheme(fallback), target) }, 520, 450)
			if target.Preview != source.Preview || target.SplitRatio != .5 || source.SplitRatio != .7 {
				t.Fatal("the popup must reuse the data while owning its reading state")
			}
			if target.ContextLinesOnly || !target.DiffHunkSelected || target.DiffHunkIndex != 1 {
				t.Fatalf("popup did not start at requested hunk in full context: index=%d selected=%t", target.DiffHunkIndex, target.DiffHunkSelected)
			}
			for _, text := range []string{"主分支基线", "当前提交", "2 / 2", "折叠未改动内容"} {
				if !tester.HasText(text) {
					t.Fatalf("narrow popup missing %q, got %q", text, tester.Texts())
				}
			}
			if err := tester.Click("折叠或展开未改动内容"); err != nil {
				t.Fatal(err)
			}
			if !target.ContextLinesOnly || source.ContextLinesOnly || !tester.HasText("展开未改动内容") {
				t.Fatal("popup context toggle did not stay confined to the popup")
			}
			if fallback {
				if target.DiffRows == nil || !target.DiffRows.contextOnly {
					t.Fatal("rows did not collapse unchanged lines")
				}
			} else if target.NativeDiff == nil || target.NativeDiff.view.ExpandUnchanged || target.NativeDiff.view.Editable || target.NativeDiff.view.Inline == editor.DiffInlineNone {
				t.Fatal("native editor did not retain a read-only highlighted comparison with collapsed context")
			}
			if err := tester.Click("上一处"); err != nil {
				t.Fatal(err)
			}
			if target.DiffHunkIndex != 0 || !tester.HasText("1 / 2") {
				t.Fatal("popup navigation did not move to the previous change")
			}
			popup := &workspaceReviewDiffWindow{target: ui.NewSignal(target)}
			popup.showTarget(newWorkspaceReviewDiffTarget(source, source.Preview, 1), 1)
			tester.Frame()
			if popup.target.Peek() != target || target.DiffHunkIndex != 1 || !target.ContextLinesOnly {
				t.Fatal("opening the same file from its gutter should move the existing comparison")
			}
		})
	}
}

func TestWorkspaceReviewDiffWindowDistinguishesMissingAndEmptySides(t *testing.T) {
	for _, kind := range []domain.WorkspaceGitFileChangeKind{domain.WorkspaceGitAdded, domain.WorkspaceGitUntracked, domain.WorkspaceGitDeleted} {
		t.Run(string(kind), func(t *testing.T) {
			for _, empty := range []bool{false, true} {
				text := "let value = 42\n"
				if empty {
					text = ""
				}
				content := &workspace.WorkspaceFilePreviewContent{Origin: workspace.PreviewOriginWorktree, Text: text}
				comparison := &workspace.WorkspaceFileComparison{NewContent: content}
				oldLabel, newLabel := "HEAD（修改前）（文件不存在）", "工作区（当前）"
				if kind == domain.WorkspaceGitDeleted {
					content.Origin = workspace.PreviewOriginHead
					comparison.OldContent, comparison.NewContent = content, nil
					oldLabel, newLabel = "HEAD（修改前）", "工作区（当前）（文件已删除）"
				}
				if !empty {
					row := workspace.WorkspaceFileComparisonRow{NewLine: &workspace.WorkspaceFileComparisonLine{Kind: workspace.PreviewAdded, LineNumber: 1, Text: strings.TrimSpace(text)}}
					if kind == domain.WorkspaceGitDeleted {
						row.NewLine.Kind = workspace.PreviewDeleted
						row.OldLine, row.NewLine = row.NewLine, nil
					}
					comparison.Rows = []workspace.WorkspaceFileComparisonRow{row}
				}
				state := &workspaceHistoryState{CompareMode: workspaceReviewUncommitted, SelectedPath: "file.js", SelectedKind: kind}
				target := newWorkspaceReviewDiffTarget(state, &workspace.WorkspaceGitFilePreview{Content: content, Comparison: comparison}, -1)
				s := &app{}
				tester := ui.NewTester(func() { s.renderWorkspaceReviewDiffTarget(setTheme(false), target) }, 900, 480)
				if target.NativeDiff == nil || target.NativeDiff.singlePane || !tester.HasText(oldLabel) || !tester.HasText(newLabel) {
					t.Fatalf("popup did not keep two labeled sides (empty=%v): %q", empty, tester.Texts())
				}
				if empty && !tester.HasText("无差异块") || !empty && !tester.HasText("1 / 1") {
					t.Fatalf("unexpected hunk count for empty=%v: %q", empty, tester.Texts())
				}
			}
		})
	}
}

func TestWorkspaceReviewDiffWindowExplainsUnavailableComparison(t *testing.T) {
	state := &workspaceHistoryState{CompareMode: workspaceReviewCommits, SelectedPath: "new.bin", SelectedOldPath: "old.bin", SelectedKind: domain.WorkspaceGitRenamed}
	for _, tc := range []struct {
		name, want string
		preview    *workspace.WorkspaceGitFilePreview
	}{
		{"binary", "二进制文件暂不支持文本差异预览", &workspace.WorkspaceGitFilePreview{UnavailableReason: "二进制文件暂不支持文本差异预览"}},
		{"truncated", "文件超过预览上限，无法生成完整左右对比。", &workspace.WorkspaceGitFilePreview{Content: &workspace.WorkspaceFilePreviewContent{Truncated: true}}},
		{"failed", "读取文件失败", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state.Error = "读取文件失败"
			target := newWorkspaceReviewDiffTarget(state, tc.preview, -1)
			s := &app{}
			tester := ui.NewTester(func() { s.renderWorkspaceReviewDiffTarget(setTheme(true), target) }, 720, 450)
			for _, text := range []string{tc.want, "old.bin → new.bin", "范围起点（内容不可用）", "所选提交（内容不可用）"} {
				if !tester.HasText(text) {
					t.Fatalf("unavailable comparison missing %q: %q", text, tester.Texts())
				}
			}
		})
	}
}
