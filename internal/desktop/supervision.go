package desktop

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/supervision"
)

func (s *app) startSupervision() {
	provider, ok := s.backend.(application.SupervisionProvider)
	if !ok || s.supervisor != nil {
		return
	}
	window := s.win
	s.supervisor = provider.NewSupervision(func(r supervision.Record) {
		window.Update(func() {
			if window.IsDestroyed() || !s.supervisor.Enabled() {
				return
			}
			if r.Attention && s.supervisor.TaskEnabled(r.Task) {
				name, _, _ := strings.Cut(r.Task, "\x00")
				s.lastMessage = "独立监督 · " + name + " · " + r.Status
				s.refreshDesktop()
			}
			s.publishSupervision()
		})
	})
	if err := s.supervisor.Start(); err != nil {
		s.lastError = err.Error()
	}
}

func (s *app) publishSupervision() {
	if s.supervisionRevision != nil {
		s.supervisionRevision.Update(func(v uint64) uint64 { return v + 1 })
	}
}

func (s *app) settingsSupervision(p palette) {
	loop := s.supervisor
	if s.supervisionRevision == nil {
		s.supervisionRevision = ui.NewSignal(uint64(0))
	}
	rules := settingsHelpText(
		"任务准备结束或连续 10 分钟没有进展时审查。正常等待、审批和主动暂停除外。",
		"可执行的建议会发回原对话。连续两次续做无进展就停止，有进展则重新计数。审查失败只重试一次。",
		"最小化 Silverwing 仍会监督，关闭主窗口即停止。可在任务的「Codex 配置 → 会话」查看建议或单独关闭监督。",
	)
	settingsHelpCard(p, "Codex 独立监督", rules, func() {
		enabled := func() bool { return loop != nil && loop.Enabled() }
		settingsSwitchRowWithControl(p, "自动审查并续做", settingsHelpText(
			"审查时向所选模型发送任务目标原文、约束、答复摘要和必要证据。目标中的敏感信息也会原样发送。",
			"开启后添加 Silverwing 钩子，关闭时移除。关闭监督不会中断当前任务。",
		), func() {
			signal := ui.NewSignal(enabled())
			settingsToggle(signal, true).Key("settings-switch-codex-supervision").Label("自动审查并续做").
				Disabled(loop == nil).OnChange(func() {
				if loop == nil {
					return
				}
				if err := loop.SetEnabled(signal.Peek()); err != nil {
					s.lastError = err.Error()
				}
				signal.Set(enabled())
				s.publishSupervision()
				s.refreshDesktop()
			})
		})
		s.reviewerChoices(p)
		ui.Show(func() bool { s.supervisionRevision.Get(); return enabled() }, func() {
			if runtime.GOOS == "windows" {
				s.wakeConnectionSettings(p)
			}
			label("首次使用，请在 Codex 设置 → Hooks 中信任 Silverwing。", 11, p.muted).Style(style.Wrap(true))
		})
	})
}

func (s *app) reviewerChoices(p palette) {
	loop := s.supervisor
	if loop == nil {
		return
	}
	if s.supervisionRevision == nil {
		s.supervisionRevision = ui.NewSignal(uint64(0))
	}
	settingsSwitchRowWithControl(p, "审查模型", settingsHelpText(
		"Codex CLI 使用桌面端的 ChatGPT 登录和订阅额度，登录不可用时跳过审查。",
		"选择 DeepSeek 后，任务目标原文会发给 DeepSeek。可在「命令行与账号」查看账号状态。",
	), func() {
		choice := func(provider supervision.Provider, name string) {
			s.settingsBoundChoice(p, "supervision-"+string(provider), name, func() bool {
				s.supervisionRevision.Get()
				return loop.Provider() == provider
			}, func() {
				if err := loop.SetProvider(provider); err != nil {
					s.lastError = err.Error()
				}
				s.publishSupervision()
			})
		}
		choice(supervision.ProviderCodex, "Codex CLI（订阅）")
		choice(supervision.ProviderDeepSeek, "DeepSeek")
	})
}

func (s *app) wakeConnectionSettings(p palette) {
	ui.DynamicOn(s.supervisionRevision.Get, func(_ uint64) {
		if s.supervisor == nil || !s.supervisor.Enabled() {
			return
		}
		state := s.codexDesktop
		settingsSwitchRowWithControl(p, "用代理启动", "Codex 桌面端和本机服务使用 "+domain.DefaultCommandProxyURL+"。关闭后不指定代理，下次启动或重启时生效。", func() {
			label(strings.TrimPrefix(domain.DefaultCommandProxyURL, "http://"), 12, p.muted).Style(style.NoWrap(true))
			proxy := ui.NewSignal(s.supervisor.WakeProxyEnabled())
			settingsToggle(proxy, true).Key("settings-switch-codex-wake-proxy").Label("用代理启动").
				Disabled(state != nil && state.waking).OnChange(func() {
				if err := s.supervisor.SetWakeProxyEnabled(proxy.Peek()); err != nil {
					proxy.Set(s.supervisor.WakeProxyEnabled())
					s.lastError = err.Error()
					s.refreshDesktop()
				}
			})
		})
		settingsSwitchRowWithControl(p, "即时唤醒", settingsHelpText(
			"独立监督开启后，从这里或侧栏启动、重启 Codex，均可在任务卡住时将建议发回原对话。",
			"此模式使用本机专用连接，部分桌面插件可能不可用。退出 Codex 后连接断开。",
		), func() {
			s.wakeConnectionControls(p, state, s.supervisor.WakeConnected())
		})
	})
}

