package desktop

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

func TestWorkspaceReviewSourceMarksUseComparePositions(t *testing.T) {
	p := colors(false)
	preview := reviewSourcePreviewFixture(
		[2]string{"deleted above first line", ""},
		[2]string{"first", "first"},
		[2]string{"old first", "new first"},
		[2]string{"old second", "new second"},
		[2]string{"between", "between"},
		[2]string{"", "added"},
		[2]string{"last", "last"},
		[2]string{"deleted at EOF", ""},
	)
	want := []workspaceReviewSourceMark{
		{first: 0, last: 0, hunk: 0, color: p.danger},
		{first: 1, last: 2, hunk: 1, color: p.blue},
		{first: 4, last: 4, hunk: 2, color: p.green},
		{first: 5, last: 5, hunk: 3, color: p.danger},
	}
	lines := codeeditor.NewBufferPreservingLineEndings(preview.Content.Text).LineCount()
	if got := workspaceReviewSourceMarks(p, preview, domain.WorkspaceGitModified, lines); !slices.Equal(got, want) {
		t.Fatalf("preview marks = %+v, want %+v", got, want)
	}
}

func TestWorkspaceReviewSourceMarksProjectMixedLineEndings(t *testing.T) {
	p := colors(false)
	preview := reviewSourcePreviewFixture(
		[2]string{"first\rsecond", "first\rsecond"},
		[2]string{"old", "new\rsplit"},
		[2]string{"between", "between"},
		[2]string{"removed before last", ""},
		[2]string{"keep\rcontinued", "keep\rcontinued"},
		[2]string{"removed at EOF", ""},
	)
	want := []workspaceReviewSourceMark{
		{first: 2, last: 3, hunk: 0, color: p.blue},
		{first: 5, last: 5, hunk: 1, color: p.danger},
		{first: 6, last: 6, hunk: 2, color: p.danger},
	}
	lines := codeeditor.NewBufferPreservingLineEndings(preview.Content.Text).LineCount()
	if got := workspaceReviewSourceMarks(p, preview, domain.WorkspaceGitModified, lines); !slices.Equal(got, want) {
		t.Fatalf("preview marks = %+v, want %+v", got, want)
	}
}

func TestWorkspaceReviewSourceMarksShareOneSurvivingLine(t *testing.T) {
	p := colors(false)
	preview := reviewSourcePreviewFixture(
		[2]string{"deleted above", ""},
		[2]string{"surviving", "surviving"},
		[2]string{"deleted below", ""},
	)
	lines := codeeditor.NewBufferPreservingLineEndings(preview.Content.Text).LineCount()
	want := []workspaceReviewSourceMark{{first: 0, last: 0, hunk: 0, color: p.danger}}
	if got := workspaceReviewSourceMarks(p, preview, domain.WorkspaceGitModified, lines); !slices.Equal(got, want) {
		t.Fatalf("preview marks = %+v, want the first hunk at the only surviving line: %+v", got, want)
	}
	if hunks, ok := workspacePreparedDiffHunks(preview.Comparison); !ok || len(hunks) != 2 {
		t.Fatalf("the same marker must leave both original hunks in the comparison, got %v", hunks)
	}
}

