package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func tagLayoutFixture(t *testing.T) *app {
	t.Helper()
	root := t.TempDir()
	checked, completed := "2026-10-15 13:48:21", "2026-10-14 17:42:38"
	s := &app{
		taskUnit: taskController{state: taskState{tasks: []task{{id: "task-a", title: "示例扩容适配", requirementTitle: "示例扩容适配：完整的需求标题与发版通知", path: filepath.Join(root, "tasks", "task-a"), createdAt: "task-created", requirementURL: "https://example.invalid/requirement/1"}}}},
		inputs:   map[string]*string{},
	}
	s.snapshot.Home = filepath.Join(root, "home")
	seedPlatformConnectionsForDesktopTest(s, true, false)
	s.snapshot.TagHistory = []application.TagRecord{
		{ID: "running", TaskID: "task-a", FolderName: "示例扩容适配", ServiceName: "transit-notification-service", Tag: "1.6.28.beta-4", State: "SUCCESS", CreatedAt: "2026-10-15 13:48:03", Updated: "2026-10-15 13:48:21", SourceBranch: "feature/example.user_1000000008_tns_scaleout", TargetBranch: "release/test", Detail: "transit-notification-service: 1.6.28.beta-4", GenbuStatus: domain.GenbuTagProbeStatus{Build: domain.GenbuBuilding, UAT: domain.GenbuInitial, CheckedAt: &checked}},
		{ID: "success", TaskID: "task-a", BatchID: "batch", FolderName: "示例扩容适配", ServiceName: "ios-transit-service", Tag: "3.0.35.beta-8", State: "SUCCESS", CreatedAt: "2026-10-14 16:46:19", Updated: "2026-10-15 13:48:23", SourceBranch: "feature/" + strings.Repeat("long-branch-name/", 12), TargetBranch: "release/" + strings.Repeat("target-branch/", 8), GenbuStatus: domain.GenbuTagProbeStatus{Build: domain.GenbuSuccess, UAT: domain.GenbuSuccess, CheckedAt: &checked, BuiltCompletedAt: &completed, ReleasedCompletedAt: &completed, StoppedByNewerRelease: true}},
		{ID: "failed", TaskID: "task-a", BatchID: "batch", FolderName: "示例扩容适配", ServiceName: "android-transit-service", Tag: "3.11.82.beta-1", State: "SUCCESS", CreatedAt: "2026-10-14 16:45:48", Updated: "2026-10-15 13:48:23", SourceBranch: "feature/example.user_1000000008_tns_scaleout", TargetBranch: "release/test", GenbuStatus: domain.GenbuTagProbeStatus{Build: domain.GenbuFailed, UAT: domain.GenbuUnknown, CheckedAt: &checked}},
		{ID: "other-task", TaskID: "task-b", ServiceName: "other-task-service", Tag: "other-tag", State: "SUCCESS"},
	}
	services := make([]map[string]any, 0, len(s.snapshot.TagHistory))
	for i := range s.snapshot.TagHistory {
		record := &s.snapshot.TagHistory[i]
		record.ServiceID = record.ServiceName
		record.GenbuStatus.ProbeService = record.ServiceName
		services = append(services, map[string]any{
			"id": record.ServiceID, "displayName": record.ServiceName, "enabled": true,
			"genbuProbeEnabled": true, "genbuServiceName": record.ServiceName,
			"repositoryId": "repo-" + record.ServiceID, "masterBranch": "origin/main",
			"testTagBaselineRef": "origin/release/test",
		})
	}
	config, err := json.Marshal(map[string]any{
		"taskRoot":     filepath.Join(root, "tasks"),
		"optionalCLIs": map[string]bool{"genbu": true, "lark": true},
		"services":     services,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.snapshot.ConfigJSON = string(config)
	s.settingsUnit.state.configJSON = string(config)
	if _, err := s.readSnapshotAppConfig(); err != nil {
		t.Fatalf("invalid Tag layout fixture configuration: %v", err)
	}
	return s
}

// Test fixtures changing controller fields directly publish their replacement
// data without starting background observers for unrelated views.
func publishTagTestState(s *app) {
	shell := s.desktopState()
	shell.route.Set(s.currentDesktopRoute())
	shell.changes.Update(func(value uint64) uint64 { return value + 1 })
}

func tagLayoutTester(s *app, width int, dark bool) *ui.Tester {
	s.dark = dark
	return ui.NewTester(func() {
		p := setTheme(dark)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.bg)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Height(51), style.Align(style.Center)).Children(func() {
				label("Tag", 14, p.blue)
			})
			ui.DynamicOn(s.desktopState().route.Get, func(desktopRoute) {
				s.renderTaskTagHistory(p, s.taskUnit.currentTask())
			})
		})
	}, float32(width), 780)
}

