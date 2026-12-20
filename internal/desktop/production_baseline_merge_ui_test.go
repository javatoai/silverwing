package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
	"silverwing-go/internal/workspace"
)

func TestProductionNoDiffButtonIsDisabled(t *testing.T) {
	for _, kind := range []string{"same-commit", "included", "commit-only", "release-report-only"} {
		t.Run(kind, func(t *testing.T) {
			s, v, _ := productionFixture(t)
			s.releaseUnit.state.production.batches, v.BatchID = nil, ""
			v.Branch = ""
			if kind != "same-commit" {
				v.Preview.ProductionSHA = strings.Repeat("e", 40)
			}
			v.Preview.ProductionInMain = kind == "same-commit" || kind == "included"
			if kind == "release-report-only" {
				v.Preview.Diff = "\n\n远端 release 相对本地批次的文件变化：\n changed.go | 1 +"
			}
			tester := productionIterationTester(s, 960, false)
			if err := tester.Click("无差异"); err != nil {
				t.Fatal(err)
			}
			if s.releaseUnit.state.production.diffDialog != nil {
				t.Fatal("no-file-change button opened an empty dialog")
			}
			for i := 0; i < 24; i++ {
				tester.Key(0, ui.KeyTab)
				if tester.Focused("无差异") {
					t.Fatal("disabled no-diff button is still a keyboard stop")
				}
			}
			if !v.Preview.ProductionInMain {
				if _, ok := tester.Find("合并生产 Tag 到 master"); !ok {
					t.Fatal("empty file diff incorrectly removed required commit merge")
				}
			}
		})
	}
}

func TestProductionUnifiedBaselineStatusUsesCurrentEvidence(t *testing.T) {
	for _, tc := range []struct{ name, text, state string }{
		{"unknown", "待检查", "pending"},
		{"needs-merge", "待合并", "pending"},
		{"included", "已完成", "skipped"},
		{"inspect-busy", "检查中…", "running"},
		{"merge-busy", "进行中…", "running"},
		{"inspect-failed", "需要处理", "failed"},
		{"inspect-failed-with-conflict", "需要处理", "failed"},
		{"conflict", "等待解决冲突", "warning"},
		{"abort-pending", "待核对撤回", "warning"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, v, b := productionFixture(t)
			b.InitialSHA = ""
			v.Branch = ""
			v.Steps = map[int]productionStepView{1: {State: "complete"}, 2: {State: "complete"}}
			switch tc.name {
			case "unknown":
				v.Preview = nil
			case "needs-merge":
				v.Preview.ProductionSHA, v.Preview.ProductionInMain = strings.Repeat("e", 40), false
			case "inspect-busy":
				v.Busy, v.ActiveStep, v.ActiveAction = true, 1, "production.inspect"
			case "merge-busy":
				v.Busy, v.ActiveStep, v.ActiveAction = true, 2, "production.merge-main"
			case "inspect-failed":
				v.ActiveStep, v.Error = 1, "fixture inspect failed"
			case "inspect-failed-with-conflict":
				b = productionConflictBatch(b, "main")
				v.ActiveStep, v.Error = 1, "fixture inspect failed"
			case "conflict", "abort-pending":
				b = productionConflictBatch(b, "main")
				if tc.name == "abort-pending" {
					b.Phase = "ABORTING"
				}
			}
			s.releaseUnit.state.production.batches[0] = b
			status := s.productionBaselineStatus(v, &b)
			if status.Text != tc.text || status.State != tc.state {
				t.Fatalf("status=%+v, want %s / %s", status, tc.text, tc.state)
			}
			if tc.name == "included" && !strings.Contains(status.Tooltip, v.Preview.ProductionTag) {
				t.Fatal("inclusion relationship missing from tooltip")
			}
			tester := productionCardsTester(s, 960, false)
			for _, old := range []string{"对比生产 Tag 与主分支差异卡片", "合并生产 Tag 到主分支卡片"} {
				if tester.HasText(old) {
					t.Fatal("old baseline cards remain")
				}
			}
			if _, ok := tester.Find("生产 Tag → 主分支卡片"); !ok {
				t.Fatal("merged baseline card missing")
			}
			if strings.HasPrefix(tc.name, "inspect-failed") {
				if !tester.HasText(v.Error) || tester.HasText("无差异") {
					t.Fatal("failed read was disguised as an empty diff")
				}
				if err := tester.Click("查看差异"); err != nil || s.releaseUnit.state.production.diffDialog != nil {
					t.Fatal("failed comparison remained actionable")
				}
			}
		})
	}
}

