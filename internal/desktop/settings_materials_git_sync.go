package desktop

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/workspace"
)

func (s *app) settingsMaterialsGitSync(p palette) {
	s.settingsDocumentsGitSync(p, taskMaterialsGit)
}

type settingsDocumentsGitView struct {
	settings                                                                        domain.MaterialsGitSyncSettings
	scope                                                                           workspace.MaterialsGitScope
	label, syncError, lastSuccess, conflictCopy                                     string
	color                                                                           style.Color
	valid, bound, pending, saving, ready, busy, paused, hasStatus, visible, picking bool
}

func (s *app) settingsDocumentsGitSync(p palette, target documentsGitTarget) {
	view := ui.NewMemo(func() settingsDocumentsGitView {
		s.observeSettingsView()
		config, ok := s.materialsGitConfig()
		if !ok {
			return settingsDocumentsGitView{}
		}
		settings := target.settings(config)
		scope := target.scope(s.snapshot.Home, config)
		status := s.documentsGitSettingsStatus(target, settings.Enabled, p)
		result := settingsDocumentsGitView{
			settings: settings, scope: scope, valid: true,
			label: status.label, color: status.color, visible: status.visible,
			busy: status.busy, paused: status.paused, hasStatus: status.sync != nil,
			bound:   strings.TrimSpace(settings.RepositoryURL) != "" && scope.Root != "",
			pending: s.documentsGitSettingsPending(target, config),
			ready:   s.documentsGitBranchReady(target, settings),
			saving:  s.busy, picking: s.settingsUnit.state.settingsPickerBusy,
		}
		if status.sync != nil {
			result.syncError = status.sync.Error
			result.lastSuccess = status.sync.LastSuccess
			if result.bound && !result.busy && !result.pending && status.sync.Paused {
				result.conflictCopy = documentsGitConflictCopyText(target, scope, status.sync.Conflict)
			}
		}
		return result
	})
	if s.settingsUnit.state.view != nil {
		ui.Watch(func() workspace.MaterialsGitScope { return view.Get().scope }, func(_, _ workspace.MaterialsGitScope) {
			s.loadDocumentsGitBranches(target, false)
		})
	} else {
		s.loadDocumentsGitBranches(target, false)
	}
	ui.Show(func() bool { return view.Get().valid }, func() {
		type location struct {
			scope          workspace.MaterialsGitScope
			bound, pending bool
		}
		ui.DynamicOn(func() location {
			v := view.Get()
			return location{v.scope, v.bound, v.busy || v.pending || v.saving || v.picking}
		}, func(l location) {
			s.settingsDocumentsGitLocation(p, target, l.scope, l.bound, l.pending)
		})
		s.renderDocumentsGitBranch(p, target, view)
		s.renderDocumentsGitSyncControls(p, target, view)
	})
}

