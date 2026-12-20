package desktop

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func productionRebuildFixture(t *testing.T) (*app, *productionView, production.Batch, *productionTestBackend, *refreshTestWindow) {
	t.Helper()
	s, v, b, backend, window := productionRequestFixture(t)
	s.win = &mygo.Window{}
	b.Target.GenbuService = "fixture-service"
	v.Preview.Target = b.Target
	b.Tags = []production.Tag{{
		Name: "2.3.44.1", Commit: strings.Repeat("c", 40), Object: strings.Repeat("d", 40),
		PushedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Status:   domain.GenbuTagProbeStatus{Build: domain.GenbuFailed},
	}}
	s.ensureProduction().batches[0] = b
	return s, v, b, backend, window
}

func productionRebuildRecordTester(s *app, batch *production.Batch, key string) *ui.Tester {
	return ui.NewTesterWith(func() {
		p := setTheme(false)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			s.renderProductionTagRecord(p, key, *batch, batch.Tags[0], func() *production.Batch { return batch }, productionCardStatus{Text: "生产状态未知"})
		})
		s.renderConfirmationDialog(p)
	}, float32(760), float32(380), ui.TesterOptions{Now: time.Now()})
}

func TestProductionTagRebuildRequiresConfirmationAndTracksReceipt(t *testing.T) {
	for _, outcome := range []string{"accepted", "uncertain", "rejected"} {
		t.Run(outcome, func(t *testing.T) {
			s, v, b, backend, window := productionRebuildFixture(t)
			tag := b.Tags[0]
			tester := productionIterationTester(s, 1440, false)
			attached := productionTestCall(t, backend)
			if attached.Kind != "service.runtime.pods" || attached.ServiceID != b.Target.ServiceID {
				t.Fatalf("opening the page dispatched an unexpected request: %+v", attached)
			}
			backend.replies <- productionTestAnswer{result: application.ActionResult{Data: application.TaskServicePodsResult{
				ServiceID: b.Target.ServiceID, GenbuServiceName: b.Target.GenbuService, Environment: "prod",
			}}}
			if err := tester.Click(productionTagRebuildLabel); err != nil {
				t.Fatal(err)
			}
			dialog := s.confirmationDialog
			if dialog == nil || !tester.HasText("重新构建生产 Tag") || !tester.Focused("取消") || len(dialog.Summary) != 3 ||
				dialog.Summary[0].Value != b.Target.ServiceName || dialog.Summary[1].Value != b.Target.GenbuService || dialog.Summary[2].Value != tag.Name {
				t.Fatalf("confirmation did not identify the service and Tag with Cancel as default: %+v", dialog)
			}
			tester.Key(0, ui.KeyEnter)
			if s.confirmationDialog != nil || v.Busy || len(backend.calls) != 0 {
				t.Fatalf("Enter from the default focus did not cancel: dialog open=%t busy=%t backend calls=%d cancel focused=%t",
					s.confirmationDialog != nil, v.Busy, len(backend.calls), tester.Focused("取消"))
			}
			if err := tester.Click(productionTagRebuildLabel); err != nil {
				t.Fatal(err)
			}
			s.win = nil
			if err := tester.Click(productionTagRebuildLabel); err != nil {
				t.Fatal(err)
			}
			call := productionTestCall(t, backend)
			if call.Kind != "production.rebuild-tag" || call.ServiceID != b.Target.ServiceID || call.Payload["batchId"] != b.ID ||
				call.Payload["tag"] != tag.Name || call.Payload["tagCommit"] != tag.Commit || call.Payload["tagObject"] != tag.Object ||
				call.Payload["target"] != b.Target || call.Payload["confirmed"] != true {
				t.Fatalf("unexpected rebuild request: %+v", call)
			}
			var toasts []ui.Toast
			toastTester := productionToastTester(s, &toasts)
			if !v.Busy || v.ActiveStep != 6 || len(toasts) != 1 || toasts[0].Title != "正在请求重新构建 Tag…" {
				t.Fatalf("rebuild did not publish progress: view=%+v toasts=%+v", v, toasts)
			}

			updated := b
			updated.Tags = []production.Tag{tag}
			updated.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			var message string
			var err error
			switch outcome {
			case "accepted":
				message = "已提交重新构建"
				updated.Tags[0].Status.Build = domain.GenbuInitial
			case "uncertain":
				err = errors.New("Genbu 重新构建结果待确认")
				updated.Tags[0].Status.Build = domain.GenbuUnknown
			case "rejected":
				err = errors.New("Genbu 拒绝重新构建")
			}
			backend.replies <- productionTestAnswer{result: application.ActionResult{Message: message, Data: production.Report{Batch: &updated}}, err: err}
			productionTestUpdate(t, window)
			toastTester.Frame()
			if v.Busy || s.productionBatch(v).Tags[0].Status.Build != updated.Tags[0].Status.Build {
				t.Fatal("rebuild result did not update the current Tag")
			}
			if timer := s.ensureProduction().timers[b.ID]; (timer != nil) != (outcome != "rejected") {
				t.Fatalf("unexpected build polling after %s: %v", outcome, timer)
			}
			if err == nil {
				if len(toasts) != 1 || toasts[0].Title != message {
					t.Fatalf("rebuild acknowledgment missing from notifications: %+v", toasts)
				}
			} else if feedback := s.productionSection(v, s.productionBatch(v), 6); feedback.State != "failed" || feedback.Message != err.Error() {
				t.Fatalf("rebuild failure missing from the build card: %+v", feedback)
			}
		})
	}
}

