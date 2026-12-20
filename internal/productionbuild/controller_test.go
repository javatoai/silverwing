package productionbuild

import (
	"context"
	"errors"
	"testing"

	"silverwing-go/internal/production"
)

type fakeBackend struct {
	prepare PrepareRequest
	publish PublishRequest
	result  Result
	writes  int
}

func (b *fakeBackend) PrepareProductionTag(_ context.Context, r PrepareRequest) (Result, error) {
	b.prepare = r
	return b.result, nil
}

func (b *fakeBackend) PublishProductionTag(_ context.Context, r PublishRequest) (Result, error) {
	b.publish = r
	b.writes++
	return b.result, nil
}

func fixture() (Scope, production.Batch, Result) {
	target := production.Target{Selection: production.Selection{ServiceID: "svc"}, Repository: "repo"}
	old := production.Preview{Target: target, ProductionSHA: "baseline", ReleaseSHA: "release", MainSHA: "main", ProductionCandidates: []string{"a", "b"}}
	current := production.Batch{Target: target, ID: "batch", ReleaseSHA: "release", InitialSHA: "base", UpdatedAt: "2026-12-01T00:00:00Z"}
	fresh := old
	fresh.ProductionCandidates = []string{"b", "a"}
	prepared := current
	prepared.TagPlan = &production.TagPlan{Token: "fresh", Tag: "2.1.0", Commit: current.ReleaseSHA, MainSHA: fresh.MainSHA, Preview: old}
	return Scope{Selection: target.Selection, BatchID: current.ID, Home: "home", ConfigScope: "config", Generation: 3, Preview: &old}, current, Result{Report: production.Report{Batch: &prepared, Preview: &fresh}}
}

func TestBuildConsumesFreshPreparationOnlyOnce(t *testing.T) {
	scope, b, r := fixture()
	backend := &fakeBackend{result: r}
	c := Prepare(scope, b, true)
	result, err := c.Execute(context.Background(), backend)
	if err != nil || backend.prepare.BatchID != b.ID || backend.prepare.Target != b.Target || backend.writes != 0 {
		t.Fatalf("preflight: %+v %v", backend, err)
	}
	event := production.Progress{Selection: b.Target.Selection, BatchID: b.ID, Step: 5, CreatedTag: "candidate"}
	if p, ok := c.Progress(scope, event); !ok || p.Step != 6 || c.CreatedTag() != "" {
		t.Fatal("preflight must stay in build and withhold copy")
	}
	out := c.Finish(scope, &b, true, false, result, nil)
	req := Publication(out.Preview, *out.Batch, out.Batch)
	if !out.Apply || !out.Prepared || !out.Continue || req == nil || !req.Confirmed || req.Token != "fresh" || req.BatchID != b.ID {
		t.Fatalf("bad continuation: %+v", out)
	}
	if c.Finish(scope, &b, true, false, result, nil).Apply {
		t.Fatal("duplicate receipt accepted")
	}
	if _, ok := c.Progress(scope, event); ok {
		t.Fatal("progress after completion")
	}
	write := Publish(scope, b.Target, *req)
	if _, err := write.Execute(context.Background(), backend); err != nil || backend.writes != 1 || backend.publish != *req {
		t.Fatalf("write: %+v %v", backend, err)
	}
	if _, err := write.Execute(context.Background(), backend); err == nil || backend.writes != 1 {
		t.Fatal("duplicate write reached backend")
	}
	event.Step, event.CreatedTag = 6, "2.1.0"
	if _, ok := write.Progress(scope, event); !ok || write.CreatedTag() != "2.1.0" {
		t.Fatal("saved tag unavailable during push")
	}
	write.Revoke()
	receipt := write.Finish(scope, &b, false, true, Result{Report: production.Report{Batch: &b}}, nil)
	if !receipt.Apply || receipt.Err != nil || receipt.Continue || write.CreatedTag() != "" {
		t.Fatal("navigation lost a dispatched write or retained quick-copy state")
	}
}

