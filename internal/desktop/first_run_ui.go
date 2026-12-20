package desktop

import (
	"fmt"
	"strings"

	"silverwing-go/internal/productprofile"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type firstRunView struct {
	TaskRoot                                        string
	GitStatus                                       string
	GitReady                                        bool
	Repositories                                    int
	CLI                                             firstRunCLIState
	InstallCLI, SkipCLI, RetryCLI, ManageCLI        func()
	OpenTaskRoot, OpenGit, OpenRepositories, Finish func()
}

func renderFirstRun(p palette, v firstRunView) {
	taskRoot := strings.TrimSpace(v.TaskRoot)
	rootReady := taskRoot != ""
	rootValue := taskRoot
	rootStatus := "已就绪"
	rootAction := "更改任务根目录"
	if !rootReady {
		rootValue = "尚未选择任务根目录"
		rootStatus = "待选择"
		rootAction = "选择任务根目录"
	}

	gitValue := strings.TrimSpace(v.GitStatus)
	if gitValue == "" {
		if v.GitReady {
			gitValue = "Git 可用"
		} else {
			gitValue = "未检测到 Git，可稍后配置"
		}
	}
	gitStatus := "可跳过"
	if v.GitReady {
		gitStatus = "已就绪"
	}

	repoCount := max(0, v.Repositories)
	repoReady := repoCount > 0
	repoValue := "尚未连接本地仓库"
	repoStatus := "待添加"
	if repoReady {
		repoValue = fmt.Sprintf("已连接 %d 个本地仓库", repoCount)
		repoStatus = "已就绪"
	}

	windowSize := ui.Current().Size()
	ui.ScrollView().Key("first-run-welcome").Label("Silverwing 首次安装引导").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(p.bg),
	).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill), s.MinHeight(func() s.Length { return s.Px(windowSize.Get().Height) }), s.Padding(28, 32),
			s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			ui.Column().Key("first-run-container").Style(
				s.Width(s.Fill), s.MaxWidth(680), s.MinWidth(0), s.Gap(20),
			).Children(func() {
				firstRunHeader(p)

				ui.Column().Key("first-run-steps").Label("初始配置步骤").Style(
					s.Width(s.Fill), s.MinWidth(0),
					s.Background(p.surface), s.BorderWidth(1), s.BorderColor(p.line), s.Radius(14),
				).Children(func() {
					firstRunStepRow(p, firstRunStepSpec{
						key:         "first-run-step-task-root",
						number:      "1",
						iconName:    "folder",
						title:       "确认任务根目录",
						summary:     "存放任务清单、说明文档与独立 Git 工作区。",
						value:       rootValue,
						fullPath:    taskRoot,
						badge:       rootStatus,
						ready:       rootReady,
						primary:     !rootReady,
						actionKey:   "first-run-open-task-root",
						actionLabel: rootAction,
						actionText:  firstRunRootButtonText(rootReady),
						onAction:    v.OpenTaskRoot,
					})
					ui.Divider()
					firstRunStepRow(p, firstRunStepSpec{
						key:         "first-run-step-git",
						number:      "2",
						iconName:    "git",
						title:       "检查 Git",
						summary:     "用于创建分支和独立工作区。",
						value:       gitValue,
						badge:       gitStatus,
						ready:       v.GitReady,
						actionKey:   "first-run-open-git",
						actionLabel: "打开 Git 设置",
						actionText:  "Git 设置",
						onAction:    v.OpenGit,
					})
					ui.Divider()
					firstRunStepRow(p, firstRunStepSpec{
						key:         "first-run-step-repositories",
						number:      "3",
						iconName:    "repo",
						title:       "添加本地仓库",
						summary:     "在服务页创建项目组，添加本机的 Git 仓库。",
						value:       repoValue,
						badge:       repoStatus,
						ready:       repoReady,
						actionKey:   "first-run-open-repositories",
						actionLabel: "前往服务页添加本地仓库",
						actionText:  "管理仓库",
						onAction:    v.OpenRepositories,
					})
					ui.Divider()
					firstRunStepRow(p, firstRunCLIStep(v))
				})

				firstRunFooter(p, rootReady, v.Finish)
			})
		})
	})
}

