package desktop

import (
	"context"
	"errors"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
)

func TestProductionTagRuntimeStatusUsesPodEvidence(t *testing.T) {
	for _, test := range []struct {
		name       string
		pods       []production.RuntimePod
		incomplete bool
		want       string
	}{
		{"ready despite missing group", []production.RuntimePod{{Version: "v2", Ready: true}}, true, "生产在线"},
		{"starting", []production.RuntimePod{{Version: "v2"}}, false, "生产未就绪"},
		{"different tag with missing readiness", []production.RuntimePod{{Version: "v3", ReadyUnknown: true}}, false, "生产未运行"},
		{"no pods", nil, false, "生产未运行"},
		{"missing group", nil, true, "生产状态未知"},
		{"missing version", []production.RuntimePod{{Ready: true}}, false, "生产状态未知"},
		{"missing readiness", []production.RuntimePod{{Version: "v2", ReadyUnknown: true}}, false, "生产状态未知"},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := productionTagRuntime{result: &application.TaskServicePodsResult{Pods: test.pods, Incomplete: test.incomplete}}
			if got := runtime.status("v2"); got.Text != test.want {
				t.Fatalf("status = %+v, want %q", got, test.want)
			}
		})
	}
}

type productionTagRuntimeTestCall struct {
	ctx    context.Context
	action application.Action
	reply  chan productionTestAnswer
}

func awaitProductionTagRuntimeCall(t *testing.T, calls <-chan productionTagRuntimeTestCall) productionTagRuntimeTestCall {
	t.Helper()
	select {
	case call := <-calls:
		return call
	case <-time.After(time.Second):
		t.Fatal("no production Tag state request")
		return productionTagRuntimeTestCall{}
	}
}

func TestProductionTagRuntimeLoadsAndRefreshesActiveAndHistory(t *testing.T) {
	for _, historical := range []bool{false, true} {
		name := "active"
		if historical {
			name = "history"
		}
		t.Run(name, func(t *testing.T) {
			s, v, batch, backend, window := productionRequestFixture(t)
			batch.Target.GenbuService = "fixture-service"
			batch.Tags = []production.Tag{{Name: "v1"}, {Name: "v2"}}
			state := s.releaseUnit.state.production
			if historical {
				batch.ID, batch.ReleaseBranch, batch.Ended, batch.Phase = "ended-history", "release/older", true, "ENDED"
				state.batches = append(state.batches, batch)
				d := openProductionHistoryTest(t, s, v, backend, window)
				s.viewProductionHistory(d, batch)
			} else {
				state.batches[0] = batch
			}
			calls := make(chan productionTagRuntimeTestCall, 8)
			s.backend = &asyncLifecycleBackend{dispatch: func(ctx context.Context, action application.Action) (application.ActionResult, error) {
				call := productionTagRuntimeTestCall{ctx: ctx, action: action, reply: make(chan productionTestAnswer, 1)}
				calls <- call
				select {
				case answer := <-call.reply:
					return answer.result, answer.err
				case <-ctx.Done():
					return application.ActionResult{}, ctx.Err()
				}
			}}
			tester := productionCardsTester(s, 1200, false)
			first := awaitProductionTagRuntimeCall(t, calls)
			if scope, ok := first.action.Payload["serviceRuntimeContext"].(application.ServiceRuntimeContext); !ok || scope.Home != s.snapshot.Home ||
				first.action.Kind != "service.runtime.pods" || first.action.ServiceID != batch.Target.ServiceID ||
				first.action.Payload["environment"] != "prod" || scope.GenbuServiceName != batch.Target.GenbuService {
				t.Fatalf("wrong runtime scope: %+v", first.action)
			}
			result := func(pods ...production.RuntimePod) productionTestAnswer {
				return productionTestAnswer{result: application.ActionResult{Data: application.TaskServicePodsResult{
					ServiceID: batch.Target.ServiceID, GenbuServiceName: batch.Target.GenbuService, Environment: "prod", Pods: pods,
					FetchedAt: "2026-10-31T00:00:00Z",
				}}}
			}
			first.reply <- result(production.RuntimePod{Version: "v1", Ready: true}, production.RuntimePod{Version: "v2", Ready: true})
			productionTestUpdate(t, window)
			tester.Frame()
			if !tester.HasText("生产在线") || state.tagRuntime.status("v1").Text != "生产在线" || state.tagRuntime.status("v2").Text != "生产在线" || len(calls) != 0 {
				t.Fatal("rolling versions did not share one read on entry")
			}
			refresh := func(pods productionTestAnswer) {
				t.Helper()
				if err := tester.Click("刷新状态"); err != nil {
					t.Fatal(err)
				}
				build, runtime := awaitProductionTagRuntimeCall(t, calls), awaitProductionTagRuntimeCall(t, calls)
				if build.action.Kind == "service.runtime.pods" {
					build, runtime = runtime, build
				}
				if build.action.Kind != "production.refresh-build" || build.action.Payload["batchId"] != batch.ID || runtime.action.Kind != "service.runtime.pods" {
					t.Fatalf("unexpected state refresh requests: %+v / %+v", build.action, runtime.action)
				}
				for i := range batch.Tags {
					batch.Tags[i].Status.Build = domain.GenbuSuccess
				}
				build.reply <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batch: &batch}}}
				runtime.reply <- pods
				productionTestUpdate(t, window)
				productionTestUpdate(t, window)
				tester.Frame()
			}
			refresh(result(production.RuntimePod{Version: "v2"}))
			if !tester.HasText("构建成功") || !tester.HasText("生产未运行") || !tester.HasText("生产未就绪") {
				t.Fatalf("refresh did not update both status types: %v", tester.Texts())
			}
			refresh(productionTestAnswer{err: errors.New("运行版本暂不可用")})
			if !tester.HasText("构建成功") || !tester.HasText("生产状态未知") || tester.HasText("生产未就绪") || tester.HasText("生产未运行") {
				t.Fatalf("failed runtime refresh left stale evidence: %v", tester.Texts())
			}
		})
	}
}