func TestStaleBuildCannotAuthorizePublication(t *testing.T) {
	for _, change := range []string{"page", "roundtrip", "cancel", "manual", "preview", "branch", "generation", "config", "home", "selection", "batch", "wrong result", "wrong target", "pending", "ended", "replaced token", "changed release", "newer record", "missing plan", "missing baseline", "changed candidates", "missing token"} {
		t.Run(change, func(t *testing.T) {
			scope, b, result := fixture()
			c := Prepare(scope, b, change != "manual")
			now := scope
			switch change {
			case "roundtrip":
				c.Revoke()
			case "preview":
				other := *scope.Preview
				now.Preview = &other
			case "branch":
				now.Branch = "other"
			case "generation":
				now.Generation++
			case "config":
				now.ConfigScope = "other"
			case "home":
				now.Home = "other"
			case "selection":
				now.Selection.ServiceID = "other"
			case "batch":
				now.BatchID = "other"
			case "wrong result":
				result.Report.Batch.ID = "other"
			case "wrong target":
				result.Report.Preview.Target.Repository = "other"
			case "pending":
				b.Intent = &production.Intent{Kind: "tag"}
			case "ended":
				b.Ended = true
			case "replaced token":
				b.TagPlan = &production.TagPlan{Token: "replacement"}
			case "changed release":
				b.ReleaseSHA = "replacement"
			case "newer record":
				b.UpdatedAt = "2026-12-02T00:00:00Z"
			case "missing plan":
				result.Report.Batch.TagPlan = nil
			case "missing baseline":
				result.Report.Preview = nil
			case "changed candidates":
				result.Report.Preview.ProductionCandidates = []string{"different"}
			case "missing token":
				result.Report.Batch.TagPlan.Token = ""
			}
			out := c.Finish(now, &b, change != "page", change == "cancel", result, nil)
			if out.Continue {
				t.Fatalf("started a write: %+v", out)
			}
			if change == "cancel" && !errors.Is(out.Err, context.Canceled) {
				t.Fatal("late cancel not surfaced")
			}
			if (scope != now || change == "wrong result" || change == "wrong target" || change == "replaced token" || change == "newer record") && out.Apply {
				t.Fatal("changed a newer view or batch")
			}
		})
	}
}

func TestBuildFailuresAndProgressIsolation(t *testing.T) {
	scope, b, result := fixture()
	c := Prepare(scope, b, true)
	out := c.Finish(scope, &b, true, false, result, production.ErrProductionBaselineUnavailable)
	if !out.BaselineFailed || out.Continue || out.Prepared || out.Preview == nil {
		t.Fatalf("failed baseline: %+v", out)
	}
	write := Publish(scope, b.Target, PublishRequest{BatchID: b.ID, Confirmed: true, Token: "fresh"})
	for _, field := range []string{"service", "step", "batch", "generation"} {
		now := scope
		p := production.Progress{Selection: scope.Selection, BatchID: b.ID, Step: 6, CreatedTag: "wrong"}
		switch field {
		case "service":
			p.Selection.ServiceID = "other"
		case "step":
			p.Step = 1
		case "batch":
			p.BatchID = ""
		case "generation":
			now.Generation++
		}
		if _, ok := write.Progress(now, p); ok || write.CreatedTag() != "" {
			t.Fatalf("accepted foreign progress: %s", field)
		}
	}
	failure := errors.New("push failed")
	b.Intent = &production.Intent{Kind: "tag", Step: "tag-push"}
	out = write.Finish(scope, &b, true, false, Result{Report: production.Report{Batch: &b}}, failure)
	if !errors.Is(out.Err, failure) || out.Batch.Intent == nil || out.Continue || out.BaselineFailed {
		t.Fatalf("lost retry state: %+v", out)
	}
}

func TestPublishReceiptBelongsOnlyToOriginalBatch(t *testing.T) {
	scope, b, _ := fixture()
	next := scope
	next.BatchID = "another"
	req := PublishRequest{BatchID: b.ID, Confirmed: true, Token: "token"}
	r := Result{Report: production.Report{Batch: &b}}
	out := Publish(scope, b.Target, req).Finish(next, &b, true, false, r, nil)
	if out.Apply || out.Batch != &b || out.Continue {
		t.Fatal("lost the original write or changed the new view")
	}
	next.ConfigScope = "new config"
	out = Publish(scope, b.Target, req).Finish(next, &b, true, false, r, nil)
	if out.Apply || out.Batch != nil {
		t.Fatal("a stale write leaked into a new configuration")
	}
}

func TestPreparationCannotReplayPreviousToken(t *testing.T) {
	scope, b, r := fixture()
	b.TagPlan = r.Report.Batch.TagPlan
	out := Prepare(scope, b, true).Finish(scope, &b, true, false, r, nil)
	if out.Prepared || out.Continue {
		t.Fatal("saved plan reauthorized a new click")
	}
}

func TestPrepareRejectsReplacedTargetBeforeBackend(t *testing.T) {
	for _, change := range []string{"repository", "batch", "ended"} {
		scope, b, _ := fixture()
		switch change {
		case "repository":
			b.Target.Repository = "other"
		case "batch":
			b.ID = "other"
		case "ended":
			b.Ended = true
		}
		backend := &fakeBackend{}
		if _, err := Prepare(scope, b, true).Execute(context.Background(), backend); err == nil || backend.prepare.BatchID != "" {
			t.Fatalf("%s reached backend", change)
		}
	}
}
