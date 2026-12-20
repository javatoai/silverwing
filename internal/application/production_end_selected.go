package application

import (
	"context"
	"errors"

	"silverwing-go/internal/production"
)

func (a *App) endSelectedProductionBatches(ctx context.Context, action Action) (ActionResult, error) {
	if !boolPayload(action, "confirmed") || textPayload(action, "expectedHome") != a.Paths.Home {
		return ActionResult{}, errors.New("请核对数据目录和所选批次后再确认结束")
	}
	var request struct {
		Selection []production.BatchEndSelection `json:"selection"`
	}
	if err := decodePayload(action.Payload, &request); err != nil {
		return ActionResult{}, err
	}
	service := production.New(a.Paths, nil, nil, nil)
	rows, err := service.EndSelected(ctx, request.Selection)
	return ActionResult{Data: rows}, err
}