func (s *app) renderDocumentsGitSyncControls(p palette, target documentsGitTarget, view *ui.Memo[settingsDocumentsGitView]) {
	c := ui.Current()
	help := func() string {
		status := view.Get()
		details := status.label
		if when, err := time.Parse(time.RFC3339, status.lastSuccess); err == nil {
			details = settingsHelpText(details, "最近成功 "+when.Local().Format("2006-01-02 15:04"))
		}
		return settingsHelpText("按周期拉取远端内容，再提交并推送本地修改。仅在 Silverwing 运行时执行。", details)
	}
	const syncTitle = "Git 自动同步"
	renderSettingsAppearanceRow(func() {
		renderSettingsHelpLabel(p, syncTitle, 12, 600, func() { settingsHelp(p, syncTitle, help) })
	}, func(bool) {
		enabled := ui.NewSignal(view.Peek().settings.Enabled)
		ui.Watch(func() settingsDocumentsGitView { return view.Get() }, func(current, _ settingsDocumentsGitView) {
			if !current.pending && !current.saving {
				enabled.Set(current.settings.Enabled)
			}
		})
		settingsToggle(enabled, true).Key("settings-" + string(target) + "-enabled").Label(syncTitle).Disabled(func() bool {
			v := view.Get()
			return !v.bound || v.saving || v.pending || !v.settings.Enabled && !v.ready
		}).OnChange(func() {
			v := view.Peek()
			v.settings.Enabled = enabled.Peek()
			s.saveDocumentsGitSetting(target, v.scope, v.settings, "enabled")
		})
	})
	const intervalTitle = "同步周期（分钟）"
	settingsAppearanceRow(p, intervalTitle, "", func(bool) {
		const field = "intervalMinutes"
		input := s.input(target.inputKey(field), strconv.Itoa(view.Peek().settings.IntervalMinutes))
		save := func(text string) {
			current, ok := s.materialsGitConfig()
			if !ok {
				return
			}
			minutes, err := strconv.Atoi(strings.TrimSpace(text))
			if err != nil || minutes <= 0 || int64(minutes) > int64((1<<63-1)/time.Minute) {
				s.lastError = "同步周期必须为正整数分钟"
				return
			}
			settings := target.settings(current)
			settings.IntervalMinutes = minutes
			s.saveDocumentsGitSetting(target, target.scope(s.snapshot.Home, current), settings, field)
		}
		observe := func() { s.autosaveSettingsInput(string(target)+":"+field, input, save) }
		observe()
		s.settingsTextInput(input).OnSubmit(func() { s.flushSettingsAutosaves(true) }).Key("settings-"+string(target)+"-"+field).
			Style(style.Width(120), style.MinWidth(0), style.Height(36)).Label(intervalTitle).
			Disabled(func() bool { return !view.Get().bound }).OnChange(observe)
	})
	ui.Show(func() bool { return view.Get().hasStatus && view.Get().visible }, func() {
		ui.Text(func() string { return view.Get().label }).Style(style.FontSize(11), style.TextColor(func() style.Color { return view.Get().color }), style.Wrap(true))
	}, func() {
		ui.Show(func() bool {
			v := view.Get()
			return v.settings.Enabled && v.hasStatus && v.syncError != ""
		}, func() { label("等待下次自动重试", 11, p.amber).Style(style.Wrap(true)) })
	})
	ui.Show(func() bool { return view.Get().syncError != "" }, func() {
		ui.Text(func() string { return view.Get().syncError }).Style(style.FontSize(11), style.TextColor(p.danger), style.Wrap(true)).Selectable()
	})
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Justify(style.End)).Children(func() {
		ui.Row().Disabled(func() bool { v := view.Get(); return v.scope.Root == "" || v.pending }).Children(func() {
			actionButton(string(target)+"-open", "folder", "打开仓库", p, false).OnClick(func() {
				s.act("system.open", "", "", "", view.Peek().scope.Root, "", map[string]any{"desktopSystemOpenDirectory": true})
			})
		})
		ui.Show(func() bool { return view.Get().conflictCopy != "" }, func() {
			actionButton(string(target)+"-copy-conflict", "copy", "复制冲突信息", p, false).OnClick(func() {
				if text := view.Peek().conflictCopy; text != "" {
					s.copyTextToClipboard(c, text, "冲突信息已复制")
				}
			})
		})
		title := func() string {
			if view.Get().paused {
				return "重新检查并恢复"
			}
			return "立即同步"
		}
		disabled := func() bool {
			v := view.Get()
			return !v.bound || !v.hasStatus || v.busy || v.saving || v.pending || !v.ready
		}
		ui.ButtonBase().Key(string(target)+"-sync-now").
			Style(style.Height(34), style.Padding(0, 16), style.Radius(20), style.BorderWidth(1), style.BorderColor(p.line), style.Background(p.surface)).
			Label(title).Disabled(disabled).OnClick(func() {
			if target == projectInstructionsGit {
				s.syncProjectInstructions(s.projectInstructions, true)
			} else {
				s.beginMaterialsGitSync(true)
			}
			s.refreshDesktop()
		}).Children(func() {
			ui.Text(title).Style(style.FontSize(13), style.TextColor(p.text), style.NoWrap(true), style.Disabled(style.TextColor(p.muted)))
		})
	})
}

func documentsGitConflictCopyText(target documentsGitTarget, scope workspace.MaterialsGitScope, conflict *workspace.MaterialsGitConflict) string {
	if conflict == nil || len(conflict.Paths) == 0 {
		return ""
	}
	var reason string
	switch conflict.Kind {
	case workspace.MaterialsGitConflictWouldOverwrite:
		reason = "Git 中止了合并，本地修改仍保留。"
	case workspace.MaterialsGitConflictUnmerged:
		reason = "Git 工作区有未解决的文件冲突。"
	default:
		return ""
	}
	name := "任务资料"
	if target == projectInstructionsGit {
		name = "项目资料"
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Silverwing %s同步冲突\n工作区：%s\n同步分支：%s\n%s\n\n冲突文件（相对工作区）\n",
		name, scope.Root, firstNonEmpty(conflict.Branch, scope.Branch, "远端默认分支"), reason)
	for _, path := range conflict.Paths {
		if strings.ContainsAny(path, "\r\n\t") {
			path = strconv.Quote(path)
		}
		text.WriteString("- " + path + "\n")
	}
	text.WriteString("\n请在这个工作区核对本地和远端改动，协助解决上述冲突。需要取舍的内容请先和我确认。处理完成后，我会在 Silverwing 点击「重新检查并恢复」。")
	return text.String()
}

