package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

type workspaceCardCopyTarget uint8

const (
	workspaceCardCopyProjectName workspaceCardCopyTarget = iota
	workspaceCardCopyPath
	workspaceCardCopyBranch
)

func workspaceCardClipboardValue(target workspaceCardCopyTarget, projectName, path, branch string) string {
	switch target {
	case workspaceCardCopyProjectName:
		return projectName
	case workspaceCardCopyPath:
		return path
	case workspaceCardCopyBranch:
		return branch
	default:
		return ""
	}
}

func workspaceCardCopyButton(key, name, tooltip string, disabled bool) ui.Element {
	return ui.ButtonBase().Key(key).Style(style.AlignSelf(style.Start), style.MaxWidth(style.Percent(100)), style.MinWidth(0), style.Padding(2), style.Justify(style.Start)).
		Label(name).Tooltip(tooltip).FocusRing(true).Disabled(disabled)
}

func (s *app) workspaceCard(p palette, t task, w application.Workspace, index int) {
	c := ui.Current()
	size := c.Size()
	stacked := func() bool { return size.Get().Width < 790 }
	changed := s.desktopState().changes
	name, moduleName := s.workspaceNames(t.groupID, w)
	title := name
	if moduleName != "" && moduleName != name {
		title += " · " + moduleName
	}
	type branchPresentation struct{ branch, text string }
	branch := ui.NewMemo(func() branchPresentation {
		changed.Get()
		raw, verified := w.Branch, false
		health, known := s.workspaceDisplayHealth(w)
		if known && health.ActualBranch != nil && strings.TrimSpace(*health.ActualBranch) != "" {
			raw, verified = *health.ActualBranch, true
		}
		text := displayGitBranch(raw, health.SoleRemote)
		if !verified {
			text += "（未验证）"
		}
		return branchPresentation{raw, text}
	})
	key := firstNonEmpty(w.ID, w.ServiceID+"-"+w.ModuleID)
	showAddModule := true
	for previous := 0; previous < index && previous < len(t.workspaces); previous++ {
		if t.workspaces[previous].ServiceID == w.ServiceID {
			showAddModule = false
			break
		}
	}
	ui.Column().Style(style.Width(style.Fill), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12), style.Background(p.surface), style.Padding(10, 14), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Gap(12), style.Align(style.Start)).Children(func() {
			ui.Box().Style(style.Width(34), style.Height(34), style.Radius(8), style.Background(p.soft), style.Align(style.Center), style.Justify(style.Center)).Children(func() { icon("branch", 20, p.muted) })
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
				projectCopy := workspaceCardCopyButton(key+"-copy-project-name", "复制项目名", "点击复制项目名\n"+title, strings.TrimSpace(title) == "")
				projectHover := ui.NewSignal(false)
				projectCopy.OnHover(func(value bool) { projectHover.Set(value) })
				projectCopy.Children(func() {
					ui.Text(title).Style(style.FontSize(14), style.FontWeight(600), style.SingleLine(true), style.TextColor(func() style.Color {
						if projectHover.Get() {
							return p.blue
						}
						return p.text
					}))
				}).OnClick(func() {
					s.copyTextToClipboard(c, workspaceCardClipboardValue(workspaceCardCopyProjectName, title, w.Path, ""), "已复制项目名")
				})
				branchCopy := workspaceCardCopyButton(key+"-copy-branch", "复制分支名", "", false).
					Tooltip(func() string { return "点击复制分支名\n" + branch.Get().text }).
					Disabled(func() bool { return strings.TrimSpace(branch.Get().branch) == "" })
				branchHover := ui.NewSignal(false)
				branchCopy.OnHover(func(value bool) { branchHover.Set(value) })
				branchCopy.Children(func() {
					ui.Text(func() string { return branch.Get().text }).Style(style.FontSize(13), style.SingleLine(true), style.TextColor(func() style.Color {
						if branchHover.Get() {
							return p.blue
						}
						return p.muted
					}))
				}).OnClick(func() {
					s.copyTextToClipboard(c, workspaceCardClipboardValue(workspaceCardCopyBranch, title, w.Path, branch.Peek().branch), "已复制分支名")
				})
				s.workspaceHealthLine(p, t, w, key)
				if w.State != "" && !strings.EqualFold(w.State, "READY") && len(w.Warnings) == 0 {
					state, color := "工作区有提醒", p.amber
					if strings.EqualFold(w.State, "FAILED") || strings.EqualFold(w.State, "MISSING") {
						state = "工作区创建失败"
					} else if strings.EqualFold(w.State, "CREATING") {
						state, color = "工作区创建中", p.muted
					}
					label(state, 11, color)
				}
			})
			ui.Show(func() bool { return !stacked() }, func() {
				s.workspaceActions(p, t, w, title, key, showAddModule)
			})
		})
		ui.Show(stacked, func() {
			ui.Divider()
			s.workspaceActions(p, t, w, title, key, showAddModule)
		})
		s.workspaceWarning(p, t, w, key)
		s.renderWorkspaceMergePanel(p, t, w)
	})
}