func TestTagHistoryCompactLayout(t *testing.T) {
	for _, width := range []int{1100, 480, 360} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark-%t", width, dark), func(t *testing.T) {
				s := tagLayoutFixture(t)
				before := append([]application.TagRecord(nil), s.snapshot.TagHistory...)
				tester := tagLayoutTester(s, width, dark)
				if tester.HasText("复制构建记录") {
					t.Fatal("individual copy controls remain in single/batch rows")
				}
				for _, row := range []struct{ id, build, uat string }{
					{"running", "构建 进行中", "UAT 未开始"},
					{"success", "构建 成功", "UAT 成功"},
					{"failed", "构建 失败", "UAT 未知"},
				} {
					build, buildOK := tester.Find(row.build)
					uat, uatOK := tester.Find(row.uat)
					branches, branchesOK := tester.Find("合并分支 · " + row.id)
					if !buildOK || !uatOK || !branchesOK || math.Abs(float64(build.Y-uat.Y)) > 1 || uat.X < build.X+build.W || uat.X+uat.W > float32(width-28) {
						t.Fatalf("status pair split or clipped: build=%+v uat=%+v branches=%+v", build, uat, branches)
					}
					cardID := "batch"
					if row.id == "running" {
						cardID = "running"
					}
					card, _ := tester.Find("Tag 批次 · " + cardID)
					if !tagHistoryBoundsNear(uat.X+uat.W+2, card.X+card.W-13) {
						t.Fatalf("status group without a publish action must be right-aligned: card=%+v uat=%+v", card, uat)
					}
					if width == 1100 && (build.X <= branches.X || build.Y > branches.Y) {
						t.Fatalf("wide status pair did not stay to the right: build=%+v branches=%+v", build, branches)
					}
					if width <= 360 && build.Y <= branches.Y+branches.H {
						t.Fatalf("narrow status group squeezed the main text instead of wrapping: build=%+v branches=%+v", build, branches)
					}
					if branches.X < 0 || branches.X+branches.W > float32(width-28) || branches.H > 20 {
						t.Fatalf("branch row escaped/tried to wrap: %+v", branches)
					}
					source, sourceOK := tester.Find("来源分支 · " + row.id)
					target, targetOK := tester.Find("目标分支 · " + row.id)
					if !sourceOK || !targetOK || source.W <= 0 || target.W <= 0 || target.X <= source.X+source.W || target.X+target.W > branches.X+branches.W+1 {
						t.Fatalf("source/target branch direction lost: source=%+v target=%+v", source, target)
					}
				}
				for _, removed := range []string{"构建于", "显示 1 /", "最近检查", "完成 ·", "other-task-service", "Tag 记录更多操作", "批次更多操作", "transit-notification-service:", "示例扩容适配 · 测试 Tag", "示例扩容适配 · 批量测试 Tag", "后续 Tag 已发布，停止自动探测"} {
					if tester.HasText(removed) {
						t.Fatalf("redundant or misleading content remains: %s", removed)
					}
				}
				if !reflect.DeepEqual(before, s.snapshot.TagHistory) {
					t.Fatal("rendering changed persisted status/time data")
				}
				captureTagHistoryEvidence(t, tester, fmt.Sprintf("tags-%d-dark-%t.png", width, dark))
			})
		}
	}
}

func captureTagHistoryEvidence(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	directory := os.Getenv("SILVERWING_TAG_EVIDENCE_DIR")
	if directory == "" {
		return
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(directory, name))
	if err != nil {
		t.Fatal(err)
	}
	encodeErr := png.Encode(file, tester.Image())
	if closeErr := file.Close(); encodeErr != nil || closeErr != nil {
		t.Fatalf("capture failed: %v / %v", encodeErr, closeErr)
	}
}

func TestTagHistoryWideUATActionAlignment(t *testing.T) {
	for _, width := range []int{1060, 1440} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark-%t", width, dark), func(t *testing.T) {
				s, _ := uatBatchDesktopFixture(t)
				first, second := s.snapshot.TagHistory[0], s.snapshot.TagHistory[1]
				first.FolderName, second.FolderName = "双服务测试发布", "双服务测试发布"
				first.GenbuStatus.UAT, second.GenbuStatus.UAT = domain.GenbuInitial, domain.GenbuSuccess
				single := first
				single.ID, single.BatchID, single.Tag, single.FolderName = "operation-19", "single-member-batch", "3.4.0.beta-9", "单服务测试发布"
				single.GenbuStatus.UAT = domain.GenbuBuilding
				ineligible := second
				ineligible.ID, ineligible.BatchID, ineligible.Tag, ineligible.FolderName = "operation-20", "", "3.4.1.beta-5", "构建失败记录"
				ineligible.GenbuStatus.Build, ineligible.GenbuStatus.UAT = domain.GenbuFailed, domain.GenbuUnknown
				s.snapshot.TagHistory = []application.TagRecord{first, second, single, ineligible}
				for i := range s.snapshot.TagHistory {
					s.snapshot.TagHistory[i].SourceBranch = "feature/uat-tag-activity"
					s.snapshot.TagHistory[i].TargetBranch = "release/test"
				}
				tester := tagLayoutTester(s, width, dark)
				tester.Frame()
				root := ui.Rect{W: float32(width), H: 780}
				card := taskServicesBoundsWithin(t, tester, root, "Tag 批次 · "+uatTestBatchID)
				footer := taskServicesBoundsWithin(t, tester, card, "Tag 批次信息 · "+uatTestBatchID)
				batch := taskServicesBoundsWithin(t, tester, footer, uatBatchReleaseLabel+" · "+uatTestBatchID)
				right := batch.X + batch.W
				if _, found := tester.Find(uatBatchReleaseLabel + " · " + single.BatchID); found {
					t.Fatal("single target kept a duplicate batch release action")
				}
				copy := taskServicesBoundsWithin(t, tester, footer, "复制发版通知 · "+uatTestBatchID)
				if copy.X+copy.W >= batch.X || !tagHistoryBoundsNear(copy.Y, batch.Y) || copy.H != batch.H || batch.H != tagHistoryActionHeight {
					t.Fatalf("batch copy should sit next to publish: copy=%+v publish=%+v", copy, batch)
				}
				singleCopy := taskServicesBoundsWithin(t, tester, root, "复制发版通知 · "+single.BatchID)
				if !tagHistoryBoundsNear(singleCopy.X+singleCopy.W, right) || singleCopy.H != batch.H {
					t.Fatalf("single batch copy should remain aligned: copy=%+v publish=%+v", singleCopy, batch)
				}
				statusGroup := taskServicesBoundsWithin(t, tester, root, "构建与 UAT 状态")
				firstBuild := taskServicesBoundsWithin(t, tester, statusGroup, "构建 成功")
				firstStage := taskServicesBoundsWithin(t, tester, statusGroup, "UAT 未开始")
				firstRelease := taskServicesBoundsWithin(t, tester, root, uatReleaseLabel+" · "+first.Tag)
				if firstBuild.X+firstBuild.W >= firstStage.X || statusGroup.X+statusGroup.W >= firstRelease.X ||
					statusGroup.H != firstRelease.H || !tagHistoryBoundsNear(statusGroup.Y, firstRelease.Y) {
					t.Fatalf("status pair and publish action must be separate and aligned: group=%+v build=%+v UAT=%+v publish=%+v", statusGroup, firstBuild, firstStage, firstRelease)
				}
				var stagePosition float32
				stageLabels := [...]string{"UAT 未开始", "UAT 成功", "UAT 发布中", "UAT 未知"}
				releaseLabels := [...]string{uatReleaseLabel, uatReleaseAgainLabel, uatReleaseLabel, uatReleaseLabel}
				for i, record := range []application.TagRecord{first, second, single, ineligible} {
					stage := taskServicesBoundsWithin(t, tester, root, stageLabels[i])
					branches := taskServicesBoundsWithin(t, tester, root, "合并分支 · "+record.ID)
					if record.BatchID == uatTestBatchID && branches.Y+branches.H >= footer.Y {
						t.Fatalf("batch actions must follow every service in the batch: row=%s branches=%+v footer=%+v", record.ID, branches, footer)
					}
					if i == 0 {
						stagePosition = stage.X
					}
					if !tagHistoryBoundsNear(stage.X, stagePosition) || stage.H != firstStage.H || branches.Y < stage.Y+stage.H {
						t.Fatalf("wide status column shifted: row=%s stage=%+v branches=%+v", record.ID, stage, branches)
					}
					publication := releaseLabels[i] + " · " + record.Tag
					if i == 3 {
						if _, found := tester.Find(publication); found {
							t.Fatal("a reserved release slot appeared as an action on a failed build")
						}
						continue
					}
					release := taskServicesBoundsWithin(t, tester, root, publication)
					if !tagHistoryBoundsNear(release.X+release.W, right) || !tagHistoryBoundsNear(release.Y+release.H/2, stage.Y+stage.H/2) ||
						release.H != statusGroup.H || stage.X+stage.W >= release.X {
						t.Fatalf("publish action is misaligned: release=%+v stage=%+v header=%+v", release, stage, batch)
					}
				}
				if tester.HasText("查看发布结果") || !tester.HasText("构建日志") {
					t.Fatal("wide Tag history must offer build logs without the retired release action")
				}
				taskServicesBoundsWithin(t, tester, root, "构建日志 · "+ineligible.Tag)
				captureTagHistoryEvidence(t, tester, fmt.Sprintf("tags-wide-uat-%d-dark-%t.png", width, dark))
			})
		}
	}
}

