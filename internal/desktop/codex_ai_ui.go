package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) renderCodexAI(p palette) {
	c := ui.Current()
	state := s.toolsUnit.state.codexAI
	if state == nil || !state.Open {
		return
	}
	if !s.codexAIIdentityCurrent(state) {
		c.Post(func() { s.closeCodexAI() })
		return
	}
	changed := s.desktopState().changes
	size := c.Size()
	open := ui.NewSignal(true)
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
		panel.Key("codex-ai-dialog").Style(
			style.Width(func() style.Length { return style.Px(max(1, min(1040, size.Get().Width-48))) }),
			style.Height(func() style.Length { return style.Px(max(1, min(760, size.Get().Height-48))) }),
			style.Padding(18), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16),
		)
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			icon("skills", 19, p.blue)
			ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
				label("任务 Codex 配置", 17, p.text).Style(style.FontWeight(600))
				label(state.identity.cwd, 10, p.muted).Style(style.SingleLine(true)).Tooltip(state.identity.cwd)
			})
			codexAIAction("codex-ai-refresh", "refresh", "刷新", p, false, func() bool {
				changed.Get()
				return state.snapshotLoading || state.tab == codexAITabSessions && state.threadsLoading || state.bindLoading
			}).OnClick(func() {
				s.requestCodexAISnapshot()
				if state.tab == codexAITabSessions {
					s.requestCodexAIThreads()
				}
			})
			action("codex-ai-close", "close", "关闭", p, false).OnClick(func() { open.Set(false) })
		})
		ui.Row().Style(style.Gap(7)).Children(func() {
			for _, tab := range []string{codexAITabSkills, codexAITabGuides, codexAITabSessions} {
				formChoice(p, "codex-ai-tab-"+tab, tab, func() bool { changed.Get(); return state.tab == tab }, func() {
					state.tab = tab
					state.filePath, state.fileContent, state.fileError = "", "", ""
					state.resetFilePreview()
					state.fileLoading = false
					s.cancelCodexAIRequest(state, "file-read")
					if tab == codexAITabSessions && !state.threadsLoaded && !state.threadsLoading {
						s.requestCodexAIThreads()
					}
					if tab == codexAITabSkills && !state.skillsLoaded {
						s.requestCodexAISnapshot()
					}
					s.refreshDesktop()
				})
			}
		})
		ui.Show(func() bool { changed.Get(); return state.snapshotLoading }, func() {
			label("正在读取当前目录的 Codex 配置…", 11, p.muted)
		})
		s.renderCodexAIBinding(p, state)
		ui.DynamicOn(func() string { changed.Get(); return state.snapshotError }, func(message string) {
			if message != "" {
				codexAIErrorPanel(p, message)
			}
		})
		ui.DynamicOn(func() string { changed.Get(); return state.externalError }, func(message string) {
			if message != "" {
				codexAIErrorPanel(p, message)
			}
		})
		externalMessage := func() string { changed.Get(); return state.externalMessage }
		ui.Show(func() bool { return externalMessage() != "" }, func() {
			ui.Text(externalMessage).Style(style.FontSize(10), style.TextColor(p.green))
		})
		type destination struct{ tab, file string }
		ui.DynamicOn(func() destination {
			changed.Get()
			return destination{state.tab, state.filePath}
		}, func(target destination) {
			if target.file != "" {
				s.renderCodexAIFile(p, state)
				return
			}
			ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Padding(2), style.Gap(10)).Children(func() {
				if target.tab == codexAITabSessions {
					s.renderCodexAISessions(p, state)
					return
				}
				ui.DynamicOn(func() *codexAISnapshot { changed.Get(); return state.snapshot }, func(*codexAISnapshot) {
					if target.tab == codexAITabGuides {
						s.renderCodexAIGuides(p, state)
					} else {
						s.renderCodexAISkills(p, state)
					}
				})
			})
		})
	})
	ui.Watch(func() bool { changed.Get(); return s.codexAIIdentityCurrent(state) }, func(valid, _ bool) {
		if !valid {
			open.Set(false)
		}
	})
	ui.Watch(open.Get, func(value, _ bool) {
		if !value && s.toolsUnit.state.codexAI == state && state.Open {
			s.closeCodexAI()
		}
	})
}