func (s *app) workspaceWarning(p palette, t task, w application.Workspace, key string) {
	if len(w.Warnings) == 0 {
		return
	}
	heading := "工作区提醒"
	if strings.EqualFold(w.State, "FAILED") || strings.EqualFold(w.State, "MISSING") {
		heading = "工作区创建失败"
	} else if strings.EqualFold(w.State, "CREATING") {
		heading = "工作区创建中"
	}
	detail := strings.Join(w.Warnings, "\n")
	ui.Row().Key(key+"-workspace-warning").Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(8, 10), style.Gap(8), style.Align(style.Start), style.Background(p.amberBg), style.Radius(8)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
			label(heading, 12, p.amber).Style(style.FontWeight(500), style.SingleLine(true))
			label(detail, 11, p.text).Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true)).Selectable().Tooltip(detail)
		})
		ui.Row().Style(style.Width(72), style.Height(34), style.NoShrink(true), style.Gap(4), style.Align(style.Center)).Label("工作区提醒操作").Children(func() {
			iconButtonDisabled(key+"-bootstrap-rerun", "refresh", "重新执行 Bootstrap", p, s.busy || s.settingsUnit.state.settingsPickerBusy).OnClick(func() {
				s.confirmNative(
					"重新执行 Bootstrap",
					"将按当前服务配置对该工作区重新执行 Bootstrap 复制规则与命令；已有文件按规则覆盖，命令会重复执行一次。禁止覆盖的规则会因目标已存在而报警告。",
					w.Path,
					func() {
						s.act("workspace.bootstrap-rerun", t.id, w.ServiceID, w.ModuleID, w.Path, "", map[string]any{"confirmed": true, "selectionKeys": []string{w.Path}})
					},
				)
			})
			iconButtonDisabled(key+"-bootstrap-clear", "close", "清除警告（确认已知晓）", p, s.busy).OnClick(func() {
				s.act("workspace.bootstrap-clear", t.id, w.ServiceID, w.ModuleID, w.Path, "", map[string]any{"selectionKeys": []string{w.Path}})
			})
		})
	})
}

func (s *app) workspaceNames(groupID string, w application.Workspace) (string, string) {
	name, moduleName := w.Record.ServiceName, w.Record.ModuleName
	for _, service := range s.snapshot.Services {
		if service.ID != w.ServiceID {
			continue
		}
		name = firstNonEmpty(name, service.Name, w.Name, w.ServiceID)
		for _, module := range service.Modules {
			if module.ID == w.ModuleID {
				return name, firstNonEmpty(moduleName, module.Name, w.ModuleID)
			}
		}
		return name, firstNonEmpty(moduleName, w.ModuleID)
	}
	return firstNonEmpty(name, w.Name, w.ServiceID), firstNonEmpty(moduleName, w.ModuleID)
}

type workspaceHealthPresentation struct {
	dirty, push, issue string
	disabled, warn     bool
}

