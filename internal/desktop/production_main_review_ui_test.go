package desktop

import (
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const testMainReviewLink = "https://gitlab.example.test/payments/example-service/-/merge_requests/37"

func reviewTestBatch(s *app, v *productionView, b production.Batch, created bool) production.Batch {
	b = productionConflictBatch(b, "main")
	m := b.Intent.Merge
	v.Preview.ProductionSHA = m.SourceSHA
	v.Preview.ProductionInMain = false
	v.Preview.ReleaseSHA = ""
	b.Intent.Preview = *v.Preview
	m.Conflicts, m.BeforeSHA, m.AfterSHA, m.ReviewRequired = nil, v.Preview.MainSHA, strings.Repeat("f", 40), true
	b.Phase, b.Message = "MR_REQUIRED", "主分支受保护，可用已保存的合并结果创建 MR。"
	if created {
		m.ReviewURL = testMainReviewLink
		b.Phase, b.Message = "WAITING_MR", "请将 MR 链接发给有权限的同事，合并后点击「检查合并结果」。"
	}
	s.releaseUnit.state.production.batches[0] = b
	v.ActiveStep, v.Branch = 2, ""
	if s.releaseUnit.state.production.window == nil {
		s.win = &mygo.Window{}
	}
	return b
}

func TestProductionMainReviewCard(t *testing.T) {
	for _, tc := range []struct {
		name  string
		width int
		p     palette
		dark  bool
	}{
		{"light", 1240, colors(false), false}, {"white", 1440, classicWhitePalette, false}, {"dark", 960, colors(true), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, v, b, backend, window := productionRequestFixture(t)
			b = reviewTestBatch(s, v, b, true)
			view := ui.NewTesterWith(func() {
				ui.Current().SetTheme(newDesktopTheme(tc.p, tc.dark))
				p := desktopPaletteFor(tc.p.classicWhite)
				ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.bg), style.Align(style.Stretch)).Children(func() { s.renderProductionPage(p) })
				s.renderConfirmationDialog(p)
			}, float32(tc.width), 1000, ui.TesterOptions{Now: time.Now()})
			captureDesktopTestFrame(t, view, "production-mr-"+tc.name)
			if !view.HasText(testMainReviewLink) || !view.HasText("等待 MR 合并") || view.HasText("校验并继续") || view.HasText("撤回合并") || view.HasText(b.Intent.Merge.Worktree) || view.HasText("创建 MR") {
				t.Fatalf("wrong recovery actions: %v", view.Texts())
			}
			for _, action := range []string{"打开 MR", "复制 MR 链接", "检查合并结果"} {
				if r, ok := view.Find(action); !ok || r.W <= 0 || r.X < 0 || r.X+r.W > float32(tc.width) {
					t.Fatalf("missing or clipped %s: %+v", action, r)
				}
			}
			if err := view.Click("复制 MR 链接"); err != nil || view.Clipboard() != testMainReviewLink || s.lastMessage != "MR 链接已复制" {
				t.Fatal("copy", err, view.Clipboard())
			}
			if err := view.Click("创建 release"); err != nil || len(backend.calls) != 0 || v.Busy {
				t.Fatal("release available before merge", err)
			}
			if err := view.Click("检查合并结果"); err != nil {
				t.Fatal(err)
			}
			call := productionTestCall(t, backend)
			if call.Kind != "production.resume" || call.Payload["batchId"] != b.ID || call.Payload["reviewMergeId"] != b.Intent.Merge.ID || call.Payload["reviewUrl"] != testMainReviewLink || s.confirmationDialog != nil {
				t.Fatalf("incorrect check %+v", call)
			}
			if err := view.Click("检查合并结果"); err != nil || len(backend.calls) != 0 {
				t.Fatal("concurrent check", err)
			}
			backend.replies <- productionTestAnswer{result: application.ActionResult{Message: b.Message, Data: production.Report{Batch: &b}}}
			productionTestUpdate(t, window)
			view.Frame()
			if v.Busy || v.Preview.ProductionInMain || !view.HasText(testMainReviewLink) {
				t.Fatal("unmerged review advanced the release")
			}
		})
	}
}

