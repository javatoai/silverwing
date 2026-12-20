package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func TestTagBatchPreviewConflictRetryAndReselect(t *testing.T) {
	for _, dark := range []bool{false, true} {
		s, state, tester := tagBuildSelectionFixture(t, 360, dark)
		win := newTagDesktopTestWindow()
		s.ensureTagDesktopJobs().window = win
		backend := &tagPreviewTestBackend{tagLayoutCaptureBackend: &tagLayoutCaptureBackend{actions: make(chan application.Action, 1)}}
		wantScope := s.tagJobScope()
		backend.check = func(_ context.Context, scope application.TagJobScope, keys []string, id string) (application.TagBatchPreview, error) {
			if scope != wantScope || len(keys) != 2 || (id != "" && id != "approved") {
				return application.TagBatchPreview{}, errors.New("unexpected request")
			}
			preview := tagReadyPreview(keys)
			if id == "" {
				preview.Ready = false
				preview.Items[1].Error = "目标分支存在冲突"
				preview.Items[1].ConflictFiles = []string{"src/file.go"}
				preview.Items[1].Worktree = "D:/isolated"
			}
			return preview, nil
		}
		s.backend = backend
		click := func(text string) {
			t.Helper()
			if err := tester.Click(text); err != nil {
				t.Fatal(err)
			}
			win.until(t, func() bool { return state.Checking == nil })
			tester.Frame()
		}
		click("全选")
		click("开始预检")
		for _, w := range state.Workspaces {
			if !tester.HasText(w.Record.ServiceName + " · " + w.Record.ModuleName) {
				t.Fatalf("missing service name on module %s", w.ServiceID)
			}
		}
		if !tester.HasText("目标分支存在冲突") || !tester.HasText("冲突文件 · src/file.go") || !tester.HasText("隔离工作区 · D:/isolated") || tester.HasText("确认构建") {
			t.Fatalf("incorrect conflict preview %+v %s", state.Preview, state.Error)
		}
		click("复检")
		for _, title := range []string{"返回选择", "确认构建", "取消"} {
			row, ok := tester.Find(title)
			if !ok || row.X < 0 || row.X+row.W > 360 || row.H <= 0 {
				t.Fatalf("%s clipped: %+v", title, row)
			}
		}
		click("返回选择")
		click("api")
		if state.Preview != nil || len(state.Selected) != 1 || tester.HasText("确认构建") || len(backend.actions) != 0 {
			t.Fatal("old confirmation survived selection change")
		}
		tagDesktopClose(t, s, win)
	}
}

func TestTagBatchPreviewDistinguishesDefaultModules(t *testing.T) {
	for _, service := range []string{"gateway", "payment"} {
		w := application.Workspace{ServiceID: service, ModuleID: "default"}
		if got := tagPreviewName(w); got != service+" · default" {
			t.Fatalf("ambiguous module label %q", got)
		}
	}
}

