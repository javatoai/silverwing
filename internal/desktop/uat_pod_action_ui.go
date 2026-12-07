package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
)

const uatReleaseButtonWidth = 88

func uatReleaseButton(p palette, key, target string, height float32, disabled bool) ui.Element {
	background, color := p.selected, p.blue
	if disabled {
		background, color = p.soft, p.muted
	}
	title := uatReleaseLabel + " · " + target
	return ui.ButtonBase().Key(key).Style(
		style.Width(uatReleaseButtonWidth), style.Height(height), style.NoShrink(true),
		style.Radius(8), style.Align(style.Center), style.Justify(style.Center),
		style.BorderWidth(1), style.BorderColor(p.line), style.Background(background),
		style.Hover(style.BorderColor(p.blue)),
	).FocusRing(true).Label(title).Tooltip(title).Disabled(disabled).Children(func() {
		label(uatReleaseLabel, 12, color).Style(style.FontWeight(600), style.NoWrap(true))
	})
}

func (s *app) renderUATPodActionDialog(p palette) {
	d := s.taskServicesUnit.uatDialog
	if !s.uatPodActionCurrent(d) {
		s.closeUATPodAction(d)
		return
	}
	changes := s.desktopState().changes
	open := ui.NewSignal(true)
	close := func() {
		open.Set(false)
		s.closeUATPodAction(d)
		s.refreshDesktop()
	}
	ui.Watch(func() bool {
		changes.Get()
		return s.uatPodActionCurrent(d)
	}, func(current, _ bool) {
		if !current {
			close()
		}
	})
	title := d.title()
	if d.operation == uatRelease {
		title = "UAT 发布"
	}
	renderUATActionDialog(p, "uat-pod-action", func() string { return title }, d.service+" · UAT", open, nil, close,
		func() { s.renderUATPodActionBody(p, d) }, func() { s.renderUATPodActionFooter(p, d) })
}

func renderUATActionDialog(p palette, key string, title func() string, scope string, open *ui.Signal[bool], scroll *ui.ScrollState, close, body, footer func()) {
	size := ui.Current().Size()
	ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, .38)))
		panel.Key(key).Label(title).Description(scope).Style(
			style.Width(func() float32 { return max(1, min(560, size.Get().Width-32)) }),
			style.MaxHeight(func() float32 { return max(1, size.Get().Height-32) }),
			style.Padding(18), style.Gap(12), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16),
		).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Text(title).Style(style.FontSize(17), style.TextColor(p.text), style.FontWeight(600))
					label(scope, 12, p.muted).Style(style.SingleLine(true)).Tooltip(scope)
				})
				iconButton(key+"-close", "close", "关闭", p).OnClick(close)
			})
			ui.Divider()
			ui.ScrollView().Key(key+"-content").TrackScroll(scroll).Style(
				style.Width(style.Fill), style.MinHeight(0), style.Shrink(1), style.Gap(10),
			).Children(body)
			footer()
		})
	}, close)
}

func uatPrimaryButton(key, text string, disabled func() bool) ui.Element {
	return ui.Button(text).Key(key).Disabled(disabled).Style(
		style.Height(34), style.Padding(0, 16), style.Radius(20),
		style.When(func() bool { return !disabled() }, style.Background(style.Hex("#356AE6")), style.TextColor(style.Hex("#FFFFFF"))),
		style.Hover(style.Background(style.Hex("#2454C6"))),
	)
}

func (s *app) renderUATPodActionBody(p palette, d *uatPodActionDialog) {
	changes := s.desktopState().changes
	submitting := func() bool {
		changes.Get()
		return s.taskServicesUnit.uatSubmission == d
	}
	if d.operation == uatRelease {
		ui.Show(func() bool { return submitting() || d.pinned != "" || d.receipt != "" }, func() {
			ui.Text(func() string { changes.Get(); return "Tag · " + strings.TrimSpace(d.tag) }).
				Style(style.FontSize(13), style.TextColor(p.text), style.Wrap(true)).Selectable()
		}, func() { s.renderUATTagPicker(p, d) })
	} else {
		ui.DynamicOn(func() *application.CLIUATOperationResult { changes.Get(); return d.preview }, func(preview *application.CLIUATOperationResult) {
			if preview != nil {
				renderUATRestartScope(p, d)
				ui.Show(func() bool { return !submitting() && d.receipt == "" }, func() {
					label("此操作会重启整个 Pod Group。", 12, p.muted).Style(style.Wrap(true))
				})
			}
		})
	}
	ui.Show(func() bool { changes.Get(); return d.previewRequest != nil }, func() {
		message := "正在检查目标和影响范围…"
		if d.operation == uatRelease {
			message = "正在准备发布…"
		}
		label(message, 12, p.muted).Style(style.Wrap(true))
	})
	ui.Show(func() bool { changes.Get(); return d.failure != "" }, func() {
		ui.Text(func() string { changes.Get(); return d.failure }).Style(style.FontSize(12), style.TextColor(p.danger), style.Wrap(true)).Selectable()
	})
	type receiptState struct {
		submitting bool
		receipt    string
	}
	ui.DynamicOn(func() receiptState { return receiptState{submitting(), d.receipt} }, func(state receiptState) {
		if state.receipt != "" || state.submitting {
			renderUATPodReceipt(p, state.receipt)
		}
	})
}