func TestProductionMainReviewLegacyConfirmation(t *testing.T) {
	s, v, b := productionFixture(t)
	b = reviewTestBatch(s, v, b, false)
	view := productionIterationTester(s, 1200, false)
	captureDesktopTestFrame(t, view, "production-mr-existing")
	if !view.HasText("待创建 MR") || !view.HasText("创建 MR") || view.HasText("重新确认生产基线并合并主分支") || view.HasText("打开 IDE") {
		t.Fatalf("legacy actions %v", view.Texts())
	}
	if err := view.Click("创建 MR"); err != nil {
		t.Fatal(err)
	}
	d := s.confirmationDialog
	if d == nil || !d.Current() || d.DefaultIndex != d.CancelIndex || !strings.Contains(d.Detail, b.Intent.Merge.AfterSHA) || !strings.Contains(d.Detail, b.Intent.Merge.Branch) {
		t.Fatal("unscoped creation")
	}
	captureDesktopTestFrame(t, view, "production-mr-confirm")
	view.Key(0, ui.KeyEscape)
	if s.confirmationDialog != nil || v.Busy || s.productionBatch(v).PendingMainReview() == nil {
		t.Fatal("cancel changed release")
	}
	s.confirmProductionResume(v, b)
	d = s.confirmationDialog
	s.releaseUnit.state.production.batches[0].Intent.Merge.ReviewURL = testMainReviewLink
	if d == nil || d.Current() {
		t.Fatal("creation still enabled for completed operation")
	}
}

func TestProductionMainReviewExistingReleaseKeepsTagBlocked(t *testing.T) {
	s, v, b := productionFixture(t)
	pending := reviewTestBatch(s, v, b, true)
	pending.Version, pending.ReleaseBranch, pending.InitialSHA, pending.ReleaseSHA = b.Version, b.ReleaseBranch, b.InitialSHA, b.ReleaseSHA
	s.releaseUnit.state.production.batches[0] = pending
	v.Preview = nil
	v.ActiveStep = 5
	view := productionIterationTester(s, 1220, false)
	captureDesktopTestFrame(t, view, "production-mr-with-release")
	if !view.HasText("Tag 2.3.43 → origin/master") || !view.HasText(testMainReviewLink) || !view.HasText("检查合并结果") || view.HasText("校验并继续") {
		t.Fatalf("release missing the pending MR: %v", view.Texts())
	}
	if model := s.productionReleaseModel(v, &pending); model.CanBuild || model.Ready {
		t.Fatal("pending MR must block the next Tag")
	}
}

func TestProductionMainReviewCreationAction(t *testing.T) {
	s, v, b, backend, window := productionRequestFixture(t)
	b = reviewTestBatch(s, v, b, false)
	s.win = &mygo.Window{}
	s.confirmProductionResume(v, b)
	if s.confirmationDialog == nil || !s.confirmationDialog.Current() {
		t.Fatal("no MR confirmation")
	}
	s.win = nil
	s.finishConfirmationDialog(s.confirmationDialog, 0)
	call := productionTestCall(t, backend)
	if call.Kind != "production.resume" || call.Payload["reviewMergeId"] != b.Intent.Merge.ID || call.Payload["reviewUrl"] != "" || call.Payload["confirmed"] != true {
		t.Fatalf("wrong action %+v", call)
	}
	m := *b.Intent.Merge
	newIntent := *b.Intent
	m.ReviewURL = testMainReviewLink
	newIntent.Merge = &m
	b.Intent = &newIntent
	b.Phase, b.Message = "WAITING_MR", "等待 MR 合并"
	backend.replies <- productionTestAnswer{result: application.ActionResult{Message: b.Message, Data: production.Report{Batch: &b}}}
	productionTestUpdate(t, window)
	if v.Busy || v.Preview.ProductionInMain || s.productionBatch(v).PendingMainReview().ReviewURL != testMainReviewLink {
		t.Fatal("creation lost review or prematurely enabled release")
	}
}
