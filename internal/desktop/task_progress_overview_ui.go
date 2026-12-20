package desktop

import (
	"fmt"
	"strings"
	"time"

	"silverwing-go/internal/taskprogress"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func dashboardPalette(p palette) palette {
	// Counts use small text on a tint on top of the active tab.
	p.blue = p.blue.Mix(p.text, .20)
	p.selected = p.selected.Mix(p.surface, .32)
	p.danger = p.danger.Mix(p.text, .24)
	p.amber, p.amberBg = p.workItems.submission.fg, p.workItems.submission.bg
	return p
}

const dashboardCategoryHeight = 44

func (v *progressDashboard) render(p palette, size ui.Reader[ui.Size]) {
	p = dashboardPalette(p)
	state := &v.app.progressBrowsing
	category, query, filter := ui.NewSignal(state.category), ui.NewSignal(state.query), ui.NewSignal(state.filter)
	filters := func() progressDashboardFilters {
		return progressDashboardFilters{category: category.Get(), query: query.Get(), filter: filter.Get()}
	}
	ui.Watch(filters, func(next, _ progressDashboardFilters) {
		if next != state.progressDashboardFilters {
			state.progressDashboardFilters = next
			state.scroll.ScrollTo(0, 0)
		}
	})
	results := ui.NewMemo(func() *dashboardResult {
		if data := v.rows.Get(); data != nil {
			return data.project(filters())
		}
		return nil
	})
	panel := ui.Column().Key("progress-dashboard").Style(style.Width(style.Fill), style.MinWidth(0), style.Grow(1), style.MinHeight(0), style.Padding(18, 20, 0, 20), style.Gap(14))
	narrow := func() bool { return size.Get().Width < 600 }
	panel.Style(style.When(narrow, style.Padding(12, 10, 0, 10), style.Gap(10)))
	panel.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(9), style.NoShrink(true)).Children(func() {
			label("进展总览", 20, p.text).Style(style.FontWeight(600), style.MinWidth(0), style.SingleLine(true))
			ui.Box().Style(style.Grow(1))
			ui.Show(func() bool { return size.Get().Width >= 460 && v.rows.Get() != nil }, func() {
				ui.Show(func() bool { return v.failure.Get() != "" }, func() {
					label("刷新失败，显示上次结果", 12, p.danger).Tooltip(v.failure.Get)
				}, func() {
					ui.Text(v.refreshed).Style(style.FontSize(12), style.TextColor(p.muted))
				})
			})
			ui.Select(category, []string{progressActive, progressAll, progressArchived}).Label("任务范围").Key("dashboard-category").Style(style.Width(110), style.Height(32))
			v.copyMenu(p, filters, results.Get)
			ui.Show(v.busy.Get, func() {
				ui.Box().Style(style.Width(30), style.Height(30), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
					ui.Spinner().Label("读取进展总览").Style(style.Width(16), style.Height(16), style.TextColor(p.blue))
				})
			}, func() {
				miniButton(p, "dashboard-refresh", "refresh", "刷新进展总览", false).OnClick(v.refresh)
			})
		})
		// Keep the toolbar in place even if the first sidebar read is still pending.
		ui.Show(func() bool { return v.rows.Get() != nil || v.failure.Get() == "" }, func() {
			stackSearch := func() bool { return size.Get().Width < 1120 }
			ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center), style.NoShrink(true),
				style.When(stackSearch, style.Direction(style.Vertical), style.Align(style.Stretch))).Children(func() {
				dashboardCategoryCards(p, results.Get, filter, func() bool { return size.Get().Width < 810 })
				ui.Row().Style(style.Align(style.Center), style.Gap(4), style.Width(278), style.MinWidth(0),
					style.When(stackSearch, style.Width(style.Fill))).Children(func() {
					search := ui.TextInput(query).Placeholder("搜索任务、服务或进展")
					search.Element.Key("dashboard-search").Label("搜索任务、服务或进展").Style(
						style.Grow(1), style.MinWidth(0), style.Height(dashboardCategoryHeight), style.Radius(10),
						style.When(stackSearch, style.Height(32), style.Radius(7)))
					ui.Shortcut(ui.Cmd, ui.KeyF, func() { search.Element.Focus(); search.SetTextSelection(0, len(query.Peek())) })
					search.OnShortcut(0, ui.KeyEscape, func() { query.Set("") })
					ui.Show(func() bool { return query.Get() != "" }, func() {
						miniButton(p, "dashboard-clear", "close", "清空搜索", false).OnClick(func() { query.Set(""); search.Element.Focus() })
					})
				})
			})
		})
		// An empty scroll view would clamp the saved reading position to zero.
		ui.Show(func() bool { return v.rows.Get() != nil }, func() {
			ui.ScrollView().Key("dashboard-scroll").Label("任务进展列表").TrackScroll(state.scroll).Style(style.Width(style.Fill), style.Grow(1),
				style.MinHeight(0), style.Gap(10), style.Padding(0, 4, 16, 0)).Children(func() {
				ui.DynamicOn(results.Get, func(r *dashboardResult) {
					if r == nil {
						return
					}
					tab, q := filter.Peek(), strings.TrimSpace(query.Peek())
					terms := strings.Fields(strings.ToLower(q))
					switch {
					case len(r.groups) != 0:
						v.workGroups(p, tab, terms, r)
					case len(r.activity) != 0:
						label(fmt.Sprintf("最近 %d 条", len(r.activity)), 13, p.muted)
						for i, e := range r.activity {
							v.activityRow(p, i, e, terms)
						}
					case len(r.cards) != 0:
						if q != "" {
							label(fmt.Sprintf("匹配 %d 个任务", len(r.cards)), 13, p.muted)
						}
						// Share tracks across rows so partial rows keep the same column edges.
						columns := func() style.TrackList {
							n := max(1, min(4, int((size.Get().Width-24)/325)))
							return style.Repeat(n, style.Fr(1))
						}
						ui.Box().Style(style.Width(style.Fill), style.Columns(columns), style.GapX(11), style.GapY(10), style.NoShrink(true)).Children(func() {
							for _, card := range r.cards {
								v.taskCard(p, card, terms)
							}
						})
					default:
						message := "暂无任务"
						switch {
						case q != "":
							message = "没有匹配的结果"
						case tab == progressRecent:
							message = "暂无进展动态"
						case tab == progressBlocked || tab == progressPlanned:
							message = "暂无" + tab
						case tab == progressFailed:
							message = "所有任务均已成功读取"
						case tab != "":
							message = "没有匹配的任务"
						}
						ui.Column().Style(style.Width(style.Fill), style.Padding(36, 0), style.Align(style.Center), style.Gap(12)).Children(func() {
							icon("progress", 24, p.muted)
							label(message, 14, p.muted)
							if q != "" || tab != "" {
								actionButton("dashboard-reset", "close", "清除筛选", p, false).OnClick(func() { filter.Set(""); query.Set("") })
							}
						})
					}
				})
			})
		}, func() {
			ui.Show(func() bool { return v.failure.Get() != "" }, func() {
				ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(20), style.Gap(10)).Children(func() {
					label("无法读取进展总览", 16, p.text).Style(style.FontWeight(600))
					ui.Text(v.failure).Style(style.TextColor(p.muted), style.Wrap(true), style.MaxWidth(510)).Selectable()
					actionButton("dashboard-retry", "refresh", "重试", p, false).Disabled(v.busy.Get).OnClick(v.refresh)
				})
			})
		})
	})
}