func TestWorkspaceReviewSourceMarksForOneSidedAndUnavailableContent(t *testing.T) {
	p := colors(true)
	added := reviewSourcePreviewFixture([2]string{"", "first"}, [2]string{"", "last"})
	deleted := reviewSourcePreviewFixture([2]string{"first", ""}, [2]string{"last", ""})
	deleted.Content = deleted.Comparison.OldContent
	empty := reviewSourcePreviewFixture()
	renamed := reviewSourcePreviewFixture([2]string{"same contents", "same contents"})
	truncated := reviewSourcePreviewFixture([2]string{"", "first"})
	truncated.Content.Truncated = true

	for _, tc := range []struct {
		name    string
		kind    domain.WorkspaceGitFileChangeKind
		preview *workspace.WorkspaceGitFilePreview
		want    []workspaceReviewSourceMark
	}{
		{"added", domain.WorkspaceGitAdded, added, []workspaceReviewSourceMark{{first: 0, last: 1, color: p.green}}},
		{"untracked", domain.WorkspaceGitUntracked, added, []workspaceReviewSourceMark{{first: 0, last: 1, color: p.green}}},
		{"deleted", domain.WorkspaceGitDeleted, deleted, []workspaceReviewSourceMark{{first: 0, last: 1, color: p.danger}}},
		{"empty", domain.WorkspaceGitAdded, empty, nil},
		{"renamed", domain.WorkspaceGitRenamed, renamed, nil},
		{"truncated", domain.WorkspaceGitAdded, truncated, nil},
		{"no content", domain.WorkspaceGitModified, &workspace.WorkspaceGitFilePreview{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := 1
			if tc.preview.Content != nil {
				lines = codeeditor.NewBufferPreservingLineEndings(tc.preview.Content.Text).LineCount()
			}
			if got := workspaceReviewSourceMarks(p, tc.preview, tc.kind, lines); !slices.Equal(got, tc.want) {
				t.Fatalf("preview marks = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestWorkspaceReviewSourceEditorOpensMarkedHunkAndStaysReadOnly(t *testing.T) {
	long := strings.Repeat("A long source line ", 40)
	preview := reviewSourcePreviewFixture(
		[2]string{"old", "new"},
		[2]string{"untouched\rcontinued", "untouched\rcontinued"},
		[2]string{"", long},
	)
	state := &workspaceHistoryState{SelectedPath: "review.go", SelectedKind: domain.WorkspaceGitModified}
	var opened []int
	var opener ui.Element
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			renderWorkspaceReviewSourcePreview(setTheme(true), state, preview, func(hunk int, editor ui.Element) {
				opened = append(opened, hunk)
				opener = editor
			}).Style(style.Grow(1))
		})
	}, 440, 320)
	view := state.ContentPreview.view
	bounds, found := tester.Find("review.go")
	if !found || view.SoftWrap || view.LineNumbers != codeeditor.LineNumbersOn || view.HorizontalExtent() <= 0 {
		t.Fatalf("expected a numbered, horizontally scrollable source editor, bounds %+v", bounds)
	}
	clickGutter := func(line int) {
		top, height, _ := view.LineGeometry(line)
		tester.ClickAt(ui.Point{X: bounds.X + 16, Y: bounds.Y + float32(top-view.ScrollPosition().Y) + height/2})
	}
	clickGutter(3)
	clickGutter(2)
	if !slices.Equal(opened, []int{1}) {
		t.Fatalf("opened hunks %v, want [1]", opened)
	}
	if !opener.Focused() {
		t.Fatal("gutter returned a different element from the focused source editor")
	}
	source := view.Buffer.Snapshot()
	if selection := view.Selection(); selection.Anchor != source.LineStart(2) || selection.Head != source.LineStart(3) {
		t.Fatalf("ordinary gutter click selected %+v", selection)
	}
	tester.Type("mutation")
	if !view.ReadOnly || view.Buffer.OriginalText() != preview.Content.Text || view.Buffer.Version() != source.Version() {
		t.Fatal("viewing changes modified the source")
	}
}

func reviewSourcePreviewFixture(pairs ...[2]string) *workspace.WorkspaceGitFilePreview {
	oldContent := &workspace.WorkspaceFilePreviewContent{Origin: workspace.PreviewOriginHead}
	newContent := &workspace.WorkspaceFilePreviewContent{Origin: workspace.PreviewOriginWorktree}
	comparison := &workspace.WorkspaceFileComparison{OldContent: oldContent, NewContent: newContent}
	oldLine, newLine := 0, 0
	for _, pair := range pairs {
		var row workspace.WorkspaceFileComparisonRow
		oldKind, newKind := workspace.PreviewDeleted, workspace.PreviewAdded
		if pair[0] == pair[1] {
			oldKind, newKind = workspace.PreviewContext, workspace.PreviewContext
		}
		if pair[0] != "" {
			oldLine++
			row.OldLine = &workspace.WorkspaceFileComparisonLine{Kind: oldKind, LineNumber: oldLine, Text: pair[0]}
			oldContent.Text += pair[0] + "\r\n"
		}
		if pair[1] != "" {
			newLine++
			row.NewLine = &workspace.WorkspaceFileComparisonLine{Kind: newKind, LineNumber: newLine, Text: pair[1]}
			newContent.Text += pair[1] + "\r\n"
		}
		comparison.Rows = append(comparison.Rows, row)
	}
	return &workspace.WorkspaceGitFilePreview{Content: newContent, Comparison: comparison}
}