func tagHistoryBoundsNear(a, b float32) bool {
	return math.Abs(float64(a-b)) <= 1
}

func TestTagHistoryMixedBuildColumns(t *testing.T) {
	for _, width := range []int{1100, 680, 480, 360, 352} {
		for _, preflight := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-preview-%t", width, preflight), func(t *testing.T) {
				s, _ := uatBatchDesktopFixture(t)
				failed, success := s.snapshot.TagHistory[0], s.snapshot.TagHistory[1]
				failed.ServiceName, success.ServiceName = "api", "example-service-with-a-very-long-module-name"
				failed.SourceBranch, success.SourceBranch = "feature/smoke", "feature/worker"
				failed.TargetBranch, success.TargetBranch = "", ""
				failed.GenbuStatus.Build, failed.GenbuStatus.UAT = domain.GenbuFailed, domain.GenbuUnknown
				success.GenbuStatus.UAT = domain.GenbuInitial
				failed.RetryKind = "RETAG"
				action := "重新打Tag"
				if preflight {
					failed.PreflightID, failed.RetryKind = "plan", ""
					action = "重新预检"
				}
				running := success
				running.ID, running.ServiceName, running.Tag = "running", "example-worker", "3.3.14.beta-2"
				running.GenbuStatus.Build, running.GenbuStatus.UAT = domain.GenbuBuilding, domain.GenbuBuilding
				local := running
				local.ID, local.ServiceID, local.ServiceName, local.Tag = "git", "git-only", "git-only", "1.0.2.beta-5"
				local.GenbuStatus = domain.GenbuTagProbeStatus{}
				s.snapshot.TagHistory = []application.TagRecord{failed, running, success, local}
				tester := tagLayoutTester(s, width, preflight)
				card, ok := tester.Find("Tag 批次 · " + uatTestBatchID)
				if !ok || tester.HasText("→") || !tester.HasText("feature/smoke") {
					t.Fatal("current-branch history must show the branch without a dangling merge arrow")
				}
				get := func(name string) ui.Rect { return taskServicesBoundsWithin(t, tester, card, name) }
				retry, release := get(action), get(uatReleaseLabel+" · "+success.Tag)
				if !tagHistoryBoundsNear(retry.X, release.X) || retry.W != release.W || retry.H != release.H {
					t.Fatalf("retry and release actions should share a column: %+v %+v", retry, release)
				}
				var versionX, logX, statusX float32
				for i, row := range []application.TagRecord{failed, running, success} {
					version, log := get(row.Tag), get("构建日志 · "+row.Tag)
					status := get([]string{"构建 失败", "构建 进行中", "构建 成功"}[i])
					if i == 0 {
						versionX, logX, statusX = version.X, log.X, status.X
					}
					if !tagHistoryBoundsNear(version.X, versionX) || !tagHistoryBoundsNear(log.X, logX) || !tagHistoryBoundsNear(status.X, statusX) {
						t.Fatalf("misaligned version, log or status for %q: %+v %+v %+v", row.ID, version, log, status)
					}
					if width >= 680 && (!tagHistoryBoundsNear(version.Y+version.H/2, status.Y+status.H/2) || !tagHistoryBoundsNear(log.Y+log.H/2, status.Y+status.H/2) || version.X+version.W > log.X) {
						t.Fatalf("wide service row is split or overlapping: %+v %+v %+v", version, log, status)
					}
					if i != 1 {
						button := retry
						if i == 2 {
							button = release
						}
						if !tagHistoryBoundsNear(status.Y+status.H/2, button.Y+button.H/2) || status.X+status.W > button.X {
							t.Fatalf("action and status misaligned: %+v %+v", status, button)
						}
					}
				}
				if version := get(local.Tag); !tagHistoryBoundsNear(version.X, versionX) {
					t.Fatalf("Git-only Tag at %v, expected %v", version.X, versionX)
				}
				captureTagHistoryEvidence(t, tester, fmt.Sprintf("mixed-%d-preview-%t.png", width, preflight))
				if err := tester.Click(action); err != nil {
					t.Fatalf("recovery button is unreachable on the first frame: %v", err)
				}
			})
		}
	}
}