func dashboardCategoryCards(p palette, results func() *dashboardResult, filter *ui.Signal[string], wrap func() bool) {
	ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Wrap(true)).Children(func() {
		for _, tab := range []struct {
			name      string
			ink, fill style.Color
		}{
			{progressAll, p.blue, p.selected}, {progressBlocked, p.amber, p.amberBg},
			{progressPlanned, p.purple, p.purpleBg}, {progressToday, p.blue, p.selected},
			{progressMissing, p.blue, p.selected}, {progressRecent, p.blue, p.selected},
			{progressFailed, p.danger, p.danger.Alpha(.08)},
		} {
			value := tab.name
			if value == progressAll {
				value = ""
			}
			selected := func() bool { return filter.Get() == value }
			ui.Show(func() bool {
				r := results()
				return tab.name != progressFailed || selected() || r != nil && r.count[tab.name] > 0
			}, func() {
				ink := p.muted
				if value == progressBlocked || value == progressPlanned || value == progressFailed {
					ink = tab.ink
				}
				ui.ButtonBase().Label(tab.name).Key("dashboard-tab-"+tab.name).Checked(selected).Style(
					style.Basis(0), style.Grow(1), style.MinWidth(0), style.Height(dashboardCategoryHeight), style.Gap(7),
					style.When(wrap, style.Basis(style.Percent(30))),
					style.Radius(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line),
					style.Hover(style.Background(p.surface.Mix(tab.fill, .42)), style.BorderColor(tab.ink.Alpha(.65))),
					style.Pressed(style.Background(tab.fill)),
					style.Checked(style.Background(tab.fill), style.BorderColor(tab.ink), style.BorderWidth(1, 1, 2, 1)),
					style.FocusVisible(style.BorderColor(tab.ink), style.BorderWidth(2))).
					OnClick(func() { filter.Set(value) }).Children(func() {
					label(tab.name, 14, ink).Style(style.SingleLine(true), style.When(selected, style.TextColor(tab.ink), style.FontWeight(600)))
					if tab.name != progressRecent {
						ui.Text(func() string {
							if r := results(); r != nil {
								return fmt.Sprint(r.count[tab.name])
							}
							return ""
						}).Style(style.FontSize(12), style.TextColor(ink), style.FontWeight(600), style.SingleLine(true),
							style.Background(ink.Alpha(.08)), style.Radius(8), style.Padding(1, 6), style.When(selected, style.TextColor(tab.ink), style.Background(tab.ink.Alpha(.09))))
					}
				})
			})
		}
	})
}

