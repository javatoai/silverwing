package desktop

import (
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func productionTagRecordText(b production.Batch, tag production.Tag) string {
	return firstNonEmpty(strings.TrimSpace(b.Target.ServiceName), b.Target.ServiceID) + "：" + tag.Name
}

func (s *app) productionDisplayedBatchCurrent(v *productionView, b production.Batch) bool {
	if !s.productionAvailable() || v == nil || s.page != "production" || s.productionView() != v || v.BatchID != b.ID ||
		s.releaseUnit.state.production.loadedHome != s.snapshot.Home || s.releaseUnit.state.production.configScope != s.currentProductionScope() {
		return false
	}
	current := s.productionBatch(v)
	return current != nil && current.ID == b.ID && current.Target == b.Target
}

func productionTagBuildLabel(stage domain.GenbuStageStatus) string {
	switch stage {
	case domain.GenbuSuccess:
		return "构建成功"
	case domain.GenbuFailed:
		return "构建失败"
	case domain.GenbuBuilding:
		return "构建中"
	case domain.GenbuInitial:
		return "等待构建"
	default:
		return "构建状态待查询"
	}
}

func (s *app) renderProductionTagRecords(p palette, v *productionView, b production.Batch) {
	if v == nil {
		return
	}
	s.renderProductionBatchTagRecords(p, "production", b, func() *production.Batch {
		if !s.productionDisplayedBatchCurrent(v, b) {
			return nil
		}
		return s.productionBatch(v)
	})
}

func (s *app) renderProductionHistoryTagRecords(p palette, d *productionHistoryDialog, b production.Batch) {
	s.renderProductionBatchTagRecords(p, "production-history", b, func() *production.Batch {
		return s.productionHistoryDetail(d)
	})
}

func (s *app) renderProductionBatchTagRecords(p palette, key string, b production.Batch, currentBatch func() *production.Batch) {
	if len(b.Tags) == 0 {
		return
	}
	var runtime *productionTagRuntime
	if state := s.releaseUnit.state.production; state != nil {
		visible, history := s.visibleProductionTagBatch(state)
		if visible != nil && visible.ID == b.ID && s.productionTagRuntimeCurrent(state, state.tagRuntime, visible, history) {
			runtime = state.tagRuntime
		}
	}
	ui.Column().Key(key+"-tag-records-"+b.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(12)).Label("Tag 记录").Children(func() {
		for _, tag := range slices.Backward(b.Tags) {
			s.renderProductionTagRecord(p, key, b, tag, currentBatch, runtime.status(tag.Name))
		}
	})
}

func (s *app) renderProductionBuildRefresh(p palette, v *productionView, b production.Batch) {
	if len(b.Tags) == 0 || v == nil {
		return
	}
	productionButton("production-refresh-build", "刷新状态", p, false, v.Busy).OnClick(s.productionAction(func() {
		if !(s.productionDisplayedBatchCurrent(v, b)) {
			return
		}

		s.productionRequestFor(v, application.Action{Kind: "production.refresh-build", Payload: map[string]any{"batchId": b.ID}}, "")
		s.productionTagRuntimeFor(b, true)
	}))
}

func (s *app) renderProductionTagRecord(p palette, key string, b production.Batch, tag production.Tag, currentBatch func() *production.Batch, runtimeStatus productionCardStatus) {
	text := productionTagRecordText(b, tag)
	showGenbu := !s.productionGenbuProbeDisabled(b.Target.ServiceID)
	ui.Column().Key(key+"-tag-record-"+b.ID+"-"+tag.Name).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
			timestamp := "时间未知"
			if pushed, err := time.Parse(time.RFC3339Nano, tag.PushedAt); err == nil {
				timestamp = pushed.Local().Format("2006-01-02 15:04")
			}
			ui.Box().Style(style.NoShrink(true), style.MinWidth(0), style.MaxWidth(style.Percent(100))).Label("Tag 推送时间 " + tag.Name).Children(func() {
				label(timestamp, 11, p.muted).Style(style.Wrap(true)).Tooltip("Tag 推送时间 " + timestamp)
			})
			ui.Box().Style(style.NoShrink(true), style.MinWidth(0), style.MaxWidth(style.Percent(100))).Label("Tag 服务与版本 " + tag.Name).Children(func() {
				label(text, 14, p.text).Style(style.FontWeight(550), style.MinWidth(0), style.MinHeight(28), style.Padding(4, 0), style.Wrap(true)).Selectable().Tooltip(text)
			})
			if showGenbu {
				ui.Row().Style(style.NoShrink(true), style.MinWidth(0), style.MaxWidth(style.Percent(100)), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
					buildLabel := productionTagBuildLabel(tag.Status.Build)
					buildBackground, buildForeground := statusBadgeColors(buildLabel, p)
					productionTagRecordBadge(p, buildLabel, productionTagBuildLabel(domain.GenbuUnknown), buildBackground, buildForeground).
						Label("Tag 构建状态 " + tag.Name)
					background, foreground := p.soft, p.muted
					switch runtimeStatus.State {
					case "complete":
						background, foreground = p.greenBg, p.green
					case "warning":
						background, foreground = p.amberBg, p.amber
					}
					productionTagRecordBadge(p, runtimeStatus.Text, "生产状态未知", background, foreground).
						Label("Tag 生产状态 " + tag.Name).Tooltip(runtimeStatus.Tooltip)
				})
			}
			s.renderProductionTagRecordActions(p, key, b, tag, currentBatch, showGenbu)
		})
		if showGenbu && tag.Status.FailureReason != nil {
			label(*tag.Status.FailureReason, 11, p.amber).Style(style.Wrap(true))
		}
	})
}