func (s *app) renderCodexAISkills(p palette, state *codexAIState) {
	settingsCard(p, "当前目录 Skills", "读取 Codex 针对当前任务目录发现的 Skill；外部编辑会交给系统默认应用。", func() {
		if state.snapshot == nil {
			settingsMuted(p, "等待读取当前目录的 Skill 清单。")
			return
		}
		for _, warning := range state.snapshot.Warnings {
			label(warning, 10, p.amber).Style(style.Wrap(true))
		}
		if len(state.snapshot.Skills) == 0 {
			settingsMuted(p, "该任务目录没有可用 Skill。可在 Skills 页面查看或安装。")
			return
		}
		for index, skill := range state.snapshot.Skills {
			s.renderCodexAIFileRow(p, state, skill.Name, codexAISkillScopeLabel(skill.Scope)+" · "+codexAIEnabledLabel(skill.Enabled), skill.Description, skill.Path, true, index)
		}
	})
}

func codexAISkillScopeLabel(scope string) string {
	switch strings.ToLower(scope) {
	case "user":
		return "用户"
	case "repo", "project":
		return "当前项目"
	case "system":
		return "系统"
	case "admin":
		return "受管理"
	default:
		return firstNonEmpty(scope, "未知来源")
	}
}

func codexAIEnabledLabel(enabled bool) string {
	if enabled {
		return "已启用"
	}
	return "已停用"
}

func (s *app) renderCodexAIGuides(p palette, state *codexAIState) {
	settingsCard(p, "有效说明文件", "按当前任务目录与 Codex 用户配置识别出的文件。这里只读取，不会改写文件内容。", func() {
		if state.snapshot == nil {
			settingsMuted(p, "等待读取当前目录的说明文件。")
			return
		}
		if len(state.snapshot.Files) == 0 {
			settingsMuted(p, "当前目录没有发现有效说明文件。")
			return
		}
		for index, file := range state.snapshot.Files {
			description := file.Source
			if !file.Exists {
				description += " · 文件缺失"
			}
			s.renderCodexAIFileRow(p, state, file.Title, description, "", file.File, file.Exists, index)
		}
	})
}

func (s *app) renderCodexAIFileRow(p palette, state *codexAIState, title, subtitle, detail, path string, exists bool, index int) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(5), style.Padding(9, 10), style.Background(p.soft), style.Radius(8)).Children(func() {
		ui.Row().Style(style.Gap(7)).Children(func() {
			label(firstNonEmpty(title, "Codex 文件"), 12, p.text).Style(style.FontWeight(600), style.Grow(1))
			if !exists {
				label("文件缺失", 9, p.amber)
			}
		})
		if subtitle != "" {
			label(subtitle, 10, p.muted).Style(style.Wrap(true))
		}
		if detail != "" {
			label(detail, 10, p.muted).Style(style.Wrap(true))
		}
		if path != "" {
			label(path, 9, p.muted).Style(style.Wrap(true)).Selectable()
		}
		ui.Row().Style(style.Gap(7)).Children(func() {
			if exists {
				action(fmt.Sprintf("codex-ai-file-read-%s-%d", state.tab, index), "file", "阅读", p, false).
					OnClick(func() { s.readCodexAIFile(path) })
				action(fmt.Sprintf("codex-ai-file-open-%s-%d", state.tab, index), "launch", "外部编辑", p, false).
					OnClick(func() { s.openCodexAIFileExternally(path) })
			}
		})
	})
}

