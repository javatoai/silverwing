package desktop

import (
	"context"

	"silverwing-go/internal/application"
)

// The slot belongs to the UI thread. These requests run independently of the
// selected batch's foreground operation, but drain with the production page.
func (s *app) dispatchProductionBackground(state *productionUIState, parent context.Context, slot **productionWorker, action application.Action, apply func(application.ActionResult, error)) {
	s.runProductionBackground(state, parent, slot, func(ctx context.Context, backend application.Backend) (application.ActionResult, error) {
		return backend.Dispatch(ctx, action)
	}, apply)
}

func (s *app) runProductionBackground(state *productionUIState, parent context.Context, slot **productionWorker,
	work func(context.Context, application.Backend) (application.ActionResult, error), apply func(application.ActionResult, error)) {
	window := state.window
	if s.win != nil {
		window = s.win
	}
	backend := s.backend
	if *slot != nil || parent.Err() != nil || backend == nil || window == nil || window.IsDestroyed() {
		return
	}
	worker := state.beginWorker(parent)
	if worker == nil {
		return
	}
	ctx := worker.lease.Context()
	*slot = worker
	s.publishProductionPresentation()
	go func() {
		defer worker.complete()
		result, err := work(ctx, backend)
		if ctx.Err() != nil || window.IsDestroyed() {
			return
		}
		delivered := make(chan struct{})
		s.postDesktop(window, func() {
			defer close(delivered)
			defer s.publishProductionPresentation()
			if ctx.Err() != nil || *slot != worker || s.releaseUnit.state.production != state {
				return
			}
			*slot = nil
			apply(result, err)
			window.Invalidate()
		})
		select {
		case <-delivered:
		case <-ctx.Done():
		}
	}()
}
