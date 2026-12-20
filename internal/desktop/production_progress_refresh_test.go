package desktop

import (
	"context"
	"github.com/egoist/mygo"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
	"silverwing-go/internal/productionbuild"
)

func TestProductionTagProgressRefresh(t *testing.T) {
	s, v, b, base, window := productionRequestFixture(t)
	backend := &productionProgressBackend{productionTestBackend: base, contexts: make(chan context.Context, 1)}
	s.backend = backend
	b.TagPlan = &production.TagPlan{Tag: "2.3.44.1", Token: "prepared-token", Commit: b.ReleaseSHA, MainSHA: v.Preview.MainSHA, Preview: *v.Preview}
	s.releaseUnit.state.production.batches[0] = b
	shell, presentation := s.desktopState(), s.productionPresentationState()
	s.publishProductionTag(v, b)
	productionTestCall(t, base)
	ctx := <-backend.contexts
	event := production.Progress{Selection: v.Selection, BatchID: b.ID, Step: 6, State: "running", Message: "正在推送生产 Tag", CreatedTag: b.TagPlan.Tag}
	const n = 1000
	g, p := shell.changes.Get(), presentation.changed.Get()
	toasts := shell.productionProgress.Get()
	start := time.Now()
	for i := 0; i < n; i++ {
		production.EmitProgress(ctx, event)
		productionTestUpdate(t, window)
	}
	elapsed := time.Since(start)
	global, local := shell.changes.Get()-g, presentation.changed.Get()-p
	t.Logf("%d events: desktop=%d production=%d elapsed=%s", n, global, local, elapsed)
	if global != 0 || local != n || shell.productionProgress.Get()-toasts != n || v.Steps[6].Message != event.Message {
		t.Fatal("progress must publish only the production page and toast")
	}
	backend.replies <- productionTestAnswer{}
	productionTestUpdate(t, window)
	if shell.changes.Get() == g {
		t.Fatal("completion did not reconcile the desktop")
	}
}

type typedTagBackend struct {
	*productionTestBackend
	prepared productionbuild.Result
	prepare  chan productionbuild.PrepareRequest
	publish  chan productionbuild.PublishRequest
	release  chan struct{}
}

func (b *typedTagBackend) PrepareProductionTag(ctx context.Context, r productionbuild.PrepareRequest) (productionbuild.Result, error) {
	b.prepare <- r
	return b.prepared, nil
}

func (b *typedTagBackend) PublishProductionTag(ctx context.Context, r productionbuild.PublishRequest) (productionbuild.Result, error) {
	b.publish <- r
	batch := *b.prepared.Report.Batch
	production.EmitProgress(ctx, production.Progress{Selection: batch.Target.Selection, BatchID: batch.ID, Step: 6, State: "running", CreatedTag: batch.TagPlan.Tag})
	select {
	case <-b.release:
	case <-ctx.Done():
		return productionbuild.Result{}, ctx.Err()
	}
	batch.Tags = []production.Tag{{Name: batch.TagPlan.Tag, Commit: batch.ReleaseSHA}}
	batch.TagPlan = nil
	return productionbuild.Result{Report: production.Report{Batch: &batch}}, nil
}

func TestProductionBuildPrefersTypedBackend(t *testing.T) {
	s, v, b, base, window := productionRequestFixture(t)
	p := *v.Preview
	b.TagPlan = &production.TagPlan{Token: "typed", Tag: "2.3.44", Commit: b.ReleaseSHA, MainSHA: p.MainSHA, Preview: p}
	typed := &typedTagBackend{productionTestBackend: base, prepare: make(chan productionbuild.PrepareRequest, 2), publish: make(chan productionbuild.PublishRequest, 2),
		prepared: productionbuild.Result{Report: production.Report{Batch: &b, Preview: &p}}, release: make(chan struct{})}
	s.backend = typed
	tester := productionIterationTester(s, 960, false)
	productionRevealControl(t, tester, "构建 Tag")
	if err := tester.Click("构建 Tag"); err != nil {
		t.Fatal(err)
	}
	s.win = &mygo.Window{}
	productionTestUpdate(t, window)
	if s.confirmationDialog == nil || len(typed.publish) != 0 {
		t.Fatal("expected a confirmation before publishing")
	}
	s.win = nil
	s.finishConfirmationDialog(s.confirmationDialog, 0)
	productionTestUpdate(t, window)
	tester.Frame()
	if len(base.calls) != 0 || len(typed.prepare) != 1 || len(typed.publish) != 1 {
		t.Fatal("dispatch used or request repeated")
	}
	if req := <-typed.prepare; req.BatchID != b.ID || req.Target != b.Target {
		t.Fatalf("prepare: %+v", req)
	}
	if req := <-typed.publish; req.BatchID != b.ID || req.Token != "typed" || !req.Confirmed {
		t.Fatalf("publish: %+v", req)
	}
	if !v.Busy || s.productionCopyableCreatedTag(v, b) != b.TagPlan.Tag {
		t.Fatal("missing quick copy while blocked")
	}
	close(typed.release)
	productionTestUpdate(t, window)
	if v.Busy || len(s.productionBatch(v).Tags) != 1 || s.productionCopyableCreatedTag(v, b) != "" {
		t.Fatal("push did not replace quick copy with a record")
	}
}

func TestProductionBuildCloseDropsQueuedReceipt(t *testing.T) {
	s, v, b, backend, window := productionRequestFixture(t)
	s.startProductionBuild(v, true, nil)
	productionTestCall(t, backend)
	b.TagPlan = &production.TagPlan{Token: "closed", Tag: "2.3.44", Commit: b.ReleaseSHA, MainSHA: v.Preview.MainSHA, Preview: *v.Preview}
	backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batch: &b, Preview: v.Preview}}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := v.request.lease.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.releaseUnit.closeProductionJobs(ctx); err != nil {
		t.Fatal(err)
	}
	productionTestUpdate(t, window)
	if len(backend.calls) != 0 || s.productionBatch(v).TagPlan != nil {
		t.Fatal("queued callback mutated a closed workspace")
	}
}