func (s *app) renderCodexAIFile(p palette, state *codexAIState) {
	c := ui.Current()
	changed := s.desktopState().changes
	path := state.filePath
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
			action("codex-ai-file-back", "chevron-left", "返回", p, false).OnClick(func() {
				s.cancelCodexAIRequest(state, "file-read")
				state.filePath, state.fileContent, state.fileError = "", "", ""
				state.resetFilePreview()
				state.fileLoading = false
				s.refreshDesktop()
			})
			ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
				label(filepathBaseCodexAI(path), 12, p.text).Style(style.FontWeight(600))
				label(path, 9, p.muted).Style(style.SingleLine(true)).Tooltip(path)
			})
			if markdown := state.markdownFilePreview(); markdown != nil {
				s.renderReadonlyMarkdownReaderActions(p, markdown, nil)
			}
			iconButton("codex-ai-file-copy-source", "copy", "复制源码（保留原始换行）", p).OnClick(func() {
				s.copyTextToClipboard(c, state.fileContent, "")
			})
			action("codex-ai-file-read-again", "refresh", "重新读取", p, false).
				OnClick(func() { s.readCodexAIFile(path) })
			action("codex-ai-file-open-external", "launch", "外部编辑", p, false).
				OnClick(func() { s.openCodexAIFileExternally(path) })
		})
		ui.Show(func() bool { changed.Get(); return state.fileLoading }, func() {
			label("正在读取文件…", 11, p.muted)
		})
		ui.DynamicOn(func() string { changed.Get(); return state.fileError }, func(message string) {
			if message != "" {
				codexAIErrorPanel(p, message)
			}
		})
		if state.markdownFilePreview() != nil {
			ui.Watch(func() string { changed.Get(); return state.fileContent }, func(_, _ string) {
				state.markdownFilePreview()
			})
			s.renderCodexAIFileContent(p, state)
		} else {
			ui.DynamicOn(func() string { changed.Get(); return state.fileContent }, func(string) {
				s.renderCodexAIFileContent(p, state)
			})
		}
	})
}

func filepathBaseCodexAI(path string) string {
	path = strings.TrimRight(path, `/\\`)
	if path == "" {
		return "Codex 文件"
	}
	index := strings.LastIndexAny(path, `/\\`)
	if index >= 0 && index+1 < len(path) {
		return path[index+1:]
	}
	return path
}

