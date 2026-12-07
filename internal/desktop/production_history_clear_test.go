package desktop

import (
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
)

func TestProductionHistoryClearButtonAndConfirmedScope(t *testing.T) {
	s, view, active, backend, window := productionRequestFixture(t)
	state := s.ensureProduction()
	s.win = &mygo.Window{}
	tester := productionIterationTester(s, 960, false)
	if productionExactText(tester, "生产发布") {
		t.Fatal("the redundant production page title is still visible")
	}
	search := productionAlignmentRect(t, tester, "搜索生产发布服务")
	button := productionAlignmentRect(t, tester, productionHistoryClearLabel)
	if button.X < search.X || button.X+button.W > search.X+search.W || button.Y+button.H != 880 {
		t.Fatalf("clear action is outside the all-services footer: search=%+v button=%+v", search, button)
	}
	if err := tester.Click(productionHistoryClearLabel); err != nil || s.confirmationDialog != nil {
		t.Fatal("clear action was available with only an active batch", err)
	}

	matching := active
	matching.ID, matching.Ended, matching.Phase = strings.Repeat("a", 32), true, "ENDED"
	filtered := matching
	filtered.ID, filtered.Target.ServiceID, filtered.Target.ServiceName = strings.Repeat("c", 32), "other", "其它服务"
	state.batches = append(state.batches, matching, filtered)
	state.addHistoricalChoices(s.snapshot)
	*s.input("production-service-query", "") = "示例服务"
	s.publishProductionPresentation()
	tester.Frame()
	if tester.HasText("其它服务") {
		t.Fatal("search did not filter the other service in the fixture")
	}
	if err := tester.Click(productionHistoryClearLabel); err != nil {
		t.Fatal(err)
	}
	dialog := s.confirmationDialog
	if dialog == nil || dialog.Message != "清空 2 个服务的 2 条已结束发布记录？" || !tester.Focused("取消") {
		t.Fatalf("confirmation omitted a filtered service or focused the wrong button: %+v", dialog)
	}
	tester.Key(0, ui.KeyEscape)
	if s.confirmationDialog != nil || state.historyClear != nil || len(backend.calls) != 0 {
		t.Fatal("cancelling cleared history")
	}
	if err := tester.Click(productionHistoryClearLabel); err != nil {
		t.Fatal(err)
	}
	s.win = nil
	s.finishConfirmationDialog(s.confirmationDialog, 0)
	call := productionTestCall(t, backend)
	tokens, _ := call.Payload["recordTokens"].(map[string]string)
	wantToken, err := production.BatchRecordToken(filtered)
	if err != nil || call.Kind != "production.clear-history" || call.Payload["expectedHome"] != s.snapshot.Home ||
		call.Payload["confirmed"] != true || len(tokens) != 2 || tokens[matching.ID] == "" || tokens[filtered.ID] != wantToken {
		t.Fatalf("unexpected clear scope: %+v", call)
	}
	filtered.Message = "saved after confirmation"
	backend.replies <- productionTestAnswer{result: application.ActionResult{Data: application.ProductionHistoryClearResult{
		Cleared:  []string{matching.ID},
		Failures: []application.ProductionHistoryClearFailure{{BatchID: filtered.ID, Reason: "批次记录已变化", Current: &filtered}},
	}}}
	productionTestUpdate(t, window)
	if state.historyClear != nil || state.productionHistoryCount(view.Selection, false) != 0 ||
		state.productionHistoryCount(filtered.Target.Selection, false) != 1 || view.BatchID != active.ID ||
		!strings.Contains(s.lastError, "已清空 1 条，剩余 1 条") || !strings.Contains(s.lastError, "批次记录已变化") {
		t.Fatalf("clear result lost records, counts, or failure details: %s", s.lastError)
	}
}

func TestProductionHistoryClearAvailableWithoutConfiguredServices(t *testing.T) {
	s, _, history, backend, window := productionRequestFixture(t)
	s.snapshot.Services = nil
	s.ensureProduction().batches = nil
	history.Ended, history.Phase = true, "ENDED"
	s.enterProductionPage()
	if call := productionTestCall(t, backend); call.Kind != "production.list" || call.ServiceID != "" {
		t.Fatalf("history load required a selected service: %+v", call)
	}
	backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batches: []production.Batch{history}}}}
	productionTestUpdate(t, window)

	s.win = &mygo.Window{}
	tester := productionIterationTester(s, 960, false)
	if err := tester.Click(productionHistoryClearLabel); err != nil {
		t.Fatal(err)
	}
	if dialog := s.confirmationDialog; dialog == nil || dialog.Message != "清空 1 个服务的 1 条已结束发布记录？" {
		t.Fatalf("history-only service could not be cleared: %+v", dialog)
	}
}
