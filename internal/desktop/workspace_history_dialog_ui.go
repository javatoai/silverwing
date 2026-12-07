package desktop

import (
	"strings"
	"time"

	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) workspaceCommitHistoryDialogVisible(state *workspaceHistoryState) bool {
	if state == nil || state.Mode != "history" || !state.Open || (s.page != "tasks" && s.page != "archive") {
		return false
	}
	t := s.taskUnit.currentTask()
	if t.id != state.TaskID || t.path != state.TaskPath || t.createdAt != state.TaskCreatedAt || (s.page == "archive") != t.archived {
		return false
	}
	_, exists := workspaceReviewWorkspace(t, state)
	return exists
}

func (s *app) renderWorkspaceCommitHistoryDialog(p palette, state *workspaceHistoryState) {
	if !s.workspaceCommitHistoryDialogVisible(state) {
		return
	}
	c := ui.Current()
	changes := state.historyChanges()
	isLoading := func() bool { changes.Get(); return state.HistoryLoading }
	open := ui.NewSignal(true)
	closeDialog := func() {
		open.Set(false)
		s.closeWorkspaceCommitHistoryDialog(state)
	}
	ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, .38)))
		panel.Key("workspace-commit-history-dialog").Style(
			style.Width(func() float32 { return max(420, min(920, c.Size().Get().Width-40)) }),
			style.Height(func() float32 { return max(1, min(720, c.Size().Get().Height-40)) }),
			style.Padding(18), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16),
		)
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				label("提交历史", 17, p.text).Style(style.FontWeight(600))
				label("主分支 "+firstNonEmpty(state.BaselineDisplayRef, state.BaselineRef)+" 之后的提交", 11, p.muted).Style(style.SingleLine(true)).Tooltip(state.BaselineDisplayRef)
			})
			ui.DynamicOn(isLoading, func(loading bool) {
				iconButtonRunning("workspace-history-dialog-refresh", "refresh", "重新读取提交历史", p, loading, loading).OnClick(func() {
					s.readWorkspaceHistoryPage(state, true)
				})
			})
			iconButton("workspace-history-dialog-close", "close", "关闭", p).OnClick(closeDialog)
		})
		ui.Divider()
		s.renderWorkspaceHistoryPageError(p, state, "workspace-history-dialog")
		ui.DynamicOn(func() string { changes.Get(); return state.Error }, func(problem string) {
			if problem == "" {
				return
			}
			ui.Box().Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(9, 11), style.Radius(8), style.Background(p.amberBg)).Children(func() {
				label(problem, 12, p.danger).Style(style.Wrap(true)).Selectable()
			})
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.NoShrink(true)).Children(func() {
				action("workspace-history-dialog-retry", "refresh", "重试", p, false).Disabled(isLoading).OnClick(func() {
					s.readWorkspaceCommitHistoryDialog(state)
				})
			})
		})
		ui.Show(func() bool { changes.Get(); return state.Error == "" }, func() {
			s.renderWorkspaceHistoryList(p, state)
			s.renderWorkspaceHistoryMore(p, state, "workspace-history-dialog")
		})
	}, closeDialog)
}

func (s *app) renderWorkspaceHistoryList(p palette, state *workspaceHistoryState) {
	changes := state.historyChanges()
	ui.Show(func() bool { changes.Get(); return len(state.Commits) != 0 }, func() {
		list := ui.List(func() []domain.WorkspaceGitCommit {
			changes.Get()
			return state.Commits
		}, workspaceHistoryCommitKey, func(commit domain.WorkspaceGitCommit, row ui.ListRow) {
			s.renderWorkspaceCommitHistoryRow(p, state, row, commit)
		})
		list.Key("workspace-commit-history-list").Style(style.Grow(1), style.MinHeight(0), style.Padding(2, 4), style.Gap(2))
		state.HistoryList = list
	}, func() {
		ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Text(func() string {
				changes.Get()
				switch {
				case state.HistoryLoading:
					return "获取中…"
				case state.HistoryPageError != "":
					return "提交历史未完整读取。"
				default:
					return "主分支之后没有提交。"
				}
			}).Style(style.FontSize(12), style.TextColor(p.muted))
		})
	})
}