func TestProductionCompletedBaselineUsesSavedBatchAndBuildCheckOwnsSync(t *testing.T) {
	s, v, b, backend, window := productionRequestFixture(t)
	b.ProductionTag, b.ProductionSHA, b.MainSHA = v.Preview.ProductionTag, v.Preview.ProductionSHA, v.Preview.MainSHA
	s.releaseUnit.state.production.batches[0] = b
	fresh := *v.Preview
	fresh.ProductionTag, fresh.ProductionSHA, fresh.ProductionInMain = "2.3.44", strings.Repeat("e", 40), false
	fresh.MainInRelease = true
	fresh.Diff = " incoming.go | 1 +"
	v.Preview = nil
	tester := productionCardsTester(s, 960, false)
	assertCompletedSummary := func() {
		t.Helper()
		if status := s.productionBaselineStatus(v, &b); status.Text != "已完成" || status.State != "complete" {
			t.Fatalf("saved initialization lost its completion: %+v", status)
		}
		if !tester.HasText(b.ProductionTag) || !tester.HasText("基线生产 Tag") {
			t.Fatal("first card did not show the saved baseline as a read-only result")
		}
		if _, exists := tester.Find("生产 Tag → 主分支操作栏"); exists {
			t.Fatal("completed initialization rendered an action bar")
		}
	}
	assertCompletedSummary()
	if tester.HasText("重新检查") {
		t.Fatal("completed initialization offered a redundant recheck")
	}
	v.Preview, v.ActiveStep, v.Error = &fresh, 1, "fixture stale baseline error"
	s.publishProductionPresentation()
	tester.Frame()
	assertCompletedSummary()
	if tester.HasText(v.Error) || tester.HasText("合并生产 Tag 到 master") {
		t.Fatal("a stale live baseline brought back the first step controls or error")
	}
	if err := tester.Click("构建 Tag"); err != nil {
		t.Fatal(err)
	}
	if call := productionTestCall(t, backend); call.Kind != "production.prepare-tag" || call.Payload["batchId"] != b.ID {
		t.Fatalf("build did not request a fresh baseline for its own batch: %+v", call)
	}
	backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batch: &b, Preview: &fresh}}}
	productionTestUpdate(t, window)
	tester.Frame()
	assertCompletedSummary()
	build := productionAlignmentRect(t, tester, "构建生产 Tag卡片")
	merge := productionAlignmentRect(t, tester, "合并生产 Tag 到 master")
	if merge.Y < build.Y || merge.Y+merge.H > build.Y+build.H || len(backend.calls) != 0 {
		t.Fatal("build check did not keep the required sync inside the build card")
	}
	productionAssertTextColor(t, tester, "合并生产 Tag 到 master", nativeDesktopTheme(false).Resolve(desktopPrimaryButton))
	if tester.HasText("构建 Tag") || !tester.HasText("重新检查") {
		t.Fatal("blocked build did not expose the appropriate sync and recheck actions")
	}
}

