package desktop

import (
	"fmt"
	"strings"

	"silverwing-go/internal/taskprogress"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (v *taskProgressPage) render(p palette) {
	// Small labels sit on tinted cards rather than the plain page surface.
	p.blue = p.blue.Mix(p.text, .16)
	p.selected = p.selected.Mix(p.surface, .25)
	panel := ui.Column().Key("task-progress-page").Style(style.Width(style.Fill), style.Grow(1), style.MinWidth(0), style.MinHeight(0),
		style.Background(p.side), style.Padding(14, 18, 0, 18), style.Gap(11))
	size := panel.Size()
	actions := func() { v.timelineActions(p, size) }
	panel.Children(func() {
		ui.Show(func() bool { return v.message.Get() != "" && v.failure.Get() == "" }, func() {
			ui.Text(v.message).Style(style.TextColor(p.amber), style.FontSize(12), style.Wrap(true))
		})
		ui.Show(v.hasHistory, func() {
			expanded := ui.NewSignal("")
			ui.DynamicOn(v.view.Get, func(view *taskprogress.View) {
				if view != nil {
					progressOverview(p, view, size, expanded)
				}
			})
			v.progressTimeline(p, actions)
		}, func() {
			// Retain refresh and navigation when there is no timeline yet.
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(actions)
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(20), style.Gap(10)).Children(func() {
				ui.Show(func() bool { return v.failure.Get() != "" }, func() {
					label("无法读取任务进展", 16, p.text).Style(style.FontWeight(600))
					ui.Text(v.failure).Style(style.Wrap(true), style.MinWidth(0), style.MaxWidth(520), style.FontSize(13), style.TextColor(p.muted)).Selectable()
					actionButton("progress-retry", "refresh", "重试", p, false).Disabled(v.busy.Get).OnClick(v.refresh)
				}, func() {
					ui.Show(func() bool { return !v.busy.Get() }, func() {
						icon("clock", 26, p.muted)
						label("暂无进展记录", 16, p.text).Style(style.FontWeight(600))
						label("Codex 记录进展后会自动显示在这里。", 13, p.muted).Style(style.Wrap(true))
					})
				})
			})
		})
	})
}

func (v *taskProgressPage) timelineActions(p palette, size ui.Reader[ui.Size]) {
	c := ui.Current()
	ui.Show(func() bool {
		view := v.view.Get()
		return view != nil && view.Updated != nil && size.Get().Width >= 476
	}, func() {
		ui.Text(func() string {
			if view := v.view.Get(); view != nil && view.Updated != nil {
				if size.Get().Width < 548 {
					return view.Updated.Local().Format("15:04 更新")
				}
				return view.Updated.Local().Format("01-02 15:04 更新")
			}
			return ""
		}).Style(style.FontSize(12), style.SingleLine(true), style.MinWidth(0), style.TextColor(p.muted), style.Padding(0, 6))
	})
	ui.Box().Style(style.Grow(1))
	miniButton(p, "progress-to-overview", "progress", "查看进展总览", false).OnClick(func() {
		v.app.navigateFromSidebar("progress")
	})
	ui.Show(v.hasHistory, func() {
		miniButton(p, "progress-copy", "copy", "复制任务进展", false).OnClick(func() {
			if view := v.view.Peek(); view != nil && v.current() {
				v.app.copyTextToClipboard(c, view.ReadingText(), "已复制任务进展")
			}
		})
	})
	ui.Show(v.busy.Get, func() {
		ui.Box().Style(style.Width(30), style.Height(30), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
			ui.Spinner().Style(style.Width(16), style.Height(16), style.TextColor(p.blue)).Label("读取任务进展")
		})
	}, func() {
		miniButton(p, "progress-refresh", "refresh", "刷新任务进展", false).OnClick(v.refresh)
	})
}

func (v *taskProgressPage) hasHistory() bool {
	data := v.view.Get()
	return data != nil && len(data.History) > 0
}

type progressCard struct {
	name, glyph      string
	ink, fill        style.Color
	count            int
	hidden           bool
	preview, details func()
}

func progressHeadline(text string) string {
	return taskprogress.ShortTitle(text)
}

func progressWorkText(items []taskprogress.Entry) string {
	if len(items) == 1 {
		return items[0].Text
	}
	var parts []string
	for _, entry := range items {
		parts = append(parts, entry.Text)
	}
	return "•  " + strings.Join(parts, "\n•  ")
}