func dashboardTime(t time.Time) string {
	now := time.Now()
	t = t.Local()
	switch {
	case t.IsZero():
		return ""
	case t.Format("2006-01-02") == now.Format("2006-01-02"):
		return t.Format("今天 15:04")
	case t.Year() != now.Year():
		return t.Format("2006-01-02")
	default:
		return t.Format("01-02 15:04")
	}
}

// A search can match a hidden summary or next step. Surface the hit in
// the one-line caption without adding a second paragraph to the card.
func dashboardCaption(c *dashboardCard, terms []string) string {
	fields := []string{c.Stage, c.Summary, c.Next}
	if len(c.Activity) != 0 && c.Activity[0].Kind != taskprogress.Blocker && c.Activity[0].Kind != taskprogress.Plan {
		fields = append(fields, c.Activity[0].Text)
	}
	if len(terms) > 0 {
		for _, field := range fields {
			if term := dashboardHit(field, terms); term != "" {
				return taskprogress.SentencePreview(field, term, 18)
			}
		}
	}
	return taskprogress.SentencePreview(firstNonEmpty(fields...), "", 60)
}

func dashboardCardSurface(p palette, c *dashboardCard) style.Attr {
	if c.Failure == "" && !c.Updated.IsZero() {
		// Use the first outstanding kind in display order, even when a
		// search matched only the second one.
		for _, list := range c.workLists() {
			if len(list.items) == 0 {
				continue
			}
			_, fill, accent := dashboardWorkColors(p, list.kind)
			tint := float32(.90)
			if list.kind == progressBlocked {
				tint = .52 // The orange badge fill is more saturated than purple.
			}
			bg := p.surface.Mix(fill, tint)
			return style.Of(style.Background(bg), style.BorderColor(p.line.Mix(accent, .30)),
				style.Hover(style.Background(bg.Mix(accent, .065)), style.BorderColor(p.line.Mix(accent, .65))))
		}
	}
	return style.Of(style.Background(p.surface), style.BorderColor(p.line),
		style.Hover(style.Background(p.surface.Mix(p.selected, .18)), style.BorderColor(p.blue.Alpha(.65))))
}