func (s *app) renderUATTagPicker(p palette, d *uatPodActionDialog) {
	changes := s.desktopState().changes
	locked := func() bool { changes.Get(); return d.previewRequest != nil }
	query := ui.NewSignal(d.tagQuery)
	ui.Watch(func() string { changes.Get(); return d.tagQuery }, func(value, _ string) { query.Set(value) })
	search := func() { s.searchUATTags(d, strings.TrimSpace(query.Peek()), 1, false) }
	label("发布 Tag", 12, p.text).Style(style.FontWeight(600))
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.TextInput(query).Placeholder("输入完整 Tag 或搜索关键词").OnSubmit(search).ReadOnly(locked).OnChange(func() {
			d.tagQuery = query.Peek()
			cancelGenbuRead(&d.tagsRequest)
			d.tagsError = ""
			s.refreshDesktop()
		}).Key("uat-tag-query").Style(style.Height(34), style.Grow(1), style.MinWidth(0)).Label("Tag 关键词")
		ui.Button("搜索 Tag").Key("uat-tag-search").Disabled(func() bool { return locked() || d.tagsRequest != nil }).OnClick(search)
	})
	ui.Show(func() bool { changes.Get(); return d.tagsRequest != nil && !d.tagsLoaded }, func() {
		label("正在读取 Genbu Tag…", 12, p.muted)
	})
	ui.Show(func() bool { changes.Get(); return d.tagsError != "" }, func() {
		ui.Text(func() string { changes.Get(); return "读取 Tag 失败。" + d.tagsError }).
			Style(style.FontSize(12), style.TextColor(p.danger), style.Wrap(true))
	})
	ui.Show(func() bool { changes.Get(); return d.tagsLoaded && len(d.tags.Items) == 0 }, func() {
		label("没有匹配的 Tag。请调整搜索词后重试。", 12, p.muted).Style(style.Wrap(true))
	})
	if d.tagScroll == nil {
		d.tagScroll = ui.NewScrollState()
	}
	ui.Show(func() bool { changes.Get(); return d.tagsLoaded && len(d.tags.Items) > 0 }, func() {
		ui.ScrollView().Key("uat-tag-list").Style(style.Width(style.Fill), style.MaxHeight(192), style.MinHeight(0), style.Radius(8), style.BorderWidth(1), style.BorderColor(p.line)).
			TrackScroll(d.tagScroll).Children(func() {
			ui.For(func() []production.GenbuTagItem { changes.Get(); return d.tags.Items }, func(item production.GenbuTagItem) string { return item.Tag }, func(item production.GenbuTagItem) {
				entry := ui.ButtonBase().Key("uat-tag-option-"+item.Tag).Style(
					style.Direction(style.Horizontal), style.Width(style.Fill), style.Height(32), style.Padding(0, 9), style.Gap(8), style.Align(style.Center),
					style.Hover(style.Background(p.soft)), style.When(func() bool { changes.Get(); return d.tag == item.Tag }, style.Background(p.selected)),
				).FocusRing(true).Label("选择 Tag " + item.Tag).Tooltip(item.Tag).Disabled(locked)
				entry.Children(func() {
					label(item.Tag, 12, p.text).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true))
					if item.CreatedAt != "" {
						label(item.CreatedAt, 11, p.muted).Style(style.NoShrink(true), style.NoWrap(true))
					}
				}).OnClick(func() {
					if !s.uatPodActionCurrent(d) || d.previewRequest != nil {
						return
					}
					cancelGenbuRead(&d.tagsRequest)
					d.tag, d.failure = item.Tag, ""
					s.refreshDesktop()
				})
			})
		})
		type pageState struct {
			page, size, total int
			locked            bool
		}
		ui.DynamicOn(func() pageState { return pageState{d.tags.Page, d.tags.PageSize, d.tags.Total, locked()} }, func(pager pageState) {
			if pager.total > pager.size && pager.size > 0 {
				genbuReadPagination(p, pager.page, pager.size, pager.total, true, pager.locked, func(page int) {
					s.searchUATTags(d, d.tagsKeyword, page, false)
				})
			}
		})
	})
}

