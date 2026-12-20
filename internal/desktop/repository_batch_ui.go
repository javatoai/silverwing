package desktop

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) openRepositoryBatchDialog() {
	s.workspaceUnit.state.repositoryBatchOpen = true
	s.workspaceUnit.state.repositoryBatchGeneration++
	s.workspaceUnit.state.repositoryBatchHome = s.snapshot.Home
	s.workspaceUnit.state.repositoryBatchPaths = nil
	s.workspaceUnit.state.localPreviews = nil
	s.workspaceUnit.state.githubPage = 0
	s.workspaceUnit.state.githubMore = false
	s.workspaceUnit.state.githubRepos = nil
	s.workspaceUnit.state.gitlabHosts = nil
	s.workspaceUnit.state.gitlabPage = application.GitLabPage{}
	s.workspaceUnit.state.gitlabMore = false
	s.lastError = ""
	s.refreshDesktop()
}

func (s *app) pickRepositoryBatchDirectories() {
	if s.workspaceUnit.state.repositoryBatchPickerBusy || s.win == nil {
		return
	}
	s.workspaceUnit.state.repositoryBatchPickerBusy = true
	win := s.win
	generation, home := s.workspaceUnit.state.repositoryBatchGeneration, s.workspaceUnit.state.repositoryBatchHome
	s.refreshDesktop()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win, Title: "选择要添加的仓库目录", Message: "可以一次选择多个本地 Git 仓库根目录。",
			Directory: true, Multiple: true,
		})
		if win.IsDestroyed() {
			return
		}
		s.postDesktop(win, func() {
			s.workspaceUnit.state.repositoryBatchPickerBusy = false
			if !s.workspaceUnit.state.repositoryBatchOpen || s.workspaceUnit.state.repositoryBatchGeneration != generation ||
				s.snapshot.Home != home {
				return
			}
			if err != nil {
				s.lastError = err.Error()
				return
			}
			seen := make(map[string]bool, len(s.workspaceUnit.state.repositoryBatchPaths)+len(paths))
			for _, existing := range s.workspaceUnit.state.repositoryBatchPaths {
				seen[repositoryPathKey(existing)] = true
			}
			for _, selected := range paths {
				path := filepath.Clean(strings.TrimSpace(selected))
				key := repositoryPathKey(path)
				if path == "." || path == "" || seen[key] {
					continue
				}
				seen[key] = true
				s.workspaceUnit.state.repositoryBatchPaths = append(s.workspaceUnit.state.repositoryBatchPaths, path)
			}
			if len(paths) > 0 {
				s.act("repository.inspect", "", "", "", "", "", map[string]any{"paths": slices.Clone(s.workspaceUnit.state.repositoryBatchPaths)})
			}
		})
	}()
}

func repositoryPathKey(path string) string {
	return strings.ToLower(filepath.Clean(strings.TrimSpace(path)))
}

func (s *app) submitRepositoryBatch(address string, direct, skip bool) {
	defer s.refreshDesktop()
	state := &s.workspaceUnit.state
	if state.repositoryBatchHome != s.snapshot.Home {
		s.lastError = "应用数据目录已切换，请重新打开添加仓库窗口。"
		return
	}
	if s.busy {
		return
	}
	payload := map[string]any{"direct": direct, "skipLFS": skip}
	if address != "" {
		src, err := workspace.ParseRepositorySource(address)
		if err != nil {
			s.lastError = err.Error()
			return
		}
		payload["url"] = src.URL
	} else {
		if len(state.repositoryBatchPaths) == 0 {
			s.lastError = "请选择本地仓库"
			return
		}
		payload["paths"] = slices.Clone(state.repositoryBatchPaths)
	}
	s.act("service.add-repositories", "", "", "", "", "", payload)
}