func (v *progressDashboard) taskCard(p palette, c *dashboardCard, terms []string) {
	title := firstNonEmpty(c.item.title, c.item.id)
	terms = c.bodyTerms(terms)
	ui.ButtonBase().Key("dashboard-card-"+c.item.id).Label("查看任务进展 "+title).Style(
		style.Direction(style.Vertical), style.Align(style.Stretch), style.Justify(style.Start),
		style.MinWidth(0), style.Padding(13, 14), style.Gap(8), style.Radius(11),
		style.BorderWidth(1), dashboardCardSurface(p, c),
		style.FocusVisible(style.BorderWidth(2), style.BorderColor(p.blue))).OnClick(func() { v.open(c) }).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(7)).Children(func() {
			label(title, 16, p.text).Style(style.MinWidth(0), style.Grow(1), style.SingleLine(true), style.FontWeight(600)).Tooltip(title)
			dashboardSource(p, c)
			if !c.Updated.IsZero() {
				label(dashboardTime(c.Updated), 12, p.muted).Style(style.SingleLine(true), style.NoShrink(true))
			}
		})
		switch {
		case c.Failure != "":
			label(c.Failure, 13, p.danger).Style(style.MinWidth(0), style.Wrap(true), style.MaxLines(2)).Tooltip(c.Failure)
		case c.Updated.IsZero():
			label("暂无进展记录", 13, p.muted).Style(style.SingleLine(true))
		default:
			if body := dashboardCaption(c, terms); body != "" {
				label(body, 14, p.muted).Style(style.MinWidth(0), style.Width(style.Fill), style.SingleLine(true)).Tooltip(body)
			}
			for _, list := range c.workLists() {
				dashboardBrief(p, list.kind, list.items, terms)
			}
		}
	})
}

func dashboardSource(p palette, c *dashboardCard) {
	if c.item.archived {
		label("已归档", 11, p.muted).Style(style.Radius(5), style.Padding(2, 6), style.Background(p.soft), style.NoShrink(true))
	}
	if c.Notice != "" {
		label("本机资料", 11, p.amber).Style(style.SingleLine(true), style.NoShrink(true)).Tooltip(c.Notice)
	}
}

func (v *progressDashboard) activityRow(p palette, i int, e dashboardActivity, terms []string) {
	ink, fill := progressEntryColors(p, e.Kind)
	title := firstNonEmpty(e.card.item.title, e.card.item.id)
	if e.card.item.archived {
		title = "已归档 · " + title
	}
	ui.ButtonBase().Key(fmt.Sprintf("dashboard-event-%d", i)).Label("查看进展动态 "+title).Style(
		style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Direction(style.Vertical), style.Align(style.Stretch),
		style.Padding(10, 14), style.Gap(5), style.Radius(9), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line),
		style.Hover(style.BorderColor(p.blue.Alpha(.65))), style.FocusVisible(style.BorderColor(p.blue), style.BorderWidth(2))).OnClick(func() { v.openRecord(e.card, e.ID) }).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			label(e.Label, 12, ink).Style(style.Background(fill), style.Radius(5), style.Padding(2, 7), style.MaxWidth(84), style.SingleLine(true), style.NoShrink(true))
			label(title, 14, p.text).Style(style.SingleLine(true), style.FontWeight(600), style.MinWidth(0), style.Grow(1)).Tooltip(title)
			label(dashboardTime(e.At), 12, p.muted).Style(style.NoShrink(true))
			icon("chevron-right", 15, p.muted)
		})
		body := taskprogress.TimelineRow{Body: e.Text}.Preview("")
		if term := dashboardHit(e.Text, e.card.bodyTerms(terms)); term != "" {
			body = taskprogress.SentencePreview(e.Text, term, 36)
		}
		label(body, 13, p.muted).Style(style.Wrap(true), style.MaxLines(2), style.LineHeight(1.5), style.Width(style.Fill), style.MinWidth(0)).Tooltip(e.Text)
	})
}
