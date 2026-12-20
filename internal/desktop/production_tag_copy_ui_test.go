package desktop

import (
	"context"
	"errors"
	"strings"
	"testing"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/ui"
)

func TestProductionTagCopyDuringPush(t *testing.T) {
	const name = "2.3.44.1"
	const copyTag = "复制 Tag 记录 " + name
	const copied = "示例服务：" + name
	for _, scenario := range []string{"success", "retry", "switch batch"} {
		t.Run(scenario, func(t *testing.T) {
			s, v, batch, baseBackend, window := productionRequestFixture(t)
			backend := &productionProgressBackend{productionTestBackend: baseBackend, contexts: make(chan context.Context, 2)}
			s.backend = backend
			batch.TagPlan = &production.TagPlan{Tag: name, Token: "prepared-token", Commit: batch.ReleaseSHA, MainSHA: v.Preview.MainSHA, Preview: *v.Preview}
			s.releaseUnit.state.production.batches[0] = batch
			tester := productionIterationTester(s, 960, false)
			tester.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
			if !tester.HasExactText(name) || tester.HasExactText(copyTag) {
				t.Fatal("the preflight candidate must appear without a copy button")
			}

			s.publishProductionTag(v, batch)
			if call := productionTestCall(t, baseBackend); call.Kind != "production.publish" {
				t.Fatalf("unexpected publish request: %+v", call)
			}
			ctx := <-backend.contexts
			s.publishProductionPresentation()
			tester.Frame()
			if !tester.HasExactText("创建 Tag 中…") || tester.HasExactText(copyTag) {
				t.Fatal("starting a publish must not make the candidate copyable")
			}

			created := production.Progress{Selection: batch.Target.Selection, BatchID: batch.ID, Step: 6, State: "running", Message: "正在推送生产 Tag " + name, CreatedTag: name}
			production.EmitProgress(ctx, created)
			productionTestUpdate(t, window)
			tester.Frame()
			productionRevealControl(t, tester, copyTag)
			if err := tester.Click(copyTag); err != nil || tester.Clipboard() != copied || s.lastMessage != "Tag 记录已复制" {
				t.Fatalf("copy during a blocked push: %v, clipboard %q, feedback %q", err, tester.Clipboard(), s.lastMessage)
			}
			if !v.Busy || !tester.HasExactText("推送中…") {
				t.Fatal("the copy button must work while the push is still pending")
			}

			if scenario == "retry" {
				batch.Intent = &production.Intent{Kind: "tag", Step: "tag-push", Tag: name, TagCommit: batch.ReleaseSHA, TagObject: strings.Repeat("d", 40)}
				batch.Phase = "PUSH_TAG"
				const failure = "synthetic push failure"
				backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batch: &batch}}, err: errors.New(failure)}
				productionTestUpdate(t, window)
				tester.Frame()
				if tester.HasExactText(copyTag) || !tester.HasText(failure) || !tester.HasText(name) ||
					!tester.HasText("推送待核对") || !tester.HasExactText("校验并继续推送") {
					t.Fatal("failed push must identify the pending Tag and offer recovery without a copy button")
				}

				s.productionRequestFor(v, application.Action{Kind: "production.resume", Payload: map[string]any{"batchId": batch.ID, "confirmed": true}}, "")
				if call := productionTestCall(t, baseBackend); call.Kind != "production.resume" {
					t.Fatalf("unexpected resume request: %+v", call)
				}
				ctx = <-backend.contexts
				s.publishProductionPresentation()
				tester.Frame()
				if tester.HasExactText(copyTag) || tester.HasExactText("推送中…") {
					t.Fatal("retry must check the previous push before making the Tag copyable")
				}
				production.EmitProgress(ctx, created)
				productionTestUpdate(t, window)
				tester.Frame()
				tester.SetClipboard("")
				productionRevealControl(t, tester, copyTag)
				if err := tester.Click(copyTag); err != nil || tester.Clipboard() != copied {
					t.Fatalf("copy during retry: %v, clipboard %q", err, tester.Clipboard())
				}
			}

			if scenario == "switch batch" {
				other := batch
				other.ID, other.ReleaseBranch, other.TagPlan = strings.Repeat("e", 32), "release/2.3.45", nil
				state := s.releaseUnit.state.production
				state.batches = append(state.batches, other)
				v.selectProductionBatch(other.ID)
				// Click the old control before repaint to exercise its request guard.
				tester.SetClipboard("unchanged")
				if err := tester.Click(copyTag); err != nil || tester.Clipboard() != "unchanged" {
					t.Fatalf("stale copy button touched the clipboard: %v, %q", err, tester.Clipboard())
				}
				production.EmitProgress(ctx, created)
				productionTestUpdate(t, window)
				tester.Frame()
				if tester.HasExactText(copyTag) || !tester.HasText(other.ReleaseBranch) {
					t.Fatal("late creation progress escaped its original batch")
				}
			}

			var pressed ui.Rect
			if scenario == "success" {
				tester.SetClipboard("")
				pressed = productionAlignmentRect(t, tester, copyTag)
				tester.Press(pressed.Center(), 0)
				if tester.Clipboard() != "" {
					t.Fatal("the copy button activated before mouse release")
				}
			}

			batch.Tags = []production.Tag{{Name: name, Commit: batch.ReleaseSHA, Status: domain.GenbuTagProbeStatus{Build: domain.GenbuInitial}}}
			batch.TagPlan, batch.Intent, batch.Phase = nil, nil, "READY"
			backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batch: &batch}}}
			productionTestUpdate(t, window)
			tester.Frame()
			if scenario == "switch batch" {
				original := s.releaseUnit.state.production.findBatch(batch.Target.Selection, batch.ID)
				if original == nil || len(original.Tags) != 1 || original.Tags[0].Name != name {
					t.Fatal("a completed push must be retained in its original batch")
				}
				if tester.HasExactText(copyTag) || v.BatchID == batch.ID {
					t.Fatal("the completed push changed the selected batch or showed its record there")
				}
				return
			}
			if !tester.HasText("已推送") || !tester.HasText("等待构建") {
				t.Fatal("a saved push awaiting a build must report both states")
			}
			copies := 0
			for _, text := range tester.Texts() {
				if text == copyTag {
					copies++
				}
			}
			if copies != 1 {
				t.Fatalf("completed push has %d copy buttons for one Tag", copies)
			}
			if scenario == "success" {
				if after := productionAlignmentRect(t, tester, copyTag); after != pressed {
					t.Fatalf("copy button moved during push completion: before %+v, after %+v", pressed, after)
				}
				if !tester.Focused(copyTag) {
					t.Fatal("completing the push removed focus from the pressed copy button")
				}
				tester.Release(pressed.Center())
				if tester.Clipboard() != copied {
					t.Fatalf("push completion interrupted the click: clipboard %q", tester.Clipboard())
				}
				tester.SetClipboard("")
				tester.Key(0, ui.KeyEnter)
				if tester.Clipboard() != copied {
					t.Fatalf("copy lost keyboard activation on push completion: clipboard %q", tester.Clipboard())
				}
				return
			}
			tester.SetClipboard("")
			productionRevealControl(t, tester, copyTag)
			if err := tester.Click(copyTag); err != nil || tester.Clipboard() != copied {
				t.Fatalf("copy from the saved Tag record: %v, clipboard %q", err, tester.Clipboard())
			}
		})
	}
}