func (s *app) repositoryBatchDialog(p palette) {
	state := &s.workspaceUnit.state
	if !state.repositoryBatchOpen {
		return
	}
	size := ui.Current().Size()
	changed := s.desktopState().changes
	ui.DynamicOn(func() uint64 { changed.Get(); return state.repositoryBatchGeneration }, func(generation uint64) {
		open := ui.NewSignal(true)
		mode := ui.NewSignal("本地项目")
		address, query := ui.NewSignal(""), ui.NewSignal("")
		host, search := ui.NewSignal("gitlab.com"), ui.NewSignal("")
		ssh := ui.NewSignal(false)
		direct, skip := ui.NewSignal(false), ui.NewSignal(false)
		busy := func() bool { changed.Get(); return s.busy || state.repositoryBatchPickerBusy }
		load := func() {
			if !busy() {
				s.act("repository.github", "", "", "", "", "", map[string]any{"page": state.githubPage + 1})
			}
		}
		matchesGitLab := func() bool {
			changed.Get()
			h := strings.ToLower(strings.TrimSpace(host.Get()))
			if h == "" {
				h = "gitlab.com"
			}
			return state.gitlabPage.Host == h && state.gitlabPage.Search == strings.TrimSpace(search.Get())
		}
		loadGitLab := func(page int) {
			if !busy() {
				s.act("repository.gitlab", "", "", "", "", "", map[string]any{"host": host.Get(), "search": search.Get(), "page": page})
			}
		}
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			lifecyclePanel(p, backdrop, panel, "repository-batch-add-dialog",
				func() style.Length { return style.Px(max(1, min(760, size.Get().Width-80))) },
				func() style.Length { return style.Px(max(1, min(680, size.Get().Height-32))) })
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				icon("repo", 18, p.blue)
				label("添加仓库", 17, p.text).Style(style.FontWeight(600), style.Grow(1))
				action("repository-batch-close", "close", "关闭", p, false).Disabled(busy).OnClick(func() { open.Set(false) })
			})
			ui.Row().Style(style.Gap(8)).Children(func() {
				for _, tab := range []string{"本地项目", "Git URL", "GitHub 我的项目", "GitLab 我的项目"} {
					s.settingsBoundChoice(p, "repository-mode-"+tab, tab, func() bool { return mode.Get() == tab }, func() {
						if busy() {
							return
						}
						mode.Set(tab)
						s.lastError = ""
						if tab == "GitLab 我的项目" && state.gitlabHosts == nil {
							s.act("repository.gitlab-hosts", "", "", "", "", "", nil)
						}
						if tab == "GitHub 我的项目" && state.githubPage == 0 {
							load()
						}
						s.refreshDesktop()
					})
				}
			})
			ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Gap(8)).Children(func() {
				ui.DynamicOn(mode.Get, func(tab string) {
					switch tab {
					case "本地项目":
						label("默认隔离克隆，保留本地提交、分支与 Tag，不包含未提交改动。无远端时直接使用并标为仅本地。", 12, p.muted).Style(style.Wrap(true))
						action("repository-batch-browse", "folder", "选择目录…", p, true).Disabled(busy).OnClick(s.pickRepositoryBatchDirectories)
						ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Gap(8)).Children(func() {
							ui.For(func() []string { changed.Get(); return slices.Clone(state.repositoryBatchPaths) }, repositoryPathKey, func(path string) {
								ui.Row().Style(style.Width(style.Fill), style.Padding(8), style.Background(p.soft), style.Gap(6)).Children(func() {
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
										label(path, 12, p.text).Style(style.Wrap(true))
										ui.Text(func() string {
											changed.Get()
											info, ok := state.localPreviews[path]
											if !ok {
												return "等待检查"
											}
											if info.Problem != "" {
												return info.Problem
											}
											repo := info.Repository
											branch, remote := "分离 HEAD", "仅本地"
											if repo.CurrentBranch != nil {
												branch = *repo.CurrentBranch
											}
											if repo.OriginURL != nil {
												remote = info.RemoteName + " · " + *repo.OriginURL
											}
											if info.Empty {
												branch += "（空仓库或未出生分支）"
											}
											return fmt.Sprintf("%s · %s · %d 个改动文件 · %s\n%s\n子模块 %s · LFS %s", info.Kind, branch, info.Dirty, info.Tracking, remote, info.Submodules, info.LFS)
										}).Style(style.Wrap(true), style.FontSize(12), style.TextColor(p.muted))
									})
									iconButton("repository-batch-remove-"+repositoryPathKey(path), "delete", "移除选择", p).Disabled(busy).OnClick(s.serviceAction(func() {
										state.repositoryBatchPaths = slices.DeleteFunc(state.repositoryBatchPaths, func(v string) bool { return v == path })
									}))
								})
							})
						})
						ui.Checkbox(direct, "高级 · 直接使用原目录").Disabled(busy)
						label("直接使用会共享 Git 引用与工作树登记。应用不会在原目录切换分支、重置、清理、打 Tag 或构建，只清理自己创建的工作树。", 11, p.amber).Style(style.Wrap(true))
					case "Git URL":
						label("使用系统 Git 凭据或 SSH 密钥。地址中的 HTTPS 凭据将被移除。", 12, p.muted).Style(style.Wrap(true))
						ui.TextInput(address).Placeholder("https://host/owner/repo.git 或 git@host:owner/repo.git").Key("repository-url").Style(style.Width(style.Fill), style.Height(36))
					case "GitLab 我的项目":
						ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							label("GitLab 实例", 12, p.muted)
							ui.Select(host, func() []string { changed.Get(); return state.gitlabHosts }).Label("已配置实例").Key("repository-gitlab-hosts").Disabled(busy).Style(style.Width(200), style.Height(36))
							ui.TextInput(host).Placeholder("gitlab.com 或自建主机:端口").Key("repository-gitlab-host").Disabled(busy).Style(style.Grow(1), style.MinWidth(0), style.Height(36))
						})
						ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							ui.TextInput(search).Placeholder("留空列出参与的项目，或输入搜索词").Key("repository-gitlab-search").Disabled(busy).Style(style.Grow(1), style.MinWidth(0), style.Height(36))
							action("repository-gitlab-load", "search", "搜索项目", p, true).Disabled(busy).OnClick(func() { loadGitLab(1) })
							ui.Checkbox(ssh, "优先 SSH").Disabled(busy)
						})
						ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Gap(4)).Children(func() {
							ui.For(func() []application.GitLabProject {
								if !matchesGitLab() {
									return nil
								}
								return state.gitlabPage.Projects
							}, func(r application.GitLabProject) string { return r.HTTPS + "|" + r.SSH }, func(r application.GitLabProject) {
								action("repository-gl-"+r.Name, "plus", r.Name, p, false).Disabled(busy).OnClick(func() {
									address := r.HTTPS
									if address == "" || ssh.Get() && r.SSH != "" {
										address = r.SSH
									}
									s.submitRepositoryBatch(address, false, skip.Get())
								})
							})
							ui.Show(func() bool { return matchesGitLab() && !busy() && len(state.gitlabPage.Projects) == 0 }, func() { label("没有匹配的 GitLab 项目", 12, p.muted) })
						})
						ui.Show(func() bool { return matchesGitLab() && state.gitlabMore }, func() {
							action("repository-gitlab-next", "plus", "加载更多", p, false).Disabled(busy).OnClick(func() { loadGitLab(state.gitlabPage.Page + 1) })
						})
					case "GitHub 我的项目":
						ui.TextInput(query).Placeholder("搜索已加载的个人与组织仓库").Key("repository-search").Style(style.Width(style.Fill), style.Height(36))
						ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Gap(4)).Children(func() {
							ui.For(func() []application.GitHubRepository {
								changed.Get()
								q := strings.ToLower(strings.TrimSpace(query.Get()))
								return slices.DeleteFunc(slices.Clone(state.githubRepos), func(r application.GitHubRepository) bool { return !strings.Contains(strings.ToLower(r.Name), q) })
							}, func(r application.GitHubRepository) string { return r.URL }, func(r application.GitHubRepository) {
								action("repository-gh-"+r.Name, "plus", r.Name, p, false).Disabled(busy).OnClick(func() { s.submitRepositoryBatch(r.URL, false, skip.Get()) })
							})
						})
						ui.Show(func() bool { changed.Get(); return state.githubMore || state.githubPage == 0 }, func() {
							action("repository-next", "plus", "加载更多 / 重试", p, false).Disabled(busy).OnClick(load)
						})
					}
				})
			})
			ui.Checkbox(skip, "跳过 LFS 下载（保留指针文件）").Disabled(busy)
			ui.Text(func() string {
				changed.Get()
				if s.busy {
					return s.operation
				}
				return s.lastError
			}).Style(style.Wrap(true), style.TextColor(p.amber), style.FontSize(12))
			ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
				action("repository-batch-cancel", "close", "取消", p, false).OnClick(s.serviceAction(func() {
					if s.busy {
						s.cancelAction()
					} else {
						open.Set(false)
					}
				}))
				ui.Show(func() bool { return mode.Get() == "本地项目" || mode.Get() == "Git URL" }, func() {
					action("repository-batch-submit", "plus", "添加所选仓库", p, true).Disabled(busy).OnClick(func() {
						if mode.Get() == "Git URL" {
							if strings.TrimSpace(address.Get()) == "" {
								s.lastError = "请输入 Git URL"
								s.refreshDesktop()
								return
							}
							s.submitRepositoryBatch(address.Get(), false, skip.Get())
						} else {
							s.submitRepositoryBatch("", direct.Get(), skip.Get())
						}
					})
				})
			})
		})
		ui.Watch(open.Get, func(on, _ bool) {
			if !on && state.repositoryBatchGeneration == generation {
				if s.busy {
					s.cancelAction()
				}
				state.repositoryBatchOpen = false
				s.refreshDesktop()
			}
		})
	})
}

