package desktop

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/domain"
)

func (s *app) renderRequirementBatchDialog(p palette) {
	state := &s.requirementUnit.state
	if state.batchDialog == nil {
		state.batchDialog = ui.NewSignal(s.currentRequirementBatch())
	}
	size := ui.Current().Size()
	panelWidth := func() float32 { return max(1, min(720, size.Get().Width-32)) }
	ui.DynamicOn(state.batchDialog.Get, func(view *requirementBatchView) {
		if view == nil {
			return
		}
		open := ui.NewSignal(true)
		close := func() {
			if view.running.Peek() {
				return
			}
			s.closeRequirementBatch(view)
			open.Set(false)
			s.refreshRequirementDesktop()
		}
		ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
			lifecyclePanel(p, backdrop, panel, "requirement-batch-dialog",
				func() style.Length { return style.Px(panelWidth()) },
				func() style.Length { return style.Px(max(1, size.Get().Height-32)) })
			panel.Label("批量创建任务")
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.Wrap(true), style.NoShrink(true)).Children(func() {
				label("批量创建任务", 18, p.text).Style(style.FontWeight(600))
				selectLabel := func() string {
					all, _ := view.allActiveSelected()
					selected, _ := view.selectionCounts()
					if all && selected > 0 {
						return "取消全选"
					}
					return "全选可创建项"
				}
				ui.Show(func() bool {
					_, hasActive := view.allActiveSelected()
					selected, _ := view.selectionCounts()
					return hasActive || selected > 0
				}, func() {
					requirementProgressButton(p, "requirement-batch-select-all", selectLabel, false).Disabled(view.running.Get).OnClick(func() {
						view.refreshStatuses(s.requirementUnit.state.requirements)
						all, hasActive := view.allActiveSelected()
						view.selectAll(hasActive && !all)
					})
				})
			})
			ui.Show(view.hasVisibleRows, func() {
				titleWidth := func() style.Length { return style.Px(max(1, (panelWidth()-72)*0.54)) }
				ui.Row().Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(12), style.Radius(7), style.Background(p.soft), style.NoShrink(true)).Children(func() {
					label("需求名称", 12, p.muted).Style(style.Width(titleWidth), style.NoShrink(true), style.FontWeight(600))
					label("文件夹名", 12, p.muted).Style(style.FontWeight(600))
				})
				ui.ScrollView().Key("requirement-batch-rows").Label("可批量创建的需求").
					Style(style.Width(style.Fill), style.MinHeight(0), style.Shrink(1),
						style.MaxHeight(func() style.Length { return style.Px(max(64, min(500, size.Get().Height-220))) })).
					Children(func() {
						for _, row := range view.rows {
							ui.Show(row.visible, func() { s.renderRequirementBatchRow(p, view, row, titleWidth) })
						}
					})
			})
			ui.Show(func() bool { return !view.running.Get() && !view.hasVisibleRows() && view.message.Get() == "" }, func() {
				label("当前 Sprint 没有可创建的需求", 13, p.muted).Style(style.Width(style.Fill), style.Wrap(true))
			})
			ui.Show(func() bool { return view.message.Get() != "" }, func() {
				requirementText(view.message.Get, 12, p.muted).Tooltip(view.completionWarnings).
					Style(style.Width(style.Fill), style.Wrap(true), style.NoShrink(true))
			})
			s.renderRequirementBatchFooter(p, view, close)
		}, close)
	})
}

