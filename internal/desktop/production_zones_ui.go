package desktop

import (
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func productionDisclosure(p palette, key, title string, open *bool, body func()) {
	expanded := ui.NewSignal(*open)
	ui.Watch(expanded.Get, func(value, _ bool) { *open = value })
	d := ui.CollapsibleBase(expanded)
	d.Trigger.Key(key).Label(title).Style(style.AlignSelf(style.Start), style.MinHeight(26),
		style.Padding(2, 4), style.Radius(6), style.Gap(6), style.Align(style.Center),
		style.Hover(style.Background(p.soft)), style.FocusVisible(style.BorderWidth(1), style.BorderColor(p.blue))).
		Children(func() {
			ui.Show(expanded, func() { icon("chevron", 12, p.muted) }, func() { icon("chevron-right", 12, p.muted) })
			label(title, 12, p.muted).Style(style.NoWrap(true))
		})
	d.Panel(func(panel ui.Element) {
		panel.Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Padding(4, 0))
		body()
	})
}

func (s *app) renderProductionSectionFeedback(p palette, result productionSectionPresentation) {
	if result.Message != "" && result.Message != result.Activity {
		color := p.muted
		switch result.State {
		case "failed":
			color = p.danger
		case "warning":
			color = p.amber
		case "skipped":
			color = p.text
		}
		label(result.Message, 12, color).Style(style.Wrap(true)).Selectable()
	}
}

func (s *app) renderProductionRelations(p palette, v *productionView, b production.Batch, blocked bool) {
	for _, relation := range productionRelations(v.Preview, b) {
		if relation.Included || !relation.Known {
			continue
		}
		ui.Column().Key("production-relation-"+relation.Key).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8)).Label("同步关系 " + relation.Key).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(12), style.Align(style.Start)).Children(func() {
				label(relation.Label, 12, p.text).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true)).Tooltip(relation.Label)
				label("需要合并", 12, p.muted).Style(style.NoShrink(true), style.NoWrap(true)).Tooltip(relation.Explanation)
			})
			if relation.NeedsMainSync {
				label("先将生产 Tag 合入 "+b.Target.MainBranch+"，再同步 release。", 11, p.muted).Style(style.Wrap(true))
			}
			ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Wrap(true), style.Align(style.Center), style.Justify(style.End)).Label("同步操作 " + relation.Key).Children(func() {
				productionButton("production-relation-diff-"+relation.Key, relation.DiffLabel, p, false, false).OnClick(s.productionAction(func() {
					s.openProductionDiff(v, relation.Label, relation.Source, relation.Target, relation.SourceSHA, relation.TargetSHA, true)
				}))
				productionButton("production-relation-merge-"+relation.Key, relation.MergeLabel, p, !relation.NeedsMainSync, blocked || relation.NeedsMainSync).OnClick(s.productionAction(func() {
					v.ActiveStep = 5
					if relation.Key == "main" {
						s.confirmProductionMain(v)
					} else {
						s.confirmProductionSync(v, *v.Preview)
					}
				}))
			})
		})
	}
}
