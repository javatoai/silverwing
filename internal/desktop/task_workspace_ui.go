package desktop

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"reflect"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"slices"
	"strings"
)

func workspaceGitRefreshButton(p palette, busy bool) ui.Element {
	return workspaceGitRefreshControl(p, func() bool { return busy })
}

func workspaceGitRefreshControl(p palette, busy func() bool) ui.Element {
	tooltip := func() string {
		if busy() {
			return "正在刷新 Git 状态；再次点击会在当前读取完成后再刷新一次"
		}
		return "刷新 Git 状态"
	}
	button := ui.ButtonBase().Key("task-git-refresh").Style(
		style.Width(34), style.Height(34), style.Radius(20), style.Align(style.Center),
		style.Justify(style.Center), style.Hover(style.Background(p.soft)),
	).Label("刷新 Git 状态").Tooltip(tooltip)
	button.Children(func() {
		ui.Show(busy, func() {
			ui.Spinner().Style(style.Width(18), style.Height(18), style.TextColor(p.blue)).Label("刷新中")
		}, func() {
			icon("refresh", 18, p.text)
		})
	})
	return button
}

func (s *app) taskWorkspace(p palette) {
	if s.workspaceReviewPageVisible() {
		s.renderWorkspaceReviewPage(p)
		return
	}
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Padding(8)).Children(func() {
		s.taskListPaneSplit(p, func() { s.taskIndex(p) }, func() { s.taskWorkspaceDetail(p) })
	})
}

type taskContentViewKey struct {
	tab                             int
	taskID, taskPath, taskCreatedAt string
}

func (s *app) taskWorkspaceDetail(p palette) {
	shell := s.desktopState()
	tabList := ui.NewMemoFunc(func() []int {
		_ = shell.changes.Get()
		return s.visibleTaskContentTabs()
	}, slices.Equal)
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.Padding(0, 0, 0, 7)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(51), style.NoShrink(true), style.Padding(8), style.Gap(2)).Label("任务内容页签").Children(func() {
			ui.ScrollView().Key("task-content-tab-scroll").Style(
				style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinWidth(0), style.Height(35),
			).Children(func() {
				ui.Row().Style(style.Height(35), style.Gap(2)).Children(func() {
					ui.For(tabList, func(i int) int { return i }, func(i int) { s.taskContentTabButton(p, shell, i) })
				})
			})
		})
		ui.Divider()
		ui.DynamicOn(func() taskContentViewKey {
			route := shell.route.Get()
			if route.tab == taskProjectInstructionsTab {
				return taskContentViewKey{tab: route.tab}
			}
			return taskContentViewKey{route.tab, route.taskID, route.taskPath, route.taskCreatedAt}
		}, func(k taskContentViewKey) {
			s.taskWorkspaceContent(p, k)
		})
	})
}

func (s *app) taskContentTabButton(p palette, shell *desktopShell, tab int) {
	name := tabs[tab]
	active := func() bool { return shell.route.Get().tab == tab }
	pending := ui.NewMemo(func() int {
		if tab != 0 {
			return 0
		}
		_ = shell.changes.Get()
		_ = shell.route.Get()
		return len(s.pendingWorktreeRequestsFor(s.taskUnit.currentTask()))
	})
	hovered := ui.NewSignal(false)
	bg := func() style.Color {
		if active() {
			return p.selected
		}
		if hovered.Get() {
			return p.soft
		}
		return style.Transparent
	}
	ui.ButtonBase().Key(fmt.Sprintf("tab-%d", tab)).Label(name).Description(func() string {
		if count := pending.Get(); count > 0 {
			return worktreeReviewCountText(count)
		}
		return ""
	}).Style(
		style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(6),
		style.Height(35), style.Padding(0, 10), style.Radius(10), style.Background(bg),
	).OnHover(hovered.Set).OnClick(func() {
		s.selectTaskContentTab(tab)
	}).Children(func() {
		label(name, 14, p.muted).Style(style.NoWrap(true), style.When(active, style.TextColor(p.blue)))
		ui.DynamicOn(pending.Get, func(count int) {
			if count > 0 {
				worktreeReviewCountBadge(p, count)
			}
		})
	})
}

func (s *app) taskWorkspaceContent(p palette, key taskContentViewKey) {
	if key.tab == taskProjectInstructionsTab && s.taskContentTabAvailable(taskProjectInstructionsTab) {
		s.renderProjectInstructions(p)
		return
	}
	if key.taskID == "" {
		s.emptyTask(p)
		return
	}
	switch key.tab {
	case 1:
		s.materials(p)
	case taskProgressTab:
		s.renderTaskProgressTab(p)
	case taskTagTab:
		s.renderTaskTagHistory(p, s.taskUnit.currentTask())
	case taskFilesTab:
		s.renderTaskFiles(p)
	case taskServicesTab:
		s.renderTaskServices(p)
	case taskTerminalTab:
		s.renderTaskTerminals(p)
	case 0:
		ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(18)).Children(func() {
			ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Padding(18)).
				TrackScroll(s.taskWorkspaceDetailScroll(s.taskUnit.currentTask())).Children(func() { s.taskDetails(p) })
		})
	case 2:
		s.requirementDetails(p)
	}
}