func (s *app) workspaceHealthLine(p palette, t task, w application.Workspace, key string) {
	changed := s.desktopState().changes
	health := ui.NewMemo(func() workspaceHealthPresentation {
		changed.Get()
		value, known := s.workspaceDisplayHealth(w)
		return presentWorkspaceHealth(value, known, s.busy)
	})
	disabled := func() bool { return health.Get().disabled }

	ui.Row().Key(key+"-git-summary").Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(28), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
		dirtyKey := key + "-dirty-summary"
		dirty := func() string { return health.Get().dirty }
		warn := func() bool { return health.Get().warn }
		dirtyButton := workspaceHealthActionButton(dirtyKey, "查看暂存、未暂存和未跟踪文件的本地改动", p, dirty, disabled, warn).
			Style(style.MinWidth(88))
		s.restoreWorkspaceReviewFocus(dirtyKey, dirtyButton)
		dirtyButton.OnClick(func() {
			s.openWorkspaceDirtyFiles(t, w, dirtyKey)
			s.refreshDesktop()
		})
		historyKey := key + "-history"
		historyButton := workspaceHealthActionButton(historyKey, "查看当前分支相对主分支新增的提交", p,
			func() string { return "提交历史" }, disabled, func() bool { return false })
		s.restoreWorkspaceReviewFocus(historyKey, historyButton)
		historyButton.OnClick(func() {
			s.openWorkspaceHistory(t, w, historyKey)
			s.refreshDesktop()
		})
		push := func() string { return health.Get().push }
		ui.Row().Key(key+"-push-status").Style(
			style.MinWidth(0), style.MaxWidth(style.Percent(100)), style.MinHeight(24), style.Padding(3, 8),
			style.Radius(12), style.Background(p.soft), style.Align(style.Center),
		).Label(push).Role(ui.RoleStatus).Children(func() {
			ui.Text(push).Style(style.FontSize(11), style.TextColor(p.muted), style.MinWidth(0), style.Wrap(true))
		})
	})
	ui.Show(func() bool { return health.Get().issue != "" }, func() {
		ui.Text(func() string { return health.Get().issue }).Style(style.FontSize(11), style.TextColor(p.amber), style.Wrap(true))
	})
}

func presentWorkspaceHealth(health domain.WorkspaceGitHealth, known, busy bool) workspaceHealthPresentation {
	ready := known && health.State == domain.WorkspaceGitReady
	value := workspaceHealthPresentation{dirty: "本地未提交", push: "推送状态未知", disabled: busy || known && !ready}
	if ready {
		value.dirty = fmt.Sprintf("本地未提交 %d", health.DirtyFileCount)
		value.push = workspacePushStatusText(health)
		value.warn = health.DirtyFileCount > 0 && !busy
		return value
	}
	if !known || (health.State != domain.WorkspaceGitMissing && health.State != domain.WorkspaceGitFailed) {
		return value
	}

	value.push = "检查失败"
	value.issue = workspaceHealthIssueLabel(health.Issue)
	if health.Issue == domain.WorkspaceGitIssueBranchMismatch {
		actual, expected := "未知", "未提供"
		if health.ActualBranch != nil && strings.TrimSpace(*health.ActualBranch) != "" {
			actual = *health.ActualBranch
		}
		if health.ExpectedBranch != nil && strings.TrimSpace(*health.ExpectedBranch) != "" {
			expected = *health.ExpectedBranch
		}
		value.issue += "：" + actual + " → " + expected
	}
	if health.Message != nil && strings.TrimSpace(*health.Message) != "" {
		value.issue += " · " + strings.TrimSpace(*health.Message)
	}
	return value
}

func workspaceHealthActionButton(key, tooltip string, p palette, title func() string, disabled, warn func() bool) ui.Element {
	button := ui.ButtonBase().Key(key).Label(title).Tooltip(tooltip).FocusRing(true).Disabled(disabled).Style(
		style.MinWidth(0), style.MaxWidth(style.Percent(100)), style.Height(28), style.Padding(0, 8),
		style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8),
		style.Background(func() style.Color {
			if warn() {
				return p.amberBg
			}
			return p.surface
		}),
		style.Hover(style.Background(p.soft)), style.Pressed(style.Background(p.selected)),
		style.Disabled(style.Background(p.surface)),
	)
	return button.Children(func() {
		ui.Text(title).Style(style.FontSize(11), style.MinWidth(0), style.Wrap(true), style.TextColor(func() style.Color {
			if disabled() {
				return p.muted
			}
			if warn() {
				return p.amber
			}
			return p.text
		}))
	})
}