func TestTagHistoryPushedBeforeInterruptionKeepsResumeAndRelease(t *testing.T) {
	s, _ := uatBatchDesktopFixture(t)
	record := s.snapshot.TagHistory[0]
	record.State, record.RetryKind = string(domain.TagOperationTagPushed), "RESUME_PARTIAL"
	record.GenbuStatus.UAT = domain.GenbuInitial
	s.snapshot.TagHistory = []application.TagRecord{record}
	tester := tagLayoutTester(s, 680, false)
	card, _ := tester.Find("Tag 批次 · " + record.BatchID)
	release := taskServicesBoundsWithin(t, tester, card, uatReleaseLabel+" · "+record.Tag)
	resume := taskServicesBoundsWithin(t, tester, card, "继续构建Tag")
	if resume.Y < release.Y+release.H {
		t.Fatalf("resume overlaps release: %+v %+v", resume, release)
	}
}

func TestTagHistoryManagementWithReleaseNoticeCopy(t *testing.T) {
	s := tagLayoutFixture(t)
	tester := tagLayoutTester(s, 900, false)
	if !tester.HasText("复制发版通知") || tester.HasText("发送发版通知") || !tester.HasText("3.11.82.beta-1") {
		t.Fatal("Tag history should retain copy and individual Tags without a send action")
	}
	if err := tester.Click("管理历史"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("选择批次 batch"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !s.releaseUnit.state.tagHistory.Selected["batch"] || tester.HasText("选择记录 ") || tester.HasText("选择批次 other-task") || !tester.HasText("已选 1 批") {
		t.Fatal("selection identity/task scope changed")
	}
	if err := tester.Click("删除所选"); err != nil {
		t.Fatal(err)
	}
	if !s.releaseUnit.state.tagHistory.DeleteOpen || !reflect.DeepEqual(s.releaseUnit.state.tagHistory.DeleteIDs, []string{"failed", "success"}) || !tester.HasText("删除 1 批 Tag 历史") || !tester.HasText("确认删除") {
		t.Fatal("selection no longer requires the existing confirmation")
	}
	if err := tester.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if !s.releaseUnit.state.tagHistory.Selected["batch"] || len(s.snapshot.TagHistory) != 4 {
		t.Fatal("cancel changed selection or records")
	}
}

func TestTagHistoryCopiesCompleteFilteredBatchNotice(t *testing.T) {
	s := tagLayoutFixture(t)
	s.page, s.tab = "tasks", taskTagTab
	s.taskUnit.state.tasks[0].requirementURL = "https://project.feishu.cn/test/userstory/detail/123"
	s.snapshot.TagHistory[2].GenbuStatus.Build = domain.GenbuSuccess
	s.snapshot.TagHistory[3].BatchID = "batch"
	title := "合成需求的完整标题"
	email := "qa@example.invalid"
	s.requirementUnit.state.taskRequirementMetadata = map[string]taskRequirementMetadataState{
		"task-a": {URL: s.taskUnit.currentTask().requirementURL, Status: requirementMetadataLoaded, Metadata: requirementMetadata{
			Title: &title,
			Participants: domain.RequirementParticipants{QCOwners: []domain.RequirementPerson{
				{Name: "测试甲"}, {Name: " 测试甲 "}, {Email: &email},
			}},
		}},
	}
	backend := &tagLayoutCaptureBackend{actions: make(chan application.Action, 1)}
	s.backend, s.backendGate = backend, make(chan struct{}, 1)
	tester := ui.NewTester(func() {
		p := setTheme(false)
		state := s.ensureTagHistoryView()
		for _, group := range filterTagHistory(s.taskTagHistoryRecords(state.TaskID), "ios-transit-service", false) {
			s.renderTagHistoryGroup(p, state, group, func() tagHistoryColumns { return tagHistoryColumns{} })
		}
		ui.Watch(s.desktopState().changes.Get, func(_, _ uint64) { s.renderOperationNotifications() })
	}, 900, 600)
	if !tester.HasText("ios-transit-service") || tester.HasText("android-transit-service") || tester.HasText("other-task-service") {
		t.Fatal("fixture must show only the matching service in this task")
	}
	if err := tester.Click("复制发版通知 · batch"); err != nil {
		t.Fatal(err)
	}
	want := "需求：" + title + "\n测试Tag已构建完毕，辛苦发版：\n\nandroid-transit-service · 3.11.82.beta-1\nios-transit-service · 3.0.35.beta-8"
	if got := tester.Clipboard(); got != want {
		t.Fatalf("clipboard should contain the complete selected batch, got %q", got)
	}
	feedback := "已复制：\n\n" + want + "\n\n请发送给：测试甲、" + email
	if !tester.HasText(feedback) || s.lastMessage != feedback || s.lastError != "" {
		t.Fatalf("copy feedback should include the cached test owners, got %q / %q", s.lastMessage, s.lastError)
	}

	// The hidden record changed after the group was rendered.
	s.snapshot.TagHistory[2].GenbuStatus.Build = domain.GenbuFailed
	if err := tester.Click("复制发版通知 · batch"); err != nil {
		t.Fatal(err)
	}
	want = "需求：" + title + "\n测试Tag状态：\n\nandroid-transit-service · 3.11.82.beta-1 · 构建失败\nios-transit-service · 3.0.35.beta-8 · 构建成功"
	if got := tester.Clipboard(); got != want || !strings.HasSuffix(s.lastMessage, "请发送给：测试甲、"+email) {
		t.Fatalf("copy missed the current state of the hidden Tag: %q, %q", got, s.lastMessage)
	}
	select {
	case request := <-backend.actions:
		t.Fatalf("clipboard copy dispatched a business operation: %+v", request)
	default:
	}
}

func TestTagHistoryCopyRequiresCurrentGenbuAlias(t *testing.T) {
	s := tagLayoutFixture(t)
	record := &s.snapshot.TagHistory[2]
	record.GenbuStatus.Build = domain.GenbuSuccess
	group := filterTagHistory(s.taskTagHistoryRecords(record.TaskID), record.ServiceName, false)[0]
	const alias = "android-renamed"
	updateCatalogRuntimeService(t, s, record.ServiceID, func(service *domain.ServiceConfig) { service.GenbuServiceName = alias })

	for _, savedAlias := range []string{record.GenbuStatus.ProbeService, ""} {
		record.GenbuStatus.ProbeService = savedAlias
		got, _ := s.tagReleaseNoticeCopy(record.TaskID, group)
		if !strings.Contains(got, record.Tag+" · Tag 已推送，构建状态待核实") || strings.Contains(got, "已构建完毕") {
			t.Fatalf("cached success without current service evidence was reused: %q", got)
		}
	}
	record.GenbuStatus.ProbeService = alias
	if got, _ := s.tagReleaseNoticeCopy(record.TaskID, group); !strings.Contains(got, "已构建完毕") {
		t.Fatalf("current service evidence did not restore the verified notice: %q", got)
	}
}

func TestTagHistoryCopyUsesGitStatusWithoutGenbuEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *app, string)
	}{
		{"integration-disabled", func(_ *testing.T, s *app, _ string) { setTestPlatformSwitch(s, "genbu", false) }},
		{"probe-disabled", func(t *testing.T, s *app, serviceID string) {
			updateCatalogRuntimeService(t, s, serviceID, func(service *domain.ServiceConfig) { service.GenbuProbeEnabled = false })
		}},
		{"service-disabled", func(t *testing.T, s *app, serviceID string) {
			updateCatalogRuntimeService(t, s, serviceID, func(service *domain.ServiceConfig) { service.Enabled = false })
		}},
		{"service-removed", func(t *testing.T, s *app, serviceID string) {
			updateCatalogRuntimeService(t, s, serviceID, func(service *domain.ServiceConfig) { service.ID += "-replacement" })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := tagLayoutFixture(t)
			record := &s.snapshot.TagHistory[2]
			record.GenbuStatus.Build = domain.GenbuSuccess
			groups := filterTagHistory(s.taskTagHistoryRecords(record.TaskID), record.ServiceName, false)
			tc.change(t, s, record.ServiceID)
			got, _ := s.tagReleaseNoticeCopy(record.TaskID, groups[0])
			if !strings.Contains(got, record.ServiceName+" · "+record.Tag) || strings.Contains(got, "已构建完毕") {
				t.Fatalf("notice lost the Git Tag or claimed a verified build: %q", got)
			}
			if tc.name == "integration-disabled" {
				if !strings.Contains(got, "测试Tag已推送") || strings.Contains(got, "构建成功") {
					t.Fatalf("disabled integration exposed Genbu states: %q", got)
				}
			} else if !strings.Contains(got, record.Tag+" · Tag 已推送") ||
				!strings.Contains(got, s.snapshot.TagHistory[1].Tag+" · 构建成功") {
				t.Fatalf("notice did not distinguish Git-only and probed services: %q", got)
			}
		})
	}
}