func (s *app) renderCodexAISessions(p palette, state *codexAIState) {
	s.taskSupervision(p, state)
	changed := s.desktopState().changes
	boundID := func() string { changed.Get(); return state.boundThreadID }
	settingsCard(p, "任务目录会话", "只列出 Codex 返回且工作目录与当前任务一致的会话。关联不会创建新会话。", func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			label("当前关联", 10, p.muted)
			ui.DynamicOn(boundID, func(id string) {
				if id == "" {
					label("未关联", 10, p.muted)
				} else {
					label(id, 10, p.blue).Style(style.SingleLine(true)).Tooltip(id).Selectable()
				}
			})
			ui.Spacer()
			codexAIAction("codex-ai-threads-refresh", "refresh", "刷新会话", p, false,
				func() bool { changed.Get(); return state.threadsLoading || state.bindLoading }).
				OnClick(s.requestCodexAIThreads)
		})
		label(state.identity.cwd, 9, p.muted).Style(style.SingleLine(true)).Tooltip(state.identity.cwd)
		ui.Show(func() bool { changed.Get(); return state.threadsLoading }, func() {
			label("正在读取会话…", 10, p.muted)
		})
		for _, failure := range []*string{&state.threadsError, &state.bindError, &state.newSessionError} {
			ui.DynamicOn(func() string { changed.Get(); return *failure }, func(message string) {
				if message != "" {
					codexAIErrorPanel(p, message)
				}
			})
		}
		for _, result := range []*string{&state.bindMessage, &state.newSessionMessage} {
			message := func() string { changed.Get(); return *result }
			ui.Show(func() bool { return message() != "" }, func() {
				ui.Text(message).Style(style.FontSize(10), style.TextColor(p.green), style.Wrap(true))
			})
		}
		ui.Show(func() bool {
			changed.Get()
			return len(state.threads) == 0 && !state.threadsLoading && state.threadsError == ""
		}, func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Gap(8), style.Background(p.soft), style.Radius(9)).Children(func() {
				label("还没有该目录的 Codex 会话。", 11, p.text).Style(style.FontWeight(600))
				label("可以为当前任务目录新建一个 Codex 会话。", 10, p.muted).Style(style.Wrap(true))
				codexAIAction("codex-ai-new-session", "launch", "在 Codex 中新建会话", p, true,
					func() bool { changed.Get(); return state.newSessionLoading }).
					OnClick(s.requestCodexAINewSession)
			})
		})
		ui.Show(func() bool { changed.Get(); return state.newSessionLoading }, func() {
			ui.ProgressBar(-1).Style(style.Width(style.Fill)).Label("正在为当前任务目录新建 Codex 会话…")
		})

		threads := ui.NewMemoFunc(func() []codexAIThread {
			changed.Get()
			return slices.Clone(state.threads)
		}, slices.Equal)
		ui.For(threads, func(thread codexAIThread) string { return thread.ID }, func(thread codexAIThread) {
			selected := func() bool { changed.Get(); return state.selectedThread == thread.ID }
			button := ui.ButtonBase().Key("codex-ai-thread-"+thread.ID).Label(thread.Title).
				Disabled(func() bool { changed.Get(); return state.bindLoading }).Style(
				style.Direction(style.Horizontal), style.Width(style.Fill), style.Padding(9, 10), style.Gap(9), style.Radius(8),
				style.Background(p.soft), style.When(selected, style.Background(p.selected)),
			)
			button.Children(func() {
				ui.Show(selected, func() { icon("check", 16, p.blue) }, func() { icon("user", 16, p.muted) })
				ui.Column().Style(style.Grow(1), style.Gap(3)).Children(func() {
					label(firstNonEmpty(thread.Title, thread.ID), 11, p.text).Style(style.Wrap(true))
					label(thread.ID, 9, p.muted).Style(style.SingleLine(true)).Selectable()
				})
				ui.Show(func() bool { return thread.ID == boundID() }, func() { compactState("已关联", p) })
			})
			button.OnClick(func() {
				state.selectedThread = thread.ID
				state.bindError, state.bindMessage = "", ""
				s.refreshDesktop()
			})
		})
		ui.Row().Style(style.Gap(8)).Children(func() {
			codexAIAction("codex-ai-thread-bind", "branch", "关联选中会话", p, true,
				func() bool { changed.Get(); return state.bindLoading || !codexAIThreadSelectionValid(state) }).
				OnClick(s.bindCodexAISelectedThread)
			codexAIAction("codex-ai-thread-unbind", "close", "解除关联", p, false,
				func() bool { changed.Get(); return state.bindLoading || state.boundThreadID == "" }).
				OnClick(s.unbindCodexAIThread)
		})
		ui.Show(func() bool { changed.Get(); return state.bindLoading }, func() {
			label("正在保存会话关联…", 10, p.muted)
		})
	})
}

func codexAIThreadSelectionValid(state *codexAIState) bool {
	_, ok := codexAISelectedThread(state)
	return ok
}

func codexAIErrorPanel(p palette, message string) {
	ui.Box().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(p.amberBg)).Children(func() {
		label(message, 10, p.amber).Style(style.Wrap(true)).Selectable()
	})
}

func codexAIAction(key, iconName, title string, p palette, primary bool, disabled func() bool) ui.Element {
	background, foreground, hover := p.surface, p.text, p.soft
	if primary {
		background, foreground, hover = desktopPrimaryButton, style.Hex("#FFFFFF"), desktopPrimaryPressed
	}
	button := ui.ButtonBase().Key(key).Label(title).Disabled(disabled).Style(
		style.Direction(style.Horizontal), style.Gap(7), style.Height(34), style.Padding(0, 16), style.Radius(20), style.Align(style.Center),
		style.Background(background), style.Hover(style.Background(hover)),
	)
	if !primary {
		button.Style(style.BorderWidth(1), style.BorderColor(p.line))
	}
	button.Children(func() {
		ui.Show(disabled, func() { icon(iconName, 16, p.muted) }, func() { icon(iconName, 16, foreground) })
		ui.Text(title).Style(style.FontSize(11), style.NoWrap(true), style.TextColor(func() style.Color {
			if disabled() {
				return p.muted
			}
			return foreground
		}))
	})
	return button
}
