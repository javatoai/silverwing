package desktop

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestProductionActiveBranchChoicesRespectRemoteAndWorkspace(t *testing.T) {
	preview := production.Preview{
		Target:   production.Target{RepositoryID: "repo", Repository: "C:/sample/repo", Remote: "origin"},
		Branches: []string{"master", "feature/first", "feature/other-remote", "feature/from-task", "feature/unverified", "release/1.2.3"},
		BranchHeads: map[string]string{
			"feature/from-task": strings.Repeat("b", 40), "feature/other-remote": strings.Repeat("c", 40),
		},
	}
	workspace := func(branch, remote string) application.Workspace {
		return application.Workspace{Record: domain.ServiceWorkspace{RepositoryID: "repo", RepositoryPath: "C:/sample/repo",
			PushRemote: remote, Branch: branch, Health: domain.WorkspaceReady}}
	}
	tasks := []task{{workspaces: []application.Workspace{
		workspace("feature/from-task", "origin"), workspace("feature/other-remote", "other"), workspace("feature/unverified", "origin"),
	}}, {archived: true, workspaces: []application.Workspace{workspace("feature/other-remote", "origin")}}}
	want := []productionFeatureChoice{{"feature/from-task", true}, {"feature/first", false}, {"feature/other-remote", false}, {"feature/unverified", false}}
	if got := productionFeatureChoices(preview, tasks, "release/1.2.3", "master", " FEATURE "); !slices.Equal(got, want) {
		t.Fatalf("unexpected branch order and task hints: %+v", got)
	}
}

func TestProductionActiveSummaryDropsExpiredAndForeignPodEvidence(t *testing.T) {
	s, _, b := productionFixture(t)
	state := s.ensureProduction()
	b.Target.GenbuService = "fixture-service"
	now := time.Now()
	fetchedAt := now.Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	b.Tags = []production.Tag{
		{Name: "2.3.44", Commit: b.ReleaseSHA, PushedAt: fetchedAt, Status: domain.GenbuTagProbeStatus{Build: domain.GenbuSuccess, CheckedAt: &fetchedAt}},
		{Name: "2.3.44.1", Commit: b.ReleaseSHA},
	}
	b.Intent = &production.Intent{Kind: "tag", Step: "tag-push", Tag: "2.3.44.1"}
	scope := s.productionReadScope()
	state.rememberProductionRuntime(b.Target, scope, application.TaskServicePodsResult{
		ServiceID: b.Target.ServiceID, GenbuServiceName: b.Target.GenbuService, Environment: "prod", FetchedAt: fetchedAt,
		Pods: []production.RuntimePod{{Version: "2.3.44", Ready: true}},
	})
	check := func(summary productionActiveTagSummary, online string) {
		t.Helper()
		if summary.tag != "2.3.44" || !strings.Contains(summary.pending, "2.3.44.1") || summary.online != online {
			t.Fatalf("summary = %+v, expected production status %q", summary, online)
		}
	}
	check(s.productionActiveTagSummary(state, b, now), "生产在线")
	check(s.productionActiveTagSummary(state, b, now.Add(2*time.Minute)), "生产待查")
	foreign := b
	foreign.Target.RepositoryID = "other"
	check(s.productionActiveTagSummary(state, foreign, now), "生产待查")
	s.snapshot.ProfileID = "new-profile"
	check(s.productionActiveTagSummary(state, b, now), "生产待查")
}

type productionDeliveryTestBackend struct {
	*productionTestBackend
	events chan string
	tag    application.ProductionDeliveryPendingTag
	done   bool
}

func (b *productionDeliveryTestBackend) ProductionDeliveryPending(_ context.Context, home, id string) (application.ProductionDeliveryStatus, error) {
	b.events <- "read " + home + " " + id
	if b.done {
		return application.ProductionDeliveryStatus{}, nil
	}
	return application.ProductionDeliveryStatus{Pending: true, Tags: []application.ProductionDeliveryPendingTag{b.tag}}, nil
}

func (b *productionDeliveryTestBackend) ReconcileProductionDelivery(_ context.Context, home, id string) (application.ProductionDeliveryStatus, error) {
	b.events <- "reconcile " + home + " " + id
	b.done = true
	return application.ProductionDeliveryStatus{Message: "已完成本机交付核对"}, nil
}