func (s *app) renderDocumentsGitBranch(p palette, target documentsGitTarget, view *ui.Memo[settingsDocumentsGitView]) {
	type branchView struct {
		settings                                                            domain.MaterialsGitSyncSettings
		state                                                               *materialsGitBranchesState
		branches, error                                                     string
		saving, pending, loading, loaded, authenticating, terminalPreparing bool
	}
	ui.DynamicOn(func() branchView {
		s.observeSettingsView()
		settings := view.Get()
		state := s.documentsGitBranchesCurrent(target)
		result := branchView{settings: settings.settings, saving: settings.saving, pending: settings.pending, state: state}
		if state != nil {
			result.branches, result.error = strings.Join(state.branches, "\x00"), state.err
			result.loading, result.loaded, result.authenticating, result.terminalPreparing = state.loading, state.loaded, state.authenticating, state.terminalPreparing
		}
		return result
	}, func(model branchView) {
		s.settingsDocumentsGitBranch(p, target, model.settings)
	})
}

// Idle details belong to the help; active and actionable states stay visible.
// Publish them from the current repository scope so each result stays with its owner.
func (s *app) settingsMaterialsGitStatus(enabled bool, p palette) (string, style.Color, bool) {
	text, color, visible := "自动同步未启用", p.muted, false
	if enabled {
		text = "等待下次同步"
	}
	state := s.materialsUnit.state.materialsGit
	if state == nil || !s.materialsGitScopeCurrent(state.scope) {
		return text, color, visible
	}
	if state.status.Paused || state.needsResume {
		text, color, visible = "同步已暂停", p.amber, true
	}
	if state.phase != "" {
		text, visible = state.phase, true
	} else if state.running {
		text, visible = "正在同步…", true
	}
	if state.reading {
		text, visible = "正在读取同步状态…", true
	}
	return text, color, visible
}

type documentsGitStatus struct {
	label                 string
	color                 style.Color
	sync                  *workspace.MaterialsGitSyncStatus
	visible, busy, paused bool
}

func (s *app) documentsGitSettingsStatus(target documentsGitTarget, enabled bool, p palette) documentsGitStatus {
	var result documentsGitStatus
	if target == taskMaterialsGit {
		result.label, result.color, result.visible = s.settingsMaterialsGitStatus(enabled, p)
		if state := s.materialsUnit.state.materialsGit; state != nil && s.materialsGitScopeCurrent(state.scope) {
			result.sync, result.busy, result.paused = &state.status, state.reading || state.running, state.status.Paused || state.needsResume
		}
		return result
	}
	result.label, result.color = "自动同步未启用", p.muted
	if enabled {
		result.label = "等待下次同步"
	}
	if view := s.projectInstructions; s.projectInstructionsCurrent(view) {
		result.sync, result.busy, result.paused = &view.status, view.syncing || view.readingStatus, view.status.Paused
		switch {
		case view.syncing:
			result.label, result.visible = "正在同步…", true
		case view.readingStatus:
			result.label, result.visible = "正在读取同步状态…", true
		case result.paused:
			result.label, result.color, result.visible = "同步已暂停", p.amber, true
		}
	}
	return result
}

const documentsGitDefaultBranch = "远端默认分支 (自动跟随)"

func (s *app) documentsGitBranchReady(target documentsGitTarget, settings domain.MaterialsGitSyncSettings) bool {
	if target == taskMaterialsGit {
		return s.materialsGitBranchReady(settings.Branch)
	}
	state := s.documentsGitBranchesCurrent(target)
	return state != nil && state.loaded && !state.loading && state.err == "" && len(state.branches) > 0 &&
		(settings.Branch == "" || slices.Contains(state.branches, settings.Branch))
}

