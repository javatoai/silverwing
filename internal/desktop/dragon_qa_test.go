package desktop

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/ui"
)

const dragonQATestRequirement = "https://project.feishu.cn/obt/userstory/detail/7160000000"
const dragonQATestApproval = "https://dragon.snowballtech.com/#/workorder/detail/1234"

type dragonQATestBackend struct {
	application.Backend
	status func(context.Context, application.DragonQATask) (application.DragonQAState, error)
	submit func(context.Context, application.DragonQASubmitRequest) (application.DragonQAState, error)
}

func (b *dragonQATestBackend) DragonQAStatus(ctx context.Context, task application.DragonQATask) (application.DragonQAState, error) {
	return b.status(ctx, task)
}

func (b *dragonQATestBackend) SubmitDragonQA(ctx context.Context, request application.DragonQASubmitRequest) (application.DragonQAState, error) {
	return b.submit(ctx, request)
}

func (*dragonQATestBackend) RecheckDragonQA(context.Context, application.DragonQATask, string) (application.DragonQAState, error) {
	panic("unexpected approval check")
}

func (*dragonQATestBackend) RetryDragonQAComment(context.Context, application.DragonQATask) (application.DragonQAState, error) {
	panic("unexpected comment retry")
}

type dragonQAHistoryTestBackend struct {
	*dragonQATestBackend
	refresh func(application.DragonQATask, string) (application.DragonQAState, error)
}

func (b *dragonQAHistoryTestBackend) RefreshDragonQAApproval(_ context.Context, task application.DragonQATask, id string) (application.DragonQAState, error) {
	return b.refresh(task, id)
}

func dragonQATestApp(t *testing.T) *app {
	t.Helper()
	home := t.TempDir()
	s := &app{backend: &dragonQATestBackend{}, page: "tasks", snapshot: application.Snapshot{Home: home}, inputs: make(map[string]*string)}
	s.taskUnit.state.tasks = []task{
		{id: "a", path: filepath.Join(home, "a"), createdAt: "created-a", title: "任务甲", groupID: "group"},
		{id: "b", path: filepath.Join(home, "b"), createdAt: "created-b", title: "任务乙"},
	}
	s.settingsUnit.state.configJSON = `{"tagEnabled":true}`
	seedPlatformConnectionsForDesktopTest(s, false, true)
	return s
}

func TestDragonQATaskBranchToolbar(t *testing.T) {
	s := dragonQATestApp(t)
	s.snapshot.Groups = []application.Group{{ID: "group"}}
	s.taskUnit.state.tasks[0].workspaces = []application.Workspace{{
		ServiceID: "svc", ModuleID: "module", Name: "Service", State: "READY",
		Record: domain.ServiceWorkspace{TagEnabled: true},
	}}
	tester := ui.NewTester(func() { s.taskWorkspaceDetail(setTheme(false)) }, 800, 560)
	entry, entryFound := tester.Find("青龙提测")
	batch, batchFound := tester.Find("批量构建 Tag")
	if !entryFound || !batchFound || entry.W != batch.W || entry.H != batch.H || entry.X < batch.X+batch.W || entry.X-batch.X-batch.W > 10 {
		t.Fatalf("toolbar entry not adjacent to batch Tag: Dragon %+v/%t, Tag %+v/%t", entry, entryFound, batch, batchFound)
	}
	if dragonQAIconBitmap() == nil {
		t.Fatal("the Dragon icon did not decode")
	}
	if err := tester.Click("青龙提测"); err != nil {
		t.Fatal(err)
	}
	if state := s.taskUnit.state.dragonQA; state == nil || !state.open {
		t.Fatal("clicking the Dragon icon did not open the QA dialog")
	}
	s.tab = taskTagTab
	publishTagTestState(s)
	tester.Frame()
	if tester.HasText("青龙提测") {
		t.Fatal("Tag tab exposed the Dragon QA action")
	}
	s.tab, s.page = 0, "archive"
	s.taskUnit.state.tasks[0].archived = true
	publishTagTestState(s)
	tester.Frame()
	if tester.HasText("青龙提测") {
		t.Fatal("archived task exposed the Dragon QA action")
	}
}

