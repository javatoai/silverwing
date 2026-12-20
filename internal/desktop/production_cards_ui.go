package desktop

import (
	"strings"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type productionCardStatus struct{ Text, State, Tooltip string }

const (
	productionInfoLabelWidth  = 88
	productionInfoColumnGap   = 12
	productionCardStatusWidth = 112
)

// Information rows share one value column; wrapping never moves the label
// away from the first line of its value.
func productionInfoRow(p palette, key, name, value, tooltip string) {
	ui.Row().Key(key).Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(20), style.Gap(productionInfoColumnGap), style.Align(style.Start)).Label(key).Children(func() {
		ui.Box().Style(style.Width(productionInfoLabelWidth), style.NoShrink(true)).Label(key + "标签").Children(func() {
			label(name, 13, p.muted).Style(style.NoWrap(true))
		})
		ui.Box().Style(style.Grow(1), style.MinWidth(0)).Label(key + "值").Children(func() {
			label(value, 13, p.text).Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true)).Selectable().Tooltip(firstNonEmpty(tooltip, value))
		})
	})
}

func productionCard(p palette, key, title string, status productionCardStatus, body, actions func()) {
	productionLiveCard(p, key, title, func() productionCardStatus { return status }, body, actions, nil)
}

func productionLiveCard(p palette, key, title string, status func() productionCardStatus, body, actions func(), showActions func() bool) {
	ui.Column().Key(key).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(16), style.Gap(16), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12)).Label(title + "卡片").Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(12), style.Align(style.Center)).Label(title + "标题行").Children(func() {
			label(title, 16, p.text).Style(style.FontWeight(600), style.Grow(1), style.MinWidth(0), style.Wrap(true))
			ui.DynamicOn(status, func(status productionCardStatus) {
				color := p.muted
				switch status.State {
				case "complete", "skipped":
					color = p.green
				case "running", "prepared", "ready":
					color = p.blue
				case "warning":
					color = p.amber
				case "failed":
					color = p.danger
				}
				ui.Row().Style(style.Width(productionCardStatusWidth), style.NoShrink(true), style.Justify(style.End)).Label(title + "状态").Tooltip(status.Tooltip).Children(func() {
					label(status.Text, 12, color).Style(style.NoWrap(true))
				})
			})
		})
		if body != nil {
			body()
		}
		if actions != nil {
			renderActions := func() {
				ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Wrap(true), style.Align(style.Center), style.Justify(style.End)).
					Label(title + "操作栏").Children(actions)
			}
			if showActions == nil {
				renderActions()
			} else {
				ui.Show(showActions, renderActions)
			}
		}
	})
}

// A card describes this operation, never an older branch or Tag's build result.
func (s *app) productionCardActivity(v *productionView, b *production.Batch, steps ...int) (productionCardStatus, bool) {
	for _, step := range steps {
		if v.Busy && v.ActiveStep == step {
			text := "进行中…"
			switch v.ActiveAction {
			case "production.inspect", "production.feature-preview":
				text = "检查中…"
			case "production.publish":
				text = "创建 Tag 中…"
			case "production.resume":
				if b != nil && b.PendingMainReview() != nil {
					text = "创建 MR 中…"
					if b.PendingMainReview().ReviewURL != "" {
						text = "检查合并中…"
					}
				} else if productionIntentStep(b) == 6 {
					text = "核对推送…"
				}
			case "production.refresh-build":
				text = "刷新中…"
			case productionRebuildTagAction:
				text = "提交重建中…"
			case "production.abort-merge":
				text = "撤回中…"
			}
			if step == 6 && b != nil && s.productionCopyableCreatedTag(v, *b) != "" {
				text = "推送中…"
				if v.Steps[6].State == "complete" {
					return productionCardStatus{Text: "已推送 · 等待构建", State: "prepared"}, true
				}
			}
			return productionCardStatus{Text: text, State: "running"}, true
		}
		if b != nil && b.Intent != nil && productionIntentStep(b) == step {
			if b.Phase == "ABORTING" {
				return productionCardStatus{Text: "待核对撤回", State: "warning"}, true
			}
			if productionHasConflict(*b) {
				return productionCardStatus{Text: "等待解决冲突", State: "warning"}, true
			}
			if m := b.PendingMainReview(); m != nil {
				if m.ReviewURL == "" {
					return productionCardStatus{Text: "待创建 MR", State: "warning"}, true
				}
				return productionCardStatus{Text: "等待 MR 合并", State: "warning"}, true
			}
			return productionCardStatus{Text: "待继续", State: "warning"}, true
		}
		if result := s.productionSection(v, b, step); v.ActiveStep == step {
			if result.State == "failed" || result.State == "warning" {
				return productionCardStatus{Text: "需要处理", State: result.State}, true
			}
		}
	}
	return productionCardStatus{}, false
}