func (s *app) settingsDocumentsGitBranch(p palette, target documentsGitTarget, settings domain.MaterialsGitSyncSettings) {
	state := s.documentsGitBranchesCurrent(target)
	loading := state != nil && state.loading
	ready := state != nil && state.loaded && !loading && state.err == ""
	config, _ := s.materialsGitConfig()
	pending := s.documentsGitSettingsPending(target, config)
	keyPrefix := string(target)
	followRemoteDefault := target == projectInstructionsGit && settings.LocalRoot == "" && !storage.SharedDocumentsCheckout(s.snapshot.Home, config)
	settingsAppearanceRow(p, "同步分支", "", func(stacked bool) {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
			selected, options := settings.Branch, []string{}
			if state != nil {
				options = state.branches
			}
			if followRemoteDefault && len(options) > 0 {
				options = append([]string{documentsGitDefaultBranch}, options...)
				if selected == "" {
					selected = documentsGitDefaultBranch
				}
			}
			if !ready || !slices.Contains(options, selected) {
				selected = ""
			}
			placeholder := "选择远程分支"
			if settings.RepositoryURL == "" {
				placeholder = "请先选择仓库"
			}
			if loading {
				placeholder = "正在读取远程分支…"
			}
			if state != nil && state.authenticating {
				placeholder = "正在登录并验证…"
			}
			if selected == "" {
				selected = placeholder
			}
			// Replacing the query scope also replaces the native popup identity.
			// An option from an old repository cannot survive in an open menu.
			key := fmt.Sprintf("settings-%s-branch-%p", target, state)
			s.settingsDraftSelect(&selected, options).Key(key).Style(style.Grow(1), style.MinWidth(0), style.Height(36)).Label("选择同步分支").Disabled(!ready || len(options) == 0 || s.busy || pending).OnChange(func() {
				if slices.Contains(options, selected) {
					if selected == documentsGitDefaultBranch {
						selected = ""
					}
					current, ok := s.materialsGitConfig()
					if ok && s.documentsGitBranchesCurrent(target) == state && selected != target.settings(current).Branch {
						next := target.settings(current)
						next.Branch = selected
						s.saveDocumentsGitSetting(target, target.scope(s.snapshot.Home, current), next, "branch")
					}

				}
			})
			miniButton(p, keyPrefix+"-branches-refresh", "refresh", "刷新远程分支", false).Disabled(loading || state != nil && state.terminalPreparing || s.busy || pending || settings.RepositoryURL == "").OnClick(func() {
				s.loadDocumentsGitBranches(target, true)
				s.refreshDesktop()
			})
		})
	})
	if state != nil && state.authenticating {
		label("正在等待 Git 凭据助手完成验证…", 11, p.muted).Style(style.Wrap(true))
		actionButton(keyPrefix+"-login-cancel", "close", "取消登录验证", p, false).OnClick(func() {
			state.cancel()
		})
	}
	if state == nil || loading || settings.RepositoryURL == "" {
		return
	}
	if state.err != "" {
		label(state.err, 11, p.danger).Style(style.Wrap(true)).Selectable()
		if state.needsLogin && s.settingsDocumentsGitLoginActions(p, target, settings, state) {
			return
		}
		if !pending {
			actionButton(keyPrefix+"-branches-retry", "refresh", "重试读取分支", p, false).OnClick(func() {
				s.loadDocumentsGitBranches(target, true)
				s.refreshDesktop()
			})
		}
	} else if ready && len(state.branches) == 0 {
		label("请先在远程仓库创建分支", 11, p.amber).Style(style.Wrap(true))
	} else if ready && !s.documentsGitBranchReady(target, settings) {
		label(fmt.Sprintf("已保存的分支 %s 不在远程，请重新选择。", settings.Branch), 11, p.amber).Style(style.Wrap(true)).Selectable()
	}
}

func (s *app) settingsDocumentsGitLoginActions(p palette, target documentsGitTarget, settings domain.MaterialsGitSyncSettings, state *materialsGitBranchesState) bool {
	c := ui.Current()
	key := string(target)
	running := s.materialsGitRunning()
	if target == projectInstructionsGit {
		running = s.projectInstructions != nil && s.projectInstructions.syncing
	}
	if candidate := workspace.MaterialsGitHTTPSUpgrade(settings.RepositoryURL); candidate != "" {
		label("Git 登录需要 HTTPS。请解除关联，更新本地仓库的远程地址后重新选择目录。", 11, p.muted).Style(style.Wrap(true))
		label(candidate, 11, p.text).Style(style.Wrap(true)).Selectable()
		return true
	}
	if _, ok := s.backend.(application.MaterialsGitLoginBackend); !ok || !workspace.MaterialsGitUsesHTTPS(settings.RepositoryURL) {
		return false
	}
	if runtime.GOOS == "darwin" {
		label("Git 使用已配置的凭据助手，未配置时使用 macOS 钥匙串。", 11, p.muted).Style(style.Wrap(true))
	}
	label("终端验证时，粘贴复制的命令，完成后刷新远程分支。", 11, p.muted).Style(style.Wrap(true))
	services := c
	disabled := s.busy || state.terminalPreparing || running
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true)).Children(func() {
		ui.Button("登录并验证").Key(key + "-login").Disabled(disabled).OnClick(func() {
			s.beginDocumentsGitLogin(target)
		})
		ui.Button("打开终端").Key(key + "-login-terminal").Disabled(disabled).OnClick(func() {
			s.prepareDocumentsGitLoginTerminal(target, services, true)
		})
		ui.Button("复制验证命令").Key(key + "-login-copy").Disabled(disabled).OnClick(func() {
			s.prepareDocumentsGitLoginTerminal(target, services, false)
		})
	})
	return true
}