func TestProductionBuildUsesOwnDeployedTagAlreadyOnRelease(t *testing.T) {
	for _, tc := range []struct {
		name          string
		mainInRelease bool
	}{
		{name: "current-main", mainInRelease: true},
		{name: "new-main-commits"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, v, b := productionFixture(t)
			s.win = &mygo.Window{}
			p := v.Preview
			b.ProductionTag, b.ProductionSHA = p.ProductionTag, p.ProductionSHA
			p.ProductionTag, p.ProductionSHA = b.Version, strings.Repeat("e", 40)
			b.Tags = []production.Tag{{Name: p.ProductionTag, Commit: p.ProductionSHA}}
			s.releaseUnit.state.production.batches[0] = b
			v.BuildChecked = true
			p.RuntimeAvailable, p.ProductionCandidates = true, []string{p.ProductionTag}
			p.ProductionInMain, p.ProductionInRelease, p.MainInRelease = false, true, tc.mainInRelease

			tester := productionCardsTester(s, 1440, false)
			if tester.HasText("合并生产 Tag 到 master") || tester.HasText("先将生产 Tag 合入 master，再同步 release。") || !tester.HasText(b.ProductionTag) {
				t.Fatal("own deployed Tag incorrectly requires updating master or replaced the saved initialization baseline")
			}
			if m := s.productionReleaseModel(v, &b); m.ShowSync == tc.mainInRelease || m.CanBuild != tc.mainInRelease {
				t.Fatalf("wrong build availability and sync state: %+v", m)
			}
			if tc.mainInRelease {
				if tester.HasText("合并主分支到 release") {
					t.Fatal("up-to-date release still requires a branch merge")
				}
				return
			}
			productionAssertTextColor(t, tester, "合并主分支到 release", nativeDesktopTheme(false).Resolve(desktopPrimaryButton))
			if err := tester.Click("合并主分支到 release"); err != nil {
				t.Fatal(err)
			}
			if d := s.confirmationDialog; d == nil || d.Title != "合并主分支到 release" {
				t.Fatal("genuine main branch changes cannot be confirmed")
			}
		})
	}
}

func TestProductionBuildRecheckReadsCurrentBatchAndUpdatesNextAction(t *testing.T) {
	const syncMain, syncRelease, recheck = "合并生产 Tag 到 master", "合并主分支到 release", "重新检查"
	for _, outcome := range []string{"main-merged", "ready", "release-advanced", "read-failed"} {
		t.Run(outcome, func(t *testing.T) {
			s, v, b, backend, window := productionRequestFixture(t)
			v.BuildChecked, v.Preview.ProductionInMain = true, false
			v.Preview.ProductionSHA = strings.Repeat("e", 40)
			tester := productionCardsTester(s, 960, false)
			primary := nativeDesktopTheme(false).Resolve(desktopPrimaryButton)
			productionAssertTextColor(t, tester, syncMain, primary)
			if err := tester.Click(syncRelease); err != nil || s.confirmationDialog != nil || len(backend.calls) != 0 {
				t.Fatalf("release sync ran before the baseline merge: %v", err)
			}
			if err := tester.Click(recheck); err != nil {
				t.Fatal(err)
			}
			if call := productionTestCall(t, backend); call.Kind != "production.inspect" || call.Payload["batchId"] != b.ID || call.Payload["confirmed"] != nil || v.ActiveStep != 6 {
				t.Fatalf("recheck left the current build card or started a write: %+v", call)
			}
			fresh := *v.Preview
			fresh.ProductionInMain = true
			fresh.MainInRelease = outcome == "ready" || outcome == "release-advanced"
			if outcome == "release-advanced" {
				fresh.ReleaseSHA = strings.Repeat("f", 40)
			}
			if outcome == "read-failed" {
				backend.replies <- productionTestAnswer{err: errors.New("fixture recheck failure")}
			} else {
				backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batch: &b, Preview: &fresh}}}
			}
			productionTestUpdate(t, window)
			tester.Frame()
			if len(backend.calls) != 0 || s.confirmationDialog != nil || v.Busy {
				t.Fatal("recheck automatically continued into a write or confirmation")
			}
			if tester.HasText("构建 Tag") != (outcome == "ready") || tester.HasText(recheck) != (outcome != "ready") || tester.HasText(syncMain) {
				t.Fatal("build card kept a stale action after checking")
			}
			switch outcome {
			case "main-merged":
				productionAssertTextColor(t, tester, syncRelease, primary)
			case "release-advanced":
				productionAssertTextColor(t, tester, "查看并采纳远端", primary)
				s.win = &mygo.Window{}
				if err := tester.Click("查看并采纳远端"); err != nil || s.confirmationDialog == nil || len(backend.calls) != 0 {
					t.Fatalf("advanced release bypassed explicit adoption: %v", err)
				}
			case "read-failed":
				if tester.HasText(syncRelease) || !tester.HasText("fixture recheck failure") {
					t.Fatal("failed read hid the error or left stale merge evidence actionable")
				}
			}
		})
	}
}

