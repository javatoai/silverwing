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
	s.snapshot.TagHistory = []application.TagRecord{
		{ID: "running", TaskID: "task-a", FolderName: "示例扩容适配", ServiceName: "transit-notification-service", Tag: "1.6.28.beta-4", State: "SUCCESS", CreatedAt: "2026-10-15 13:48:03", Updated: "2026-10-15 13:48:21", SourceBranch: "feature/example.user_1000000008_tns_scaleout", TargetBranch: "release/test", Detail: "transit-notification-service: 1.6.28.beta-4", BuildStatus: domain.BuildStatus{Build: domain.StageBuilding, CheckedAt: &checked}},
		{ID: "success", TaskID: "task-a", BatchID: "batch", FolderName: "示例扩容适配", ServiceName: "ios-transit-service", Tag: "3.0.35.beta-8", State: "SUCCESS", CreatedAt: "2026-10-14 16:46:19", Updated: "2026-10-15 13:48:23", SourceBranch: "feature/" + strings.Repeat("long-branch-name/", 12), TargetBranch: "release/" + strings.Repeat("target-branch/", 8), BuildStatus: domain.BuildStatus{Build: domain.StageSuccess, CheckedAt: &checked, BuiltCompletedAt: &completed, ReleasedCompletedAt: &completed, StoppedByNewerRelease: true}},
		{ID: "failed", TaskID: "task-a", BatchID: "batch", FolderName: "示例扩容适配", ServiceName: "android-transit-service", Tag: "3.11.82.beta-1", State: "SUCCESS", CreatedAt: "2026-10-14 16:45:48", Updated: "2026-10-15 13:48:23", SourceBranch: "feature/example.user_1000000008_tns_scaleout", TargetBranch: "release/test", BuildStatus: domain.BuildStatus{Build: domain.StageFailed, CheckedAt: &checked}},
		{ID: "other-task", TaskID: "task-b", ServiceName: "other-task-service", Tag: "other-tag", State: "SUCCESS"},
	}
	services := make([]map[string]any, 0, len(s.snapshot.TagHistory))
	for i := range s.snapshot.TagHistory {
		record := &s.snapshot.TagHistory[i]
		record.ServiceID = record.ServiceName
		record.BuildStatus.ProbeService = record.ServiceName
		services = append(services, map[string]any{
			"id": record.ServiceID, "displayName": record.ServiceName, "enabled": true,
			"repositoryId": "repo-" + record.ServiceID, "masterBranch": "origin/main",
			"testTagBaselineRef": "origin/release/test",
		})
	}
	config, err := json.Marshal(map[string]any{
		"taskRoot":     filepath.Join(root, "tasks"),
		"optionalCLIs": map[string]bool{"lark": true},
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
				for _, id := range []string{"running", "success", "failed"} {
					branches, ok := tester.Find("合并分支 · " + id)
					if !ok {
						t.Fatal("missing branches", id)
					}
					if branches.X < 0 || branches.X+branches.W > float32(width-28) || branches.H > 20 {
						t.Fatalf("branch row escaped/tried to wrap: %+v", branches)
					}
					source, sourceOK := tester.Find("来源分支 · " + id)
					target, targetOK := tester.Find("目标分支 · " + id)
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

func tagHistoryBoundsNear(a, b float32) bool {
	return math.Abs(float64(a-b)) <= 1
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
	s.snapshot.TagHistory[2].BuildStatus.Build = domain.StageSuccess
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
	want := "需求：" + title + "\n测试Tag已推送：\n\nandroid-transit-service · 3.11.82.beta-1\nios-transit-service · 3.0.35.beta-8"
	if got := tester.Clipboard(); got != want {
		t.Fatalf("clipboard should contain the complete selected batch, got %q", got)
	}
	feedback := "已复制：\n\n" + want + "\n\n请发送给：测试甲、" + email
	if !tester.HasText(feedback) || s.lastMessage != feedback || s.lastError != "" {
		t.Fatalf("copy feedback should include the cached test owners, got %q / %q", s.lastMessage, s.lastError)
	}

	// The hidden record changed after the group was rendered.
	s.snapshot.TagHistory[2].State = "FAILED"
	if err := tester.Click("复制发版通知 · batch"); err != nil {
		t.Fatal(err)
	}
	want = "需求：" + title + "\n测试Tag状态：\n\nandroid-transit-service · 3.11.82.beta-1 · Git 失败\nios-transit-service · 3.0.35.beta-8 · Tag 已推送"
	if got := tester.Clipboard(); got != want || !strings.HasSuffix(s.lastMessage, "请发送给：测试甲、"+email) {
		t.Fatalf("copy missed the current state of the hidden Tag: %q, %q", got, s.lastMessage)
	}
	select {
	case request := <-backend.actions:
		t.Fatalf("clipboard copy dispatched a business operation: %+v", request)
	default:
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
	select {
	case request := <-backend.actions:
		if request.Kind != "tag.history.refresh" {
			t.Fatal(request.Kind)
		}
	case <-time.After(time.Second):
		t.Fatal("refresh was not dispatched")
	}
	s.busy = false
	publishTagTestState(s)
	tester.Frame()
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
			if tester.HasText(longName) || !tester.HasText("推送成功 2/2") {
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
	if summary.text() != "推送成功 2/2" || summary.hasFailures() {
		t.Fatalf("filtered rows changed the complete cohort: %+v", summary)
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
	record.BuildStatus = domain.BuildStatus{}
	tester := tagLayoutTester(s, 480, false)
	if !tester.HasText("已推送") || tester.HasText("构建成功") {
		t.Fatal("empty remote state inferred local Tag success")
	}
	record.State, record.Tag, record.Detail = "FAILED", "", "fixture: push rejected"
	failure := "fixture: build unavailable"
	record.BuildStatus.FailureReason = &failure
	publishTagTestState(s)
	tester.Frame()
	if !tester.HasText("Tag 创建失败") || !tester.HasText(record.Detail) || tester.HasText(failure) || !tester.HasText("尚未生成 Tag") || tester.HasText("构建 未知") {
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
	record.BuildStatus = domain.BuildStatus{NotFound: true, Build: domain.StageSuccess, ProbeService: record.ServiceName}
	tester.MoveTo(ui.Point{})
	publishTagTestState(s)
	tester.Frame()
	if tester.HasText("未找到该 Tag") || !tester.HasText("已推送") || tester.HasText("构建 成功") {
		t.Fatal("not-found state showed stale success")
	}
}
func taskServicesBoundsWithin(t *testing.T, tester *ui.Tester, parent ui.Rect, label string) ui.Rect {
	t.Helper()
	bounds, ok := tester.Find(label)
	if !ok || bounds.W <= 0 || bounds.H <= 0 || bounds.X < parent.X || bounds.Y < parent.Y || bounds.X+bounds.W > parent.X+parent.W+0.5 || bounds.Y+bounds.H > parent.Y+parent.H+0.5 {
		t.Fatalf("%q bounds %+v (found %t) are outside %+v", label, bounds, ok, parent)
	}
	return bounds
}
