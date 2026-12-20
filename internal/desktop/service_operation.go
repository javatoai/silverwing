package desktop

import (
	"context"

	"silverwing-go/internal/application"
)

// Older hosts and extensions can still implement only Backend.Dispatch.
func executeServiceOperation(ctx context.Context, backend application.Backend, action application.Action) (application.ActionResult, error) {
	if err := ctx.Err(); err != nil {
		return application.ActionResult{}, err
	}
	if reader, ok := backend.(application.ServiceReader); ok {
		if result, err, handled := application.ExecuteServiceRead(ctx, reader, action); handled {
			return result, err
		}
	}
	if operator, ok := backend.(application.UATService); ok {
		if result, err, handled := application.ExecuteUATAction(ctx, operator, action); handled {
			return result, err
		}
	}
	if batch, ok := backend.(application.UATBatchReleaser); ok && (action.Kind == "tag.history.uat-batch-preview" || action.Kind == "tag.history.uat-batch-submit") {
		return application.ExecuteUATBatchAction(ctx, batch, action)
	}
	return backend.Dispatch(ctx, action)
}