func renderUATRestartScope(p palette, d *uatPodActionDialog) {
	preview := d.preview
	group := fmt.Sprintf("ID %d", preview.GroupID)
	if preview.Group != "" {
		group = preview.Group + " · " + group
	}
	fields := []struct{ label, value string }{
		{"Genbu 服务", preview.GenbuService},
		{"命名空间", preview.Namespace},
		{"Pod Group", group},
		{"影响 Pod", fmt.Sprintf("%d 个", preview.PodCount)},
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(12), style.Radius(8), style.Background(p.soft)).Children(func() {
		for _, field := range fields {
			ui.Row().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
				label(field.label, 12, p.muted).Style(style.Width(74), style.NoShrink(true), style.NoWrap(true))
				label(field.value, 13, p.text).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true)).Selectable()
			})
		}
	})
}

func renderUATPodReceipt(p palette, receipt string) {
	text, detail, background, color := "正在提交…", "", p.soft, p.text
	switch receipt {
	case "submitted":
		text, detail = "已提交", "可打开 Pod 明细确认运行版本与就绪状态。"
		background, color = p.greenBg, p.green
	case "unknown":
		text, detail = "结果待确认", "请先查看 Pod 明细，核对服务状态后再操作。"
		background, color = p.amberBg, p.amber
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(4), style.Padding(10), style.Radius(8), style.Background(background)).Children(func() {
		label(text, 13, color).Style(style.FontWeight(600), style.Wrap(true))
		if detail != "" {
			label(detail, 12, p.text).Style(style.Wrap(true))
		}
	})
}

func (s *app) renderUATPodActionFooter(p palette, d *uatPodActionDialog) {
	changes := s.desktopState().changes
	type footerMode uint8
	const (
		idle footerMode = iota
		receipt
		submitting
		restart
	)
	mode := func() footerMode {
		changes.Get()
		switch {
		case d.receipt != "":
			return receipt
		case s.taskServicesUnit.uatSubmission == d:
			return submitting
		case d.operation == uatRestart && d.preview != nil:
			return restart
		default:
			return idle
		}
	}
	close := func() {
		s.closeUATPodAction(d)
		s.refreshDesktop()
	}
	ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center), style.Justify(style.End), style.Wrap(true)).Children(func() {
		ui.DynamicOn(mode, func(current footerMode) {
			switch current {
			case receipt:
				ui.Button("查看 Pod 明细").Key("uat-pod-action-pods").OnClick(func() {
					if s.uatPodActionCurrent(d) {
						s.closeUATPodAction(d)
						d.showPods()
						s.refreshDesktop()
					}
				})
			case submitting:
				ui.Button("关闭").Key("uat-pod-action-hide").OnClick(close)
			case restart:
				action("uat-pod-action-confirm", "", "确认重启 UAT Pod", p, true).OnClick(func() {
					s.submitUATPodAction(d, d.preview)
				})
			default:
				if d.operation == uatRelease && d.pinned == "" {
					tag := func() string { changes.Get(); return strings.TrimSpace(d.tag) }
					ui.Show(func() bool { return tag() != "" }, func() {
						ui.Text(func() string { return d.service + " · " + tag() }).Style(
							style.FontSize(12), style.TextColor(p.text), style.Grow(1), style.MinWidth(0), style.Wrap(true),
						).Selectable()
					}, func() {
						label("请选择一个 Tag", 12, p.muted).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true))
					})
				}
				ui.Button("取消").Key("uat-pod-action-cancel").OnClick(close)
				if d.operation == uatRestart {
					ui.Button("检查重启范围").Key("uat-pod-action-preview").Disabled(func() bool {
						changes.Get()
						return d.previewRequest != nil
					}).OnClick(func() { s.previewUATPodAction(d) })
					return
				}
				uatPrimaryButton("uat-pod-action-release", firstNonEmpty(d.releaseLabel, uatReleaseLabel), func() bool {
					changes.Get()
					return !d.open || s.busy || d.previewRequest != nil || strings.TrimSpace(d.tag) == ""
				}).OnClick(func() { s.previewUATPodAction(d) })
			}
		})
	})
}