func TestProductionMergeHistoryWaitsForSuccessfulSavedReport(t *testing.T) {
	s, v, b, backend, window := productionRequestFixture(t)
	failed := b
	failed.Branches = append(append([]production.MergedBranch{}, b.Branches...), production.MergedBranch{Branch: "feature/unsaved", Commit: strings.Repeat("e", 40)})
	s.productionRequest(application.Action{Kind: "production.merge", Payload: map[string]any{"batchId": b.ID}}, "")
	productionTestCall(t, backend)
	backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batch: &failed}}, err: errors.New("fixture record save failed")}
	productionTestUpdate(t, window)
	tester := productionCardsTester(s, 960, false)
	if tester.HasText("已合并：feature/unsaved") || !tester.HasText("已合并：feature/synthetic") || v.Error == "" {
		t.Fatal("unconfirmed failed result became successful merge history")
	}
	// A later successful disk snapshot is authoritative even if the original
	// command's acknowledgement was lost. No new merge or push is initiated.
	s.productionRequest(application.Action{Kind: "production.list"}, "")
	if call := productionTestCall(t, backend); call.Kind != "production.list" {
		t.Fatal("recovery issued a write")
	}
	backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batches: []production.Batch{failed}}}}
	productionTestUpdate(t, window)
	tester.Frame()
	if !tester.HasText("已合并：feature/unsaved") || len(s.releaseUnit.state.production.batches[0].Branches) != 2 {
		t.Fatal("persisted snapshot did not restore confirmed full history")
	}
}

func TestProductionMergedBranchesShowEachMergeInBatch(t *testing.T) {
	for _, width := range []int{960, 1440} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark-%t", width, dark), func(t *testing.T) {
				s, v, b := productionFixture(t)
				long := "feature/" + strings.Repeat("long-branch-name-", 12)
				b.Branches = []production.MergedBranch{{Branch: "feature/one"}, {Branch: long}, {}, {Branch: "feature/two"}, {Branch: "feature/one"}}
				s.releaseUnit.state.production.batches[0] = b
				tester := productionCardsTester(s, width, dark)
				var records []string
				for _, text := range tester.Texts() {
					if strings.HasPrefix(text, "已合并：") {
						records = append(records, text)
					}
				}
				want := []string{"已合并：feature/one", "已合并：feature/two", "已合并：" + long, "已合并：feature/one"}
				if !slices.Equal(records, want) {
					t.Fatalf("merge rows = %v, want %v", records, want)
				}
				previous := float32(-1)
				for _, name := range []string{"feature/one", "feature/two", long} {
					text := "已合并：" + name
					rect, ok := tester.Find(text)
					if !ok || rect.Y <= previous || rect.X+rect.W > float32(width) || rect.H <= 0 {
						t.Fatalf("flat record missing or incorrectly ordered: %q %+v", text, rect)
					}
					previous = rect.Y
				}
				if tester.HasText("合入到") || tester.HasText("合并记录 ·") {
					t.Fatal("removed target row or collapsed history remains")
				}
				captureProductionSummary(t, tester, fmt.Sprintf("flat-merged-branches-%d-dark-%t", width, dark))
				// Changing the pending source, or its result, never rewrites the
				// persisted successful history of the batch.
				v.Branch, v.ActiveStep, v.Error = "feature/not-merged", 4, "fixture merge failed"
				s.publishProductionPresentation()
				tester.Frame()
				if tester.HasText("已合并：feature/not-merged") || !tester.HasText("已合并：feature/one") {
					t.Fatal("failed selection became a success record")
				}
				other := b
				other.ID, other.ReleaseBranch, other.Branches = "other-batch", "release/other", []production.MergedBranch{{Branch: "feature/other"}}
				s.releaseUnit.state.production.batches = append(s.releaseUnit.state.production.batches, other)
				v.selectProductionBatch(other.ID)
				s.publishProductionPresentation()
				tester.Frame()
				if tester.HasText("已合并：feature/one") || !tester.HasText("已合并：feature/other") {
					t.Fatal("previous batch records leaked after switching")
				}
				s.releaseUnit.state.production.selected = "missing-service"
				s.publishProductionPresentation()
				tester.Frame()
				if tester.HasText("已合并：") {
					t.Fatal("previous service records leaked after switching")
				}
			})
		}
	}
}

