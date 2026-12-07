package desktop

import (
	"fmt"

	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Only the currently displayed record owns expanded details. A background
// refresh of that record keeps them open; a different identity starts closed.
type productionDetailIdentity struct {
	Selection                           production.Selection
	Target                              production.Target
	Home, Scope, BatchID                string
	MergeID, SourceSHA, BeforeSHA, Path string
	SourceRef, TargetRef, LocalBranch   string
}

type productionDetailDisclosures struct {
	identity     productionDetailIdentity
	conflictOpen bool
}

func (s *app) productionDisclosures(v *productionView, b *production.Batch) *productionDetailDisclosures {
	id := productionDetailIdentity{Selection: v.Selection, Home: s.snapshot.Home, Scope: s.currentProductionScope()}
	if b != nil {
		id.BatchID, id.Target = b.ID, b.Target
		if b.Intent != nil && b.Intent.Merge != nil {
			m := b.Intent.Merge
			id.MergeID, id.SourceSHA, id.BeforeSHA, id.Path = m.ID, m.SourceSHA, m.BeforeSHA, m.Worktree
			id.SourceRef, id.TargetRef = productionConflictRefs(*b)
			id.LocalBranch = m.Branch
		}
	}
	d := &s.ensureProduction().disclosures
	if d.identity != id {
		*d = productionDetailDisclosures{identity: id}
	}
	return d
}

func productionConflictHeading(v *productionView, b production.Batch) (string, string) {
	if v.Busy && v.ActiveAction == "production.abort-merge" {
		return "正在撤回合并…", "正在核对并撤回当前合并。"
	}
	if b.Phase == "ABORTING" {
		return "等待核对撤回结果", "请重试撤回，核对工作区实际状态。"
	}
	return "合并冲突", "请在隔离工作区解决冲突并完成合并提交。"
}

func (s *app) renderProductionConflict(p palette, v *productionView, b production.Batch) {
	c := ui.Current()
	m := b.Intent.Merge
	d := s.productionDisclosures(v, &b)
	title, instruction := productionConflictHeading(v, b)
	source, target := productionConflictRefs(b)
	ui.Column().Key("production-conflict-"+m.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(12), style.Wrap(true), style.Align(style.Center)).Children(func() {
			label(title, 14, p.amber).Style(style.FontWeight(600), style.Wrap(true))
			tagRecordAction(p, "production-conflict-copy-"+m.ID, "copy", "复制冲突信息", false).Label("复制冲突信息").OnClick(func() {
				s.copyTextToClipboard(c, productionConflictCopyText(b), "冲突信息已复制")
			})
		})
		for _, field := range []struct{ name, value string }{{"来源", source}, {"目标", target}} {
			productionInfoRow(p, "production-conflict-"+field.name, field.name, field.value, "")
		}
		label(instruction, 12, p.muted).Style(style.Wrap(true))
		detailTitle := "冲突详情"
		if len(m.Conflicts) > 0 {
			detailTitle = fmt.Sprintf("冲突详情 · %d 个文件", len(m.Conflicts))
		}
		productionDisclosure(p, "production-conflict-details-"+m.ID, detailTitle, &d.conflictOpen, func() {
			if len(m.Conflicts) == 0 {
				label("未返回具体冲突文件。", 12, p.muted).Style(style.Wrap(true))
			} else {
				ui.ScrollView().Key("production-conflict-files-"+m.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.MaxHeight(200), style.Gap(4)).Label("冲突文件列表").Children(func() {
					for _, path := range m.Conflicts {
						label(path, 12, p.text).Style(style.MinWidth(0), style.Wrap(true)).Selectable()
					}
				})
			}
			label("隔离工作区", 12, p.muted)
			label(m.Worktree, 12, p.text).Style(style.MinWidth(0), style.Wrap(true)).Selectable()
			tagRecordAction(p, "production-conflict-path-"+m.ID, "copy", "复制工作区路径", false).Style(style.AlignSelf(style.Start)).Label("复制工作区路径").OnClick(func() {
				s.copyTextToClipboard(c, m.Worktree, "工作区路径已复制")
			})
		})
	})
}