func (s *app) emptyTask(p palette) {
	archived := s.page == "archive"
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(12), style.Padding(24), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(18)).Children(func() {
		icon(map[bool]string{true: "archive", false: "tasks"}[archived], 28, p.muted)
		title := "还没有任务"
		if archived {
			title = "没有归档任务"
		}
		label(title, 18, p.text).Style(style.FontWeight(600))
		if archived {
			label("已归档的任务会保留在这里，可随时恢复。", 13, p.muted)
		} else {
			changes := s.desktopState().changes
			ui.Show(func() bool {
				changes.Get()
				return !s.profileNeedsTaskRoot()
			}, func() { label("请在需求列表中创建任务。", 13, p.muted) })
		}
	})
}

func (s *app) taskHeader(p palette) {
	t := s.taskUnit.currentTask()
	ui.Column().Style(style.Width(style.Fill), style.Gap(6), style.Padding(2)).Children(func() {
		if t.requirementURL != "" {
			s.renderTaskRequirementMetadata(p, t)
			copyKey := ""
			if s.configBool("showTaskAreaCopyIcons", true) && s.configBool("showTaskAreaRequirementCopyIcons", true) {
				copyKey = "copy-task-detail-requirement-url"
			}
			scroll := s.taskWorkspaceDetailScroll(t)
			ui.DynamicOn(func() bool { return scroll.Y() == 0 }, func(headerVisible bool) {
				s.renderTaskRequirementLinkRow(p, t, copyKey, headerVisible)
			})
		}
	})
}

func (s *app) copyTaskWorkspacePath(services textClipboard) {
	s.copyTextToClipboard(services, s.taskUnit.currentTask().path, "已复制任务路径")
}

func (s *app) taskDetails(p palette) {
	shell := s.desktopState()
	detail := ui.NewMemoFunc(func() taskDetailPresentation {
		_ = shell.changes.Get()
		t := s.taskUnit.currentTask()
		return taskDetailPresentation{t, s.settingsUnit.state.configJSON, s.busy, s.taskRequirementMetadataFor(t), s.worktreeRequestsFor(t)}
	}, func(a, b taskDetailPresentation) bool { return reflect.DeepEqual(a, b) })
	ui.Dynamic(func() {
		s.renderTaskDetails(p, detail.Get().task)
	})
}

type taskDetailPresentation struct {
	task     task
	config   string
	busy     bool
	metadata taskRequirementMetadataState
	requests []application.WorktreeRequest
}

