package desktop

import (
	"fmt"
	"slices"

	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type productionWorktreesDialog struct {
	Open        bool
	View        *productionView
	Batch       production.Batch
	Home, Scope string
}

func (s *app) openProductionWorktrees(v *productionView, b production.Batch) {
	if !s.productionDisplayedBatchCurrent(v, b) || len(b.RetainedWorktrees) == 0 {
		return
	}
	b.RetainedWorktrees = slices.Clone(b.RetainedWorktrees)
	s.releaseUnit.state.production.worktreesDialog = &productionWorktreesDialog{Open: true, View: v, Batch: b, Home: s.snapshot.Home, Scope: s.currentProductionScope()}
}

func (s *app) productionWorktreesCurrent(d *productionWorktreesDialog) bool {
	state := s.releaseUnit.state.production
	return d != nil && d.Open && state != nil && state.worktreesDialog == d && d.Home == s.snapshot.Home && d.Scope == s.currentProductionScope() && s.productionDisplayedBatchCurrent(d.View, d.Batch)
}

func (s *app) renderProductionWorktreesDialog(p palette) {
	c := ui.Current()
	state := s.ensureProduction()
	changed := s.productionPresentationState().changed
	ui.DynamicOn(func() *productionWorktreesDialog {
		changed.Get()
		if d := state.worktreesDialog; s.productionWorktreesCurrent(d) {
			return d
		}
		return nil
	}, func(d *productionWorktreesDialog) {
		if d == nil {
			return
		}
		open := ui.NewSignal(true)
		closeDialog := s.productionAction(func() {
			d.Open = false
			if state.worktreesDialog == d {
				state.worktreesDialog = nil
			}
		})
		ui.Watch(open.Get, func(open, wasOpen bool) {
			if !open && wasOpen {
				closeDialog()
			}
		})
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(style.RGBA(0, 0, 0, .38)))
			panel.Key("production-worktrees-dialog").Style(
				style.Width(func() style.Length { return style.Px(max(1, min(float32(720), c.Size().Get().Width-32))) }),
				style.MaxHeight(func() style.Length { return style.Px(max(1, c.Size().Get().Height-32)) }),
				style.Padding(20), style.Gap(16), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16)).
				Label("保留的工作区弹窗")
			panel.Children(func() {
				label(fmt.Sprintf("保留的工作区 · %d 个", len(d.Batch.RetainedWorktrees)), 18, p.text).Style(style.FontWeight(600))
				label("合并或恢复操作留下的隔离 Git 工作区，可能包含人工修改或未跟踪文件。", 12, p.muted).Style(style.Wrap(true))
				ui.ScrollView().Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Gap(16),
					style.MaxHeight(func() style.Length { return style.Px(max(float32(80), c.Size().Get().Height-230)) })).
					Label("保留工作区路径列表").Children(func() {
					for index, path := range d.Batch.RetainedWorktrees {
						ui.Row().Key(fmt.Sprintf("production-retained-%d", index)).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(12), style.Align(style.Start)).Children(func() {
							label(path, 12, p.text).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true)).Selectable()
							tagRecordAction(p, fmt.Sprintf("production-retained-copy-%d", index), "copy", "复制路径", false).
								Label(fmt.Sprintf("复制保留工作区路径 %d", index+1)).OnClick(func() {
								if s.productionWorktreesCurrent(d) {
									s.copyTextToClipboard(c, path, "工作区路径已复制")
								}
							})
						})
					}
				})
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.NoShrink(true)).Children(func() {
					productionButton("production-worktrees-close", "关闭", p, false, false).OnClick(closeDialog)
				})
			})
		})
	})
}