func (s *app) repositoryBatchResultDialog(p palette) {
	state := &s.workspaceUnit.state
	if !state.repositoryBatchResultOpen {
		return
	}
	size := ui.Current().Size()
	open := ui.NewSignal(true)
	result := state.repositoryBatchResult
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		lifecyclePanel(p, backdrop, panel, "repository-batch-result-dialog",
			func() style.Length { return style.Px(max(1, min(820, size.Get().Width-80))) },
			func() style.Length { return style.Px(max(1, min(700, size.Get().Height-32))) },
		)
		ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			icon("check", 18, p.green)
			label("批量添加结果", 17, p.text).Style(style.FontWeight(600), style.Grow(1))
			action("repository-batch-result-close", "close", "关闭", p, false).AutoFocus().OnClick(func() { open.Set(false) })
		})
		label(fmt.Sprintf("已加入 %d 个，已跳过 %d 个。", len(result.Added), len(result.Skipped)), 13, p.text)
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Padding(10), style.Gap(9), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9)).Children(func() {
			if len(result.Added) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					label("已添加", 12, p.green).Style(style.FontWeight(600))
					for _, path := range result.Added {
						ui.Row().Style(style.Gap(7)).Children(func() {
							icon("check", 14, p.green)
							label(path, 11, p.text).Style(style.Wrap(true)).Selectable()
						})
					}
				})
			}
			if len(result.Skipped) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					label("已跳过", 12, p.amber).Style(style.FontWeight(600))
					for _, skipped := range result.Skipped {
						ui.Column().Style(style.Width(style.Fill), style.Padding(8), style.Gap(3), style.Background(p.surface), style.Radius(7)).Children(func() {
							label(skipped.Path, 11, p.text).Style(style.Wrap(true)).Selectable()
							label(skipped.Reason, 11, p.muted).Style(style.Wrap(true)).Selectable()
						})
					}
				})
			}
			if len(result.Added)+len(result.Skipped) == 0 {
				label("后端没有返回目录处理结果。", 12, p.muted)
			}
		})
	})
	ui.Watch(open.Get, func(on, _ bool) {
		if !on {
			state.repositoryBatchResultOpen = false
			s.refreshDesktop()
		}
	})
}

func (s *app) applyRepositoryBatchResult(data any) {
	encoded, err := json.Marshal(data)
	if err != nil {
		s.lastError = "批量仓库结果格式无效：" + err.Error()
		return
	}
	var result application.RepositoryBatchResult
	if err := json.Unmarshal(encoded, &result); err != nil {
		s.lastError = "批量仓库结果格式无效：" + err.Error()
		return
	}
	if result.Added == nil {
		result.Added = []string{}
	}
	if result.Skipped == nil {
		result.Skipped = []application.RepositoryBatchSkip{}
	}
	s.workspaceUnit.state.repositoryBatchOpen = false
	s.workspaceUnit.state.repositoryBatchResult = result
	s.workspaceUnit.state.repositoryBatchResultOpen = true
}
