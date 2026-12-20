package desktop

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The controller and its processes live for the task. The retained view
// belongs to the mounted terminal panel and observes controller changes.
type taskTerminalView struct {
	revision *ui.Signal[uint64]
	console  ui.Element
}

func (o *taskTerminalOwner) updateView() {
	if o.view != nil {
		o.view.revision.Update(func(value uint64) uint64 { return value + 1 })
	}
}

func (o *taskTerminalOwner) focusSelected() {
	if o.view != nil && o.view.console.Valid() {
		o.view.console.Focus()
		o.focus = false
		return
	}
	o.focus = true
}

func (o *taskTerminalOwner) selectSession(session *taskTerminalSession) {
	if o.selected == session.id {
		o.focusSelected()
		return
	}
	o.selected, o.focus = session.id, true
	o.updateView()
}

type taskTerminalConsoleKey struct {
	session    *taskTerminalSession
	generation uint64
	loading    bool
	error      string
}

func (o *taskTerminalOwner) consoleKey() taskTerminalConsoleKey {
	for _, session := range o.sessions {
		if session.id == o.selected {
			return taskTerminalConsoleKey{session, session.generation, session.loading, session.error}
		}
	}
	return taskTerminalConsoleKey{}
}

func (s *app) renderTaskTerminals(p palette) {
	s.drainTaskTerminalEvents()
	owner := s.ensureTaskTerminalsCurrent()
	if owner == nil {
		label("当前任务终端不可用，请重新选择任务。", 13, p.muted).Style(style.Padding(18))
		return
	}

	view := &taskTerminalView{revision: ui.NewSignal(uint64(0))}
	owner.view = view
	ui.OnCleanup(func() {
		if owner.view == view {
			owner.view = nil
		}
	})
	if owner.scroll == nil {
		owner.scroll = ui.NewScrollState()
	}
	deleting := func() bool {
		view.revision.Get()
		return s.taskTerminalUnit.deletePending(owner.identity)
	}
	add := func() { s.addTaskTerminal(owner) }

	ui.Column().Key("task-terminal:"+owner.identity.id+":"+owner.identity.createdAt).Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(p.surface)).Children(func() {
		ui.Column().Key("console").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
			ui.DynamicOn(func() taskTerminalConsoleKey {
				view.revision.Get()
				return owner.consoleKey()
			}, func(key taskTerminalConsoleKey) {
				switch {
				case key.session == nil:
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(12)).Children(func() {
						icon("terminal", 28, p.muted)
						ui.Button("新建终端").Key("new-empty-terminal").Disabled(deleting).OnClick(add)
					})
				case key.loading:
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
						ui.Spinner().Style(style.Width(20), style.Height(20), style.TextColor(p.blue)).Label("正在启动终端").Tooltip("正在启动终端")
					})
				case key.error != "":
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24), style.Gap(10)).Children(func() {
						label(key.error, 13, p.danger).Style(style.Wrap(true))
						ui.Button("重试").Key("retry-terminal").OnClick(func() { s.startTaskTerminal(owner, key.session) })
					})
				case key.session.process != nil:
					console := key.session.process.View().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
					view.console = console
					ui.OnCleanup(func() { view.console = ui.Element{} })
					if owner.focus {
						console.AutoFocus()
						owner.focus = false
					}
				}
			})
		})
		ui.Divider()
		ui.Row().Key("terminal-tab-bar").Style(style.Width(style.Fill), style.Height(36), style.NoShrink(true), style.Gap(4), style.Padding(2, 6), style.Align(style.Center), style.Background(p.side)).Children(func() {
			ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinWidth(0), style.Height(32)).Key("terminal-tabs").TrackScroll(owner.scroll).Children(func() {
				ui.Row().Style(style.Height(32), style.Gap(4)).Children(func() {
					ui.For(func() []*taskTerminalSession {
						view.revision.Get()
						return slices.Clone(owner.sessions)
					}, func(session *taskTerminalSession) uint64 { return session.id }, func(session *taskTerminalSession) {
						s.renderTaskTerminalTab(p, owner, view, session)
					})
				})
			})
			iconButton("add-terminal", "plus", "新建终端", p).Style(style.Width(28), style.Height(28), style.NoShrink(true)).Disabled(deleting).OnClick(add)
		})
	})
}

type taskTerminalTabStatus struct {
	loading, exited bool
	error           string
	exitCode        int
}

func (s *app) renderTaskTerminalTab(p palette, owner *taskTerminalOwner, view *taskTerminalView, session *taskTerminalSession) {
	title := fmt.Sprintf("终端 %d", session.number)
	tip := func() string {
		view.revision.Get()
		tip := title + "\n" + session.directory
		if session.exited {
			tip += fmt.Sprintf("\n退出码：%d", session.exitCode)
		} else if session.error != "" {
			tip += "\n" + session.error
		}
		if session.failedStart() && session.error == "" {
			tip += "\n终端启动失败，可重试"
		}
		return tip
	}
	selected := func() bool {
		view.revision.Get()
		return owner.selected == session.id
	}

	ui.Row().Style(style.Height(30), style.NoShrink(true), style.Gap(2), style.Padding(0, 4), style.Radius(6), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line)).Children(func() {
		ui.ButtonBase().Key("select").Style(
			style.Direction(style.Horizontal), style.Height(28), style.Padding(0, 7), style.Align(style.Center), style.Justify(style.Center), style.Radius(5),
			style.Hover(style.Background(p.soft)),
			style.When(selected, style.Background(p.selected)),
		).Label("切换到" + title).Tooltip(tip).OnClick(func() { owner.selectSession(session) }).Children(func() {
			ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
				ui.DynamicOn(func() taskTerminalTabStatus {
					view.revision.Get()
					return taskTerminalTabStatus{session.loading, session.exited, session.error, session.exitCode}
				}, func(status taskTerminalTabStatus) {
					switch {
					case status.loading:
						ui.Spinner().Style(style.Width(11), style.Height(11), style.TextColor(p.muted)).Label("正在启动")
					case status.error != "" || (status.exited && status.exitCode == -1):
						ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(p.danger)).Label("启动失败").Tooltip(firstNonEmpty(status.error, "终端进程启动失败，请重试"))
					case status.exited:
						ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(p.muted)).Label("已退出").Tooltip(fmt.Sprintf("已退出，退出码：%d", status.exitCode))
					}
				})
				ui.Text(title).Style(style.FontSize(12), style.NoWrap(true), style.TextColor(p.text), style.When(selected, style.TextColor(p.blue)))
			})
		})
		ui.Show(func() bool {
			view.revision.Get()
			return session.exited && session.exitCode == -1
		}, func() {
			iconButton("retry-start", "refresh", "重试启动终端", p).Style(style.Width(22), style.Height(24)).OnClick(func() {
				s.startTaskTerminal(owner, session)
			})
		})
		iconButton("close", "close", "关闭"+title, p).Style(style.Width(22), style.Height(24)).OnClick(func() {
			s.closeTaskTerminal(owner, session.id)
		})
	})
}
