package desktop

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"silverwing-go/internal/workspace"
)

// This explicit clipboard action never queries a repository or sends a prompt.
// Omit entire likely credential-bearing lines (including quoted shell values)
// instead of trying to extract secrets from arbitrary command languages.
var contextSensitiveLine = regexp.MustCompile(`(?i)(authorization|cookie|password|passwd|passphrase|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|signature)\\?["']?[ \t]*[:=]|--?[\w.-]*(?:password|token|secret|api[_-]?key|auth|cookie|passwd)(?:\s|$)|(?:^|\s)-p\S*|\b(?:basic|bearer)\s+\S+|://[^/ \t]+:[^/ \t]*@|-----[A-Z ]*PRIVATE KEY-----|\beyJ[\w-]{5,}\.[\w-]{5,}\.[\w-]+|^\s*[A-Za-z0-9+/]{48,}={0,2}\s*$`)

// Even unchanged PEM delimiters can surround changed key material. Do not
// export a partial key when collecting only the log tail or changed lines.
func contextHasKeyBoundary(text string) bool {
	return strings.Contains(text, "PRIVATE KEY-----")
}

func contextLine(text string) string {
	if contextSensitiveLine.MatchString(text) {
		return "[已隐藏可能含凭据的行]"
	}
	if len(text) > 1024 {
		n := 1024
		for !utf8.RuneStart(text[n]) {
			n--
		}
		return text[:n] + "…"
	}
	return text
}

func workspaceCommandDirectory(s *workspaceCommandUIState) string {
	return filepath.Join(s.Workspace.Path, filepath.FromSlash(firstNonEmpty(s.Command.WorkingDirectory, ".")))
}

func workspaceFailureContextText(s *workspaceCommandUIState) string {
	var text strings.Builder
	fmt.Fprintf(&text, "任务 %s · %s / %s\n命令 %s\n工作目录 %s\n", s.TaskID, s.Workspace.ServiceID, s.Workspace.ModuleID,
		contextLine(workspaceCommandDisplay(s.Command)), workspaceCommandDirectory(s))
	if s.HasExitCode {
		fmt.Fprintf(&text, "退出码 %d\n", s.ExitCode)
	}
	if s.Error != "" {
		fmt.Fprintf(&text, "错误 %s\n", contextLine(s.Error))
	}
	if len(s.Lines) == 0 {
		return text.String() + "没有命令输出"
	}
	for _, line := range s.Lines {
		if contextHasKeyBoundary(line.Text) {
			return text.String() + "已省略含私钥的命令输出"
		}
	}
	// The ring buffer starts at LineStart. Preserve the most recent output
	// and stream names, even when the oldest lines have wrapped.
	var tail []string
	size := 0
	for i := len(s.Lines) - 1; i >= 0 && len(tail) < 60; i-- {
		line := s.Lines[(s.LineStart+i)%len(s.Lines)]
		item := "[" + line.Stream + "] " + contextLine(line.Text)
		if size+len(item) > 16*1024 {
			break
		}
		tail = append(tail, item)
		size += len(item)
	}
	if s.Truncated || len(tail) < len(s.Lines) {
		fmt.Fprintln(&text, "… 已省略较早的输出")
	}
	for i := len(tail) - 1; i >= 0; i-- {
		fmt.Fprintln(&text, tail[i])
	}
	return strings.TrimSpace(text.String())
}

func workspaceDiffContextText(s *workspaceHistoryState, diff *workspace.WorkspaceFileComparison) string {
	var text strings.Builder
	if s.TaskID != "" {
		fmt.Fprintf(&text, "任务 %s · %s / %s\n", s.TaskID, s.ServiceID, s.ModuleID)
	}
	if s.Path != "" {
		fmt.Fprintf(&text, "工作区 %s\n", s.Path)
	}
	path := s.SelectedPath
	if s.SelectedOldPath != "" && s.SelectedOldPath != path {
		path = s.SelectedOldPath + " → " + path
	}
	fmt.Fprintf(&text, "%s · %s\n%s\n%s\n", path, workspaceChangeKindLabel(s.SelectedKind), workspaceDiffSideTooltip(s, diff, true), workspaceDiffSideTooltip(s, diff, false))
	if notice := workspaceReviewDiffNotice(s); notice != "" {
		fmt.Fprintln(&text, contextLine(notice))
	}
	if diff == nil {
		return strings.TrimSpace(text.String())
	}
	for _, row := range diff.Rows {
		if row.NewLine != nil && contextHasKeyBoundary(row.NewLine.Text) ||
			row.OldLine != nil && contextHasKeyBoundary(row.OldLine.Text) {
			return text.String() + "已省略含私钥的差异"
		}
	}
	truncated := diff.Truncated
	for _, row := range diff.Rows {
		if !workspaceComparisonRowChanged(row) {
			continue
		}
		if text.Len() >= 16*1024 {
			truncated = true
			break
		}
		if line := row.OldLine; line != nil && line.Kind != workspace.PreviewContext {
			fmt.Fprintf(&text, "- %d  %s\n", line.LineNumber, contextLine(line.Text))
		}
		if line := row.NewLine; line != nil && line.Kind != workspace.PreviewContext {
			fmt.Fprintf(&text, "+ %d  %s\n", line.LineNumber, contextLine(line.Text))
		}
	}
	if truncated {
		fmt.Fprintln(&text, "… 仅包含部分差异")
	}
	return strings.TrimSpace(text.String())
}