func progressOverview(p palette, view *taskprogress.View, size ui.Reader[ui.Size], expanded *ui.Signal[string]) {
	if len(view.Blockers)+len(view.Plans) == 0 {
		return
	}
	ui.ScrollView().Key("task-progress-current").Style(style.Width(style.Fill), style.MinHeight(0), style.Gap(6), style.NoShrink(true),
		style.MaxHeight(func() style.Length { return style.Px(max(120, size.Get().Height*.52)) })).Children(func() {
		label("当前关注", 15, p.text).Style(style.FontWeight(600), style.NoShrink(true), style.Padding(0, 0, 3, 0))
		render := func(card progressCard, items []taskprogress.Entry) {
			if len(items) == 0 {
				return
			}
			title := view.ItemTitle(items[0])
			card.count = len(items)
			card.hidden = card.count > 1 || title != items[0].Text
			card.preview = func() {
				label(title, 14, p.text).Style(style.Width(style.Fill), style.SingleLine(true), style.LineHeight(1.5)).Selectable()
			}
			card.details = func() {
				label(progressWorkText(items), 14, p.text).Style(style.Width(style.Fill), style.Wrap(true), style.LineHeight(1.55)).Selectable()
			}
			progressSmallCard(p, card, size, expanded)
		}
		render(progressCard{name: "当前卡点", glyph: "clock", ink: p.amber, fill: p.amberBg}, view.Blockers)
		render(progressCard{name: "待办", glyph: "tasks", ink: p.purple, fill: p.purpleBg}, view.Plans)
	})
}

func progressSmallCard(p palette, card progressCard, size ui.Reader[ui.Size], expanded *ui.Signal[string]) {
	open := func() bool { return expanded.Get() == card.name }
	ui.Row().Key("progress-card-"+card.name).Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Align(style.Start),
		style.Background(card.fill), style.BorderWidth(1), style.BorderColor(card.ink.Alpha(.14)), style.Radius(9), style.Gap(9),
		style.Padding(6, 9, 6, 12)).Children(func() {
		ui.Row().Style(style.Width(108), style.Align(style.Center), style.Gap(6), style.Height(24), style.NoShrink(true)).Children(func() {
			icon(card.glyph, 15, card.ink)
			label(card.name, 13, card.ink).Style(style.FontWeight(600))
			if count := card.count; count > 0 {
				label(fmt.Sprint(count), 12, card.ink).Style(style.Background(card.ink.Alpha(.1)), style.FontWeight(600), style.Radius(9), style.Padding(1, 6))
			}
		})
		// The disclosure stays available when a single line is clipped.
		cut := ui.NewSignal(false)
		var expandedWidth float32
		ui.Show(open, func() {
			expandedWidth = size.Peek().Width
			ui.ScrollView().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.MinHeight(0), style.Padding(0, 5, 0, 0),
				style.MaxHeight(func() style.Length { return style.Px(max(66, size.Get().Height*.22)) })).Children(card.details)
		}, func() {
			body := ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.AlignSelf(style.Center))
			body.Children(card.preview)
			if !card.hidden {
				// Truncated starts false before layout. Reuse the last measurement
				// at the same width so collapsing keeps the focused button mounted.
				ui.Watch(body.Truncated().Get, func(v, prev bool) {
					if v != prev || size.Peek().Width != expandedWidth {
						cut.Set(v)
					}
				})
			}
		})
		// Reserve the same space for a hidden button so its appearance cannot change the fit.
		ui.Box().Style(style.Width(24), style.Height(24), style.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return card.hidden || open() || cut.Get() }, func() {
				description := func() string {
					if open() {
						return "收起" + card.name
					}
					return "展开" + card.name
				}
				ui.ButtonBase().Key("progress-toggle-"+card.name).Label(description).Tooltip(description).Expanded(open).
					Style(style.Width(24), style.Height(24), style.Radius(12), style.Align(style.Center), style.Justify(style.Center),
						style.Background(card.ink.Alpha(.10)), style.Hover(style.Background(card.ink.Alpha(.19))),
						style.Pressed(style.Background(card.ink.Alpha(.27))), style.FocusVisible(style.BorderWidth(1), style.BorderColor(card.ink))).
					OnClick(func() {
						if expanded.Peek() == card.name {
							expanded.Set("")
						} else {
							expanded.Set(card.name)
						}
					}).Children(func() {
					ui.Show(open, func() { icon("chevron-up", 16, card.ink) }, func() { icon("chevron", 16, card.ink) })
				})
			})
		})
	})
}