func TestDragonQAFormAndResultActions(t *testing.T) {
	s := dragonQATestApp(t)
	s.openDragonQA(s.taskUnit.currentTask())
	state := s.taskUnit.state.dragonQA
	state.loaded = true
	state.result = application.DragonQAState{TaskID: "a", RequirementURL: dragonQATestRequirement}
	first := application.DragonQAService{ID: "branch-suite", Name: "miXeD-名称.API"}
	second := application.DragonQAService{ID: "other", Name: "other"}
	state.setServices([]application.DragonQAService{first, first, second})
	tester := ui.NewTester(func() { s.renderDragonQADialog(setTheme(false)) }, 610, 550)
	if !state.syncComment || !state.canSubmit() || !reflect.DeepEqual(state.selectedServices(), []application.DragonQAService{first, second}) {
		t.Fatalf("incorrect form defaults: %+v", state)
	}
	if err := tester.Click("提测服务 miXeD-名称.API"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("同步审批链接到 Meego 需求评论"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(state.selectedServices(), []application.DragonQAService{second}) || state.syncComment {
		t.Fatalf("checkbox changes were not synchronized: %+v", state)
	}
	tester.Resize(410, 430)
	if _, ok := tester.Find("提交提测"); !ok {
		t.Fatal("short window clipped the submit footer")
	}
	state.result = application.DragonQAState{
		TaskID: "a", Phase: application.DragonQAUnknown, Candidates: []application.DragonQACandidate{{
			ApprovalID: "900", ApprovalURL: "https://dragon.snowballtech.com/#/workorder/detail/900",
			Apps: []string{"other"}, CreatedAt: "2026-11-20T16:21:42+08:00",
		}},
	}
	publishTagTestState(s)
	tester.Frame()
	if !tester.HasText("核查审批") || !tester.HasText("确认为本次审批") || tester.HasText("提交提测") {
		t.Fatal("ambiguous approval should offer reconciliation only")
	}
	state.result = application.DragonQAState{
		TaskID: "a", Phase: application.DragonQAApproved, ApprovalID: "1234", ApprovalURL: dragonQATestApproval,
		CommentStatus: application.DragonQACommentUnknown,
	}
	publishTagTestState(s)
	tester.Frame()
	if !tester.HasText("打开审批") || !tester.HasText("核对评论") || tester.HasText("提交提测") || tester.HasText("核查审批") {
		t.Fatal("saved approval should offer its link and comment reconciliation only")
	}
	if err := tester.Click("打开审批"); err != nil {
		t.Fatal(err)
	}
	if urls := tester.OpenedURLs(); !reflect.DeepEqual(urls, []string{dragonQATestApproval}) {
		t.Fatalf("opened link differs from the stored receipt: %q", urls)
	}
	if err := tester.Click("复制链接"); err != nil {
		t.Fatal(err)
	}
	if copied := tester.Clipboard(); copied != dragonQATestApproval {
		t.Fatalf("copied link differs from the stored receipt: %q", copied)
	}
	state.result.CommentStatus = application.DragonQACommentFailed
	publishTagTestState(s)
	tester.Frame()
	if !tester.HasText("补发评论") || tester.HasText("提交提测") {
		t.Fatal("failed comment should only offer a separate comment retry")
	}
	state.result.CommentStatus = application.DragonQACommentSynced
	publishTagTestState(s)
	tester.Frame()
	if tester.HasText("补发评论") || tester.HasText("核对评论") {
		t.Fatal("synced comment still offers a retry")
	}
}

func TestDragonQAReceiptDisplaysServiceScope(t *testing.T) {
	s := dragonQATestApp(t)
	s.openDragonQA(s.taskUnit.currentTask())
	state := s.taskUnit.state.dragonQA
	state.loaded = true
	old := application.DragonQAService{ID: "old", Name: "old-service"}
	added := application.DragonQAService{ID: "new", Name: "new-service"}
	unselected := application.DragonQAService{ID: "optional", Name: "other-service"}
	rename := application.DragonQAServiceRename{
		Before: application.DragonQAService{ID: "rename", Name: "previous-name"},
		After:  application.DragonQAService{ID: "rename", Name: "current-name"},
	}
	state.result = application.DragonQAState{
		TaskID: "a", Phase: application.DragonQAApproved, ApprovalID: "1234", ApprovalURL: dragonQATestApproval,
		Services: []application.DragonQAService{old, rename.Before},
		ServiceChanges: application.DragonQAServiceChanges{
			Added: []application.DragonQAService{added}, Removed: []application.DragonQAService{old}, Unselected: []application.DragonQAService{unselected},
			Renamed: []application.DragonQAServiceRename{rename},
		},
	}
	tester := ui.NewTester(func() { s.renderDragonQADialog(setTheme(false)) }, 640, 560)
	for _, expected := range []string{
		"提测审批已创建", "打开审批", "提交时所选服务 · old-service、previous-name", "任务新增服务 · new-service",
		"已从任务移除的提测服务 · old-service", "提交时未勾选的服务 · other-service", "任务服务已改名 · previous-name → current-name",
	} {
		if !tester.HasText(expected) {
			t.Fatalf("receipt is missing %q", expected)
		}
	}
	if tester.HasText("提交提测") || tester.HasText("审批已通过") {
		t.Fatal("the service comparison allowed a new submission or implied approval")
	}

	state.result.ServiceChanges = application.DragonQAServiceChanges{
		Removed: []application.DragonQAService{old}, LegacyCurrentOnly: []application.DragonQAService{unselected, added},
	}
	publishTagTestState(s)
	tester.Frame()
	if !tester.HasText("旧回执之外的当前服务 · other-service、new-service") || tester.HasText("任务新增服务") || tester.HasText("提交时未勾选的服务") {
		t.Fatal("legacy receipt must explain its service difference without asserting when services were added")
	}
}

func TestDragonQAFormEligibilityAndExplicitFollowup(t *testing.T) {
	s := dragonQATestApp(t)
	s.openDragonQA(s.taskUnit.currentTask())
	state := s.taskUnit.state.dragonQA
	state.loaded = true
	first := application.DragonQAService{ID: "api", Name: "api-service"}
	duplicate := application.DragonQAService{ID: "api-alt", Name: "bp-api"}
	unmapped := application.DragonQAService{ID: "feign", Name: "feign-client"}
	options := []application.DragonQAServiceOption{
		{Service: first, Application: "api", AppID: "123"},
		{Service: duplicate, Application: "api", AppID: "123", Unavailable: "与 api-service 对应同一青龙应用"},
		{Service: unmapped, Unavailable: "无匹配的青龙应用"},
	}
	state.result = application.DragonQAState{TaskID: "a", RequirementURL: dragonQATestRequirement, Options: options}
	state.setServices(nil)
	tester := ui.NewTester(func() { s.renderDragonQADialog(setTheme(false)) }, 570, 630)
	captureDesktopTestFrame(t, tester, "dragon-qa-select-services")
	if !reflect.DeepEqual(state.selectedServices(), []application.DragonQAService{first}) ||
		!tester.HasText("无匹配的青龙应用") || !tester.HasText("与 api-service 对应同一青龙应用") {
		t.Fatal("the default selection included unavailable or duplicate applications")
	}
	if _, found := tester.Find("提测服务 feign-client"); found {
		t.Fatal("an unavailable application is selectable")
	}
	state.result.Phase, state.result.ApprovalID, state.result.ApprovalURL = application.DragonQAApproved, "1234", dragonQATestApproval
	state.result.ApprovalStatus, state.result.ApprovalHandlers = "测试审批", []string{"验收同事"}
	newService := application.DragonQAService{ID: "ats", Name: "android-transit-service"}
	state.result.Supplement = []application.DragonQAServiceOption{{Service: newService, Application: "ats", AppID: "456"}}
	publishTagTestState(s)
	tester.Frame()
	captureDesktopTestFrame(t, tester, "dragon-qa-approval")
	if !tester.HasText("当前处理人 · 验收同事") || tester.HasText("提交提测") {
		t.Fatal("a created approval lost its progress or offered an implicit new submission")
	}
	if err := tester.Click("补充新增服务"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !state.canSubmit() || state.syncComment || state.followup != application.DragonQASupplement ||
		!reflect.DeepEqual(state.selectedServices(), []application.DragonQAService{newService}) || !tester.HasText("提交补充提测") {
		t.Fatal("follow-up form omitted the limited scope or required explicit submission")
	}
	if err := tester.Click("返回审批"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if state.canSubmit() || state.result.ApprovalID != "1234" || !tester.HasText("打开审批") {
		t.Fatal("back from follow-up lost the original approval")
	}
}

func TestDragonQAHistoricalRefreshAndReapplyKeepReceiptScope(t *testing.T) {
	s := dragonQATestApp(t)
	s.openDragonQA(s.taskUnit.currentTask())
	state := s.taskUnit.state.dragonQA
	state.loaded = true
	service := application.DragonQAService{ID: "app", Name: "operation-app"}
	const priorID = "900"
	state.result = application.DragonQAState{
		TaskID: "a", RequirementURL: dragonQATestRequirement, Phase: application.DragonQAApproved,
		ApprovalID: "1234", ApprovalURL: dragonQATestApproval,
		Previous: []application.DragonQAPreviousApproval{{
			ID: priorID, URL: "https://dragon.snowballtech.com/#/workorder/detail/900",
			AttemptedAt: time.Date(2026, 12, 16, 7, 0, 0, 0, time.UTC), Services: []application.DragonQAService{service},
		}},
	}
	refreshed := state.result
	refreshed.Previous = append([]application.DragonQAPreviousApproval(nil), state.result.Previous...)
	refreshed.Previous[0].Status, refreshed.Previous[0].Handlers = "已拒绝", []string{"历史审批人"}
	refreshed.Previous[0].CheckedAt = time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	refreshed.Previous[0].Reapply = []application.DragonQAServiceOption{{Service: service, AppID: "123"}}
	submitted := make(chan application.DragonQASubmitRequest, 1)
	s.backend = &dragonQAHistoryTestBackend{
		dragonQATestBackend: &dragonQATestBackend{
			status: func(context.Context, application.DragonQATask) (application.DragonQAState, error) {
				return refreshed, nil
			},
			submit: func(_ context.Context, request application.DragonQASubmitRequest) (application.DragonQAState, error) {
				submitted <- request
				return refreshed, nil
			},
		},
		refresh: func(task application.DragonQATask, id string) (application.DragonQAState, error) {
			if task != state.scope.task || id != priorID {
				return refreshed, errors.New("unexpected history scope")
			}
			return refreshed, nil
		},
	}
	window := &refreshTestWindow{updates: make(chan func(), 4)}
	awaitUpdate := func() {
		t.Helper()
		select {
		case update := <-window.updates:
			update()
		case <-time.After(4 * time.Second):
			t.Fatal("historical approval action did not complete")
		}
	}
	tester := ui.NewTester(func() { s.renderDragonQADialog(setTheme(false)) }, 650, 810)
	if _, found := tester.Find("刷新历史审批 " + priorID); !found {
		t.Fatal("history is missing its refresh action")
	}
	if _, found := tester.Find("重新提测历史审批 " + priorID); found {
		t.Fatal("history offered reapply before denial was verified")
	}
	s.startDragonQAJob(window, state, dragonQARefresh, "foreign")
	if s.taskUnit.state.dragonQAJobs[state.scope] != nil {
		t.Fatal("a foreign approval entered the refresh queue")
	}
	s.startDragonQAJob(window, state, dragonQARefresh, priorID)
	awaitUpdate()
	publishTagTestState(s)
	tester.Frame()
	if state.err != "" || state.result.ApprovalID != "1234" || !tester.HasText("当前处理人 · 历史审批人") {
		t.Fatalf("history refresh affected the active receipt or omitted its handler: %+v, %q", state.result, state.err)
	}
	if err := tester.Click("重新提测历史审批 " + priorID); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !state.canSubmit() || !tester.HasText("驳回后重新提测 · 原审批 "+priorID) || !tester.HasText("重新提交提测") {
		t.Fatal("history action did not open the explicit reapply form")
	}
	s.startDragonQAJob(window, state, dragonQASubmit, "")
	awaitUpdate()
	select {
	case request := <-submitted:
		if request.DragonQATask != state.scope.task || request.Followup != application.DragonQAReapply ||
			request.AfterApproval != "1234" || request.OriginApproval != priorID || request.SyncComment ||
			!reflect.DeepEqual(request.Services, []application.DragonQAService{service}) {
			t.Fatalf("historical request did not bind both receipts and the selected service: %+v", request)
		}
	default:
		t.Fatal("historical reapply did not reach the backend")
	}
}

func TestDragonQASubmissionKeepsLatestObservedServiceScope(t *testing.T) {
	for _, newerInJob := range []bool{false, true} {
		s := dragonQATestApp(t)
		s.openDragonQA(s.taskUnit.currentTask())
		state := s.taskUnit.state.dragonQA
		job := &dragonQARunningJob{kind: dragonQASubmit, optionalCtx: context.Background()}
		s.taskUnit.state.dragonQAJobs = map[dragonQAScope]*dragonQARunningJob{state.scope: job}
		oldAt := time.Date(2026, 12, 16, 7, 0, 0, 0, time.UTC)
		old := application.DragonQAState{
			TaskID: "a", Phase: application.DragonQAApproved, ApprovalID: "1234", ApprovalURL: dragonQATestApproval,
			ServiceChanges: application.DragonQAServiceChanges{ObservedAt: oldAt},
		}
		fresh := old
		fresh.ServiceChanges.ObservedAt = oldAt.Add(time.Second)
		fresh.ServiceChanges.Added = []application.DragonQAService{{ID: "new", Name: "new-service"}}
		observed, completed := fresh, old
		if newerInJob {
			observed, completed = old, fresh
		}
		observed.CommentStatus, completed.CommentStatus = application.DragonQACommentPending, application.DragonQACommentSynced
		s.showDragonQAReceipt(state.scope, job, observed)
		s.finishDragonQAJob(state.scope, job, completed, nil)
		if state.result.ApprovalURL != dragonQATestApproval || state.result.CommentStatus != application.DragonQACommentSynced ||
			!reflect.DeepEqual(state.result.ServiceChanges, fresh.ServiceChanges) {
			t.Fatalf("scope and completed comment did not survive together (newer in job: %t): %+v", newerInJob, state.result)
		}
	}
}

func TestDragonQACommentCompletionRetainsReceiptWhenScopeIsUnavailable(t *testing.T) {
	for _, unavailable := range []bool{true, false} {
		s := dragonQATestApp(t)
		s.openDragonQA(s.taskUnit.currentTask())
		state := s.taskUnit.state.dragonQA
		state.loaded = true
		state.result = application.DragonQAState{
			TaskID: "a", Phase: application.DragonQAApproved, ApprovalID: "1234", ApprovalURL: dragonQATestApproval,
			CommentStatus: application.DragonQACommentFailed,
			Services:      []application.DragonQAService{{ID: "svc", Name: "submitted-service"}},
			ServiceChanges: application.DragonQAServiceChanges{
				ObservedAt: time.Date(2026, 12, 16, 7, 0, 0, 0, time.UTC),
				Added:      []application.DragonQAService{{ID: "added", Name: "observed-service"}},
			},
		}
		receipt := state.result
		job := &dragonQARunningJob{kind: dragonQAComment, receipt: &receipt, optionalCtx: context.Background()}
		s.taskUnit.state.dragonQAJobs = map[dragonQAScope]*dragonQARunningJob{state.scope: job}
		completed := receipt
		completed.CommentStatus = application.DragonQACommentSynced
		completed.ServiceChanges = application.DragonQAServiceChanges{Unavailable: unavailable}
		s.finishDragonQAJob(state.scope, job, completed, nil)

		tester := ui.NewTester(func() { s.renderDragonQADialog(setTheme(false)) }, 640, 560)
		if state.result.ApprovalID != receipt.ApprovalID || state.result.ApprovalURL != receipt.ApprovalURL ||
			state.result.CommentStatus != application.DragonQACommentSynced || !tester.HasText("打开审批") ||
			!tester.HasText("提交时所选服务 · submitted-service") || !tester.HasText("已同步") {
			t.Fatalf("stored approval or completed comment was lost: %+v", state.result)
		}
		if tester.HasText("当前任务服务清单无法核对") != unavailable || tester.HasText("任务新增服务 · observed-service") == unavailable {
			t.Fatalf("completed scope did not distinguish refresh failure from no observation (unavailable: %t): %+v", unavailable, state.result.ServiceChanges)
		}
	}
}

func TestDragonQATaskReadErrorDropsScopeFromFallbackReceipt(t *testing.T) {
	s := dragonQATestApp(t)
	s.openDragonQA(s.taskUnit.currentTask())
	state := s.taskUnit.state.dragonQA
	receipt := application.DragonQAState{
		TaskID: "a", Phase: application.DragonQAApproved, ApprovalID: "1234", ApprovalURL: dragonQATestApproval,
		CommentStatus: application.DragonQACommentFailed,
		Services:      []application.DragonQAService{{ID: "submitted", Name: "submitted-service"}},
		ServiceChanges: application.DragonQAServiceChanges{
			ObservedAt: time.Date(2026, 12, 16, 7, 0, 0, 0, time.UTC),
			Added:      []application.DragonQAService{{ID: "observed", Name: "old-observation"}},
		},
	}
	state.result, state.loaded = receipt, true
	job := &dragonQARunningJob{kind: dragonQAComment, receipt: &receipt, optionalCtx: context.Background()}
	s.taskUnit.state.dragonQAJobs = map[dragonQAScope]*dragonQARunningJob{state.scope: job}
	const message = "提测所属任务已变化，请重新打开"
	s.finishDragonQAJob(state.scope, job, application.DragonQAState{
		TaskID: state.scope.task.TaskID, ServiceChanges: application.DragonQAServiceChanges{Unavailable: true},
	}, errors.New(message))

	tester := ui.NewTester(func() { s.renderDragonQADialog(setTheme(false)) }, 640, 560)
	if state.result.ApprovalURL != receipt.ApprovalURL || state.result.CommentStatus != receipt.CommentStatus ||
		!tester.HasText("打开审批") || !tester.HasText("提交时所选服务 · submitted-service") || !tester.HasText("同步失败") {
		t.Fatalf("the task read failure hid the last known approval or comment status: %+v", state.result)
	}
	if !tester.HasText(message) || !tester.HasText("当前任务服务清单无法核对") || tester.HasText("任务新增服务 · old-observation") {
		t.Fatalf("the task read failure showed an old comparison or hid its error: %+v, %q", state.result.ServiceChanges, state.err)
	}
}

func TestDragonQABackgroundReceiptStaysWithOriginatingTask(t *testing.T) {
	s := dragonQATestApp(t)
	window := &refreshTestWindow{updates: make(chan func(), 4)}
	service := application.DragonQAService{ID: "svc", Name: "MiXeD 原服务"}
	form := func(id string) application.DragonQAState {
		return application.DragonQAState{TaskID: id, RequirementURL: dragonQATestRequirement, Services: []application.DragonQAService{service}}
	}
	receipt := form("a")
	receipt.Phase, receipt.ApprovalID, receipt.ApprovalURL = application.DragonQAApproved, "1234", dragonQATestApproval
	receipt.CommentStatus = application.DragonQACommentPending
	submitted := make(chan application.DragonQASubmitRequest, 2)
	finishComment := make(chan struct{})
	var releaseComment sync.Once
	release := func() { releaseComment.Do(func() { close(finishComment) }) }
	var receiptStored, commentSynced atomic.Bool
	t.Cleanup(release)
	s.backend = &dragonQATestBackend{
		status: func(_ context.Context, task application.DragonQATask) (application.DragonQAState, error) {
			if task.TaskID == "a" && receiptStored.Load() {
				result := receipt
				if commentSynced.Load() {
					result.CommentStatus = application.DragonQACommentSynced
				}
				return result, nil
			}
			return form(task.TaskID), nil
		},
		submit: func(_ context.Context, request application.DragonQASubmitRequest) (application.DragonQAState, error) {
			submitted <- request
			<-finishComment
			result := receipt
			result.CommentStatus = application.DragonQACommentSynced
			commentSynced.Store(true)
			return result, nil
		},
	}
	awaitUpdate := func() {
		t.Helper()
		select {
		case update := <-window.updates:
			update()
		case <-time.After(4 * time.Second):
			t.Fatal("Dragon QA did not complete its UI update")
		}
	}
	s.openDragonQA(s.taskUnit.currentTask())
	a := s.taskUnit.state.dragonQA
	s.startDragonQAJob(window, a, dragonQALoad, "")
	awaitUpdate()
	a.remark = "保留备注\n原内容"
	s.startDragonQAJob(window, a, dragonQASubmit, "")
	s.startDragonQAJob(window, a, dragonQASubmit, "")
	select {
	case request := <-submitted:
		if request.DragonQATask != a.scope.task || request.RequirementURL != dragonQATestRequirement ||
			request.Remark != a.remark || !request.SyncComment || !reflect.DeepEqual(request.Services, []application.DragonQAService{service}) {
			t.Fatalf("submission differs from visible form: %+v", request)
		}
	case <-time.After(time.Second):
		t.Fatal("selected payload did not reach backend")
	}
	receiptStored.Store(true)
	awaitUpdate()
	if a.result.ApprovalURL != dragonQATestApproval || a.result.CommentStatus != application.DragonQACommentPending ||
		s.taskUnit.state.dragonQAJobs[a.scope] == nil {
		t.Fatal("approval link was unavailable while Meego comment was pending")
	}
	s.taskUnit.state.selected = 1
	s.openDragonQA(s.taskUnit.currentTask())
	b := s.taskUnit.state.dragonQA
	s.startDragonQAJob(window, b, dragonQALoad, "")
	awaitUpdate()
	release()
	awaitUpdate()
	if s.taskUnit.state.dragonQA != b || b.result.TaskID != "b" || b.result.ApprovalURL != "" || !b.canSubmit() || len(submitted) != 0 {
		t.Fatalf("task A completion leaked into task B or resubmitted: %+v", b)
	}
	s.taskUnit.state.selected = 0
	s.openDragonQA(s.taskUnit.currentTask())
	a = s.taskUnit.state.dragonQA
	s.startDragonQAJob(window, a, dragonQALoad, "")
	awaitUpdate()
	if a.result.ApprovalURL != dragonQATestApproval || a.result.CommentStatus != application.DragonQACommentSynced || a.canSubmit() {
		t.Fatalf("reopened task A lost its saved result: %+v", a)
	}
}
