package desktop

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const firstRunPage = "welcome"

func (s *app) firstRunGitChecking() bool {
	jobs := s.toolsUnit.state.cliJobs
	return jobs != nil && jobs.requests["status:git"] != nil
}

func (s *app) checkFirstRunTools() {
	if s.win == nil || s.backend == nil || s.snapshot.Home == "" {
		return
	}
	if !s.firstRunGitChecking() {
		// Use the same local status and discovery rules as the Git settings tab.
		s.requestSettingsCLIStatus("git", false)
	}
	s.checkFirstRunCLI()
}

func (s *app) showFirstRun() {
	returning := s.firstRunStep != ""
	s.navigateFromSidebar(firstRunPage)
	if s.page == firstRunPage {
		if cli := s.settingsUnit.state.firstRunCLI; !returning && cli != nil {
			cli.skipped = false
		}
		s.checkFirstRunTools()
	}
}

func (s *app) openFirstRunStep(target string) {
	if s.page != firstRunPage {
		return
	}
	page := "services"
	if target != "services" {
		if !s.navigateSettingsPage(target, "") {
			return
		}
		page = "settings"
	}
	s.firstRunStep = target
	s.navigateFromSidebar(page)
}

type firstRunStatus struct {
	root, git      string
	ready, loading bool
	repositories   int
	cli            firstRunCLIState
}

func (s *app) firstRunStatus() firstRunStatus {
	info := firstRunStatus{loading: s.loading, root: s.snapshotTaskRoot(), repositories: len(s.snapshot.Repositories)}
	state := &s.settingsUnit.state
	if state.firstRunCLI != nil {
		info.cli = *state.firstRunCLI
	}
	status := state.settingsCLIStatus["git"]
	installed, checked := status["installed"].(bool)
	switch {
	case s.firstRunGitChecking():
		info.git = "正在检查 Git…"
	case state.settingsCLIErrors["git"] != "":
		info.git = "检测失败，可在设置中重试"
	case !checked:
		info.git = "可在设置中检查 Git"
	case !installed:
		info.git = "未检测到 Git，可手动指定路径"
	default:
		info.ready = true
		info.git = firstNonEmpty(strings.TrimSpace(mapString(status, "version")), "Git 可用")
	}
	return info
}

func (s *app) renderFirstRunPage(p palette, shell *desktopShell) {
	ui.DynamicOn(func() firstRunStatus {
		shell.changes.Get()
		return s.firstRunStatus()
	}, func(info firstRunStatus) {
		if info.loading {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.bg), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				label("正在准备 Silverwing…", 14, p.muted)
			})
			return
		}
		renderFirstRun(p, firstRunView{
			TaskRoot: info.root, GitStatus: info.git, GitReady: info.ready, Repositories: info.repositories,
			OpenTaskRoot:     func() { s.openFirstRunStep("task-paths") },
			OpenGit:          func() { s.openFirstRunStep("cli-git") },
			OpenRepositories: func() { s.openFirstRunStep("services") },
			CLI:              info.cli,
			InstallCLI:       func() { s.installFirstRunCLI("") },
			SkipCLI:          s.skipFirstRunCLI,
			RetryCLI:         s.checkFirstRunCLI,
			ManageCLI:        func() { s.openFirstRunStep("sw-install") },
			Finish:           func() { s.firstRunStep = ""; s.navigateFromSidebar("tasks") },
		})
	})
}

// Keep the actual settings and repository forms in charge of validation,
// saving, directory selection and any migration confirmations.
func (s *app) renderFirstRunReturn(p palette, shell *desktopShell) {
	ui.DynamicOn(func() string {
		shell.changes.Get()
		if s.firstRunStep != "" && s.page == "settings" {
			if s.settingsUnit.state.settingsPage == "task-paths" {
				return "task-paths"
			}
			if s.settingsUnit.state.settingsPage == "sw-install" {
				return "sw-install"
			}
			if s.settingsUnit.state.settingsPage == "cli-tools" && s.currentSettingsCLITool() == "git" {
				return "cli-git"
			}
			return "settings"
		}
		return s.firstRunStep
	}, func(step string) {
		if step == "" {
			return
		}
		ui.Row().Key("first-run-return-bar").Style(style.NoShrink(true), style.Width(style.Fill), style.Align(style.Center), style.Gap(12), style.Padding(8, 20), style.Background(p.selected)).Children(func() {
			actionButton("first-run-return", "chevron-left", "返回安装引导", p, false).OnClick(s.showFirstRun)
			hint := map[string]string{
				"task-paths": "选择存放任务和工作区的目录。",
				"cli-git":    "确认 Git 命令可用，或手动指定路径。",
				"sw-install": "管理 sw 命令行和 silverwing-tag Skill。",
				"services":   "新建项目组，再添加本机 Git 仓库。",
				"settings":   "完成设置后，返回引导页查看配置结果。",
			}[step]
			label(hint, 13, p.text).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			miniButton(p, "first-run-end", "close", "结束引导", false).OnClick(func() {
				s.firstRunStep = ""
				s.refreshDesktop()
			})
		})
	})
}