func TestTagHistoryActionsFollowLastBatch(t *testing.T) {
	for _, width := range []int{360, 640, 1100} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			s := tagLayoutFixture(t)
			s.page, s.tab = "tasks", taskTagTab
			tester := ui.NewTester(func() { s.taskWorkspaceDetail(setTheme(false)) }, float32(width), 780)
			root := ui.Rect{W: float32(width), H: 780}
			tabs := taskServicesBoundsWithin(t, tester, root, "任务内容页签")
			first := taskServicesBoundsWithin(t, tester, root, "Tag 批次 · running")
			last := taskServicesBoundsWithin(t, tester, root, "Tag 批次 · batch")
			list := taskServicesBoundsWithin(t, tester, root, "Tag 历史列表")
			toolbar := taskServicesBoundsWithin(t, tester, list, "Tag 历史操作")
			if _, found := tester.Find("Tag 历史更多操作"); found {
				t.Fatal("task tab row still exposes the Tag history overflow")
			}
			if tabs.Y+tabs.H > list.Y || first.Y < list.Y || first.Y+first.H > last.Y ||
				!tagHistoryBoundsNear(toolbar.Y, last.Y+last.H+10) {
				t.Fatalf("Tag history toolbar should follow the last batch: tabs=%+v toolbar=%+v list=%+v first=%+v last=%+v", tabs, toolbar, list, first, last)
			}
			refresh := taskServicesBoundsWithin(t, tester, toolbar, "刷新")
			manage := taskServicesBoundsWithin(t, tester, toolbar, "管理历史")
			if !tagHistoryBoundsNear(refresh.Y, manage.Y) || refresh.X+refresh.W > manage.X ||
				!tagHistoryBoundsNear(manage.X+manage.W, last.X+last.W) || tester.HasText("清空该任务历史") {
				t.Fatalf("browsing should expose refresh and manage below the last card at the right: refresh=%+v manage=%+v card=%+v", refresh, manage, last)
			}
			if err := tester.Click("管理历史"); err != nil {
				t.Fatal(err)
			}
			bar := taskServicesBoundsWithin(t, tester, list, "Tag 历史操作")
			for _, name := range []string{"全选", "删除所选", "清空该任务历史", "完成"} {
				taskServicesBoundsWithin(t, tester, bar, name)
			}
			if err := tester.Click("完成"); err != nil || tester.HasText("清空该任务历史") {
				t.Fatalf("leaving management must hide clear: %v", err)
			}
		})
	}
	t.Run("empty", func(t *testing.T) {
		s := tagLayoutFixture(t)
		s.snapshot.TagHistory = nil
		tester := tagLayoutTester(s, 360, false)
		list := taskServicesBoundsWithin(t, tester, ui.Rect{W: 360, H: 780}, "Tag 历史列表")
		empty := taskServicesBoundsWithin(t, tester, list, "没有构建记录")
		toolbar := taskServicesBoundsWithin(t, tester, list, "Tag 历史操作")
		if toolbar.Y < empty.Y+empty.H {
			t.Fatalf("Tag history toolbar overlaps the empty message: toolbar=%+v empty=%+v", toolbar, empty)
		}
		if err := tester.Click("刷新"); err != nil {
			t.Fatal(err)
		}
		taskServicesBoundsWithin(t, tester, toolbar, "管理历史")
		_ = tester.Click("管理历史")
		if s.releaseUnit.state.tagHistory.Managing {
			t.Fatal("management should not open without batches")
		}
	})
}