func (s *app) renderWorkspaceCommitHistoryRow(p palette, state *workspaceHistoryState, row ui.ListRow, commit domain.WorkspaceGitCommit) {
	key := "workspace-commit-history-" + commit.FullHash
	changes := state.historyChanges()
	message := func() string {
		changes.Get()
		text, _ := state.historyCommitText(commit)
		return strings.TrimSpace(text)
	}
	notice := func() string { changes.Get(); _, text := state.historyCommitText(commit); return text }
	expanded := func() bool { changes.Get(); return state.ExpandedCommits[commit.FullHash] }
	ui.Column().Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(9, 10), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Start)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					label(commit.ShortHash, 11, p.blue).Style(style.FontWeight(600), style.NoWrap(true)).Selectable()
					label(workspaceCommitHistoryLocalTime(commit.CommittedAt), 10, p.muted).Style(style.NoWrap(true))
				})
				ui.Text(func() string {
					shown, _ := workspaceCommitHistoryMessage(message(), expanded())
					return shown
				}).Style(style.FontSize(12), style.TextColor(p.text), style.Width(style.Fill), style.Wrap(true)).Tooltip(message).Selectable()
				ui.Show(func() bool { return notice() != "" }, func() {
					ui.Text(notice).Style(style.FontSize(10), style.TextColor(p.amber), style.Wrap(true))
				})
				ui.Show(func() bool {
					_, long := workspaceCommitHistoryMessage(message(), false)
					return long || state.HistorySummaries
				}, func() {
					ui.Button(func() string {
						if expanded() {
							return "收起"
						}
						return "展开提交信息"
					}).Key(key + "-expand").Style(style.AlignSelf(style.Start)).OnClick(func() {
						s.toggleWorkspaceCommitMessage(state, commit.FullHash)
					})
				})
			})
			ui.Button("查看差异").Key(key + "-diff").Tooltip("在全屏左右 Diff 中查看此提交").OnClick(func() {
				s.openWorkspaceCommitDiff(state, commit)
			})
		})
	})
	ui.Show(func() bool { changes.Get(); return row.Index() < len(state.Commits)-1 }, func() { ui.Divider() })
}

func (s *app) toggleWorkspaceCommitMessage(state *workspaceHistoryState, hash string) {
	if state.ExpandedCommits == nil {
		state.ExpandedCommits = make(map[string]bool)
	}
	expanding := !state.ExpandedCommits[hash]
	state.ExpandedCommits[hash] = expanding
	if expanding {
		s.readWorkspaceCommitMessage(state, hash)
	}
	state.publishHistoryView()
}

func workspaceCommitHistoryMessage(message string, expanded bool) (shown string, long bool) {
	message = strings.TrimSpace(message)
	firstLine := strings.TrimSpace(strings.SplitN(message, "\n", 2)[0])
	long = strings.Contains(message, "\n") || len([]rune(message)) > 150
	if expanded {
		return message, long
	}
	runes := []rune(firstLine)
	if len(runes) > 150 {
		firstLine = string(runes[:147]) + "…"
	}
	return firstLine, long
}

func workspaceCommitHistoryLocalTime(value time.Time) string {
	return value.Local().Format("2006-01-02 15:04:05")
}

func (s *app) readWorkspaceCommitHistoryDialog(state *workspaceHistoryState) {
	if state == nil || state != s.workspaceUnit.state.workspaceHistory || !s.workspaceCommitHistoryDialogVisible(state) {
		return
	}
	if strings.TrimSpace(state.BaselineRef) == "" {
		state.HistoryPageError = "请先在仓库配置中设置此模块的主分支。"
		state.Loading, state.HistoryLoading = false, false
		return
	}
	state.AllHistory = false
	s.retryWorkspaceHistoryPage(state)
}

func (s *app) closeWorkspaceCommitHistoryDialog(state *workspaceHistoryState) {
	if state == nil || state != s.workspaceUnit.state.workspaceHistory || state.Mode != "history" {
		return
	}
	defer s.refreshDesktop()
	t := s.taskUnit.currentTask()
	s.dismissWorkspaceHistory()
	if state.HistoryOpener != "" {
		s.workspaceUnit.state.workspaceReviewFocusReturn = &workspaceReviewFocusReturn{
			Key: state.HistoryOpener, TaskID: t.id, TaskPath: t.path, TaskCreatedAt: t.createdAt, Page: s.page,
		}
	}
}

func (s *app) openWorkspaceCommitDiff(state *workspaceHistoryState, commit domain.WorkspaceGitCommit) {
	if !s.workspaceCommitHistoryDialogVisible(state) || strings.TrimSpace(commit.FullHash) == "" {
		return
	}
	t := s.taskUnit.currentTask()
	item, exists := workspaceReviewWorkspace(t, state)
	if !exists {
		return
	}
	commits := append([]domain.WorkspaceGitCommit(nil), state.Commits...)
	s.openWorkspaceReviewWithCommits(t, item, workspaceReviewCommits, nil, state.HistoryOpener, commits, []string{commit.FullHash})
	if review := s.workspaceUnit.state.workspaceHistory; review != nil && review.Mode == "review" {
		review.HistoryHeadSHA, review.HistoryBaselineSHA = state.HistoryHeadSHA, state.HistoryBaselineSHA
		review.HistoryNextOffset, review.HistoryHasMore, review.HistorySummaries = state.HistoryNextOffset, state.HistoryHasMore, state.HistorySummaries
		review.publishHistoryView()
	}
}
