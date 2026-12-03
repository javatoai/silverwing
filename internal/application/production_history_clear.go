package application

import (
	"context"
	"errors"
	"maps"
	"slices"

	"silverwing-go/internal/production"
)

type ProductionHistoryClearResult struct {
	Cleared  []string
	Failures []ProductionHistoryClearFailure
}

type ProductionHistoryClearFailure struct {
	BatchID string
	Reason  string
	Current *production.Batch
}

func (a *App) productionClearHistory(ctx context.Context, action Action) (ActionResult, error) {
	if !boolPayload(action, "confirmed") {
		return ActionResult{}, errors.New("请先确认清空全部发布历史")
	}
	var request struct {
		ExpectedHome string            `json:"expectedHome"`
		RecordTokens map[string]string `json:"recordTokens"`
	}
	if err := decodePayload(action.Payload, &request); err != nil {
		return ActionResult{}, err
	}
	if request.ExpectedHome == "" || request.ExpectedHome != a.Paths.Home {
		return ActionResult{}, errors.New("数据目录已切换，请重新确认清空范围")
	}
	if len(request.RecordTokens) == 0 {
		return ActionResult{}, errors.New("没有已确认的发布历史")
	}

	service := production.New(a.Paths, nil, nil, nil)
	var report ProductionHistoryClearResult
	for _, id := range slices.Sorted(maps.Keys(request.RecordTokens)) {
		err := service.Delete(ctx, id, request.RecordTokens[id])
		if err == nil {
			report.Cleared = append(report.Cleared, id)
			continue
		}
		failure := ProductionHistoryClearFailure{BatchID: id, Reason: err.Error()}
		if ctx.Err() == nil {
			if current, loadErr := service.Store.Load(id); loadErr == nil {
				failure.Current = &current
			}
		}
		report.Failures = append(report.Failures, failure)
	}
	return ActionResult{Data: report}, nil
}