func workspacePushStatusText(health domain.WorkspaceGitHealth) string {
	switch health.PushState {
	case domain.LocalPushPushed:
		if health.BehindCommitCount > 0 {
			return fmt.Sprintf("落后 %d", health.BehindCommitCount)
		}
		return "已推送"
	case domain.LocalPushAhead:
		if health.BehindCommitCount > 0 {
			return fmt.Sprintf("领先 %d · 落后 %d", health.UnpushedCommitCount, health.BehindCommitCount)
		}
		return fmt.Sprintf("%d 个提交未推送", health.UnpushedCommitCount)
	case domain.LocalPushRemoteBranchMissing:
		return "上游引用不可用"
	case domain.LocalPushNoUpstream:
		return "未配置上游"
	default:
		return "检查失败"
	}
}

func workspaceHealthIssueLabel(issue domain.WorkspaceGitIssue) string {
	switch issue {
	case domain.WorkspaceGitIssueMissing:
		return "工作区不存在"
	case domain.WorkspaceGitIssueNotGit:
		return "不是有效的 Git 工作区"
	case domain.WorkspaceGitIssueIdentityMismatch:
		return "Git 仓库身份不匹配"
	case domain.WorkspaceGitIssueBranchMismatch:
		return "当前分支与任务记录不一致"
	case domain.WorkspaceGitIssueDetachedHead:
		return "Detached HEAD"
	case domain.WorkspaceGitIssueOperationInProgress:
		return "存在进行中的 Git 操作"
	case domain.WorkspaceGitIssueInspectionFailed:
		return "Git 状态检查失败"
	default:
		return "工作区检查异常"
	}
}

func (s *app) workspaceActions(p palette, t task, w application.Workspace, name, key string, showAddModule bool) {
	c := ui.Current()
	ui.Row().Style(style.Gap(8)).Children(func() {
		if s.configBool("showWorkspacePathActionGroup", false) {
			iconGroup(p, func() {
				iconButton(key+"-copy-path", "copy", "复制工作区路径", p).OnClick(func() {
					s.copyTextToClipboard(c, workspaceCardClipboardValue(workspaceCardCopyPath, name, w.Path, w.Branch), "已复制工作区路径")
				})
				iconButton(key+"-terminal", "terminal", "打开终端", p).OnClick(func() {
					s.act("system.terminal", t.id, w.ServiceID, w.ModuleID, w.Path, "", nil)
				})
				iconButton(key+"-folder", "folder", "打开工作区目录", p).OnClick(func() {
					s.act("system.open", t.id, w.ServiceID, w.ModuleID, w.Path, "", map[string]any{"desktopSystemOpenDirectory": true})
				})
			})
		}
		if s.configBool("showWorkspaceGitActionGroup", false) {
			writeBlocked := workspaceGitWritesBlocked(s, w)
			iconGroup(p, func() {
				iconButtonDisabled(key+"-commit", "commit", "提交", p, s.busy || writeBlocked).OnClick(func() {
					s.openWorkspaceGitSingle(t, w, workspaceGitModeCommit)
				})
				iconButtonDisabled(key+"-commit-push", "cloud", "提交并推送", p, s.busy || writeBlocked).OnClick(func() {
					s.openWorkspaceGitSingle(t, w, workspaceGitModeCommitAndPush)
				})
				iconButtonDisabled(key+"-push", "push", "推送", p, s.busy || writeBlocked).OnClick(func() {
					s.act("workspace.push", t.id, w.ServiceID, w.ModuleID, w.Path, "", map[string]any{"selectionKeys": []string{w.Path}})
				})
				iconButtonRunning(key+"-merge", "git", s.workspaceMainBranchMergeActionLabel(t, w), p, !s.workspaceMainBranchMergeEnabled(t, w), s.workspaceMainBranchMergeRunning(t, w)).OnClick(func() {
					s.beginWorkspaceMerge(t, w)
				})
			})
		}
		if s.workspaceCanBuildTag(t, w) {
			iconGroup(p, func() {
				iconButtonDisabled(key+"-tag", "tag", s.workspaceTagActionLabel(w), p, s.tagWorkspaceBusy(t, w)).OnClick(func() {
					s.beginWorkspaceTagBuild(t, w)
				})
				if s.workspaceTagTargetEnabled(t, w) {
					iconButtonDisabled(key+"-tag-target", "branch", "设置测试目标分支", p, s.busy).OnClick(func() {
						s.beginTagTargetEdit(t, w)
						s.refreshDesktop()
					})
				}
			})
		}
		iconGroup(p, func() {
			if showAddModule {
				iconButtonDisabled(key+"-add-module", "plus", "添加模块", p, s.busy || t.archived).OnClick(func() {
					s.openTaskAppendModules(t, w.ServiceID)
					s.refreshDesktop()
				})
			}
			iconButtonDisabled(key+"-delete-module", "delete", "回收当前模块", p, s.busy).OnClick(func() {
				s.beginWorkspaceRemoval(t, w)
			})
		})
		if s.workspaceNeedsRepair(t, w) {
			iconGroup(p, func() {
				iconButtonDisabled(key+"-repair", "build", "修复工作区", p, s.busy).OnClick(func() {
					s.beginWorkspaceRepair(t, w)
				})
			})
		}
	})
	if showAddModule && !t.archived && taskServiceFailed(t, w.ServiceID) {
		iconGroup(p, func() {
			iconButtonDisabled(key+"-retry-service", "refresh", "重试此服务", p, s.busy).OnClick(func() {
				s.retryFailedTaskServices(t, []string{w.ServiceID})
			})
		})
	}
	iconGroup(p, func() {
		iconButton(key+"-ide", "code", "使用 "+w.Record.DevelopmentTool.DisplayName()+" 打开", p).OnClick(func() {
			s.act("system.ide", t.id, w.ServiceID, w.ModuleID, w.Path, "", map[string]any{"tool": string(w.Record.DevelopmentTool)})
		})
		if s.configBool("allowTemporaryDevelopmentToolSelection", false) {
			iconButton(key+"-ide-once", "chevron", "临时选择开发工具", p).Menu(func(m *ui.Menu) {
				s.workspaceToolMenu(m, t, w)
			})
		}
	})
	s.renderWorkspaceCommandActions(p, t, w)
}

