package desktop

import (
	"time"

	"context"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/ui"
)

func TestProductionHistoryTagRecordsCopyAndReadSelectedBatch(t *testing.T) {
	s, view, active := productionFixture(t)
	historical := active
	historical.ID, historical.Version, historical.ReleaseBranch = "historical-batch", "2.3.42", "release/2.3.42"
	historical.Ended, historical.Phase = true, "ENDED"
	historical.Target.GenbuService = "historical-build-service"
	older := production.Tag{Name: "2.3.42", Commit: historical.ReleaseSHA, Object: "earlier-tag-object",
		PushedAt: "2026-11-20T00:00:00Z", Status: domain.GenbuTagProbeStatus{Build: domain.GenbuFailed}}
	tag := production.Tag{Name: "2.3.42.1", Commit: historical.ReleaseSHA, Object: "historical-tag-object",
		PushedAt: "2026-11-20T00:01:00Z", Status: domain.GenbuTagProbeStatus{Build: domain.GenbuSuccess}}
	historical.Tags = []production.Tag{older, tag}
	state := s.releaseUnit.state.production
	state.batches = append(state.batches, historical)
	preview, branch, version := view.Preview, view.Branch, view.Version
	s.openProductionHistory(view)
	drawer := state.historyDialog
	if drawer == nil {
		t.Fatal("history drawer did not open")
	}
	s.viewProductionHistory(drawer, historical)
	calls := genbuPendingReads(t, s)
	tester := ui.NewTesterWith(func() {
		p := setTheme(false)
		s.renderProductionHistoryDialog(p)
		s.renderGenbuReadDialogs(p)
	}, float32(1100), float32(850), ui.TesterOptions{Now: time.Now()})
	first := productionAlignmentRect(t, tester, "Tag 服务与版本 "+tag.Name)
	second := productionAlignmentRect(t, tester, "Tag 服务与版本 "+older.Name)
	if first.Y >= second.Y || !tester.HasText("构建成功") || !tester.HasText("构建失败") {
		t.Fatalf("history detail did not present the latest Tag first and show both statuses: %v", tester.Texts())
	}
	for _, selected := range historical.Tags {
		if err := tester.Click("复制 Tag 记录 " + selected.Name); err != nil {
			t.Fatal(err)
		}
		if tester.Clipboard() != productionTagRecordText(historical, selected) || len(calls) != 0 {
			t.Fatalf("copy did not use history Tag %s or dispatched a read", selected.Name)
		}
	}
	read := func(selected production.Tag) (genbuReadTestCall, *genbuBuildLogDialogState) {
		t.Helper()
		clickProductionTagBuildLog(t, tester, selected.Name)
		call, log := genbuAwaitRead(t, calls), s.genbuBuildLog
		if log == nil || log.tag != selected.Name || log.genbuService != historical.Target.GenbuService || log.environment != "PROD" ||
			call.action.Kind != "production.build-log" || call.action.Payload["batchId"] != historical.ID ||
			call.action.Payload["tag"] != selected.Name || call.action.Payload["tailLines"] != 1000 {
			t.Fatalf("history log lost the selected production record: %+v", call.action)
		}
		if view.BatchID != active.ID || view.Preview != preview || view.Version != version || view.Branch != branch || view.Busy {
			t.Fatal("history Tag action changed the active production workflow")
		}
		return call, log
	}
	call, _ := read(tag)
	tester.Key(0, ui.KeyEscape)
	if call.ctx.Err() != context.Canceled || s.genbuBuildLog != nil || !drawer.Open || drawer.SelectedBatchID != historical.ID {
		t.Fatal("Escape did not close only the selected history build log")
	}
	call, log := read(older)
	log.text = "outdated log output"
	drawer.SelectedBatchID = ""
	s.publishProductionPresentation()
	tester.Frame()
	if call.ctx.Err() != context.Canceled || s.genbuBuildLog != nil || log.text != "" || !drawer.Open {
		t.Fatal("leaving the history detail retained its log request or output")
	}
}

func clickProductionTagBuildLog(t *testing.T, tester *ui.Tester, tag string) {
	t.Helper()
	for _, button := range tester.AccessAll() {
		if button.Role == ui.RoleButton && button.Name == "构建日志" && strings.HasSuffix(button.Description, "查看 Tag "+tag+" 的构建日志") {
			tester.ClickAt(ui.Point{X: button.Bounds.X + button.Bounds.W/2, Y: button.Bounds.Y + button.Bounds.H/2})
			return
		}
	}
	t.Fatalf("no build log button for Tag %s", tag)
}
