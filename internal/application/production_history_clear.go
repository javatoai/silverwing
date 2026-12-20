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

func (a *App) localProductionHistoryService() *production.Service {
	service := production.New(a.Paths, nil, nil, nil)
	service.BeforeBatchDelete = a.preserveProductionReceipts
	return service
}

func (a *App) productionClearHistory(ctx context.Context, action Action) (ActionResult, error) {
	if !boolPayload(action, "confirmed") {
		return ActionResult{}, errors.New("请先确认清空全部发布历史")
	}
	var request struct {
		ExpectedHome       string            `json:"expectedHome"`
		RecordTokens       map[string]string `json:"recordTokens"`
		OldReleaseServices map[string]string `json:"oldReleaseServices"`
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
	for id, serviceID := range request.OldReleaseServices {
		if request.RecordTokens[id] == "" || serviceID == "" {
			return ActionResult{}, errors.New("旧发布批次的确认范围不完整，请重新确认")
		}
	}

	service := a.localProductionHistoryService()
	var report ProductionHistoryClearResult
	for _, id := range slices.Sorted(maps.Keys(request.RecordTokens)) {
		// Older callers only confirm ended history. Clearing an active record
		// additionally requires the service shown in the old-release preview.
		var err error
		if serviceID, old := request.OldReleaseServices[id]; old {
			err = service.ClearOldHistoryRecord(ctx, id, serviceID, request.RecordTokens[id])
		} else {
			err = service.Delete(ctx, id, request.RecordTokens[id])
		}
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