func progressEntryColors(p palette, kind string) (style.Color, style.Color) {
	ink, fill := p.blue, p.selected
	switch kind {
	case taskprogress.Blocker:
		ink, fill = p.amber, p.amberBg
	case taskprogress.Delivery, taskprogress.Done, taskprogress.Resolve, taskprogress.Conclusion:
		ink, fill = p.green, p.greenBg
	case taskprogress.Decision, taskprogress.Discussion:
		ink, fill = p.purple, p.purpleBg
	case taskprogress.Log, taskprogress.Plan:
		ink, fill = p.muted, p.soft
	}
	return ink, fill
}

func progressRecordCard(p palette, row taskprogress.TimelineRow, query string, expanded map[string]bool) ui.Element {
	ink, fill := progressEntryColors(p, row.DisplayKind)
	title := row.Title
	plain, md := progressMarkdownPreview(row, "")
	if md && title == taskprogress.ShortTitle(row.Text) {
		title = progressHeadline(plain)
	}
	if title == "" {
		title = progressHeadline(row.Body)
	}
	preview := title
	// Only surface internal IDs when they explain a search hit.
	var reference string
	if needle := strings.ToLower(query); needle != "" && !strings.Contains(strings.ToLower(title), needle) {
		switch {
		case strings.Contains(strings.ToLower(row.Body), needle):
			hit := row.Preview(query)
			if md {
				hit, _ = progressMarkdownPreview(row, query)
			}
			preview += "  ·  " + taskprogress.SentencePreview(hit, query, 36)
		case strings.Contains(strings.ToLower(row.ID), needle):
			reference = "记录 ID " + row.ID
		case strings.Contains(strings.ToLower(row.RequestID), needle):
			reference = "请求 ID " + row.RequestID
		}
		if reference != "" {
			preview += "  ·  " + taskprogress.SentencePreview(reference, query, 36)
		}
	}
	open := ui.NewSignal(expanded[row.ID])
	return ui.Row().Key("progress-"+row.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Align(style.Start),
		style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8), style.Margin(3, 0),
		style.Padding(7, 10), style.Gap(10)).Children(func() {
		label(row.Clock, 12, p.muted).Style(style.Width(35), style.Padding(3, 0), style.NoShrink(true))
		badge := (taskprogress.Entry{Change: taskprogress.Change{Kind: row.DisplayKind}}).Label()
		if badge == "" {
			badge = row.Label
		}
		if strings.Contains(row.Label, "已被修正") {
			badge = "修正前"
		}
		label(badge, 12, ink).Style(style.Background(fill), style.Radius(5), style.Padding(2, 7), style.Margin(2, 0), style.SingleLine(true), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(6)).Children(func() {
			ui.Show(open.Get, func() {
				label(title, 14, p.text).Style(style.Width(style.Fill), style.Wrap(true), style.NoShrink(true), style.LineHeight(1.55)).Selectable()
				metadata := row.TimeNote()
				if row.Label != badge {
					metadata = row.Label + "  ·  " + metadata
				}
				if reference != "" {
					metadata += "  ·  " + reference
				}
				label(metadata, 12, p.muted).Style(style.Width(style.Fill), style.Wrap(true), style.NoShrink(true)).Selectable()
				if md {
					progressMarkdownBody(p, row)
				} else if row.Body != "" && row.Body != title {
					label(row.Body, 14, p.text).Style(style.Width(style.Fill), style.Wrap(true), style.NoShrink(true), style.LineHeight(1.55)).Selectable()
				}
			}, func() {
				label(preview, 14, p.text).Style(style.Width(style.Fill), style.SingleLine(true), style.LineHeight(1.55)).Selectable()
			})
		})
		if row.ID != "" && (row.Kind == taskprogress.Plan || row.Kind == taskprogress.Blocker) {
			progressCopyID(p, "progress-copy-id-"+row.ID, row.ID)
		}
		description := func() string {
			if open.Get() {
				return "收起全文"
			}
			return "展开全文"
		}
		ui.ButtonBase().Key("progress-more-"+row.ID).Label(description).Tooltip(description).Expanded(open.Get).
			Style(style.Width(24), style.Height(24), style.NoShrink(true), style.Radius(12), style.Align(style.Center), style.Justify(style.Center),
				style.Hover(style.Background(p.soft)), style.FocusVisible(style.BorderWidth(1), style.BorderColor(p.blue))).
			OnClick(func() { expanded[row.ID] = !open.Peek(); open.Set(expanded[row.ID]) }).Children(func() {
			ui.Show(open.Get, func() { icon("chevron-up", 16, p.muted) }, func() { icon("chevron", 16, p.muted) })
		})
	})
}