func TestProductionTagRuntimeIgnoresReplyAfterServiceSelectionChanges(t *testing.T) {
	s, _, batch, backend, window := productionRequestFixture(t)
	batch.Target.GenbuService = "fixture-service"
	batch.Tags = []production.Tag{{Name: "v1"}}
	state := s.releaseUnit.state.production
	state.batches[0] = batch
	runtime := s.productionTagRuntimeFor(batch, false)
	if call := productionTestCall(t, backend); call.Kind != "service.runtime.pods" {
		t.Fatalf("unexpected read: %+v", call)
	}
	backend.replies <- productionTestAnswer{result: application.ActionResult{Data: application.TaskServicePodsResult{
		ServiceID: batch.Target.ServiceID, GenbuServiceName: batch.Target.GenbuService, Environment: "prod",
		Pods: []production.RuntimePod{{Version: "v1", Ready: true}},
	}}}
	select {
	case apply := <-window.updates:
		state.selected = "service:another"
		s.observeProductionBuildNavigation()
		apply()
	case <-time.After(time.Second):
		t.Fatal("Pod reply was not queued")
	}
	if state.tagRuntime != nil || runtime.result != nil {
		t.Fatal("leaving the service did not discard the queued reply")
	}
}

func TestProductionTagRuntimeRefreshReplacesPendingRead(t *testing.T) {
	for _, step := range []string{"waiting for Pod data", "reply queued"} {
		t.Run(step, func(t *testing.T) {
			s, _, batch, backend, window := productionRequestFixture(t)
			batch.Target.GenbuService = "fixture-service"
			batch.Tags = []production.Tag{{Name: "v1"}}
			s.releaseUnit.state.production.batches[0] = batch
			runtime := s.productionTagRuntimeFor(batch, false)
			first := runtime.request
			productionTestCall(t, backend)
			result := func(version string) productionTestAnswer {
				return productionTestAnswer{result: application.ActionResult{Data: application.TaskServicePodsResult{
					ServiceID: batch.Target.ServiceID, GenbuServiceName: batch.Target.GenbuService, Environment: "prod",
					Pods: []production.RuntimePod{{Version: version, Ready: true}},
				}}}
			}
			var stale func()
			if step == "reply queued" {
				backend.replies <- result("v1")
				select {
				case stale = <-window.updates:
				case <-time.After(time.Second):
					t.Fatal("initial Pod reply was not queued")
				}
			}
			s.productionTagRuntimeFor(batch, true)
			if runtime.request == first || productionTestCall(t, backend).Kind != "service.runtime.pods" {
				t.Fatal("manual refresh did not start a new Pod read")
			}
			select {
			case <-first.lease.Done():
			case <-time.After(time.Second):
				t.Fatal("manual refresh did not cancel the earlier Pod read")
			}
			backend.replies <- result("v2")
			productionTestUpdate(t, window)
			if stale != nil {
				stale()
			}
			if got := runtime.status("v1").Text; got != "生产未运行" || runtime.request != nil {
				t.Fatalf("status after latest Pod read = %q, request = %v", got, runtime.request)
			}
		})
	}
}