func TestProductionDeliveryInboxCanReconcileClearedBatch(t *testing.T) {
	s, _, _, backend, window := productionRequestFixture(t)
	pending := application.ProductionDeliveryPendingTag{
		BatchID: strings.Repeat("f", 32), ServiceName: "已删除批次的服务", Tag: "2.3.44",
		Reason: "无法读取任务清单", Paths: []string{"D:/sample-task/silverwing.json"},
	}
	mock := &productionDeliveryTestBackend{productionTestBackend: backend, events: make(chan string, 3), tag: pending}
	s.backend = mock
	event := func(want string) {
		t.Helper()
		select {
		case got := <-mock.events:
			if got != want {
				t.Fatalf("delivery event %q, want %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("delivery read or reconciliation not dispatched")
		}
	}
	tester := productionCardsTester(s, 1440, false)
	if err := tester.Click("待补记的交付记录"); err != nil {
		t.Fatal(err)
	}
	event("read " + s.snapshot.Home + " ")
	productionTestUpdate(t, window)
	tester.Frame()
	if !tester.HasText(pending.ServiceName) || !tester.HasText(pending.Paths[0]) {
		t.Fatal("inbox did not show receipt from a removed batch")
	}
	if err := tester.Click("重试补记"); err != nil {
		t.Fatal(err)
	}
	event("reconcile " + s.snapshot.Home + " " + pending.BatchID)
	event("read " + s.snapshot.Home + " ")
	productionTestUpdate(t, window)
	tester.Frame()
	if !tester.HasText("已完成本机交付核对") || !tester.HasText("暂无待补记的交付记录") || len(backend.calls) != 0 {
		t.Fatal("local reconciliation did not refresh the inbox or dispatched a production action")
	}
}

func TestProductionDeliveryInboxShowsEvidenceWithoutOfferingUnverifiedRetry(t *testing.T) {
	s, _, _, backend, window := productionRequestFixture(t)
	pending := application.ProductionDeliveryPendingTag{
		BatchID: strings.Repeat("a", 32), ServiceName: "示例服务", Tag: "2.3.44", ManualOnly: true,
		Reason: "需人工核实", Evidence: "Tag 提交 " + strings.Repeat("b", 40) + "\n本地仓库 D:/sample/repo\n合入 feature/api · " + strings.Repeat("c", 40),
	}
	mock := &productionDeliveryTestBackend{productionTestBackend: backend, events: make(chan string, 3), tag: pending}
	s.backend = mock
	tester := productionCardsTester(s, 1000, false)
	if err := tester.Click("待补记的交付记录"); err != nil {
		t.Fatal(err)
	}
	productionTestUpdate(t, window)
	tester.Frame()
	if !tester.HasText(pending.Evidence) || tester.HasText("重试补记") || len(backend.calls) != 0 {
		t.Fatal("manual verification must expose the local receipt without offering a retry or dispatching a production action")
	}
}

func TestProductionPodOverviewReadsSelectedServiceWithoutChangingBaseline(t *testing.T) {
	s, v, b, backend, window := productionRequestFixture(t)
	state := s.ensureProduction()
	b.Target.GenbuService = "fixture-service"
	v.Preview.Target = b.Target
	v.Preview.ProductionSHA, v.Preview.ProductionInMain = "", false
	state.batches[0] = b
	tester := ui.NewTesterWith(func() {
		s.renderProductionPodOverview(setTheme(false), state, v)
	}, 680, 740, ui.TesterOptions{Now: time.Now()})
	if err := tester.Click("查看生产 Pod 和流量"); err != nil {
		t.Fatal(err)
	}
	call := productionTestCall(t, backend)
	if call.Kind != "service.runtime.pod-overview" || call.ServiceID != b.Target.ServiceID || call.Payload["environment"] != "prod" {
		t.Fatalf("unexpected Pod overview request: %+v", call)
	}
	zero, ready := 0, 1
	pods := []production.RuntimePod{{Version: "2.3.43", Ready: true}, {Version: "2.3.44", Ready: true}}
	backend.replies <- productionTestAnswer{result: application.ActionResult{Data: application.TaskServicePodOverviewResult{
		ServiceID: b.Target.ServiceID, GenbuServiceName: b.Target.GenbuService, Environment: "prod",
		FetchedAt: time.Now().UTC().Format(time.RFC3339Nano), Overview: production.ServicePodOverview{
			Pods: pods, Incomplete: true, UnmatchedTraffic: true,
			Groups: []production.ServicePodGroup{{Namespace: "green", GroupName: "canary", Pods: pods[:1], Ready: &ready, Total: &ready,
				Traffic: []production.ServicePodGroupTraffic{{Source: "service", Rule: 1, Weight: &zero}}}},
		},
	}}}
	productionTestUpdate(t, window)
	tester.Frame()
	captureProductionSummary(t, tester, "production-pod-traffic")
	for _, expected := range []string{"green / canary", "流量 0%", "运行版本 2.3.43", "Pod 1/1 就绪", "部分路由目标", "检测到多个运行版本", "查询于"} {
		if !tester.HasText(expected) {
			t.Fatalf("missing %q in overview: %v", expected, tester.Texts())
		}
	}
	if v.Preview.ProductionSHA != "" || v.Preview.ProductionInMain || len(backend.calls) != 0 {
		t.Fatal("Pod overview authorized a baseline or a write")
	}
}

func TestProductionBatchCopyAndEndThroughSelection(t *testing.T) {
	t.Run("copy", func(t *testing.T) {
		s, _, b := productionFixture(t)
		state := s.ensureProduction()
		b.ReleaseCreatedAt = b.CreatedAt
		b.Tags = []production.Tag{{Name: "2.3.44", Commit: b.ReleaseSHA, PushedAt: b.CreatedAt}}
		b.Intent = &production.Intent{Kind: "tag", Step: "tag-push", Tag: "2.3.44.1"}
		state.batches[0] = b
		tester := productionCardsTester(s, 1440, false)
		if err := tester.Click("复制发版清单"); err != nil {
			t.Fatal(err)
		}
		if err := tester.Click("复制所选"); err != nil || tester.Clipboard() != "示例服务：2.3.44" {
			t.Fatalf("clipboard = %q, error = %v", tester.Clipboard(), err)
		}
	})
	t.Run("end", func(t *testing.T) {
		s, v, b, backend, window := productionRequestFixture(t)
		state := s.ensureProduction()
		b.ReleaseCreatedAt = b.CreatedAt
		state.batches[0] = b
		tester := productionCardsTester(s, 1440, false)
		if err := tester.Click("批量结束发布"); err != nil {
			t.Fatal(err)
		}
		d := state.batchSelection
		captureProductionSummary(t, tester, "production-end-selection")
		if d == nil || len(d.rows) != 1 || d.rows[0].selected.Peek() {
			t.Fatal("ending production batches must start unselected")
		}
		d.rows[0].selected.Set(true)
		s.win = &mygo.Window{}
		s.confirmProductionBatchSelection(state, d)
		if s.confirmationDialog == nil || len(backend.calls) != 0 {
			t.Fatal("ending must wait for the selected batch confirmation")
		}
		s.win = nil
		s.finishConfirmationDialog(s.confirmationDialog, 0)
		call := productionTestCall(t, backend)
		selected, _ := call.Payload["selection"].([]production.BatchEndSelection)
		if call.Kind != "production.end-selected" || len(selected) != 1 || selected[0].BatchID != b.ID || call.Payload["confirmed"] != true {
			t.Fatalf("unexpected bulk end request: %+v", call)
		}
		b.Ended, b.Phase = true, "ENDED"
		backend.replies <- productionTestAnswer{result: application.ActionResult{Data: []production.BatchEndResult{
			{BatchID: b.ID, ServiceID: b.Target.ServiceID, Batch: &b},
		}}}
		productionTestUpdate(t, window)
		if state.findBatch(b.Target.Selection, b.ID) == nil || !state.findBatch(b.Target.Selection, b.ID).Ended ||
			d.rows[0].result != "批次已结束" || v.BatchID != "" {
			t.Fatal("ending did not retain history or apply the row receipt")
		}
	})
}
