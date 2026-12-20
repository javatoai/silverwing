package desktop

import (
	"fmt"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/taskprogress"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func dashboardHit(text string, terms []string) string {
	if len(terms) != 0 {
		lower := strings.ToLower(text)
		for _, term := range terms {
			if strings.Contains(lower, term) {
				return term
			}
		}
	}
	return ""
}

func dashboardWorkColors(p palette, kind string) (ink, fill, dot style.Color) {
	if kind == progressBlocked {
		return p.amber, p.amberBg, style.LightDark(style.Hex("#DA681A"), style.Hex("#FFAB65"))
	}
	return p.purple, p.purpleBg, style.LightDark(style.Hex("#8055C1"), style.Hex("#C5A0FC"))
}

func dashboardBrief(p palette, kind string, entries []application.TaskProgressWork, terms []string) {
	if len(entries) == 0 {
		return
	}
	ink, _, dot := dashboardWorkColors(p, kind)
	entry, term := entries[0], ""
	// Normally preview the first item. A search may have matched a later one.
	if len(terms) != 0 {
		for _, candidate := range entries {
			if hit := dashboardHit(candidate.Text, terms); hit != "" {
				entry, term = candidate, hit
				break
			}
		}
	}
	width := 52
	if term != "" {
		width = 16
	}
	brief := taskprogress.SentencePreview(entry.Text, term, width)
	ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(7)).Children(func() {
		ui.Box().Style(style.Width(7), style.Height(7), style.Radius(4), style.NoShrink(true), style.Background(dot))
		label(fmt.Sprintf("%s %d", kind, len(entries)), 13, ink).Style(style.FontWeight(600), style.NoShrink(true))
		label(brief, 13, p.text).Style(style.MinWidth(0), style.Grow(1), style.SingleLine(true)).Tooltip(brief)
	})
}

func (v *progressDashboard) workGroups(p palette, kind string, terms []string, r *dashboardResult) {
	ink, fill, _ := dashboardWorkColors(p, kind)
	ui.Column().Style(style.Width(style.Fill), style.MaxWidth(1080), style.AlignSelf(style.Center), style.Gap(12), style.NoShrink(true)).Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(10), style.Padding(3, 2, 0, 2)).Children(func() {
			label(kind, 17, p.text).Style(style.FontWeight(600))
			label(fmt.Sprintf("%d 条 · 涉及 %d 个任务", r.count[kind], len(r.groups)), 13, p.muted)
		})
		for _, group := range r.groups {
			c := group.card
			bodyTerms := c.bodyTerms(terms)
			title := firstNonEmpty(c.item.title, c.item.id)
			ui.Column().Key("dashboard-group-"+c.item.id).Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true),
				style.Padding(6, 10), style.Background(p.surface), style.Radius(11), style.BorderWidth(1), style.BorderColor(p.line)).Children(func() {
				ui.ButtonBase().Key("dashboard-open-"+c.item.id).Label("查看任务进展 "+title).Style(
					style.Width(style.Fill), style.Direction(style.Horizontal), style.Align(style.Center), style.Gap(8),
					style.Padding(7, 7), style.Radius(6), style.Hover(style.Background(p.soft)), style.FocusVisible(style.BorderColor(p.blue), style.BorderWidth(1))).
					OnClick(func() { v.open(c) }).Children(func() {
					label(title, 16, p.text).Style(style.FontWeight(600), style.MinWidth(0), style.SingleLine(true)).Tooltip(title)
					label(fmt.Sprintf("%d 条", len(group.items)), 12, ink).Style(style.NoShrink(true), style.Background(fill), style.Radius(6), style.Padding(2, 7))
					dashboardSource(p, c)
					ui.Box().Style(style.Grow(1))
					label("查看任务进展", 13, p.blue).Style(style.NoShrink(true))
					icon("chevron-right", 15, p.blue)
				})
				for i, entry := range group.items {
					ui.Box().Style(style.Height(1), style.Margin(0, 8), style.Background(p.line))
					v.workRow(p, dashboardWorkKey{c.Target, kind, entry.ID}, entry, i+1, title, bodyTerms)
				}
			})
		}
	})
}

func (v *progressDashboard) workRow(p palette, key dashboardWorkKey, entry application.TaskProgressWork, n int, title string, terms []string) {
	_, _, dot := dashboardWorkColors(p, key.kind)
	state := &v.app.progressBrowsing
	open := ui.NewSignal(state.expanded[key])
	term := dashboardHit(entry.Text, terms)
	width := 64
	if term != "" {
		width = 30
	}
	preview := taskprogress.SentencePreview(entry.Text, term, width)
	ui.ButtonBase().Key("dashboard-row-"+key.target.TaskID+"-"+key.kind+"-"+entry.ID).
		Label(fmt.Sprintf("%s %s 第 %d 条，%s", title, key.kind, n, preview)).Expanded(open.Get).
		Style(style.Width(style.Fill), style.MinWidth(0), style.Direction(style.Horizontal), style.Align(style.Start), style.NoShrink(true),
			style.Padding(11, 9), style.Gap(11), style.Radius(6), style.When(open.Get, style.Background(p.soft.Mix(p.surface, .45))),
			style.Hover(style.Background(p.soft)), style.FocusVisible(style.BorderWidth(1), style.BorderColor(p.blue))).
		OnClick(func() {
			if open.Peek() {
				delete(state.expanded, key)
			} else {
				state.expanded[key] = true
			}
			open.Set(!open.Peek())
		}).Children(func() {
		ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.NoShrink(true), style.Margin(7, 0, 0, 0), style.Background(dot))
		ui.Column().Style(style.MinWidth(0), style.Basis(0), style.Grow(1), style.Gap(6)).Children(func() {
			ui.DynamicOn(open.Get, func(expanded bool) {
				if expanded {
					label(entry.Text, 14, p.text).Style(style.Width(style.Fill), style.MaxWidth(840), style.Wrap(true), style.LineHeight(1.65))
					ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Children(func() {
						if !entry.Recorded.IsZero() {
							label(entry.Recorded.Local().Format("01-02 15:04"), 12, p.muted).Style(style.NoShrink(true)).Tooltip(entry.Recorded.Local().Format("记录于 2006-01-02 15:04"))
						}
						label("ID "+entry.ID, 12, p.muted).Style(style.SingleLine(true), style.MinWidth(0)).Tooltip(entry.ID)
						progressCopyID(p, "dashboard-copy-"+key.target.TaskID+"-"+entry.ID, entry.ID)
					})
				} else {
					label(preview, 14, p.text).Style(style.Width(style.Fill), style.Wrap(true), style.LineHeight(1.55), style.MaxLines(2))
				}
			})
		})
		ui.Box().Style(style.Padding(3, 0), style.NoShrink(true)).Children(func() {
			ui.Show(open.Get, func() { icon("chevron-up", 16, p.muted) }, func() { icon("chevron", 16, p.muted) })
		})
	})
}
