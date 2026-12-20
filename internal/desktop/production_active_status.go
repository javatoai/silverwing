package desktop

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/application"

	"silverwing-go/internal/production"
)

const productionObservationLifetime = 2 * time.Minute

func latestPushedProductionTag(b production.Batch) (production.Tag, bool) {
	for _, tag := range slices.Backward(b.Tags) {
		if tag.Name != "" && tag.Commit != "" && tag.PushedAt != "" {
			return tag, true
		}
	}
	return production.Tag{}, false
}

type productionActiveTagSummary struct {
	tag, pending, build, online, tooltip, activity string
	expiry                                         time.Time
}

func (s *app) productionActiveTagSummary(state *productionUIState, b production.Batch, now time.Time) productionActiveTagSummary {
	var summary productionActiveTagSummary
	view := state.views[productionKey(b.Target.Selection)]
	if pending := s.productionActivePendingTag(view, b); pending != nil {
		summary.pending = pending.name + " 待确认推送"
	}
	if view != nil && view.BatchID == b.ID {
		if s.productionProgressCurrent(state, view, view.request) && view.ActiveAction == "production.publish" {
			summary.activity = "正在推送 Tag"
			if view.request.build != nil {
				if created := view.request.build.CreatedTag(); created != "" {
					summary.pending = created + " 待确认推送"
				}
			}
		} else if view.buildContinuationRevoked == b.ID && view.Error == "" {
			summary.activity = "本次发版已停止"
		}
	}
	tag, found := latestPushedProductionTag(b)
	if !found {
		summary.tooltip = "尚无已推送 Tag"
		return summary
	}
	summary.tag, summary.build, summary.online = tag.Name, productionPushLabel(tag), tag.Commit[:min(10, len(tag.Commit))]
	return summary
}

type productionActiveStatusTarget struct {
	batch production.Batch
}

type productionActiveStatusResult struct {
	target  productionActiveStatusTarget
	build   *production.Batch
	failure string
}

func (state *productionUIState) cancelActiveProductionStatusRead() {
	if request := state.activeStatusRead; request != nil {
		request.cancel()
		state.activeStatusRead = nil
	}
}

func (s *app) refreshActiveProductionStatuses(state *productionUIState, entries []productionActiveService) {
	scope := s.productionReadScope()
	if state.activeStatusRead != nil || !scope.current(s, state) {
		return
	}
	var targets []productionActiveStatusTarget
	for _, entry := range entries {
		batch := state.findBatch(entry.Selection, entry.BatchID)
		if batch == nil || batch.Ended {
			continue
		}
		if _, ok := latestPushedProductionTag(*batch); !ok {
			continue
		}
		if view := state.views[productionKey(batch.Target.Selection)]; view != nil && view.Busy {
			continue
		}
		targets = append(targets, productionActiveStatusTarget{batch: *batch})
	}
	if len(targets) == 0 {
		state.activeStatusMessage = "暂无可刷新的已推送 Tag，正在操作的批次已跳过。"
		return
	}
	state.activeStatusMessage = ""
	s.runProductionBackground(state, context.Background(), &state.activeStatusRead, func(ctx context.Context, backend application.Backend) (application.ActionResult, error) {
		ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		results := make([]productionActiveStatusResult, 0, len(targets))
		for _, target := range targets {
			row := readProductionActiveStatus(ctx, backend, target)
			results = append(results, row)
		}
		return application.ActionResult{Data: results}, nil
	}, func(reply application.ActionResult, _ error) {
		if !scope.current(s, state) {
			return
		}
		results, _ := reply.Data.([]productionActiveStatusResult)
		var failures []string
		refreshed := 0
		for _, row := range results {
			batch := state.findBatch(row.target.batch.Target.Selection, row.target.batch.ID)
			if batch == nil || batch.Ended || batch.Target != row.target.batch.Target {
				continue
			}
			if row.build != nil {
				state.mergeBatch(*row.build)
			}
			if row.failure != "" {
				failures = append(failures, batch.Target.ServiceName+" · "+row.failure)
			} else {
				refreshed++
			}
		}
		state.activeStatusMessage = fmt.Sprintf("已刷新 %d 项", refreshed)
		if len(failures) != 0 {
			state.activeStatusMessage += "\n" + strings.Join(failures, "\n")
		}
	})
}

func readProductionActiveStatus(ctx context.Context, backend application.Backend, target productionActiveStatusTarget) productionActiveStatusResult {
	b := target.batch
	row := productionActiveStatusResult{target: target}
	if ctx.Err() != nil {
		row.failure = "状态读取已超时"
		return row
	}
	build, err := backend.Dispatch(ctx, application.Action{Kind: "production.refresh-build", ServiceID: b.Target.ServiceID,
		Payload: map[string]any{"batchId": b.ID}})
	report, decodeErr := decodeProductionReport(build.Data)
	if err == nil && decodeErr == nil && report.Batch != nil && report.Batch.ID == b.ID && report.Batch.Target == b.Target {
		row.build = report.Batch
		if tag, ok := latestPushedProductionTag(*report.Batch); ok && tag.Status.FailureReason != nil && *tag.Status.FailureReason != "" {
			row.failure = "Git Tag读取未确认"
		}
	} else {
		row.failure = "Git Tag读取失败"
	}
	return row
}