func TestTagBatchPreviewRechecksOnlyFailedModuleWithANewPlan(t *testing.T) {
	s, _, _ := tagBuildSelectionFixture(t, 720, false)
	s.releaseUnit.state.tagBuild = nil
	config, err := json.Marshal(map[string]any{
		"taskRoot": s.configString("taskRoot"), "tagEnabled": true, "optionalCLIs": map[string]bool{"genbu": true},
		"services": []map[string]any{{
			"id": "service", "displayName": "Service", "enabled": true, "repositoryId": "repo",
			"masterBranch": "origin/main", "testTagBaselineRef": "origin/uat", "genbuProbeEnabled": true, "genbuServiceName": "alias",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.snapshot.ConfigJSON, s.settingsUnit.state.configJSON = string(config), string(config)
	seedPlatformConnectionsForDesktopTest(s, true, false)
	win := newTagDesktopTestWindow()
	s.ensureTagDesktopJobs().window = win
	backend := &tagPreviewTestBackend{tagLayoutCaptureBackend: &tagLayoutCaptureBackend{actions: make(chan application.Action, 1)}}
	backend.check = func(_ context.Context, _ application.TagJobScope, keys []string, previous string) (application.TagBatchPreview, error) {
		if previous != "" || len(keys) != 1 || keys[0] != "service:job" {
			return application.TagBatchPreview{}, errors.New("wrong recheck request")
		}
		return tagReadyPreview(keys), nil
	}
	s.backend = backend
	history := s.ensureTagHistoryView()
	record := application.TagRecord{TaskID: "task", ID: "original", ServiceID: "service", ModuleID: "job", State: "SUCCESS",
		Tag: "1.2.3.beta-1", PreflightID: "consumed", GenbuStatus: domain.GenbuTagProbeStatus{ProbeService: "alias", Build: domain.GenbuFailed}}
	s.snapshot.TagHistory = []application.TagRecord{record}
	s.snapshot.TagHistory[0].GenbuStatus.Build = domain.GenbuSuccess
	s.recheckFailedTag(history, record)
	if s.releaseUnit.state.tagBuild != nil {
		t.Fatal("stale failure opened a new plan")
	}
	s.snapshot.TagHistory[0] = record
	for _, key := range []string{tagGenbuErrorKey(record.ID), tagGenbuTaskErrorKey(record.TaskID)} {
		message := "timeout"
		s.inputs[key] = &message
		s.recheckFailedTag(history, record)
		if s.releaseUnit.state.tagBuild != nil || s.tagFailedBuildConfirmed(record) {
			t.Fatal("failed refresh still offered a new tag")
		}
		delete(s.inputs, key)
	}
	s.snapshot.TagHistory[0].GenbuStatus.ProbeService = "old"
	s.recheckFailedTag(history, record)
	if s.releaseUnit.state.tagBuild != nil {
		t.Fatal("old service mapping authorized a new plan")
	}
	s.snapshot.TagHistory[0] = record
	s.recheckFailedTag(history, record)
	state := s.releaseUnit.state.tagBuild
	if state == nil {
		t.Fatal("missing recheck dialog")
	}
	win.until(t, func() bool { return state.Checking == nil })
	if state.Preview == nil || state.Preview.ID != "approved" || !state.Preview.Ready || len(backend.actions) != 0 {
		t.Fatalf("expected a review before pushing: %+v", state)
	}
	for _, status := range []domain.GenbuTagProbeStatus{
		{ProbeService: "alias", Build: domain.GenbuSuccess},
		{ProbeService: "alias", Build: domain.GenbuFailed, NotFound: true},
		{ProbeService: "old", Build: domain.GenbuFailed},
	} {
		s.snapshot.TagHistory[0].GenbuStatus = status
		state.Error = ""
		s.submitTagBuildBatch()
		if state.Error != "原 Tag 的构建失败状态已变化，请核对最新结果。" || len(backend.actions) != 0 || !state.Open {
			t.Fatalf("stale failure accepted at confirmation: %+v, %+v", status, state)
		}
	}
	tagDesktopClose(t, s, win)
}

func TestTagBatchPreviewStaleCancelAndRetry(t *testing.T) {
	for _, scenario := range []string{"cancel", "scope", "error", "duplicate", "mismatch"} {
		t.Run(scenario, func(t *testing.T) {
			s, state, tester := tagBuildSelectionFixture(t, 820, false)
			win := newTagDesktopTestWindow()
			s.ensureTagDesktopJobs().window = win
			defer tagDesktopClose(t, s, win)
			backend := &tagPreviewTestBackend{tagLayoutCaptureBackend: &tagLayoutCaptureBackend{actions: make(chan application.Action, 1)}}
			gate := make(chan struct{})
			backend.check = func(ctx context.Context, scope application.TagJobScope, keys []string, previous string) (application.TagBatchPreview, error) {
				select {
				case <-ctx.Done():
					return application.TagBatchPreview{}, ctx.Err()
				case <-gate:
				}
				if scenario == "error" {
					return application.TagBatchPreview{}, errors.New("读取失败")
				}
				if scenario == "mismatch" {
					keys = []string{"other:key"}
				}
				return tagReadyPreview(keys), nil
			}
			s.backend = backend
			if err := tester.Click("全选"); err != nil {
				t.Fatal(err)
			}
			if err := tester.Click("开始预检"); err != nil {
				t.Fatal(err)
			}
			worker := state.Checking
			if worker == nil {
				t.Fatal("worker missing")
			}
			s.previewTagBuildBatch(state)
			if state.Checking != worker {
				t.Fatal("duplicate preflight")
			}
			switch scenario {
			case "cancel":
				if err := tester.Click("取消"); err != nil {
					t.Fatal(err)
				}
				tester.Frame()
				select {
				case <-worker.done:
				case <-time.After(time.Second):
					t.Fatal("cancel left worker active")
				}
				if s.releaseUnit.state.tagBuild != nil {
					t.Fatal("cancelled dialog still open")
				}
				return
			case "scope":
				s.taskUnit.state.tasks[0].createdAt = "replacement"
			}
			close(gate)
			win.until(t, func() bool { return state.Checking == nil })
			if scenario == "duplicate" {
				if state.Preview == nil || !state.Preview.Ready {
					t.Fatal(state.Error)
				}
				delete(state.Selected, "service:job")
				s.submitTagBuildBatch()
			}
			if state.Error == "" || state.Preview != nil || len(backend.actions) != 0 {
				t.Fatalf("stale preview admitted: %+v", state)
			}
		})
	}
}

func TestTagBatchPreviewFailedValidationDropsOnlyUnstartedRecords(t *testing.T) {
	s, _, w := tagDesktopTestApp()
	defer tagDesktopClose(t, s, w)
	scope := s.tagJobScope()
	view := s.tagJobView(scope)
	initial := tagDesktopTestSnapshot(scope)
	s.acceptTagJobSnapshot(view, scope, initial, true)
	if len(s.snapshot.TagHistory) != 2 {
		t.Fatal("queued rows missing")
	}
	initial.Sequence++
	initial.Error = "目标分支已变化，请重新预检"
	initial.Busy = false
	initial.Items[0].Done, initial.Items[0].Record = true, nil
	if !s.acceptTagJobSnapshot(view, scope, initial, false) || len(s.snapshot.TagHistory) != 1 || s.snapshot.TagHistory[0].ID != initial.Items[1].OperationID || s.ensureTagHistoryView().Error != initial.Error {
		t.Fatal("unstarted row survived or error hidden")
	}
}