func firstRunCLIStep(v firstRunView) firstRunStepSpec {
	cli := v.CLI
	step := firstRunStepSpec{
		key: "first-run-step-cli", number: "4", iconName: "terminal", title: "sw 命令行",
		summary: "在终端管理任务进展、申请工作区和构建测试 Tag。",
	}
	switch {
	case cli.checking:
		step.badge, step.value = "检测中", "正在检查 sw 的安装位置…"
	case cli.installing:
		step.badge, step.value = "安装中", cli.target
	case cli.checkError != "":
		step.badge, step.value = "检测失败", cli.checkError
		step.actionKey, step.actionText, step.onAction = "first-run-retry-cli", "重新检测", v.RetryCLI
	case cli.path != "":
		step.badge, step.ready = "已安装", true
		step.value, step.fullPath = cli.path, cli.path
		if cli.pathMessage != "" {
			step.summary = cli.pathMessage
		}
		if cli.external != "" {
			step.value += "\nPATH 中还有其他 sw：" + cli.external
		}
		step.actionKey, step.actionText, step.onAction = "first-run-manage-cli", "管理 CLI", v.ManageCLI
	default:
		step.title, step.badge = "是否安装 sw 命令行？", "可选"
		step.value = "仅安装 sw，按需加入用户 PATH。"
		step.actionKey, step.actionText, step.onAction = "first-run-install-cli", "安装 sw", v.InstallCLI
		step.showSkip, step.onSkip = !cli.skipped, v.SkipCLI
		if cli.external != "" {
			step.value = "PATH 已有 sw：" + cli.external + "\n将另装到 " + cli.target
		}
		if cli.skipped {
			step.title, step.badge = "sw 命令行", "已跳过"
			step.value = "可随时在「设置 → Silverwing CLI」中安装。"
		} else if cli.installError != "" {
			step.badge, step.value = "安装失败", cli.installError
			step.actionText = "重试安装"
		}
	}
	step.actionLabel = step.actionText
	return step
}

func firstRunRootButtonText(ready bool) string {
	if ready {
		return "更改目录"
	}
	return "选择目录"
}

func firstRunHeader(p palette) {
	ui.Row().Key("first-run-header").Label("Silverwing 产品标识").Style(
		s.Width(s.Fill), s.MinWidth(0), s.Gap(16), s.Align(s.Center),
	).Children(func() {
		if logo := cachedSettingsAboutLogo(); logo != nil {
			ui.Image(logo).Fit(ui.Contain).Key("first-run-logo").
				Style(s.Width(52), s.Height(52), s.NoShrink(true)).
				Label("Silverwing 应用图标")
		} else {
			ui.Box().Key("first-run-logo-fallback").Style(
				s.Width(52), s.Height(52), s.Radius(14), s.NoShrink(true),
				s.Background(p.selected), s.Align(s.Center), s.Justify(s.Center),
			).Label("Silverwing 应用图标").Children(func() {
				icon("wing", 26, p.blue)
			})
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
			label("欢迎使用 "+productprofile.Name, 24, p.text).Style(s.FontWeight(700), s.Wrap(true))
			label("先选择任务目录，再按需添加代码仓库。也可以稍后从「设置 → 关于」继续。", 13, p.muted).Style(s.LineHeight(1.45), s.Wrap(true))
		})
	})
}

type firstRunStepSpec struct {
	key         string
	number      string
	iconName    string
	title       string
	summary     string
	value       string
	fullPath    string
	badge       string
	ready       bool
	primary     bool
	actionKey   string
	actionLabel string
	actionText  string
	onAction    func()
	showSkip    bool
	onSkip      func()
}