func (s *app) renderRequirementBatchRow(p palette, view *requirementBatchView, row *requirementBatchRow, titleWidth func() style.Length) {
	ui.Column().Key("requirement-batch-row-"+row.key).Style(style.Width(style.Fill), style.NoShrink(true)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(12), style.Align(style.Start)).Children(func() {
			ui.Column().Style(style.Width(titleWidth), style.MinWidth(0), style.NoShrink(true), style.Gap(3), style.Padding(3, 0, 0, 0)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(7), style.Align(style.Start)).Children(func() {
					ui.Checkbox(row.selected, "").Key("requirement-batch-check-" + row.key).
						Label("选择 " + row.title).Disabled(func() bool { return view.running.Get() || !row.selectable() })
					titleStyle := style.Of(style.Grow(1), style.MinWidth(0), style.Wrap(true), style.FontSize(13))
					url := row.draft.RequirementLink
					if domain.ParseFeishuWorkItemLink(url) == nil {
						ui.Text(row.title).Style(titleStyle, style.TextColor(p.muted))
						return
					}
					ui.Link(row.title, "").Key("requirement-batch-link-"+row.key).Label(row.title).Tooltip(row.title).
						Style(titleStyle, style.TextColor(p.blue), style.FocusVisible(style.Underline(true))).
						OnClick(func() { s.act("system.open", "", "", "", url, "", nil) })
				})
				ui.Show(row.completed.Get, func() {
					requirementText(func() string {
						if row.needsBackfill.Get() && !row.selected.Get() {
							return "已结束 · 请手动重新选择补建"
						}
						return "已结束 · 可手动选择补建"
					}, 11, p.muted).Style(style.Width(style.Fill), style.Wrap(true))
				})
				ui.DynamicOn(func() string { return row.outcome.Get().status }, func(status string) {
					if status == "" {
						return
					}
					color := func() style.Color {
						result := row.outcome.Get()
						switch {
						case result.failed:
							return p.danger
						default:
							return p.muted
						}
					}
					ui.Text(status).Style(style.FontSize(11), style.TextColor(color), style.Width(style.Fill), style.Wrap(true))
				})
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
				ui.TextInput(row.name).ReadOnly(func() bool { return view.running.Get() || !row.selectable() }).
					OnChange(func() { row.draft = row.draft.EditName(row.name.Peek()) }).
					Key("requirement-batch-name-"+row.key).Label("文件夹名 "+row.title).
					Style(style.Width(style.Fill), style.MinWidth(0), style.Height(32))
				ui.Show(func() bool { return row.outcome.Get().detail != "" }, func() {
					color := func() style.Color {
						result := row.outcome.Get()
						if result.failed {
							return p.danger
						}
						return p.muted
					}
					ui.Text(func() string { return row.outcome.Get().detail }).
						Style(style.FontSize(11), style.TextColor(color), style.Width(style.Fill), style.Wrap(true)).Selectable()
				})
				ui.Show(func() bool { return row.outcome.Get().failed && !view.running.Get() }, func() {
					requirementProgressButton(p, "requirement-batch-retry-"+row.key, "重试", false).
						Style(style.Height(28), style.Padding(0, 10)).
						OnClick(func() { s.startRequirementBatch(view, row) })
				})
			})
		})
		ui.Box().Style(style.Width(style.Fill), style.Height(1), style.NoShrink(true), style.Background(p.line))
	})
}

func (s *app) renderRequirementBatchFooter(p palette, view *requirementBatchView, close func()) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End), style.NoShrink(true), style.Wrap(true)).Children(func() {
		ui.Show(view.running.Get, func() {
			stopText := func() string {
				if view.stopping.Get() {
					return "正在停止…"
				}
				return "停止创建"
			}
			requirementProgressButton(p, "requirement-batch-stop", stopText, false).Disabled(view.stopping.Get).OnClick(func() {
				if view.lease != nil {
					view.stopping.Set(true)
					view.lease.Cancel()
				}
			})
		}, func() {
			closeText := func() string {
				if view.started.Get() || !view.hasVisibleRows() {
					return "关闭"
				}
				return "取消"
			}
			requirementProgressButton(p, "requirement-batch-cancel", closeText, false).AutoFocus().OnClick(close)
			ui.Show(func() bool {
				_, eligible := view.selectionCounts()
				return eligible > 0
			}, func() {
				submitLabel := func() string {
					selected, _ := view.selectionCounts()
					return fmt.Sprintf("创建 %d 个任务", selected)
				}
				disabled := func() bool {
					selected, _ := view.selectionCounts()
					return selected == 0
				}
				lifecyclePrimary("requirement-batch-submit", "plus", submitLabel, p.blue, style.Hex("#FFFFFF")).
					Style(style.FocusVisible(style.BorderWidth(2), style.BorderColor(p.text)), style.Disabled(style.Background(p.muted))).
					Disabled(disabled).OnClick(func() { s.startRequirementBatch(view, nil) })
			})
		})
	})
}