func TestProductionBaselineDiffFullPageLoadingErrorAndRetry(t *testing.T) {
	s, v, _, backend, window := productionRequestFixture(t)
	s.releaseUnit.state.production.batches, v.BatchID = nil, ""
	v.Preview.ProductionSHA, v.Preview.ProductionInMain = strings.Repeat("f", 40), false
	v.Preview.Diff = " changed.go | 1 +\n 1 file changed, 1 insertion(+)"
	v.Branch = ""
	s.taskUnit.state.notes[0] = "unsaved draft"
	// Exercise the application view's modal placement, not only the dialog.
	tester := ui.NewTesterWith(func() { s.view() }, float32(1440), float32(1000), ui.TesterOptions{Now: time.Now()})
	if err := tester.Click("查看差异"); err != nil {
		t.Fatal(err)
	}
	d := s.releaseUnit.state.production.diffDialog
	if d == nil || !d.Review.FilesLoading || !tester.HasText("源：") || !tester.HasText("目标：") {
		t.Fatal("click gave no immediate visible loading dialog")
	}
	action := productionTestCall(t, backend)
	if action.Kind != "production.diff-files" || v.Busy {
		t.Fatal("file read entered write flow")
	}
	backend.replies <- productionTestAnswer{err: errors.New("fixture diff read failed")}
	productionTestUpdate(t, window)
	tester.Frame()
	if !tester.HasText("fixture diff read failed") {
		t.Fatal("diff failure was silent")
	}
	if err := tester.Click("重试"); err != nil {
		t.Fatal(err)
	}
	action = productionTestCall(t, backend)
	if action.Kind != "production.diff-files" || action.Payload["sourceSha"] != d.SourceSHA || action.Payload["targetSha"] != d.TargetSHA {
		t.Fatal("retry changed fixed commits")
	}
	backend.replies <- productionTestAnswer{result: productionDiffEmptyAnswer(d.SourceSHA, d.TargetSHA)}
	productionTestUpdate(t, window)
	tester.Frame()
	if !tester.HasText("无差异") || d.Review.Error != "" {
		t.Fatal("successful empty read did not settle")
	}
	tester.Key(0, ui.KeyEscape)
	if s.releaseUnit.state.production.diffDialog != nil || s.taskUnit.state.notes[0] != "unsaved draft" {
		t.Fatal("closing diff changed the draft or left a modal")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.releaseUnit.closeProductionJobs(ctx); err != nil {
		t.Fatal(err)
	}
}

func productionDiffEmptyAnswer(source, target string) application.ActionResult {
	return application.ActionResult{Data: production.DiffResult{Files: workspace.CompareFilesResult{BaseCommit: target, TargetCommit: source}}}
}
