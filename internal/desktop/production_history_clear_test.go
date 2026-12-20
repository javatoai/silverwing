package desktop

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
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

func TestProductionHistoryClearHandlesOldActiveBatchesAlongsideCurrentBuild(t *testing.T) {
	s, view, fresh, backend, window := productionRequestFixture(t)
	state := s.ensureProduction()
	s.win = &mygo.Window{}
	now := time.Now()
	fresh.Target.ServiceName = "pay-center"
	fresh.ReleaseCreatedAt = now.Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	fresh.Tags = []production.Tag{{Name: "2.3.44", PushedAt: fresh.ReleaseCreatedAt, Status: domain.GenbuTagProbeStatus{Build: domain.GenbuBuilding}}}
	state.batches = []production.Batch{fresh}
	oldServices := []string{"android-transit-service", "order-center", "message-push", "standard-gateway", "transit-notification-service", "ios-transit-service", "job-manager", "mobile-gateway", "data-sync-service"}
	for i, name := range oldServices {
		b := fresh
		b.Target.ServiceID, b.Target.ServiceName = name, name
		b.ID = strings.Repeat(string(rune('1'+i)), 32)
		b.ReleaseCreatedAt = now.Add(-13 * time.Hour).UTC().Format(time.RFC3339Nano)
		b.Tags = []production.Tag{{Name: "2.3.44", PushedAt: b.ReleaseCreatedAt, Status: domain.GenbuTagProbeStatus{Build: domain.GenbuSuccess}}}
		state.batches = append(state.batches, b)
	}
	state.addHistoricalChoices(s.snapshot)
	tester := productionIterationTester(s, 1440, false)
	if err := tester.Click(productionHistoryClearLabel); err != nil {
		t.Fatal(err)
	}
	dialog := s.confirmationDialog
	if dialog == nil || !strings.Contains(dialog.Message, "发布中已超 12 小时 9 条") || len(dialog.Summary) != 1 || !tester.Focused("取消") {
		t.Fatalf("old releases did not have an explicit confirmation: %+v", dialog)
	}
	captureProductionSummary(t, tester, "production-clear-expired")
	for _, name := range oldServices {
		if !strings.Contains(dialog.Summary[0].Value, name) {
			t.Fatal("missing service", name)
		}
	}
	if strings.Contains(dialog.Summary[0].Value, fresh.Target.ServiceName) {
		t.Fatal("current release included in old records")
	}
	tester.Key(0, ui.KeyEscape)
	if state.historyClear != nil || len(backend.calls) != 0 || len(state.batches) != 10 {
		t.Fatal("cancel cleared active history")
	}
	if err := tester.Click(productionHistoryClearLabel); err != nil {
		t.Fatal(err)
	}
	s.win = nil
	s.finishConfirmationDialog(s.confirmationDialog, 0)
	call := productionTestCall(t, backend)
	tokens, _ := call.Payload["recordTokens"].(map[string]string)
	old, _ := call.Payload["oldReleaseServices"].(map[string]string)
	if len(tokens) != 9 || len(old) != 9 || tokens[fresh.ID] != "" || call.Kind != "production.clear-history" {
		t.Fatalf("incorrect removal scope %+v", call)
	}
	var cleared []string
	for _, b := range state.batches[1:] {
		token, _ := production.BatchRecordToken(b)
		if old[b.ID] != b.Target.ServiceID || tokens[b.ID] != token {
			t.Fatal("unbound old release", b.ID)
		}
		cleared = append(cleared, b.ID)
	}
	backend.replies <- productionTestAnswer{result: application.ActionResult{Data: application.ProductionHistoryClearResult{Cleared: cleared}}}
	productionTestUpdate(t, window)
	if len(state.batches) != 1 || state.batches[0].ID != fresh.ID || view.BatchID != fresh.ID || state.historyClear != nil || len(backend.calls) != 0 {
		t.Fatal("clearing old rows disturbed the fresh batch or started a new operation")
	}
}

func TestProductionHistoryClearFollowsAgeBoundaryAndProtectsInFlight(t *testing.T) {
	s, view, b, backend, _ := productionRequestFixture(t)
	state := s.ensureProduction()
	s.win = &mygo.Window{}
	b.ReleaseCreatedAt = time.Now().Add(-production.ReleaseAgeLimit + time.Minute).Format(time.RFC3339Nano)
	state.batches[0] = b
	tester := productionIterationTester(s, 1440, false)
	if err := tester.Click(productionHistoryClearLabel); err != nil || s.confirmationDialog != nil {
		t.Fatal("fresh active batch was clearable", err)
	}
	tester.Advance(time.Minute + time.Second)
	tester.Frame()
	if err := tester.Click(productionHistoryClearLabel); err != nil || s.confirmationDialog == nil || !strings.Contains(s.confirmationDialog.Message, "已超 12 小时 1 条") {
		t.Fatal("clear button stayed disabled after expiry", err)
	}
	tester.Key(0, ui.KeyEscape)
	view.Busy = true
	s.publishProductionPresentation()
	tester.Frame()
	if err := tester.Click(productionHistoryClearLabel); err != nil {
		t.Fatal(err)
	}
	if d := s.confirmationDialog; d == nil || len(d.Buttons) != 1 || d.Buttons[0].label != "关闭" || !strings.Contains(d.Detail, "正在操作") || len(backend.calls) != 0 {
		t.Fatal("busy release not protected", d)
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