func TestTagHistoryToolbarScrollsWithBatches(t *testing.T) {
	s := tagLayoutFixture(t)
	s.page, s.tab = "tasks", taskTagTab
	first := s.snapshot.TagHistory[0]
	for i := range 12 {
		record := first
		record.ID = fmt.Sprintf("older-%d", i)
		record.CreatedAt = fmt.Sprintf("2026-10-%02d 12:00:00", i+1)
		s.snapshot.TagHistory = append(s.snapshot.TagHistory, record)
	}
	tester := tagLayoutTester(s, 360, false)
	root := ui.Rect{W: 360, H: 780}
	list := taskServicesBoundsWithin(t, tester, root, "Tag 历史列表")
	if err := tester.Click("管理历史"); err == nil {
		t.Fatal("Tag history toolbar is clickable above the end of the list")
	}
	tester.Scroll(ui.Point{X: list.X + list.W/2, Y: list.Y + list.H/2}, 0, 10000)
	toolbar := taskServicesBoundsWithin(t, tester, list, "Tag 历史操作")
	taskServicesBoundsWithin(t, tester, toolbar, "刷新")
	finalBatch := taskServicesBoundsWithin(t, tester, list, "Tag 批次 · older-0")
	if !tagHistoryBoundsNear(toolbar.Y, finalBatch.Y+finalBatch.H+10) {
		t.Fatalf("scrolling should reveal the toolbar immediately below the final batch: toolbar=%+v last=%+v", toolbar, finalBatch)
	}
	captureDesktopTestFrame(t, tester, "tags-toolbar-after-scroll-360")
	if err := tester.Click("管理历史"); err != nil {
		t.Fatal(err)
	}
}