func firstRunStepRow(p palette, spec firstRunStepSpec) {
	ui.Row().Key(spec.key).Style(
		s.Width(s.Fill), s.MinWidth(0), s.Padding(18, 20), s.Gap(14), s.Align(s.Center),
	).Children(func() {
		badgeBg, badgeFg := p.soft, p.blue
		if spec.ready {
			badgeBg, badgeFg = p.greenBg, p.green
		}
		ui.Box().Style(
			s.Width(36), s.Height(36), s.Radius(10), s.NoShrink(true),
			s.Background(badgeBg), s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			if spec.ready {
				icon("check", 18, badgeFg)
			} else {
				icon(spec.iconName, 18, badgeFg)
			}
		})

		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				label(spec.number+". "+spec.title, 15, p.text).Style(s.FontWeight(600))
				firstRunBadge(p, spec.badge, spec.ready)
			})
			label(spec.summary, 12, p.muted).Style(s.LineHeight(1.4), s.Wrap(true))
			valueColor := p.text
			if !spec.ready && spec.fullPath == "" && spec.iconName == "folder" {
				valueColor = p.amber
			}
			val := label(spec.value, 12, valueColor).Style(
				s.Width(s.Fill), s.MinWidth(0), s.LineHeight(1.45), s.Wrap(true),
			).Selectable()
			if spec.fullPath != "" {
				val.Tooltip(spec.fullPath)
			}
		})

		if spec.showSkip {
			ui.ButtonBase().Key("first-run-skip-cli").Label("暂不安装").FocusRing(true).Style(
				s.Height(34), s.NoShrink(true), s.Padding(0, 8), s.Align(s.Center), s.Justify(s.Center),
				s.Radius(8), s.Hover(s.Background(p.soft)), s.Pressed(s.Background(p.selected)),
			).OnClick(func() {
				if spec.onSkip != nil {
					spec.onSkip()
				}
			}).Children(func() {
				label("暂不安装", 13, p.muted).Style(s.NoWrap(true))
			})
		}
		if spec.actionText != "" {
			firstRunButton(p, spec.actionKey, spec.actionLabel, spec.actionText, spec.primary, spec.onAction)
		}
	})
}

func firstRunBadge(p palette, text string, ready bool) {
	bg, fg := p.soft, p.muted
	if ready {
		bg, fg = p.greenBg, p.green
	}
	ui.Box().Style(s.Padding(2, 8), s.Radius(6), s.Background(bg), s.NoShrink(true)).Children(func() {
		label(text, 11, fg).Style(s.NoWrap(true))
	})
}

func firstRunButton(p palette, key, accessibleLabel, text string, primary bool, onClick func()) {
	bg, hover, pressed, border, fg, arrow := p.surface, p.soft, p.selected, p.line, p.text, p.muted
	if primary {
		bg, hover, pressed = desktopPrimaryButton, desktopPrimaryHover, desktopPrimaryPressed
		border, fg, arrow = s.Transparent, s.Hex("#FFFFFF"), s.Hex("#FFFFFF")
	}
	ui.ButtonBase().Key(key).Label(accessibleLabel).FocusRing(true).Style(
		s.Direction(s.Horizontal), s.NoShrink(true), s.Height(34), s.Padding(0, 14), s.Gap(6),
		s.Radius(8), s.Align(s.Center), s.BorderWidth(1), s.BorderColor(border),
		s.Background(bg), s.Hover(s.Background(hover)), s.Pressed(s.Background(pressed)),
	).OnClick(func() {
		if onClick != nil {
			onClick()
		}
	}).Children(func() {
		label(text, 13, fg).Style(s.NoWrap(true))
		icon("chevron-right", 15, arrow)
	})
}

func firstRunFooter(p palette, rootReady bool, onFinish func()) {
	ui.Row().Key("first-run-footer").Style(
		s.Width(s.Fill), s.Justify(s.End),
	).Children(func() {
		if rootReady {
			firstRunButton(p, "first-run-finish", "开始使用", "开始使用", true, onFinish)
		} else {
			firstRunButton(p, "first-run-skip", "跳过引导", "跳过引导", false, onFinish)
		}
	})
}