func (s *app) renderProductionTagRecordActions(p palette, key string, b production.Batch, tag production.Tag, currentBatch func() *production.Batch, showGenbu bool) {
	c := ui.Current()
	text := productionTagRecordText(b, tag)
	tagRecordAction(p, key+"-copy-tag-"+tag.Name, "copy", "复制", false).Label("复制 Tag 记录 " + tag.Name).
		Tooltip("复制 " + text).OnClick(func() {
		if productionTagRecordCurrent(currentBatch(), b, tag) {
			s.copyTextToClipboard(c, text, "Tag 记录已复制")
		}
	})
	if !showGenbu {
		return
	}
	tagRecordAction(p, key+"-build-log-"+tag.Name, "terminal", "构建日志", b.Target.GenbuService == "").
		Description("查看 Tag " + tag.Name + " 的构建日志").OnClick(s.productionAction(func() {
		s.openProductionBuildLog(b, tag, currentBatch)
	}))
	if key == "production" {
		v := s.productionView()
		if s.productionTagRebuildAvailable(v, b) {
			tagRecordAction(p, key+"-rebuild-tag-"+tag.Name, "refresh", productionTagRebuildLabel, v.Busy || !tag.CanRebuild()).
				Description("重新构建 Tag " + tag.Name).OnClick(s.productionAction(func() {
				s.confirmProductionTagRebuild(v, b, tag)
			}))
		}
	}
}

func productionTagRecordBadge(p palette, text, longest string, background, foreground style.Color) ui.Element {
	// Reserve space for the longest status before a query completes.
	const fontSize = 11
	const horizontalPadding = 7
	const border = 1
	width := ui.ShapeText(longest, style.FontSize(fontSize), 0).Width
	badge := ui.Box().Style(style.NoShrink(true), style.Width(width+2*(horizontalPadding+border)), style.Padding(2, horizontalPadding), style.Radius(20), style.BorderWidth(border), style.BorderColor(p.line), style.Background(background), style.Align(style.Center), style.Justify(style.Center))
	badge.Children(func() {
		label(text, fontSize, foreground).Style(style.NoWrap(true))
	})
	return badge
}
