package desktop

import (
	"context"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
	"silverwing-go/internal/productionbuild"
)

// Older hosts may expose only Dispatch. The installed application implements
// the typed interface directly and never serializes a view's preview.
type legacyProductionTags struct{ application.Backend }

func (b legacyProductionTags) PrepareProductionTag(ctx context.Context, r productionbuild.PrepareRequest) (productionbuild.Result, error) {
	return b.call(ctx, application.Action{Kind: "production.prepare-tag", ServiceID: r.Target.ServiceID,
		Payload: map[string]any{"batchId": r.BatchID, "preview": production.Preview{Target: r.Target}}})
}

func (b legacyProductionTags) PublishProductionTag(ctx context.Context, r productionbuild.PublishRequest) (productionbuild.Result, error) {
	return b.call(ctx, application.Action{Kind: "production.publish", Payload: map[string]any{"batchId": r.BatchID, "token": r.Token, "confirmed": r.Confirmed}})
}

func (b legacyProductionTags) call(ctx context.Context, action application.Action) (productionbuild.Result, error) {
	reply, err := b.Dispatch(ctx, action)
	report, decodeErr := decodeProductionReport(reply.Data)
	if err == nil && reply.Data != nil {
		err = decodeErr
	}
	return productionbuild.Result{Message: reply.Message, Report: report}, err
}

func (s *app) productionBuildScope(v *productionView) productionbuild.Scope {
	return productionbuild.Scope{Selection: v.Selection, BatchID: v.BatchID, Branch: v.Branch, Preview: v.Preview,
		Generation: v.Generation, Home: s.snapshot.Home, ConfigScope: s.currentProductionScope()}
}

func (s *app) publishProductionTag(v *productionView, b production.Batch) {
	if !s.productionDisplayedBatchCurrent(v, b) || v.Busy || v.PreparationInvalid {
		return
	}
	if req := productionbuild.Publication(v.Preview, b, s.productionBatch(v)); req != nil {
		s.startProductionBuild(v, false, req)
	}
}

func (s *app) startProductionBuild(v *productionView, auto bool, publish *productionbuild.PublishRequest) {
	if v == nil || v.Busy || s.backend == nil || !s.productionAvailable() || s.productionServiceDisabled(v.Selection.ServiceID) {
		return
	}
	batch := s.productionBatch(v)
	if batch == nil || batch.Ended || !s.productionDisplayedBatchCurrent(v, *batch) {
		return
	}
	state := s.ensureProduction()
	window := state.window
	if s.win != nil {
		window = s.win
	}
	if window == nil || window.IsDestroyed() {
		return
	}
	worker := state.beginWorker(context.Background())
	if worker == nil {
		return
	}
	defer s.publishProductionPresentation()
	v.Generation++
	scope := s.productionBuildScope(v)
	worker.identity = productionResultIdentity{Selection: scope.Selection, BatchID: scope.BatchID, Branch: scope.Branch,
		Generation: scope.Generation, Home: scope.Home, ConfigScope: scope.ConfigScope}
	v.Busy, v.request, v.ActiveStep = true, worker, 6
	v.Error, v.Message = "", ""
	v.buildContinuationRevoked = ""
	if v.Steps == nil {
		v.Steps = map[int]productionStepView{}
	}
	if publish == nil {
		worker.build = productionbuild.Prepare(scope, *batch, auto)
		v.ActiveAction = "production.prepare-tag"
		v.PreparationInvalid, v.BuildChecked = true, true
		delete(v.Steps, 5)
		if scope.Preview != nil {
			worker.identity.SourceSHA, worker.identity.TargetSHA = scope.Preview.ProductionSHA, scope.Preview.MainSHA
		}
	} else {
		worker.build = productionbuild.Publish(scope, batch.Target, *publish)
		v.ActiveAction = "production.publish"
	}
	v.Steps[6] = productionStepView{State: "running", Identity: &worker.identity}

	ctx := production.WithProgress(worker.lease.Context(), func(progress production.Progress) {
		state.postBuild(window, func() {
			if v.request != worker || worker.canceled.Load() || s.releaseUnit.state.production != state {
				return
			}
			// The selected batch may have changed before the retained card
			// repainted. Reconcile the card without applying a foreign event.
			if v.BatchID != scope.BatchID {
				s.publishProductionProgress(state)
				window.Invalidate()
				return
			}
			if v.Steps == nil || !v.Busy || !s.productionAvailable() || state.views[productionKey(scope.Selection)] != v {
				return
			}
			event, ok := worker.build.Progress(s.productionBuildScope(v), progress)
			if !ok {
				return
			}
			v.Steps[6] = productionStepView{State: event.State, Message: event.Message, Identity: &worker.identity}
			s.publishProductionProgress(state)
			window.Invalidate()
		})
	})
	backend, ok := s.backend.(productionbuild.Backend)
	if !ok {
		backend = legacyProductionTags{s.backend}
	}
	go func() {
		defer worker.complete()
		result, err := worker.build.Execute(ctx, backend)
		state.postBuild(window, func() {
			if v.request != worker || v.Generation != scope.Generation {
				return
			}
			defer s.refreshDesktop()
			defer s.publishProductionPresentation()
			defer s.resumePendingProductionEntry(state)
			defer window.Invalidate()
			s.observeProductionBuildNavigation()
			v.Busy, v.request = false, nil
			if s.releaseUnit.state.production != state || state.views[productionKey(scope.Selection)] != v || s.snapshot.Home != scope.Home {
				return
			}
			visible := s.page == "production" && s.productionView() == v
			if !s.productionAvailable() {
				return
			}
			now := s.productionBuildScope(v)
			if now.ConfigScope != scope.ConfigScope {
				v.Preview, v.ShortMainBranchTarget, v.Steps, v.PreparationInvalid = nil, nil, nil, true
				v.Error = "相关配置已变化，请重新检查生产发布目标。"
				return
			}
			if state.deletedBatches[scope.BatchID] {
				return
			}
			current := state.findBatch(scope.Selection, scope.BatchID)
			out := worker.build.Finish(now, current, visible, worker.canceled.Load(), result, err)
			if out.Batch != nil {
				state.mergeBatch(*out.Batch)
			}
			if out.Apply {
				s.applyProductionBuild(v, worker, window, out)
			}
		})
	}()
}