func (s *app) renderTaskDetails(p palette, t task) {
	c := ui.Current()
	ui.Column().Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
		s.taskHeader(p)
		failedServiceIDs := s.taskFailedServiceIDs(t)
		showWorkspaceTools := len(t.workspaces) > 0 || len(s.taskAddableServices(t)) > 0 || len(failedServiceIDs) > 0 && !t.archived
		canBuildTag := s.taskCanBuildAnyTag(t)
		showDragonQA := s.dragonQAAvailable(t)
		if showWorkspaceTools || s.configBool("showTaskDetailPathActionGroup", false) || canBuildTag || showDragonQA {
			ui.Row().Style(style.Gap(8)).Children(func() {
				if s.configBool("showTaskDetailPathActionGroup", false) {
					iconGroup(p, func() {
						iconButton("task-copy-path", "copy", "复制任务路径", p).OnClick(func() {
							s.copyTaskWorkspacePath(c)
							s.refreshDesktop()
						})
						iconButton("task-terminal", "terminal", "在任务目录打开终端", p).OnClick(func() {
							s.act("system.terminal", t.id, "", "", t.path, "", nil)
						})
						iconButton("task-folder", "folder", "打开任务目录", p).OnClick(func() {
							s.act("system.open", t.id, "", "", t.path, "", map[string]any{"desktopSystemOpenDirectory": true})
						})
					})
				}
				if canBuildTag || showDragonQA {
					iconGroup(p, func() {
						if canBuildTag {
							iconButton("batch-tag", "tag", "批量构建 Tag", p).OnClick(func() {
								defer s.refreshDesktop()
								s.openTagBuildBatch(t)
							})
						}
						if showDragonQA {
							dragonQAIconButton(p).OnClick(func() {
								defer s.refreshDesktop()
								s.openDragonQA(t)
							})
						}
					})
				}
				if s.configBool("showTaskDetailGitActionGroup", false) && taskHasPhysicalWorkspace(t) {
					iconGroup(p, func() {
						for _, a := range []struct{ icon, name, mode string }{{"commit", "提交全部工作区", workspaceGitModeCommit}, {"push", "推送全部工作区", workspaceGitModePush}, {"cloud", "提交并推送全部工作区", workspaceGitModeCommitAndPush}} {
							iconButtonDisabled("task-git-"+a.icon, a.icon, a.name, p, s.busy).OnClick(func() {
								defer s.refreshDesktop()
								s.openWorkspaceGitBatch(t, a.mode, nil)
							})
						}
					})
				}
				if showWorkspaceTools {
					iconGroup(p, func() {
						if len(s.taskAddableServices(t)) > 0 {
							iconButton("add-service", "plus", "为任务添加服务", p).OnClick(func() {
								defer s.refreshDesktop()
								s.openTaskAppendServices(t)
							})
						}
						if len(failedServiceIDs) > 0 && !t.archived {
							iconButtonDisabled("retry-failed-services", "refresh", "重试全部失败服务", p, s.busy || t.archived).OnClick(func() {
								defer s.refreshDesktop()
								s.retryFailedTaskServices(t, nil)
							})
						}
						if len(t.workspaces) > 0 {
							iconButton("task-branches", "branch", "查看分支信息", p).OnClick(func() {
								defer s.refreshDesktop()
								s.openTaskBranchInfo(t)
							})
							workspaceGitRefreshControl(p, func() bool {
								_ = s.desktopState().changes.Get()
								return s.workspaceGitStatusBusy()
							}).OnClick(func() {
								defer s.refreshDesktop()
								s.refreshWorktreeRequests(true)
								s.requestWorkspaceGitStatus(true)
							})
						}
					})
				}
			})
		}
		if s.page == "tasks" && !t.archived && strings.TrimSpace(t.branch) == "" {
			action("task-set-default-branch", "branch", "设置任务默认分支", p, false).
				Tooltip("为后续 Worktree 指定默认分支").Disabled(s.busy).OnClick(func() {
				s.openTaskDefaultBranch(t)
				s.refreshDesktop()
			})
		}
		requests := s.worktreeRequestsFor(t)
		s.renderWorktreeInbox(p, t, requests)
		if len(t.workspaces) == 0 && len(requests) == 0 {
			emptyPanel(p, "暂未关联服务", "可先处理需求、资料和笔记，需要修改代码时再添加服务。")
		}
		for i, workspace := range t.workspaces {
			s.workspaceCard(p, t, workspace, i)
		}
		for _, launch := range t.workspaceToolLaunches {
			if launch.Status == domain.WorkspaceToolOpened || domain.IsLegacyCursorToolID(launch.ToolID) {
				continue
			}
			ui.Row().Style(style.Width(style.Fill), style.Padding(11, 13), style.Gap(10), style.Align(style.Center), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10)).Children(func() {
				icon("launch", 17, map[bool]style.Color{true: p.amber, false: p.muted}[launch.Status == domain.WorkspaceToolFailed])
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					label("工作区工具 · "+launch.ToolID, 12, p.text).Style(style.FontWeight(600))
					status := "等待打开"
					color := p.muted
					if launch.Status == domain.WorkspaceToolFailed {
						status, color = "打开失败", p.amber
						if launch.Message != nil && strings.TrimSpace(*launch.Message) != "" {
							status += " · " + *launch.Message
						}
					}
					label(status, 11, color).Style(style.Wrap(true))
				})
				if launch.Status == domain.WorkspaceToolFailed {
					action("task-tool-retry-"+launch.ToolID, "refresh", "重试", p, true).OnClick(func() {
						defer s.refreshDesktop()
						s.act("task.tools-retry", t.id, "", "", "", "", map[string]any{"toolId": launch.ToolID})
					})
				}
			})
		}
	})
}

func taskHasPhysicalWorkspace(t task) bool {
	for _, workspace := range t.workspaces {
		if strings.TrimSpace(workspace.Path) != "" {
			return true
		}
	}
	return false
}

func (s *app) taskAddableServices(t task) []application.Service {
	if t.archived {
		return nil
	}
	used := taskUsedServiceIDs(t)
	services := make([]application.Service, 0)
	config, err := s.readSnapshotAppConfig()
	if err == nil {
		for _, configured := range config.ServiceCatalog() {
			if !configured.Enabled || used[configured.ID] {
				continue
			}
			service := application.Service{ID: configured.ID, Name: configured.DisplayName, RepositoryID: configured.RepositoryID}
			for _, module := range configured.Modules {
				service.Modules = append(service.Modules, application.Module{ID: module.ID, Name: module.Name, MasterBranch: configured.EffectiveMasterBranch(module), Strategy: string(module.Strategy)})
			}
			services = append(services, service)
		}
	}
	return services
}

func (s *app) taskCanBuildAnyTag(t task) bool {
	if t.archived {
		return false
	}
	for _, workspace := range t.workspaces {
		if s.workspaceCanBuildTag(t, workspace) {
			return true
		}
	}
	return false
}

func (s *app) workspaceCanBuildTag(t task, workspace application.Workspace) bool {
	return s.tagWorkspaceCanBuild(t, workspace)
}
