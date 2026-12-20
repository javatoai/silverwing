package desktop

import (
	"context"
	"slices"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type productionDeliveryInbox struct {
	open    *ui.Signal[bool]
	scope   productionReadScope
	request *productionWorker
	tags    []application.ProductionDeliveryPendingTag
	message string
	failure string
}

func (state *productionUIState) closeProductionDeliveryInbox() {
	if inbox := state.deliveryInbox; inbox != nil {
		if inbox.request != nil {
			inbox.request.cancel()
		}
		state.deliveryInbox = nil
	}
}

func (s *app) openProductionDeliveryInbox(state *productionUIState) {
	if state.deliveryInbox != nil || s.confirmationDialog != nil {
		return
	}
	inbox := &productionDeliveryInbox{open: ui.NewSignal(true), scope: s.productionReadScope()}
	if !inbox.scope.current(s, state) {
		return
	}
	state.deliveryInbox = inbox
	s.updateProductionDeliveryInbox(state, inbox, "")
}

func (s *app) updateProductionDeliveryInbox(state *productionUIState, inbox *productionDeliveryInbox, batchID string) {
	backend, ok := s.backend.(productionDeliveryBackend)
	if !ok || state.deliveryInbox != inbox || inbox.request != nil || !inbox.scope.current(s, state) {
		return
	}
	if batchID != "" && !slices.ContainsFunc(inbox.tags, func(tag application.ProductionDeliveryPendingTag) bool {
		return tag.BatchID == batchID && !tag.ManualOnly
	}) {
		return
	}
	inbox.failure, inbox.message = "", ""
	s.runProductionBackground(state, inbox.scope.connection, &inbox.request, func(ctx context.Context, _ application.Backend) (application.ActionResult, error) {
		message := ""
		if batchID != "" {
			status, err := backend.ReconcileProductionDelivery(ctx, inbox.scope.home, batchID)
			if err != nil {
				return application.ActionResult{}, err
			}
			message = status.Message
		}
		status, err := backend.ProductionDeliveryPending(ctx, inbox.scope.home, "")
		if message == "" {
			message = status.Message
		}
		return application.ActionResult{Data: status, Message: message}, err
	}, func(reply application.ActionResult, err error) {
		if state.deliveryInbox != inbox || !inbox.scope.current(s, state) {
			return
		}
		if err != nil {
			inbox.failure, inbox.message = err.Error(), reply.Message
			return
		}
		if status, ok := reply.Data.(application.ProductionDeliveryStatus); ok {
			inbox.tags, inbox.message = status.Tags, reply.Message
		}
		if review := state.deliveryReview; batchID != "" && review != nil && review.key.batchID == batchID {
			s.readProductionDelivery(state, review, false)
		}
	})
}

func (s *app) renderProductionDeliveryInbox(p palette, state *productionUIState) {
	changed := s.productionPresentationState().changed
	ui.DynamicOn(func() *productionDeliveryInbox {
		changed.Get()
		if inbox := state.deliveryInbox; inbox != nil && inbox.scope.current(s, state) {
			return inbox
		}
		return nil
	}, func(inbox *productionDeliveryInbox) {
		if inbox == nil {
			return
		}
		closeInbox := s.productionAction(state.closeProductionDeliveryInbox)
		ui.Watch(inbox.open.Get, func(open, wasOpen bool) {
			if !open && wasOpen {
				closeInbox()
			}
		})
		ui.DialogBase(inbox.open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Align(style.Center), style.Justify(style.Center), style.Padding(12), style.Background(style.RGBA(0, 0, 0, .16)))
			panel.Key("production-delivery-inbox").Label("待补记的交付记录").
				Style(style.Width(540), style.MaxWidth(style.Percent(100)), style.MaxHeight(style.Percent(88)), style.MinHeight(0),
					style.Padding(16), style.Gap(10), style.Background(p.surface), style.Radius(12)).
				Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
						label("待补记的交付记录", 16, p.text).Style(style.Grow(1), style.FontWeight(600))
						iconButton("production-delivery-inbox-close", "close", "关闭", p).AutoFocus().OnClick(closeInbox)
					})
					ui.Dynamic(func() {
						changed.Get()
						switch {
						case inbox.request != nil:
							label("正在核对本地交付记录…", 12, p.muted)
						case inbox.failure != "":
							label(inbox.failure, 12, p.danger).Style(style.Wrap(true)).Selectable()
						case len(inbox.tags) == 0:
							label("暂无待补记的交付记录。", 12, p.muted)
						}
						if inbox.message != "" {
							label(inbox.message, 12, p.muted).Style(style.Wrap(true)).Selectable()
						}
					})
					ui.ScrollView().Style(style.Width(style.Fill), style.MinHeight(0), style.MaxHeight(style.Percent(65)), style.Gap(10)).Children(func() {
						ui.Dynamic(func() {
							changed.Get()
							tagGroups := make(map[string][]application.ProductionDeliveryPendingTag)
							var order []string
							for _, tag := range inbox.tags {
								if _, ok := tagGroups[tag.BatchID]; !ok {
									order = append(order, tag.BatchID)
								}
								tagGroups[tag.BatchID] = append(tagGroups[tag.BatchID], tag)
							}
							for _, id := range order {
								tags := tagGroups[id]
								productionCard(p, "production-delivery-batch-"+id, firstNonEmpty(tags[0].ServiceName, id), productionCardStatus{},
									func() { renderProductionDeliveryEntries(p, tags) }, func() {
										if slices.ContainsFunc(tags, func(tag application.ProductionDeliveryPendingTag) bool { return !tag.ManualOnly }) {
											productionButton("production-delivery-reconcile-"+id, "重试补记", p, false, inbox.request != nil).
												OnClick(s.productionAction(func() { s.updateProductionDeliveryInbox(state, inbox, id) }))
										}
									})
							}
						})
					})
					ui.Button("刷新待补记记录").Disabled(func() bool { changed.Get(); return inbox.request != nil }).
						OnClick(s.productionAction(func() { s.updateProductionDeliveryInbox(state, inbox, "") }))
				})
		})
	})
}