func productionBuildNavigationText(v *productionView, b production.Batch) string {
	if b.Ended || b.ID == "" || b.ID != v.BatchID {
		return ""
	}
	if v.Busy && v.ActiveAction == "production.publish" {
		return "Tag 推送已开始，切换服务后仍会继续。"
	}
	if v.buildContinuationRevoked == b.ID && v.Error == "" {
		if v.Busy && v.ActiveAction == "production.prepare-tag" {
			return "已停止本次发版，正在完成本次检查。"
		}
		if !v.Busy {
			return "切换页面或服务已停止本次发版。请重新点击「构建 Tag」。"
		}
	}
	return ""
}

func (s *app) applyProductionBuild(v *productionView, worker *productionWorker, window productionWindow, out productionbuild.Outcome) {
	if out.BaselineFailed {
		v.invalidateProductionBaseline(out.Preview)
	} else if out.Preview != nil {
		p := *out.Preview
		v.invalidateProductionBranchResult(&p)
		v.Preview = &p
		v.updateSuggestedBranch(p.SuggestedVersion)
	}
	if out.Err != nil {
		v.Error, v.PreparationInvalid = out.Err.Error(), true
		if v.Steps != nil {
			v.Steps[6] = productionStepView{State: "failed", Message: v.Error, Identity: &worker.identity}
		}
		return
	}
	v.Message = out.Message
	if v.Steps[6].State == "running" {
		delete(v.Steps, 6)
	}
	if worker.build.Preparing() {
		v.PreparationInvalid = !out.Prepared
	} else if out.Batch != nil && out.Batch.Intent == nil {
		applyProductionWritePreview(v, *out.Batch, "production.publish")
	}
	if out.Continue && out.Batch != nil && out.Batch.TagPlan != nil {
		b := *out.Batch
		if productionbuild.Publication(v.Preview, b, s.productionBatch(v)) == nil {
			return
		}
		// A same-target click queued while preparing must not start a
		// background read that would invalidate the confirmation dialog.
		s.ensureProduction().entryPending = false
		plan := *b.TagPlan
		s.confirmProduction(v, b.Target, productionConfirmationContent{Title: "确认推送生产 Tag？", Source: b.ReleaseBranch, Destination: plan.Tag, Detail: plan.Commit + "\n" + plan.Commits + "\n" + plan.Diff, ConfirmLabel: "确认推送", Current: func() bool { return productionbuild.Publication(v.Preview, b, s.productionBatch(v)) != nil }}, func() { s.publishProductionTag(v, b) })
	}
}

// Both queued stage completions and progress become inert when the group closes.
func (state *productionUIState) postBuild(window productionWindow, apply func()) {
	state.jobs.Post(func(fn func()) bool {
		if window.IsDestroyed() {
			return false
		}
		window.Update(fn)
		return true
	}, apply)
}