func (s *app) workspaceToolMenu(menu *ui.Menu, t task, w application.Workspace) {
	scope, ok := s.taskActionScopeFor(t)
	if !ok {
		return
	}
	profile := s.snapshot.ProfileID
	for _, option := range developmentToolOptions() {
		tool := domain.DevelopmentToolType(option)
		menu.Item(tool.DisplayName()).Icon(menuIcon("code")).OnClick(func() {
			current, valid := s.taskActionScopeFor(t)
			if valid && current == scope && s.snapshot.ProfileID == profile && s.taskUnit.currentTask().id == t.id &&
				s.configBool("allowTemporaryDevelopmentToolSelection", false) {
				for _, item := range s.taskUnit.currentTask().workspaces {
					if item.ServiceID == w.ServiceID && item.ModuleID == w.ModuleID && item.Path == w.Path && w.Path != "" {
						s.act("system.ide", t.id, w.ServiceID, w.ModuleID, w.Path, "", map[string]any{"tool": option})
						return
					}
				}
			}
			s.lastError = "当前任务、工作区或工具配置已变化，请重新选择开发工具"
			s.refreshDesktop()
		})
	}
}

func (s *app) workspaceNeedsRepair(t task, w application.Workspace) bool {
	if t.id == "" || w.ServiceID == "" || w.Path == "" {
		return false
	}
	if strings.EqualFold(w.State, "FAILED") || strings.EqualFold(w.State, "MISSING") {
		return true
	}
	health, ok := s.workspaceDisplayHealth(w)
	if !ok {
		return false
	}
	if health.State == domain.WorkspaceGitMissing || health.State == domain.WorkspaceGitFailed {
		return true
	}
	switch health.Issue {
	case domain.WorkspaceGitIssueMissing, domain.WorkspaceGitIssueNotGit, domain.WorkspaceGitIssueIdentityMismatch,
		domain.WorkspaceGitIssueBranchMismatch, domain.WorkspaceGitIssueDetachedHead,
		domain.WorkspaceGitIssueOperationInProgress, domain.WorkspaceGitIssueInspectionFailed:
		return true
	default:
		return false
	}
}

func taskServiceFailed(t task, serviceID string) bool {
	for _, item := range t.workspaces {
		if item.ServiceID == serviceID && strings.EqualFold(item.State, "FAILED") {
			return true
		}
	}
	return false
}
