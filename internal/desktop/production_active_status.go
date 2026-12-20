package desktop

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
)

const productionObservationLifetime = 2 * time.Minute

type productionRuntimeObservation struct {
	target production.Target
	scope  productionReadScope
	result application.TaskServicePodsResult
	at     time.Time
}

func (state *productionUIState) rememberProductionRuntime(target production.Target, scope productionReadScope, result application.TaskServicePodsResult) {
	at, err := time.Parse(time.RFC3339Nano, result.FetchedAt)
	if err != nil || result.ServiceID != target.ServiceID || result.GenbuServiceName != target.GenbuService || result.Environment != "prod" {
		return
	}
	if state.runtimeObservations == nil {
		state.runtimeObservations = make(map[string]productionRuntimeObservation)
	}
	current := state.runtimeObservations[target.ServiceID]
	if current.target == target && current.scope.connection == scope.connection && at.Before(current.at) {
		return
	}
	state.runtimeObservations[target.ServiceID] = productionRuntimeObservation{target: target, scope: scope, result: result, at: at}
}

func (s *app) activeProductionObservation(state *productionUIState, batch production.Batch, now time.Time) productionRuntimeObservation {
	observed, ok := state.runtimeObservations[batch.Target.ServiceID]
	if ok && observed.target == batch.Target && !observed.at.After(now) &&
		now.Before(observed.at.Add(productionObservationLifetime)) && observed.scope.current(s, state) {
		return observed
	}
	return productionRuntimeObservation{}
}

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
			summary.activity = "自动推送已停止"
		}
	}
	tag, found := latestPushedProductionTag(b)
	if !found {
		summary.tooltip = "尚无已推送 Tag"
		return summary
	}
	summary.tag, summary.build, summary.online = tag.Name, productionTagBuildLabel(tag.Status.Build), "生产待查"
	if summary.build == "构建状态待查询" {
		summary.build = "构建待查"
	}
	if stamp := tag.Status.CheckedAt; stamp != nil {
		if at, err := time.Parse(time.RFC3339Nano, *stamp); err == nil {
			summary.tooltip = "构建状态查询于 " + at.Local().Format("2006-01-02 15:04:05")
			switch {
			case !now.Before(at) && now.Before(at.Add(productionObservationLifetime)):
				summary.expiry = at.Add(productionObservationLifetime)
			case tag.Status.Build != "" && tag.Status.Build != domain.GenbuUnknown:
				summary.build = "上次" + summary.build
			}
		}
	}
	if observed := s.activeProductionObservation(state, b, now); !observed.at.IsZero() {
		status := productionTagPodStatus(observed.result, tag.Name)
		summary.online = status.Text
		if summary.online == "生产状态未知" {
			summary.online = "生产未知"
		}
		summary.tooltip = strings.TrimSpace(summary.tooltip + "\n" + status.Tooltip)
		expiry := observed.at.Add(productionObservationLifetime)
		if summary.expiry.IsZero() || expiry.Before(summary.expiry) {
			summary.expiry = expiry
		}
	}
	return summary
}

type productionActiveStatusTarget struct {
	batch production.Batch
	pods  application.Action
}

type productionActiveStatusResult struct {
	target  productionActiveStatusTarget
	build   *production.Batch
	pods    *application.TaskServicePodsResult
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
		if batch == nil || batch.Ended || batch.Target.GenbuService == "" {
			continue
		}
		if _, ok := latestPushedProductionTag(*batch); !ok {
			continue
		}
		if view := state.views[productionKey(batch.Target.Selection)]; view != nil && view.Busy {
			continue
		}
		if action, ok := s.productionReadPodsAction(batch.Target.ServiceID, batch.Target.GenbuService, "service.runtime.pods"); ok {
			targets = append(targets, productionActiveStatusTarget{batch: *batch, pods: action})
		}
	}
	if len(targets) == 0 {
		state.activeStatusMessage = "暂无可刷新的已推送 Tag，正在操作的批次已跳过。"
		return
	}
	state.activeStatusMessage = ""
	s.runProductionBackground(state, scope.connection, &state.activeStatusRead, func(ctx context.Context, backend application.Backend) (application.ActionResult, error) {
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
			if row.pods != nil {
				state.rememberProductionRuntime(batch.Target, scope, *row.pods)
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
			row.failure = "构建状态读取未确认"
		}
	} else {
		row.failure = "构建状态读取失败"
	}
	reply, err := backend.Dispatch(ctx, target.pods)
	pods, err := genbuReadData[application.TaskServicePodsResult](reply, err)
	if err != nil || pods.ServiceID != b.Target.ServiceID || pods.GenbuServiceName != b.Target.GenbuService || pods.Environment != "prod" {
		row.failure = strings.Trim(strings.Join([]string{row.failure, "Pod 状态读取失败"}, " · "), " ·")
	} else {
		row.pods = &pods
	}
	return row
}