func TestProductionTagRebuildVisibilityAndDisabledState(t *testing.T) {
	for _, condition := range []string{"ready", "busy", "building", "awaiting-receipt", "history", "ended", "missing-service", "changed-service", "probe-disabled", "disconnected"} {
		t.Run(condition, func(t *testing.T) {
			s, v, b, _, _ := productionRebuildFixture(t)
			key := "production"
			visible, disabled := true, false
			switch condition {
			case "busy":
				v.Busy, disabled = true, true
			case "building":
				b.Tags[0].Status.Build, disabled = domain.GenbuBuilding, true
			case "awaiting-receipt":
				pending, _ := json.Marshal(map[string]any{"rebuild": map[string]string{"requestedAt": time.Now().UTC().Format(time.RFC3339Nano)}})
				if err := json.Unmarshal(pending, &b.Tags[0]); err != nil {
					t.Fatal(err)
				}
				disabled = true
			case "history":
				key, visible = "production-history", false
			case "ended":
				b.Ended, visible = true, false
			case "missing-service":
				b.Target.GenbuService, visible = "", false
			case "changed-service":
				b.Target.GenbuService, visible = "different-genbu-service", false
			case "probe-disabled":
				s.settingsUnit.state.configJSON = strings.Replace(s.settingsUnit.state.configJSON, `"genbuProbeEnabled":true`, `"genbuProbeEnabled":false`, 1)
				visible = false
			case "disconnected":
				setTestPlatformSwitch(s, "genbu", false)
				visible = false
			}
			tester := productionRebuildRecordTester(s, &b, key)
			button, found := tester.AccessNamed(productionTagRebuildLabel)
			if found != visible || visible && button.Disabled != disabled {
				t.Fatalf("unexpected rebuild accessibility: %+v found=%t", button, found)
			}
			if disabled {
				if logs, ok := tester.AccessNamed("构建日志"); !ok || logs.Disabled {
					t.Fatal("waiting for a build should leave the log available")
				}
				tester.ClickAt(ui.Point{X: button.Bounds.X + button.Bounds.W/2, Y: button.Bounds.Y + button.Bounds.H/2})
				if s.confirmationDialog != nil {
					t.Fatal("disabled rebuild opened a confirmation")
				}
			}
		})
	}
}

func TestProductionTagRebuildDiscardsStaleConfirmation(t *testing.T) {
	for _, changed := range []string{"page", "profile", "workspace", "batch", "ended", "target", "tag", "commit", "object", "running"} {
		t.Run(changed, func(t *testing.T) {
			s, v, b, backend, _ := productionRebuildFixture(t)
			s.confirmProductionTagRebuild(v, b, b.Tags[0])
			if s.confirmationDialog == nil {
				t.Fatal("missing synthetic rebuild confirmation")
			}
			current := s.productionBatch(v)
			switch changed {
			case "page":
				s.page = "tasks"
			case "profile":
				s.snapshot.ProfileID = "other-profile"
			case "workspace":
				s.snapshot.Home = t.TempDir()
			case "batch":
				v.BatchID = "another-batch"
			case "ended":
				current.Ended = true
			case "target":
				current.Target.GenbuService = "changed-genbu-service"
			case "tag":
				current.Tags[0].Name = "2.3.44.2"
			case "commit":
				current.Tags[0].Commit = strings.Repeat("e", 40)
			case "object":
				current.Tags[0].Object = strings.Repeat("f", 40)
			case "running":
				current.Tags[0].Status.Build = domain.GenbuBuilding
			}
			s.win = nil
			s.finishConfirmationDialog(s.confirmationDialog, 0)
			if s.confirmationDialog != nil || v.Busy || len(backend.calls) != 0 {
				t.Fatal("stale confirmation submitted a rebuild")
			}
		})
	}
}