func (s *app) wakeConnectionControls(p palette, state *codexDesktopSidebar, connected bool) {
	if state != nil && state.progress() != "" {
		ui.Spinner().Style(style.Width(15), style.Height(15), style.TextColor(p.blue))
		label(state.progress(), 12, p.muted).Style(style.Wrap(true))
		return
	}
	status, color := "未连接", p.amber
	if connected {
		status, color = "已连接", p.green
	}
	ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Box().Style(style.Width(7), style.Height(7), style.Radius(4), style.Background(color))
		label(status, 12, p.text).Style(style.NoWrap(true))
	})
	if state == nil {
		return
	}
	settingsSystemAction("supervision-wake-check", "search", "检查连接", p, false).
		FocusRing(true).Tooltip("检查即时唤醒通道，不会重启 Codex").OnClick(func() {
		if s.codexDesktopCurrent(state) && s.supervisor != nil && s.supervisor.Enabled() && !s.settingsUnit.state.settingsPickerBusy {
			s.readCodexDesktopStatus(state, codexDesktopReadWake)
		}
	})
	if connected {
		return
	}
	ready := func() bool {
		return s.codexDesktopCurrent(state) && s.supervisor != nil && s.supervisor.Enabled() &&
			!s.supervisor.WakeConnected() && state.action == "" && !s.settingsUnit.state.settingsPickerBusy
	}
	switch {
	case state.status.State == "running" && state.status.Identity != "":
		identity := state.status.Identity
		primaryActionButton("supervision-wake-restart", "refresh", codexDesktopRestartLabel, p, false).
			Style(style.Radius(8)).Tooltip("重启后启用即时唤醒").OnClick(func() {
			if ready() && state.status.Identity == identity {
				s.confirmCodexDesktopRestart(state)
			}
		})
	case state.status.State == "stopped":
		primaryActionButton("supervision-wake-start", "arrow", codexDesktopStartLabel, p, false).
			Style(style.Radius(8)).Tooltip("以即时唤醒模式启动 Codex").OnClick(func() {
			if ready() && state.status.State == "stopped" {
				s.runCodexDesktopOperation(state, "start", "")
			}
		})
	}
}

func (s *app) taskSupervision(p palette, state *codexAIState) {
	loop := s.supervisor
	if loop == nil || !loop.Enabled() {
		return
	}
	key := supervision.TaskKey(state.identity.taskID, state.identity.taskCreatedAt)
	if s.supervisionRevision == nil {
		s.supervisionRevision = ui.NewSignal(uint64(0))
	}
	settingsCard(p, "独立监督", "仅影响当前任务中的 Codex 对话。", func() {
		on := ui.NewSignal(loop.TaskEnabled(key))
		settingsSwitchRowWithControl(p, "监督此任务", "关闭后停止审查并丢弃等待回送的建议。", func() {
			settingsToggle(on, false).Label("监督此任务").Key("codex-supervision-task").OnChange(func() {
				if s.codexAIIdentityCurrent(state) && key == supervision.TaskKey(state.identity.taskID, state.identity.taskCreatedAt) {
					if err := loop.SetTaskEnabled(key, on.Peek()); err != nil {
						s.lastError = err.Error()
					}
				}
				on.Set(loop.TaskEnabled(key))
				s.publishSupervision()
			})
		})
		ui.DynamicOn(s.supervisionRevision.Get, func(_ uint64) {
			if !loop.TaskEnabled(key) {
				return
			}
			rows := loop.Records(key)
			slices.SortFunc(rows, func(a, b supervision.Record) int { return b.LastProgress.Compare(a.LastProgress) })
			if len(rows) == 0 {
				label("暂无审查记录。新一轮任务开始后自动跟进。", 11, p.muted)
				return
			}
			for _, r := range rows {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
					label(r.Status, 12, p.text).Style(style.FontWeight(600))
					label(r.Reason, 10, p.muted)
					ui.Spacer()
					shortcut := s.newTaskCodexShortcut()
					if shortcut != nil {
						codexAIAction("supervision-open-"+r.Thread, "launch", "打开原聊天", p, false, shortcut.busy.Get).OnClick(func() {
							if !s.codexAIIdentityCurrent(state) {
								return
							}
							shortcut.target = s.taskCodexTarget(s.taskUnit.currentTask())
							shortcut.current = func() bool {
								return s.codexAIIdentityCurrent(state) && shortcut.target == s.taskCodexTarget(s.taskUnit.currentTask())
							}
							if old := shortcut.jobs.active; old != nil {
								old.dismiss()
							}
							shortcut.jobs.active = shortcut
							shortcut.menuError = func(err error) { s.lastError = err.Error(); s.refreshDesktop() }
							reader, target := shortcut.reader, shortcut.target
							shortcut.activate(func(ctx context.Context) error {
								list, err := reader.ReadTaskCodexSessions(ctx, target)
								if err != nil {
									return err
								}
								if list.Open == nil {
									return supervision.ErrUnavailable
								}
								return list.Open(ctx, r.Thread)
							})
						})
					}
				})
				label(fmt.Sprintf("会话 %.8s  ·  最近进展 %s  ·  连续无进展 %d 次", r.Thread, r.LastProgress.Local().Format("15:04:05"), r.NoProgress), 10, p.muted).Style(style.Wrap(true))
				if r.Suggestion != "" {
					label(r.Suggestion, 11, p.text).Style(style.Wrap(true)).Selectable()
				}
			}
		})
	})
}