func TestTagHistoryToolbarRefreshAndClearConfirmation(t *testing.T) {
	s := tagLayoutFixture(t)
	s.page, s.tab = "tasks", taskTagTab
	backend := &tagLayoutCaptureBackend{actions: make(chan application.Action, 1)}
	s.backend, s.backendGate = backend, make(chan struct{}, 1)
	tester := tagLayoutTester(s, 900, false)
	if err := tester.Click("刷新"); err != nil {
		t.Fatal(err)
	}
	probe := s.releaseUnit.state.tagGenbuAutoProbe
	if probe == nil || !probe.refreshPending || !probe.forcePending || probe.forceIdentity == "" || probe.forceIdentity != s.taskTagGenbuIdentity() {
		t.Fatal("toolbar refresh did not queue a refresh for the current task")
	}
	before := append([]application.TagRecord(nil), s.snapshot.TagHistory...)
	if err := tester.Click("管理历史"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("清空该任务历史"); err != nil {
		t.Fatal(err)
	}
	state := s.releaseUnit.state.tagHistory
	if !state.DeleteOpen || !state.DeleteAll || !reflect.DeepEqual(state.DeleteIDs, []string{"failed", "running", "success"}) ||
		!tester.HasText("清空该任务的本地 Tag 历史") || !tester.HasText("确认删除") {
		t.Fatal("clear did not confirm the current task's complete history")
	}
	if err := tester.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if state.DeleteOpen || !reflect.DeepEqual(before, s.snapshot.TagHistory) {
		t.Fatal("cancel changed Tag history")
	}
	select {
	case request := <-backend.actions:
		t.Fatalf("clearing history reached the backend before confirmation: %+v", request)
	default:
	}
}

func TestTagHistoryGroupListsRecordsBeforeBatchInfo(t *testing.T) {
	longName := strings.Repeat("长组名与完整需求标题", 10)
	for _, width := range []int{360, 480, 1100} {
		for _, dark := range []bool{false, true} {
			s := tagLayoutFixture(t)
			for index := range s.snapshot.TagHistory {
				s.snapshot.TagHistory[index].FolderName = longName
				s.snapshot.TagHistory[index].Updated = "2030-01-01 01:02:03"
			}
			tester := tagLayoutTester(s, width, dark)
			groups := filterTagHistory(s.taskTagHistoryRecords("task-a"), "", false)
			for _, group := range groups {
				id := group.Item.GroupID
				info, infoOK := tester.Find("Tag 批次信息 · " + id)
				date, dateOK := tester.Find("Tag 批次时间 · " + id)
				summary, summaryOK := tester.Find("Tag 批次状态 · " + id)
				if !infoOK || !dateOK || date.W <= 0 || date.X+date.W > info.X+info.W+.5 {
					t.Fatalf("%d dark=%t: batch date clipped in %s: info=%+v date=%+v", width, dark, id, info, date)
				}
				if (len(group.Item.Operations) > 1) != summaryOK || summaryOK && (summary.W <= 0 || summary.X+summary.W > info.X+info.W+.5 || summary.Y < date.Y+date.H) {
					t.Fatalf("%d dark=%t: wrong summary layout in %s: info=%+v date=%+v summary=%+v", width, dark, id, info, date, summary)
				}
				taskServicesBoundsWithin(t, tester, info, "复制发版通知 · "+id)
				var previousBranchesEnd float32
				for _, record := range group.Visible {
					name, nameOK := tester.Find(record.ServiceName)
					tag, tagOK := tester.Find(record.Tag)
					if !nameOK || !tagOK || name.W <= 0 || tag.W <= 0 || !tagHistoryBoundsNear(name.Y, tag.Y) || name.X+name.W >= tag.X {
						t.Fatalf("%d dark=%t: service and Tag did not share a row: name=%+v tag=%+v", width, dark, name, tag)
					}
					branches, branchesOK := tester.Find("合并分支 · " + record.ID)
					if !branchesOK || name.Y < previousBranchesEnd || branches.Y < tag.Y+tag.H || branches.Y+branches.H >= info.Y {
						t.Fatalf("%d dark=%t: service rows must appear in order before the batch footer: tag=%+v branches=%+v footer=%+v", width, dark, tag, branches, info)
					}
					previousBranchesEnd = branches.Y + branches.H
				}
			}
			if tester.HasText(longName) || !tester.HasText("构建成功 1/2，失败 1 · UAT 成功 1/2，未核对 1") {
				t.Fatal("multi-record batch should show its outcomes without repeating the task title")
			}
			if groups[1].Item.CreatedAt != "2026-10-14 16:45:48" || groups[1].Item.UpdatedAt != "2030-01-01 01:02:03" {
				t.Fatal("group creation time was replaced with last update/refresh time")
			}
		}
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	want := "批次创建于 " + time.Date(2026, 10, 15, 13, 48, 3, 0, location).Local().Format("2006-01-02 15:04")
	for _, input := range []string{"2026-10-15 13:48:03", "2026-10-15T05:48:03Z"} {
		if got := tagHistoryBatchTimeLabel(input); got != want {
			t.Fatalf("wrong local numeric creation label: %q", got)
		}
	}
	if tagHistoryBatchTimeLabel("unknown") != "批次创建时间未知" {
		t.Fatal("unknown creation time was replaced with a different timestamp")
	}
}

func TestTagHistoryBatchSummaryUsesFullBatch(t *testing.T) {
	s := tagLayoutFixture(t)
	groups := filterTagHistory(s.taskTagHistoryRecords("task-a"), "ios-transit-service", false)
	if len(groups) != 1 || len(groups[0].Visible) != 1 {
		t.Fatalf("wrong filtered batch fixture: %+v", groups)
	}
	summary := s.tagHistoryBatchSummary(groups[0].Item.Operations)
	if summary.text() != "构建成功 1/2，失败 1 · UAT 成功 1/2，未核对 1" || !summary.hasFailures() {
		t.Fatalf("filtered rows changed the complete cohort: %+v", summary)
	}
}

func TestTagHistoryBatchSummaryCountsAServiceOnlyAfterAllTagsSucceed(t *testing.T) {
	s := tagLayoutFixture(t)
	first := tagHistoryOperation(s.snapshot.TagHistory[1])
	second := first
	second.OperationID, second.ModuleID = "second-tag", "secondary-module"
	operations := []domain.TagOperation{first, second}
	for _, tc := range []struct {
		name, want string
		change     func(*domain.TagOperation)
		failure    bool
	}{
		{"all-succeeded", "构建成功 1/1 · UAT 成功 1/1", func(*domain.TagOperation) {}, false},
		{"build-pending", "构建成功 0/1 · UAT 成功 0/1", func(op *domain.TagOperation) {
			op.GenbuStatus.Build, op.GenbuStatus.UAT = domain.GenbuBuilding, domain.GenbuInitial
		}, false},
		{"uat-failed", "构建成功 1/1 · UAT 成功 0/1，失败 1", func(op *domain.TagOperation) {
			op.GenbuStatus.UAT = domain.GenbuFailed
		}, true},
		{"missing-observation", "构建未核对 1 · UAT 未核对 1", func(op *domain.TagOperation) {
			op.GenbuStatus.NotFound = true
		}, false},
		{"stale-observation", "构建未核对 1 · UAT 未核对 1", func(op *domain.TagOperation) {
			failure := "fixture Genbu timeout"
			op.GenbuStatus.FailureReason = &failure
		}, false},
		{"tag-failed", "构建未核对 1 · UAT 未核对 1 · Tag 异常 1", func(op *domain.TagOperation) {
			op.State = domain.TagOperationFailed
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			operations[1] = second
			tc.change(&operations[1])
			summary := s.tagHistoryBatchSummary(operations)
			if summary.text() != tc.want || summary.hasFailures() != tc.failure {
				t.Fatalf("got %q, has failure %v", summary.text(), summary.hasFailures())
			}
		})
	}
	s.snapshot.ConfigJSON = strings.ReplaceAll(s.snapshot.ConfigJSON, `"genbuProbeEnabled":true`, `"genbuProbeEnabled":false`)
	summary := s.tagHistoryBatchSummary([]domain.TagOperation{first, second})
	if summary.text() != "构建未核对 1 · UAT 未核对 1" || summary.hasFailures() {
		t.Fatalf("disabled Genbu probe appeared conclusive: %+v", summary)
	}
}

type tagLayoutCaptureBackend struct{ actions chan application.Action }

func (b *tagLayoutCaptureBackend) Snapshot(context.Context) (application.Snapshot, error) {
	return application.Snapshot{}, nil
}
func (b *tagLayoutCaptureBackend) Dispatch(_ context.Context, action application.Action) (application.ActionResult, error) {
	b.actions <- action
	return application.ActionResult{}, nil
}

func TestTagHistoryGroupSelectionRequestAndStaleConfirmation(t *testing.T) {
	s := tagLayoutFixture(t)
	backend := &tagLayoutCaptureBackend{actions: make(chan application.Action, 1)}
	s.backend, s.backendGate = backend, make(chan struct{}, 1)
	tester := tagLayoutTester(s, 900, false)
	for _, click := range []string{"管理历史", "全选"} {
		if err := tester.Click(click); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.releaseUnit.state.tagHistory.Selected) != 2 || !tester.HasText("已选 2 批") {
		t.Fatal("select-all counted records instead of complete current-task groups")
	}
	for _, click := range []string{"全选", "选择批次 batch", "删除所选", "确认删除"} {
		if err := tester.Click(click); err != nil {
			t.Fatal(err)
		}
	}
	var request application.Action
	select {
	case request = <-backend.actions:
	case <-time.After(time.Second):
		t.Fatal("confirmed whole-batch request did not reach memory backend")
	}
	if request.Kind != "tag.history.delete" || request.TaskID != "task-a" || !reflect.DeepEqual(request.Payload["operationIds"], []string{"failed", "success"}) || payloadString(request.Payload, "tagHistoryHome") != s.snapshot.Home || payloadString(request.Payload, "tagHistoryTaskPath") != s.taskUnit.state.tasks[0].path || payloadString(request.Payload, "tagHistoryTaskCreatedAt") != s.taskUnit.state.tasks[0].createdAt {
		t.Fatalf("request lost complete-group or task confirmation identity: %+v", request)
	}
	s.cancelOperation()
	s.busy = false
	s.beginTagHistoryDelete(false)
	s.snapshot.TagHistory = append(s.snapshot.TagHistory, application.TagRecord{ID: "new-member", TaskID: "task-a", BatchID: "batch", State: "SUCCESS"})
	s.ensureTagHistoryView()
	if s.releaseUnit.state.tagHistory.DeleteOpen || s.releaseUnit.state.tagHistory.Error == "" {
		t.Fatal("changed batch membership kept a stale partial deletion confirmation")
	}
	s.taskUnit.state.tasks = append(s.taskUnit.state.tasks, task{id: "task-b", path: filepath.Join(t.TempDir(), "task-b"), createdAt: "b-created"})
	s.taskUnit.state.selected = 1
	stateB := s.ensureTagHistoryView()
	stateB.Selected["other-task"] = true
	before := append([]application.TagRecord(nil), s.snapshot.TagHistory...)
	s.applyDeliveryActionResult(request, application.ActionResult{Data: application.TagHistoryMutationResult{Records: []application.TagRecord{}}})
	if !stateB.Selected["other-task"] || !reflect.DeepEqual(before, s.snapshot.TagHistory) {
		t.Fatal("late other-task deletion response changed current selection/history")
	}
}

func TestTagHistoryUnknownFailureAndTooltip(t *testing.T) {
	s := tagLayoutFixture(t)
	s.snapshot.TagHistory = s.snapshot.TagHistory[:1]
	record := &s.snapshot.TagHistory[0]
	publishedTag := record.Tag
	record.GenbuStatus = domain.GenbuTagProbeStatus{}
	tester := tagLayoutTester(s, 480, false)
	if !tester.HasText("构建 未知") || !tester.HasText("UAT 未知") || tester.HasText("构建成功") {
		t.Fatal("empty remote state inferred local Tag success")
	}
	record.State, record.Tag, record.Detail = "FAILED", "", "fixture: push rejected"
	failure := "fixture: Genbu unavailable"
	record.GenbuStatus.FailureReason = &failure
	publishTagTestState(s)
	tester.Frame()
	if !tester.HasText("Tag 创建失败") || !tester.HasText(record.Detail) || tester.HasText(failure) || !tester.HasText("尚未生成 Tag") || tester.HasText("构建 未知") || tester.HasText("UAT 未知") {
		t.Fatal("local failure was lost or a missing Tag displayed remote state")
	}
	branches := record.SourceBranch + " → " + record.TargetBranch
	branchRect, _ := tester.Find("合并分支 · running")
	tester.MoveTo(ui.Point{X: branchRect.X + branchRect.W/2, Y: branchRect.Y + branchRect.H/2})
	tester.Advance(650 * time.Millisecond)
	count := 0
	for _, text := range tester.Texts() {
		if text == branches {
			count++
		}
	}
	if count < 1 {
		t.Fatal("complete source and target branch tooltip missing")
	}
	record.State, record.Tag = "SUCCESS", publishedTag
	record.GenbuStatus = domain.GenbuTagProbeStatus{NotFound: true, Build: domain.GenbuSuccess, UAT: domain.GenbuSuccess, ProbeService: record.ServiceName}
	tester.MoveTo(ui.Point{})
	publishTagTestState(s)
	tester.Frame()
	if !tester.HasText("未找到该 Tag") || !tester.HasText("构建 未知") || tester.HasText("构建 成功") {
		t.Fatal("not-found state showed stale success")
	}
}
