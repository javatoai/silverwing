package desktop

import (
	"context"

	"silverwing-go/internal/application"
)

// The slot belongs to the UI thread. These requests run independently of the
// selected batch's foreground operation, but drain with the production page.
func (s *app) dispatchProductionBackground(state *productionUIState, parent context.Context, slot **productionWorker, action application.Action, apply func(application.ActionResult, error)) {
	window := state.window
	if s.win != nil {
		window = s.win
	}
	backend := s.backend
	if *slot != nil || parent.Err() != nil || backend == nil || window == nil || window.IsDestroyed() {
		return
	}
	state.mu.Lock()
	if state.closed {
		state.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	worker := &productionWorker{cancel: cancel, done: make(chan struct{})}
	state.workers[worker] = struct{}{}
	state.mu.Unlock()
	*slot = worker
	s.publishProductionPresentation()
	go func() {
		defer func() {
			cancel()
			state.mu.Lock()
			delete(state.workers, worker)
			close(worker.done)
			state.mu.Unlock()
		}()
		result, err := backend.Dispatch(ctx, action)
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
