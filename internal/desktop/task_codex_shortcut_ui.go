package desktop

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func (s *app) newTaskCodexShortcut() *taskCodexShortcut {
	reader, ok := s.backend.(application.TaskCodexSessionReader)
	if !ok {
		return nil
	}
	return &taskCodexShortcut{jobs: &s.taskUnit.state.codexShortcuts, reader: reader, window: ui.Current(),
		busy: ui.NewSignal(false), open: ui.NewSignal(false)}
}

func (s *app) taskCodexTarget(t task) application.TaskCodexTarget {
	return application.TaskCodexTarget{
		Home: s.snapshot.Home, ProfileID: s.snapshot.ProfileID, TaskID: t.id,
		Path: t.path, CreatedAt: t.createdAt, Archived: t.archived,
	}
}

func (s *app) newTaskCodexChatFromMenu(t task, scope taskMenuScope) {
	b := s.newTaskCodexShortcut()
	if b == nil {
		return
	}
	b.target = s.taskCodexTarget(t)
	if active := b.jobs.active; active != nil && active.target == b.target && active.busy.Peek() {
		return
	}
	b.wantNew = true
	b.current = func() bool { return s.snapshot.ProfileID == b.target.ProfileID && s.taskMenuScopeCurrent(scope) }
	b.menuError = func(err error) {
		s.lastError = "新建 Codex 会话失败，请重试：" + err.Error()
		s.refreshDesktop()
	}
	b.lookup()
}

func (s *app) taskCodexButton(b *taskCodexShortcut, p palette, row ui.Element, entry taskIndexEntry, state *taskIndexBrowsingState, compact, visible func() bool) {
	if b == nil {
		return
	}
	shell := s.desktopState()
	item := func() task { return s.taskIndexEntryTask(entry) }
	target := func() application.TaskCodexTarget {
		return s.taskCodexTarget(item())
	}
	ui.Show(visible, func() {
		ui.OnCleanup(b.dismiss)
		ui.Watch(shell.changes.Get, func(_, _ uint64) {
			if b.jobs.active == b && !b.current() {
				b.dismiss()
			}
		})
		button := ui.ButtonBase().Ref(&b.trigger).Key("task-codex-"+entry.key).Label(func() string { return "打开 Codex 会话 · " + item().title }).
			Tooltip("打开 Codex 会话").FocusRing(true).FocusRingColor(p.blue).
			Style(style.Width(26), style.Height(26), style.NoShrink(true), style.Radius(8),
				style.Align(style.Center), style.Justify(style.Center),
				style.When(compact, style.Width(22), style.Height(22)),
				style.Hover(style.Background(p.surface)), style.When(b.open, style.Background(p.surface)))
		button.Children(func() {
			ui.Show(b.busy.Get, func() {
				ui.Spinner().Style(style.Width(15), style.Height(15), style.TextColor(p.blue))
			}, func() {
				if logo := codexDesktopIconBitmap(); logo != nil {
					ui.Image(logo).Fit(ui.Contain).Style(style.Width(18), style.Height(18), style.When(compact, style.Width(16), style.Height(16)))
				} else {
					icon("launch", 16, p.text)
				}
			})
		})
		button.OnClick(func() {
			if b.busy.Peek() {
				return
			}
			if b.open.Peek() {
				b.dismiss()
				return
			}
			b.byPointer = b.window.PointerInteraction()
			b.target = target()
			route := shell.route.Peek()
			b.current = func() bool {
				return b.target == target() && shell.route.Peek() == route && !state.archiveBatchSelecting
			}
			b.lookup()
		})
		ui.Watch(b.open.Get, func(open, previous bool) {
			if previous && !open && !b.busy.Peek() {
				b.dismiss()
			}
		})
		// The status badge follows the shortcut. Anchor to the whole row so
		// the picker never covers it, including in the compact dot layout.
		ui.PopoverBase(row, b.open, func(panel ui.Element) {
			b.panel(panel, p, item().title)
		}, ui.Placement{Side: ui.SideRight, Align: style.Start, Offset: taskIndexListPadding + 6})
	})
}

func (b *taskCodexShortcut) panel(panel ui.Element, p palette, title string) {
	size := b.window.Size()
	panel.Key("task-codex-picker").Role(ui.RoleGroup).Label("选择 Codex 会话").Style(
		style.Direction(style.Vertical), style.Align(style.Stretch), style.Padding(10), style.Gap(8),
		style.Width(func() style.Length { return style.Px(min(336, max(1, size.Get().Width-24))) }),
		style.Radius(13), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line),
		style.Shadow(style.BoxShadow{Y: 5, Blur: 18, Color: style.RGBA(0, 0, 0, 0.15)}))
	ui.Row().Style(style.Width(style.Fill), style.Padding(1, 4), style.Gap(8), style.Align(style.Center)).Children(func() {
		label(title, 13, p.text).Style(style.FontWeight(600), style.Grow(1), style.MinWidth(0), style.SingleLine(true)).TooltipTruncated()
		if b.failure == "" {
			label(fmt.Sprintf("%d 个会话", len(b.list.Threads)), 11, p.muted).Style(style.NoShrink(true))
			if b.list.New != nil {
				miniButton(p, "task-codex-new", "plus", "新建 Codex 会话", false).OnClick(b.newChat)
			}
		}
	})
	focus := ui.FocusOptions{WithoutIndicator: b.byPointer}
	if b.failure != "" {
		label(b.failure, 12, p.danger).Style(style.Width(style.Fill), style.Wrap(true))
		actionButton("task-codex-retry", "refresh", "重试", p, false).AutoFocus(focus).OnClick(b.lookup)
		return
	}
	ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(func() style.Length {
		return style.Px(max(50, min(356, size.Get().Height-88)))
	})).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).FocusGroup(ui.Vertical).Role(ui.RoleList).Children(func() {
			for i, chat := range b.list.Threads {
				timeLabel := dashboardTime(chat.UpdatedAt)
				description := timeLabel
				if chat.Bound {
					description += " · 已关联"
				}
				card := ui.ButtonBase().Key("task-codex-chat-"+chat.ID).Label(chat.Title).Description(description).
					TooltipTruncated().Style(style.Width(style.Fill), style.Direction(style.Vertical),
					style.Align(style.Stretch), style.Gap(4), style.Padding(8, 10), style.Radius(9),
					style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line),
					style.Hover(style.Background(p.selected)), style.FocusVisible(style.BorderColor(p.blue), style.Background(p.selected))).
					OnClick(func() { b.choose(chat.ID) })
				if i == 0 {
					card.AutoFocus(focus)
				}
				card.Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
						label(chat.Title, 13, p.text).Style(style.MinWidth(0), style.Grow(1), style.SingleLine(true), style.FontWeight(500))
						icon("chevron-right", 14, p.muted)
					})
					ui.Row().Style(style.Align(style.Center), style.Gap(6), style.Height(18)).Children(func() {
						icon("clock", 12, p.muted)
						label(timeLabel, 11, p.muted)
						if chat.Bound {
							label("已关联", 11, p.blue).Style(style.Padding(1, 6), style.Radius(6), style.Background(p.selected))
						}
					})
				})
			}
		})
	})
}
