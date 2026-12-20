package application

import (
	"context"
	"errors"

	"silverwing-go/internal/production"
	"silverwing-go/internal/productionbuild"
)

var _ productionbuild.Backend = (*App)(nil)

func (a *App) productionTagService(ctx context.Context) (*production.Service, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client, err := a.genbuClient(ctx)
	if err != nil {
		return nil, err
	}
	service, err := a.productionService()
	if err != nil {
		return nil, err
	}
	service.Genbu = client
	return service, nil
}

func (a *App) PrepareProductionTag(ctx context.Context, req productionbuild.PrepareRequest) (productionbuild.Result, error) {
	s, err := a.productionTagService(ctx)
	if err != nil {
		return productionbuild.Result{}, err
	}
	batch, p, err := s.PrepareTag(ctx, req.BatchID, production.Preview{Target: req.Target})
	var report production.Report
	if p.Target.ServiceID != "" {
		report.Preview = &p
	}
	return productionResult(s, batch, report, true, err)
}

func (a *App) PublishProductionTag(ctx context.Context, req productionbuild.PublishRequest) (productionbuild.Result, error) {
	s, err := a.productionTagService(ctx)
	if err != nil {
		return productionbuild.Result{}, err
	}
	if !req.Confirmed {
		return productionbuild.Result{}, errors.New("请先确认生产发布目标和提交范围")
	}
	batch, err := s.Publish(ctx, req.BatchID, req.Token)
	return productionResult(s, batch, production.Report{}, true, err)
}

// Only the legacy transport needs to decode a partially populated preview.
// Its optional enum fields are not evidence for a fresh build.
func (a *App) productionTagAction(ctx context.Context, action Action) (ActionResult, error) {
	id := textPayload(action, "batchId")
	var result productionbuild.Result
	var err error
	if action.Kind == "production.prepare-tag" {
		var request struct {
			Preview struct{ Target production.Target }
		}
		if err := decodePayload(action.Payload, &request); err != nil {
			return ActionResult{}, err
		}
		result, err = a.PrepareProductionTag(ctx, productionbuild.PrepareRequest{BatchID: id, Target: request.Preview.Target})
	} else {
		result, err = a.PublishProductionTag(ctx, productionbuild.PublishRequest{BatchID: id, Token: textPayload(action, "token"), Confirmed: boolPayload(action, "confirmed")})
	}
	if err != nil && result.Message == "" {
		return ActionResult{}, err
	}
	return ActionResult{Message: result.Message, Data: result.Report}, err
}
