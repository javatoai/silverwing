package desktop

import (
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/application"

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

func (s *app) productionCopyableCreatedTag(v *productionView, b production.Batch) string {
	if v == nil || v.request == nil ||
		!s.productionProgressCurrent(s.releaseUnit.state.production, v, v.request) || !s.productionDisplayedBatchCurrent(v, b) {
		return ""
	}
	if v.request.build != nil {
		return v.request.build.CreatedTag()
	}
	return v.request.createdTag
}

type productionPendingTag struct {
	name     string
	copyable bool
}

func (s *app) productionActivePendingTag(v *productionView, b production.Batch) *productionPendingTag {
	if name := s.productionCopyableCreatedTag(v, b); name != "" {
		return &productionPendingTag{name: name, copyable: true}
	}
	if i := b.Intent; i != nil && i.Kind == "tag" && i.Step == "tag-push" && i.Tag != "" {
		return &productionPendingTag{name: i.Tag}
	}
	return nil
}

func (s *app) renderProductionTagRecords(p palette, v *productionView, getBatch func() *production.Batch) {
	type recordKey struct {
		batchID string
		target  production.Target
		name    string
	}
	keys := func() []recordKey {
		b := getBatch()
		if b == nil {
			return nil
		}
		pending := s.productionActivePendingTag(v, *b)
		keys := make([]recordKey, 0, len(b.Tags)+1)
		if pending != nil {
			keys = append(keys, recordKey{b.ID, b.Target, pending.name})
		}
		for _, tag := range slices.Backward(b.Tags) {
			if pending == nil || pending.name != tag.Name {
				keys = append(keys, recordKey{b.ID, b.Target, tag.Name})
			}
		}
		return keys
	}
	ui.Show(func() bool { return len(keys()) != 0 }, func() {
		ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(12)).Label("Tag 记录").Children(func() {
			// Match on the version string so receiving the saved record keeps
			// the same row, including any pointer press or keyboard focus.
			ui.For(keys, func(key recordKey) recordKey { return key }, func(key recordKey) {
				name := key.name
				original := production.Batch{ID: key.batchID, Target: key.target}
				currentBatch := func() *production.Batch {
					if !s.productionDisplayedBatchCurrent(v, original) {
						return nil
					}
					return s.productionBatch(v)
				}
				s.renderProductionTagRow(p, "production", name, func() productionTagRow {
					b := getBatch()
					if b == nil || b.ID != original.ID || b.Target != original.Target {
						return productionTagRow{}
					}
					for _, tag := range slices.Backward(b.Tags) {
						if tag.Name == name {
							return productionTagRow{batch: *b, tag: tag}
						}
					}
					if pending := s.productionActivePendingTag(v, *b); pending != nil && pending.name == name {
						return productionTagRow{batch: *b, tag: production.Tag{Name: name}, pending: pending}
					}
					return productionTagRow{}
				}, currentBatch)
			})
		})
	})
}

func (s *app) renderProductionHistoryTagRecords(p palette, d *productionHistoryDialog, b production.Batch) {
	if len(b.Tags) == 0 {
		return
	}
	ui.Column().Key("production-history-tag-records-"+b.ID).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(12)).Label("Tag 记录").Children(func() {
		for _, tag := range slices.Backward(b.Tags) {
			s.renderProductionTagRecord(p, "production-history", b, tag, func() *production.Batch {
				return s.productionHistoryDetail(d)
			}, productionCardStatus{})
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
	}))
}

type productionTagRow struct {
	batch   production.Batch
	tag     production.Tag
	runtime productionCardStatus
	pending *productionPendingTag
}

func (s *app) renderProductionTagRecord(p palette, key string, b production.Batch, tag production.Tag, currentBatch func() *production.Batch, runtimeStatus productionCardStatus) {
	s.renderProductionTagRow(p, key, tag.Name, func() productionTagRow {
		return productionTagRow{batch: b, tag: tag, runtime: runtimeStatus}
	}, currentBatch)
}

func (s *app) renderProductionTagRow(p palette, key, name string, getRow func() productionTagRow, currentBatch func() *production.Batch) {
	text := func() string {
		row := getRow()
		return productionTagRecordText(row.batch, row.tag)
	}
	c := ui.Current()
	ui.Column().Key(key+"-tag-record-"+name).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.NoShrink(true), style.MinWidth(0), style.MaxWidth(style.Percent(100))).Label("Tag 服务与版本 " + name).Children(func() {
				ui.Text(text).Style(style.FontSize(14), style.TextColor(p.text), style.FontWeight(550), style.MinWidth(0), style.MinHeight(28), style.Padding(4, 0), style.Wrap(true)).Selectable().Tooltip(text)
			})
			ui.Show(func() bool {
				row := getRow()
				return row.tag.Name != "" && (row.pending == nil || row.pending.copyable)
			}, func() {
				tagRecordAction(p, key+"-copy-tag-"+name, "copy", "复制", false).Label("复制 Tag 记录 " + name).
					Tooltip(func() string { return "复制 " + text() }).OnClick(func() {
					row, current := getRow(), currentBatch()
					if current != nil && (row.pending != nil && row.pending.copyable ||
						row.pending == nil && productionTagRecordCurrent(current, row.batch, row.tag)) {
						s.copyTextToClipboard(c, productionTagRecordText(row.batch, row.tag), "Tag 记录已复制")
					}
				})
			})
			ui.Dynamic(func() {
				row := getRow()
				if row.tag.Name == "" {
					return
				}
				if row.pending != nil {
					if !row.pending.copyable {
						label("推送待核对", 12, p.amber).Style(style.Wrap(true))
					}
					return
				}
				b, tag := row.batch, row.tag
				timestamp := "时间未知"
				if pushed, err := time.Parse(time.RFC3339Nano, tag.PushedAt); err == nil {
					timestamp = pushed.Local().Format("2006-01-02 15:04")
				}
				ui.Box().Style(style.NoShrink(true), style.MinWidth(0), style.MaxWidth(style.Percent(100))).Label("Tag 推送时间 " + name).Children(func() {
					label(timestamp, 11, p.muted).Style(style.Wrap(true)).Tooltip("Tag 推送时间 " + timestamp)
				})
				if s.productionServiceDisabled(b.Target.ServiceID) {
					return
				}
				ui.Box().Label("Tag 推送状态 " + name).Children(func() { label(productionPushLabel(tag), 11, p.muted).Tooltip(tag.Commit) })

			})
		})
		ui.Dynamic(func() {
			row := getRow()
			if row.pending == nil && row.tag.Status.FailureReason != nil && !s.productionServiceDisabled(row.batch.Target.ServiceID) {
				label(*row.tag.Status.FailureReason, 11, p.amber).Style(style.Wrap(true))
			}
		})
	})
}

func productionTagRecordCurrent(current *production.Batch, b production.Batch, tag production.Tag) bool {
	if current == nil || current.ID != b.ID || current.Target != b.Target {
		return false
	}
	return slices.ContainsFunc(current.Tags, func(item production.Tag) bool {
		return item.Name == tag.Name && item.Commit == tag.Commit && item.Object == tag.Object
	})
}

func productionPushLabel(t production.Tag) string {
	if t.Status.ObservationFailed() {
		return "Tag 待核对"
	}
	if t.PushedAt == "" {
		return "未确认推送"
	}
	return "已推送"
}