func (s *app) productionInitializationStepStatus(v *productionView, b *production.Batch, step int) productionCardStatus {
	if step < 3 && b != nil && b.InitialSHA != "" {
		return productionCardStatus{Text: "已完成", State: "complete"}
	}
	if status, ok := s.productionCardActivity(v, b, step); ok {
		return status
	}
	// Completion is derived from this step's current evidence, not another
	// step's previous success or the batch's overall initialization history.
	if step == 3 {
		if b != nil && b.InitialSHA != "" {
			return productionCardStatus{Text: "已完成", State: "complete"}
		}
		return productionCardStatus{Text: "待执行", State: "pending"}
	}
	if v.Preview == nil || v.Preview.ProductionSHA == "" || v.Preview.MainSHA == "" {
		return productionCardStatus{Text: "待检查", State: "pending"}
	}
	if step == 1 {
		return productionCardStatus{Text: "已完成", State: "complete"}
	}
	if productionMainIncluded(v.Preview) {
		return productionCardStatus{Text: "已完成", State: "skipped", Tooltip: v.Preview.Target.MainBranch + " 已包含生产 Tag " + v.Preview.ProductionTag + "。"}
	}
	return productionCardStatus{Text: "待执行", State: "pending"}
}

func (s *app) productionBaselineStatus(v *productionView, b *production.Batch) productionCardStatus {
	if b == nil || b.InitialSHA == "" {
		if status, ok := s.productionCardActivity(v, b, 1, 2); ok {
			return status
		}
	}
	status := s.productionInitializationStepStatus(v, b, 2)
	if status.State == "pending" && status.Text == "待执行" {
		status.Text = "待合并"
	}
	return status
}

func (s *app) productionMergeStatus(v *productionView, b *production.Batch) productionCardStatus {
	if status, ok := s.productionCardActivity(v, b, 4); ok {
		return status
	}
	if _, observed := v.Steps[4]; observed {
		switch s.productionSection(v, b, 4).State {
		case "skipped":
			return productionCardStatus{Text: "已完成", State: "skipped", Tooltip: b.ReleaseBranch + " 已包含 " + v.Branch + " 的提交。"}
		case "complete":
			return productionCardStatus{Text: "已完成", State: "complete"}
		}
	}
	if strings.TrimSpace(v.Branch) == "" {
		return productionCardStatus{Text: "待选择分支", State: "pending"}
	}
	return productionCardStatus{Text: "待合并", State: "pending"}
}

func (s *app) productionBuildStatus(v *productionView, b *production.Batch, m productionReleasePresentation) productionCardStatus {
	if status, ok := s.productionCardActivity(v, b, 5, 6); ok {
		return status
	}
	if b.Intent != nil {
		return productionCardStatus{Text: "待处理", State: "warning"}
	}
	if v.Busy {
		return productionCardStatus{Text: "等待当前操作", State: "pending"}
	}
	if m.NeedsAdoption {
		return productionCardStatus{Text: "待采纳远端", State: "warning"}
	}
	if m.ShowSync {
		return productionCardStatus{Text: "待同步", State: "warning"}
	}
	if m.Ready {
		return productionCardStatus{Text: "准备就绪", State: "prepared"}
	}
	if len(b.Tags) != 0 && b.ReleaseSHA != "" && b.Tags[len(b.Tags)-1].Commit == b.ReleaseSHA {
		if s.productionGenbuProbeDisabled(b.Target.ServiceID) {
			return productionCardStatus{Text: "已推送", State: "complete"}
		}
		switch b.Tags[len(b.Tags)-1].Status.Build {
		case "", domain.GenbuInitial:
			return productionCardStatus{Text: "已推送 · 等待构建", State: "prepared"}
		case domain.GenbuBuilding:
			return productionCardStatus{Text: "构建中", State: "running"}
		case domain.GenbuSuccess:
			return productionCardStatus{Text: "构建成功", State: "complete"}
		case domain.GenbuFailed:
			return productionCardStatus{Text: "构建失败", State: "failed"}
		default:
			return productionCardStatus{Text: "已推送 · 构建待确认", State: "warning"}
		}
	}
	return productionCardStatus{Text: "可构建", State: "ready"}
}
