package desktop

import (
	"context"
	"slices"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type productionDeliveryBackend interface {
	ProductionDeliveryPending(context.Context, string, string) (application.ProductionDeliveryStatus, error)
	ReconcileProductionDelivery(context.Context, string, string) (application.ProductionDeliveryStatus, error)
}

type productionDeliveryKey struct {
	home, profile, config, batchID, tag, pushedAt string
	target                                        production.Target
	history                                       *productionHistoryDialog
}

type productionDeliveryReview struct {
	key     productionDeliveryKey
	request *productionWorker
	status  application.ProductionDeliveryStatus
	failure string
}

func (s *app) visibleProductionDelivery(state *productionUIState) productionDeliveryKey {
	if _, ok := s.backend.(productionDeliveryBackend); !ok {
		return productionDeliveryKey{}
	}
	batch, history := s.visibleProductionTagBatch(state)
	if batch == nil {
		return productionDeliveryKey{}
	}
	tag, ok := latestPushedProductionTag(*batch)
	if !ok {
		return productionDeliveryKey{}
	}
	return productionDeliveryKey{
		home: s.snapshot.Home, profile: s.snapshot.ProfileID, config: state.configScope,
		batchID: batch.ID, tag: tag.Name, pushedAt: tag.PushedAt, target: batch.Target, history: history,
	}
}

func (state *productionUIState) closeProductionDeliveryReview() {
	if review := state.deliveryReview; review != nil {
		if review.request != nil {
			review.request.cancel()
		}
		state.deliveryReview = nil
	}
}

func (s *app) observeProductionDeliveryNavigation(state *productionUIState) {
	if review := state.deliveryReview; review != nil && review.key != s.visibleProductionDelivery(state) {
		state.closeProductionDeliveryReview()
	}
}

func (s *app) watchProductionDelivery(state *productionUIState) {
	changed := s.productionPresentationState().changed
	ui.Watch(func() productionDeliveryKey {
		changed.Get()
		return s.visibleProductionDelivery(state)
	}, func(key, _ productionDeliveryKey) {
		s.observeProductionDeliveryNavigation(state)
		if key.batchID != "" && state.deliveryReview == nil {
			review := &productionDeliveryReview{key: key}
			state.deliveryReview = review
			s.readProductionDelivery(state, review, false)
		}
	})
}

func (s *app) readProductionDelivery(state *productionUIState, review *productionDeliveryReview, retry bool) {
	backend, ok := s.backend.(productionDeliveryBackend)
	key := review.key
	if !ok || state.deliveryReview != review || review.request != nil || key != s.visibleProductionDelivery(state) {
		return
	}
	if retry && !canRetryProductionDelivery(review.status) && review.failure == "" {
		return
	}
	review.failure = ""
	read := backend.ProductionDeliveryPending
	if retry {
		read = backend.ReconcileProductionDelivery
	}
	s.runProductionBackground(state, context.Background(), &review.request,
		func(ctx context.Context, _ application.Backend) (application.ActionResult, error) {
			status, err := read(ctx, key.home, key.batchID)
			return application.ActionResult{Data: status}, err
		}, func(reply application.ActionResult, err error) {
			if state.deliveryReview != review || key != s.visibleProductionDelivery(state) {
				return
			}
			if err != nil {
				review.failure = err.Error()
			} else {
				review.status, _ = reply.Data.(application.ProductionDeliveryStatus)
			}
		})
}

func (s *app) renderProductionDeliveryStatus(p palette, state *productionUIState, b production.Batch) {
	review := state.deliveryReview
	if review == nil || review.key.batchID != b.ID || review.key.target != b.Target ||
		review.key != s.visibleProductionDelivery(state) {
		return
	}
	if !review.status.Pending && review.status.Message == "" && review.failure == "" {
		return
	}
	productionCard(p, "production-delivery-status", "生产 Tag 交付记录", productionCardStatus{}, func() {
		if review.failure != "" {
			label(review.failure, 12, p.danger).Style(style.Wrap(true)).Selectable()
		}
		if message := review.status.Message; message != "" {
			label(message, 12, p.muted).Style(style.Wrap(true))
		}
		renderProductionDeliveryEntries(p, review.status.Tags)
	}, func() {
		if canRetryProductionDelivery(review.status) || review.failure != "" {
			caption := "重试补记进展"
			if review.request != nil {
				caption = "正在核对本地记录…"
			}
			productionButton("production-delivery-reconcile", caption, p, false, review.request != nil).
				OnClick(s.productionAction(func() { s.readProductionDelivery(state, review, true) }))
		}
	})
}

func canRetryProductionDelivery(status application.ProductionDeliveryStatus) bool {
	return status.Pending && (len(status.Tags) == 0 || slices.ContainsFunc(status.Tags, func(tag application.ProductionDeliveryPendingTag) bool {
		return !tag.ManualOnly
	}))
}

func renderProductionDeliveryEntries(p palette, tags []application.ProductionDeliveryPendingTag) {
	for _, tag := range tags {
		label(tag.Tag+" · "+tag.Reason, 12, p.amber).Style(style.Wrap(true)).Selectable()
		if tag.Evidence != "" {
			label(tag.Evidence, 12, p.muted).Style(style.Wrap(true)).Selectable()
		}
		for _, path := range tag.Paths {
			label(path, 12, p.muted).Style(style.Wrap(true)).Selectable()
		}
	}
}

func (s *app) visibleProductionTagBatch(state *productionUIState) (*production.Batch, *productionHistoryDialog) {
	if s.releaseUnit.state.production != state || s.page != "production" || !s.productionAvailable() ||
		state.loadedHome != s.snapshot.Home || state.configScope != s.currentProductionScope() {
		return nil, nil
	}
	if history := state.historyDialog; s.productionHistoryCurrent(history) {
		return s.productionHistoryDetail(history), history
	}
	if b := s.productionBatch(state.views[state.selected]); b != nil && !b.Ended {
		return b, nil
	}
	return nil, nil
}
