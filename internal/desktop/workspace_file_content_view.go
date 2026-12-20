package desktop

import (
	"fmt"
	"sort"
	"strings"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
)

const workspaceFilePreviewTruncationNotice = "内容较大，预览已截断（前 512 KB）"

func (state *workspaceHistoryState) resetWorkspaceContentPreview() {
	if state != nil {
		state.ContentPreview = nativeCodePreviewState{}
	}
}

// The workspace preview owns one current editor. Its native buffer may
// normalize line endings for display; the service source stays unchanged.
func renderWorkspaceFileContentPreview(p palette, state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview) ui.Element {
	bindWorkspaceFileContentPreview(state, preview)
	return renderNativeCodePreview(p, &state.ContentPreview,
		workspaceFileContentIdentity(state, preview), state.SelectedPath, preview.Content.Text,
		"workspace-file-content-preview")
}

type workspaceReviewSourceMark struct {
	first, last int
	hunk        int
	color       style.Color
}

func renderWorkspaceReviewSourcePreview(p palette, state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview, onHunk func(int, ui.Element)) ui.Element {
	view := bindWorkspaceFileContentPreview(state, preview)
	var editor ui.Element
	marks := workspaceReviewSourceMarks(p, preview, state.SelectedKind, view.Buffer.LineCount())
	view.GutterMarks = make([]codeeditor.GutterMark, 0, len(marks))
	view.LineBackgrounds = make([]codeeditor.LineBackground, 0, len(marks))
	for _, mark := range marks {
		view.GutterMarks = append(view.GutterMarks, codeeditor.GutterMark{Line: mark.first, Color: mark.color})
		if mark.first < mark.last {
			view.LineBackgrounds = append(view.LineBackgrounds, codeeditor.LineBackground{
				First: mark.first, Last: mark.last, Color: mark.color.Alpha(.08),
			})
		}
	}
	view.OnGutterClick = nil
	if onHunk != nil && len(marks) > 0 {
		view.OnGutterClick = func(line int) {
			index := sort.Search(len(marks), func(index int) bool { return marks[index].last >= line })
			if index < len(marks) && marks[index].first <= line {
				onHunk(marks[index].hunk, editor)
				return
			}
			source := view.Buffer.Snapshot()
			view.Select(source.LineStart(line), source.LineStart(line+1))
		}
	}
	return nativeCodePreviewFrame(p, "workspace-file-content-preview").Children(func() {
		editor = TextEditor(p, view).Style(style.Grow(1), style.Width(style.Fill))
	})
}

func workspaceReviewSourceMarks(p palette, preview *workspace.WorkspaceGitFilePreview, kind domain.WorkspaceGitFileChangeKind, editorLines int) []workspaceReviewSourceMark {
	if preview == nil || preview.Content == nil || preview.Content.Truncated || editorLines < 1 {
		return nil
	}
	hunks, ok := workspacePreparedDiffHunks(preview.Comparison)
	if !ok || len(hunks) == 0 {
		return nil
	}
	text := preview.Content.Text
	// Git splits only at LF. The source editor also splits at a lone CR,
	// keeping the exact original bytes for selection and copy.
	var extraBreaks []int
	if extra := editorLines - 1 - strings.Count(text, "\n"); extra > 0 {
		extraBreaks = make([]int, 0, extra)
		gitLine := 0
		for index := range len(text) {
			switch text[index] {
			case '\n':
				gitLine++
			case '\r':
				if index+1 == len(text) || text[index+1] != '\n' {
					extraBreaks = append(extraBreaks, gitLine)
				}
			}
		}
	}
	editorLine := func(gitLine int) int { return gitLine + sort.SearchInts(extraBreaks, gitLine) }
	// The editor also shows an empty row after a trailing line ending.
	// Attach EOF deletions to the last source row instead.
	lastSourceLine := editorLines - 1
	if strings.HasSuffix(text, "\n") || strings.HasSuffix(text, "\r") {
		lastSourceLine = max(0, lastSourceLine-1)
	}
	marks := make([]workspaceReviewSourceMark, 0, len(hunks))
	for index, hunk := range hunks {
		start, end, color := hunk.NewStart, hunk.NewEnd, p.blue
		switch {
		case kind == domain.WorkspaceGitDeleted:
			start, end, color = hunk.OldStart, hunk.OldEnd, p.danger
		case hunk.NewStart == hunk.NewEnd:
			color = p.danger
		case hunk.OldStart == hunk.OldEnd:
			color = p.green
		}
		first := min(editorLine(start), lastSourceLine)
		last := max(first, min(editorLine(end)-1, lastSourceLine))
		// Deletions on either side of a single remaining row can share
		// its marker. Open the earlier change and leave both in the viewer.
		if n := len(marks); n > 0 && marks[n-1].first == first && marks[n-1].last == last {
			continue
		}
		marks = append(marks, workspaceReviewSourceMark{first: first, last: last, hunk: index, color: color})
	}
	return marks
}

func bindWorkspaceFileContentPreview(state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview) *codeeditor.State {
	previous := state.ContentPreview.view
	view := state.ContentPreview.bind(workspaceFileContentIdentity(state, preview), state.SelectedPath, preview.Content.Text)
	if view != previous {
		view.Buffer.SetLanguage(workspaceFilePreviewLanguage(state.SelectedPath, preview.Language))
	}
	view.SoftWrap = false
	return view
}

func workspaceFileContentIdentity(state *workspaceHistoryState, preview *workspace.WorkspaceGitFilePreview) string {
	return fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%t",
		state.TaskID, state.ServiceID, state.ModuleID, state.Path, state.Mode, state.BaselineRef,
		state.SelectedPath, state.SelectedKind, preview.Content.Origin, preview.Language, preview.Content.Truncated)
}

func workspacePreviewDisplayedMode(preview *workspace.WorkspaceGitFilePreview, selected workspace.WorkspaceFilePreviewMode) workspace.WorkspaceFilePreviewMode {
	if selected == workspace.PreviewComparison && preview.Comparison != nil && len(preview.Comparison.Rows) > 0 {
		return workspace.PreviewComparison
	}
	if preview.Content != nil {
		return workspace.PreviewContent
	}
	return workspace.PreviewComparison
}

func workspaceFilePreviewTruncationMessage(preview *workspace.WorkspaceGitFilePreview, mode workspace.WorkspaceFilePreviewMode) string {
	truncated := mode == workspace.PreviewContent && preview.Content != nil && preview.Content.Truncated ||
		mode == workspace.PreviewComparison && preview.Comparison != nil && preview.Comparison.Truncated
	if truncated && !strings.Contains(preview.Notice, workspaceFilePreviewTruncationNotice) {
		return workspaceFilePreviewTruncationNotice
	}
	return ""
}
