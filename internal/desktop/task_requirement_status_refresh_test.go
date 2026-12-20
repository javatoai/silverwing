package desktop

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func TestTaskRequirementMetadataSharesOnlyScopedLatestStatus(t *testing.T) {
	s := newApp(nil, Options{CapturePath: "isolated-task-requirement-metadata"})
	account := s.ensureRequirementIdentityJobs()
	account.confirmed, account.state, account.identity = true, application.RequirementIdentityAuthenticated, "account-one"
	s.observeRequirementListIdentity()
	state := &s.requirementUnit.state
	requirement := namingStatusItem("101", "原需求标题")
	requirement.Status = "开发中"
	requirement.WorkItem.MySprintEstimateDays = new("3")
	first := task{id: "first", path: `D:\tasks\first`, requirementURL: requirement.URL}
	peer := task{id: "peer", path: `D:\tasks\peer`, requirementURL: requirement.URL + "?ref=task"}
	unrelated := task{id: "unrelated", path: `D:\tasks\unrelated`, requirementURL: "https://project.feishu.cn/other/userstory/detail/101"}
	s.taskUnit.replaceTasks([]task{first, peer, unrelated}, 0)
	s.setTaskRequirementMetadata(peer.id, taskRequirementMetadataState{
		URL: peer.requirementURL, Status: requirementMetadataLoaded,
		Metadata: requirementMetadata{Title: new("另一任务保留的标题"), Status: new("开发中"), FetchedAt: 110},
	})
	listIdentity := s.currentRequirementListIdentity()
	priorSprint := requirementListSnapshotKey{identity: listIdentity, sprint: "fixture:100"}
	foreign := listIdentity
	foreign.account = "other-account"
	foreignSprint := requirementListSnapshotKey{identity: foreign, sprint: "fixture:100"}
	for _, key := range []requirementListSnapshotKey{priorSprint, foreignSprint} {
		state.requirementListJobs.snapshots[key] = requirementListViewSnapshot{items: []application.Requirement{requirement}, fetchedAt: 80}
	}
	state.requirements = []application.Requirement{requirement}
	state.requirementsFetchedAt = 100
	request := taskRequirementMetadataRead{
		target: taskRequirementStatusTargetFor(first), generation: 1, accountBound: true,
		identity: listIdentity, identityContext: s.currentRequirementIdentityContext(),
	}
	state.taskRequirementMetadataGeneration[first.id] = request.generation
	deliver := func(request taskRequirementMetadataRead, metadata requirementMetadata, err error) {
		s.finishTaskRequirementMetadata(request, context.Background(), state.taskRequirementMetadata[first.id],
			application.ActionResult{Data: metadata}, err)
	}
	metadata := requirementMetadata{
		Title: new("任务刚查到的标题"), Status: new("已验收"), FetchedAt: 250, StatusFetchedAt: 300,
	}
	deliver(request, metadata, nil)
	check := func() {
		t.Helper()
		if row := state.requirements[0]; row.Status != "已验收" || row.WorkItem.StatusFetchedAt != 300 ||
			row.Title != requirement.Title || *row.WorkItem.MySprintEstimateDays != "3" {
			t.Fatalf("ordinary metadata did not update just the list status: %+v", row)
		}
		if got := s.taskRequirementMetadataFor(peer).Metadata; got.Status == nil || *got.Status != "已验收" ||
			got.statusTime() != 300 || *got.Title != "另一任务保留的标题" ||
			s.taskRequirementMetadataFor(unrelated).Metadata.Status != nil {
			t.Fatalf("status did not fan out to the right tasks: %+v", got)
		}
		if state.requirementListJobs.snapshots[priorSprint].items[0].Status != "已验收" ||
			state.requirementListJobs.snapshots[foreignSprint].items[0].Status != "开发中" {
			t.Fatal("ordinary metadata missed the retained Sprint or escaped its account")
		}
	}
	check()
	stale := requirementMetadata{Status: new("进行中"), FetchedAt: 400, Stale: true, RefreshError: "请求失败"}
	older := requirementMetadata{Status: new("开发中"), FetchedAt: 420, StatusFetchedAt: 200}
	noStatus := requirementMetadata{Title: new("无状态响应"), FetchedAt: 430}
	for _, response := range []requirementMetadata{stale, older, noStatus} {
		deliver(request, response, nil)
		if got := s.taskRequirementMetadataFor(first).Metadata; *got.Status != "已验收" || got.statusTime() != 300 {
			t.Fatalf("invalid or stale result replaced the last status: %+v", got)
		}
		check()
	}
	deliver(request, requirementMetadata{}, errors.New("读取超时"))
	check()
	account.identity = "account-two"
	deliver(request, requirementMetadata{Status: new("已终止"), FetchedAt: 500}, nil)
	check()
	if _, exists := state.taskRequirementMetadata[first.id]; exists {
		t.Fatal("late metadata from the previous account was applied")
	}
}

func TestTaskStatusReadsUpdateRequirementRowsAndRetainedSprintSnapshots(t *testing.T) {
	s := newApp(nil, Options{CapturePath: "isolated-requirement-status-projection"})
	s.page, s.loading = "requirements", false
	identity := s.ensureRequirementIdentityJobs()
	identity.confirmed, identity.identity = true, "account-one"
	s.observeRequirementListIdentity()
	state := &s.requirementUnit.state
	listIdentity := s.currentRequirementListIdentity()
	active := namingStatusItem("101", "共享需求")
	active.Status, active.Participants = "开发中", []string{"测试人"}
	active.WorkItem.MySprintEstimateDays = new("1.5")
	active.WorkItem.Status = new(active.Status)
	activeSnapshot := active
	activeSnapshot.Title = "上一轮迭代的标题"
	other := namingStatusItem("101", "其他项目的同号需求")
	other.URL = "https://project.feishu.cn/another/userstory/detail/101"
	other.Status = "开发中"
	item := task{id: "task-101", path: `D:\tasks\shared`, requirementURL: active.URL + "#task"}
	s.taskUnit.replaceTasks([]task{item}, 0)
	state.requirementsSelectedSprintKey, state.requirementsFetchedAt = "fixture:200", 100
	state.requirements, state.requirementsLoaded = []application.Requirement{active, other}, true
	state.selectedRequirementKey = requirementKey(active)
	state.requirementListJobs.snapshots = map[requirementListSnapshotKey]requirementListViewSnapshot{
		{identity: listIdentity, sprint: "fixture:100"}: {
			items: []application.Requirement{activeSnapshot}, fetchedAt: 80, selected: requirementKey(active),
		},
	}
	presentation := s.requirementPagePresentation()
	presentation.search.Set("共享")
	presentation.filter.Set(requirementListLinked)
	refresh := func(mode taskStatusRefreshMode, desired string, stamp int64) {
		t.Helper()
		request := &taskRequirementStatusRefresh{
			mode: mode, identity: listIdentity, identityContext: s.currentRequirementIdentityContext(),
			taskRoot: s.configString("taskRoot"), targets: []taskRequirementStatusTarget{taskRequirementStatusTargetFor(item)},
		}
		state.taskStatusRefresh.current = request
		s.finishTaskRequirementStatusRefresh(request, application.RequirementStatuses{
			Items: []application.RequirementStatusResult{{URL: item.requirementURL, Status: desired, FetchedAt: stamp}},
		}, nil)
		s.syncRequirementViews()
	}
	assertStatus := func(rows []application.Requirement, status, title string) {
		t.Helper()
		expected := active
		expected.Title, expected.Status, expected.WorkItem.Status = title, status, new(status)
		if len(rows) == 0 {
			t.Fatal("missing the projected requirement")
		}
		expected.WorkItem.StatusFetchedAt = rows[0].WorkItem.StatusFetchedAt
		if !reflect.DeepEqual(rows[0], expected) {
			t.Fatalf("status did not update independently of other Sprint fields: %v", rows)
		}
	}
	snapshotKey := requirementListSnapshotKey{identity: listIdentity, sprint: "fixture:100"}
	for _, update := range []struct {
		mode   taskStatusRefreshMode
		status string
		stamp  int64
	}{
		{taskStatusRestore, "测试中", 110},
		{taskStatusBackground, "待验收", 130},
		{taskStatusManual, "已验收", 150},
	} {
		refresh(update.mode, update.status, update.stamp)
		assertStatus(presentation.items.Peek(), update.status, active.Title)
		assertStatus(state.requirementListJobs.snapshots[snapshotKey].items, update.status, activeSnapshot.Title)
		if got := presentation.items.Peek()[1].Status; got != other.Status {
			t.Fatalf("status crossed work-item identity: %s", got)
		}
	}
	groups := groupRequirementList(presentation.items.Peek())
	if len(groups) != 2 || groups[1].title != "已结束" || groups[1].items[0].URL != active.URL ||
		presentation.selected.Peek() != requirementKey(active) || presentation.search.Peek() != "共享" ||
		presentation.filter.Peek() != requirementListLinked {
		t.Fatalf("status regrouping changed the selection or search state: %+v", groups)
	}
	s.activateRequirementSprint("fixture:100")
	assertStatus(state.requirements, "已验收", activeSnapshot.Title)

	// A persistent Sprint cache read might arrive after the task has moved.
	request := &requirementListJob{identity: listIdentity, sameSprint: true, sprintKey: "fixture:100", selectedKey: requirementKey(active)}
	loadList := func(row application.Requirement, stamp int64) {
		s.applyRequirementListResult(request, application.ActionResult{Data: application.RequirementList{
			Items: []application.Requirement{row}, FetchedAt: stamp, CompletedQueries: 1,
		}})
	}
	loadList(activeSnapshot, 85)
	assertStatus(state.requirements, "已验收", activeSnapshot.Title)
	newerList := activeSnapshot
	newerList.Status, newerList.WorkItem.Status = "开发中", new("开发中")
	loadList(newerList, 170)
	refresh(taskStatusManual, "待验收", 160)
	assertStatus(state.requirements, "开发中", activeSnapshot.Title)
	if current := s.taskRequirementMetadataFor(item).Metadata; current.Status == nil ||
		*current.Status != "开发中" || current.statusTime() != 170 {
		t.Fatalf("late task refresh split this work item between two groups: %+v", current)
	}
	loadList(activeSnapshot, 85)
	assertStatus(state.requirements, "开发中", activeSnapshot.Title)

	// The backend may overlay 300's per-item cache onto a list dated 100.
	// A task response dated 200 must not win over the 300 evidence.
	refresh(taskStatusManual, "待验收", 200)
	cacheWithOverlay := activeSnapshot
	cacheWithOverlay.Status = "已验收"
	cacheWithOverlay.WorkItem.Status = new("已验收")
	cacheWithOverlay.WorkItem.StatusFetchedAt = 300
	loadList(cacheWithOverlay, 100)
	assertStatus(state.requirements, "已验收", activeSnapshot.Title)
	if got := s.taskRequirementMetadataFor(item).Metadata; got.statusTime() != 300 || *got.Status != "已验收" {
		t.Fatalf("cache overlay and related task disagreed about the latest status: %+v", got)
	}
	loadList(activeSnapshot, 85)
	assertStatus(state.requirements, "已验收", activeSnapshot.Title)
	if got := state.requirements[0].WorkItem.StatusFetchedAt; got != 300 {
		t.Fatalf("projected status lost observation time: %d", got)
	}

	// A late callback from another account cannot update the current view.
	identity.identity = "account-two"
	refresh(taskStatusManual, "待验收", 400)
	assertStatus(state.requirements, "已验收", activeSnapshot.Title)
	otherAccount := s.requirementStatuses().overlay([]application.Requirement{active}, 90)
	assertStatus(otherAccount, "开发中", active.Title)
}

type taskStatusRefreshBackend struct {
	calls   chan application.Action
	replies chan application.RequirementStatuses
}

func (*taskStatusRefreshBackend) Snapshot(context.Context) (application.Snapshot, error) {
	return application.Snapshot{}, nil
}

func (b *taskStatusRefreshBackend) Dispatch(ctx context.Context, action application.Action) (application.ActionResult, error) {
	b.calls <- action
	select {
	case data := <-b.replies:
		return application.ActionResult{Data: data}, nil
	case <-ctx.Done():
		return application.ActionResult{}, ctx.Err()
	}
}

func taskStatusRefreshFixture(t *testing.T) (*app, []task, *taskStatusRefreshBackend, *refreshTestWindow) {
	t.Helper()
	s, tasks := taskIndexGroupFixture([]taskIndexGroupFixtureRow{
		{"支付本地任务", "", ""},
		{"支付待验收测试", "测试中", "2026-11-26T09:00:00Z"},
		{"同需求另一任务", "测试中", "2026-11-26T08:00:00Z"},
		{"归档待验收", "待验收", ""},
		{"状态查询失败", "开发中", ""},
		{"准备重新关联", "开发中", ""},
		{"归档本地任务", "", ""},
		{"支付另一个测试", "测试中", "2026-11-26T07:00:00Z"},
		{"刷新期间删除", "开发中", ""},
	})
	tasks[2].requirementURL = tasks[1].requirementURL
	tasks[3].archived, tasks[6].archived = true, true
	s.taskUnit.replaceTasks(tasks, 1)
	s.snapshot.Home = t.TempDir()
	s.setTaskPinned(tasks[0], true)
	for index, task := range tasks {
		meta := s.taskRequirementMetadataFor(task)
		if index == 2 {
			meta = s.taskRequirementMetadataFor(tasks[1])
		}
		meta.Metadata.FetchedAt = 100
		s.setTaskRequirementMetadata(task.id, meta)
	}
	b := &taskStatusRefreshBackend{calls: make(chan application.Action, 10), replies: make(chan application.RequirementStatuses, 1)}
	w := &refreshTestWindow{updates: make(chan func(), 3)}
	s.backend = b
	s.requirementUnit.state.taskStatusRefresh.window = w
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := s.requirementUnit.closeRequirementBatchJobs(ctx); err != nil {
			t.Error(err)
		}
	})
	return s, tasks, b, w
}

func TestTaskStatusStartupShowsCacheBeforeOneSilentRefresh(t *testing.T) {
	s, tasks, backend, window := taskStatusRefreshFixture(t)
	s.page, s.tab = "tasks", taskProgressTab
	view := taskNavigationTester(s, 330, 650)
	identity := s.ensureRequirementIdentityJobs()
	identity.confirmed, identity.state, identity.identity = true, application.RequirementIdentityAuthenticated, "fixture-account"
	s.refreshDesktop()
	s.ensureTaskRequirementMetadata()
	if s.taskUnit.state.metadataDiscoveryValid {
		t.Fatal("started individual detail discovery before the cached status batch")
	}
	receive := func(cacheOnly bool) {
		t.Helper()
		select {
		case call := <-backend.calls:
			cache, _ := call.Payload["cacheOnly"].(bool)
			urls, _ := call.Payload["urls"].([]string)
			want := []string{tasks[1].requirementURL, tasks[4].requirementURL, tasks[5].requirementURL, tasks[7].requirementURL, tasks[8].requirementURL}
			if cacheOnly {
				want = slices.Insert(want, 1, tasks[3].requirementURL)
			}
			if call.Kind != "requirements.statuses" || call.Payload["expectedIdentity"] != "fixture-account" || cache != cacheOnly || !slices.Equal(urls, want) {
				t.Fatalf("unexpected startup request: %+v", call)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing startup status request (cacheOnly=%t)", cacheOnly)
		}
	}
	respond := func(rows ...application.RequirementStatusResult) {
		t.Helper()
		backend.replies <- application.RequirementStatuses{Items: rows}
		select {
		case update := <-window.updates:
			update()
			view.Frame()
		case <-time.After(time.Second):
			t.Fatal("no sidebar update")
		}
	}
	receive(true)
	respond(application.RequirementStatusResult{URL: tasks[1].requirementURL, Status: "待验收", FetchedAt: 200},
		application.RequirementStatusResult{URL: tasks[3].requirementURL, Status: "已验收", FetchedAt: 200},
		application.RequirementStatusResult{URL: tasks[4].requirementURL, Status: "待测试", FetchedAt: 200})
	receive(false)
	s.ensureTaskRequirementMetadata()
	if !s.taskUnit.state.metadataDiscoveryValid || s.taskRequirementStatus(tasks[3]) != "已验收" {
		t.Fatal("cache restoration did not include archived tasks or blocked detail reads during the network refresh")
	}
	if s.taskRequirementStatus(tasks[1]) != "待验收" || s.taskRequirementStatus(tasks[2]) != "待验收" || !view.HasText("待验收 · 2") {
		t.Fatalf("cached statuses missing while remote refresh is pending: %v", view.Texts())
	}
	respond(application.RequirementStatusResult{URL: tasks[1].requirementURL, Status: "已验收", FetchedAt: 300},
		application.RequirementStatusResult{URL: tasks[4].requirementURL, Error: "超时"})
	s.refreshDesktop()
	if s.taskRequirementStatus(tasks[1]) != "已验收" || s.taskRequirementStatus(tasks[4]) != "待测试" || !view.HasText("已结束 · 2") {
		t.Fatalf("partial refresh lost the previous status or grouping: %v", view.Texts())
	}
	if state := s.requirementUnit.state.taskStatusRefresh; state.current != nil || state.message != "" || state.failure != "" || len(backend.calls) > 0 {
		t.Fatalf("startup refresh was repeated or notified the user: %+v", state)
	}
	state := &s.requirementUnit.state.taskStatusRefresh
	due := state.lastRemoteRead.Add(taskRequirementRefreshInterval)
	if s.taskStatusReadDue(due.Add(-time.Second)) || !s.taskStatusReadDue(due) {
		t.Fatal("silent refresh did not honor the remote read interval")
	}
	identity.confirmed = false
	if s.taskStatusReadDue(due) {
		t.Fatal("unconfirmed account was allowed to refresh")
	}
	identity.confirmed = true
	s.startTaskStatusRead(taskStatusBackground)
	receive(false)
	if s.taskStatusReadDue(due) {
		t.Fatal("scheduled overlapping status reads")
	}
	respond(application.RequirementStatusResult{URL: tasks[1].requirementURL, Error: "网络超时"})
	if s.taskRequirementStatus(tasks[1]) != "已验收" || state.failure != "" || state.message != "" {
		t.Fatal("silent refresh changed the last known status")
	}
}

func TestTaskContextMenuRefreshesAllRequirementStatuses(t *testing.T) {
	for _, origin := range []struct {
		name string
		page string
		row  int
	}{{"unlinked", "tasks", 0}, {"linked", "tasks", 1}, {"archived", "archive", 6}} {
		t.Run(origin.name, func(t *testing.T) {
			s, tasks, backend, window := taskStatusRefreshFixture(t)
			s.page = origin.page
			if origin.page == "tasks" {
				s.taskIndexBrowsingFor(false).search = "支付"
			} else {
				s.taskUnit.state.selected = 6
			}
			view := taskNavigationTester(s, 330, 650)
			navigationChooseTaskMenu(t, view, tasks[origin.row].title, refreshAllTaskRequirementStatusesLabel)
			select {
			case call := <-backend.calls:
				want := []string{tasks[1].requirementURL, tasks[3].requirementURL, tasks[4].requirementURL, tasks[5].requirementURL, tasks[7].requirementURL, tasks[8].requirementURL}
				urls, ok := call.Payload["urls"].([]string)
				if call.Kind != "requirements.statuses" || call.TaskID != "" || !ok || !slices.Equal(urls, want) {
					t.Fatalf("unexpected batch request %+v", call)
				}
			case <-time.After(time.Second):
				t.Fatal("context menu did not dispatch a status query")
			}
			request := s.requirementUnit.state.taskStatusRefresh.current
			s.startTaskRequirementStatusRefresh()
			if s.requirementUnit.state.taskStatusRefresh.current != request || len(backend.calls) != 0 {
				t.Fatal("refresh was launched twice")
			}
			// The task and its existing content retain their identity and data.
			opened := s.taskUnit.currentTask()
			body := &application.RequirementContent{Body: "需求正文"}
			comments := &application.RequirementComments{Comments: []domain.RequirementComment{{ID: "1"}}}
			reader := &requirementReaderState{taskID: tasks[1].id, url: tasks[1].requirementURL, body: body, comments: comments}
			s.requirementUnit.state.requirementReaders = map[string]*requirementReaderState{"test-reader": reader}
			metadata := s.taskRequirementMetadataFor(tasks[1])
			title := "实际需求标题"
			metadata.Metadata.Title = &title
			metadata.Metadata.Participants.QCOwners = []domain.RequirementPerson{{Name: "验收人"}}
			s.setTaskRequirementMetadata(tasks[1].id, metadata)

			changed := slices.Clone(tasks[:8])
			changed[5].requirementURL += "00"
			s.taskUnit.replaceTasks(changed, s.taskUnit.state.selected)
			s.reconcileTaskRequirementIdentities(tasks, s.settingsUnit.state.configJSON)
			backend.replies <- application.RequirementStatuses{Items: []application.RequirementStatusResult{
				{URL: tasks[1].requirementURL, Status: "待验收", FetchedAt: 200},
				{URL: tasks[3].requirementURL, Status: "已验收", FetchedAt: 200},
				{URL: tasks[4].requirementURL, Error: "查询超时"},
				{URL: tasks[5].requirementURL, Status: "已终止", FetchedAt: 200},
				{URL: tasks[7].requirementURL, Status: "测试中", FetchedAt: 200},
				{URL: tasks[8].requirementURL, Status: "已验收", FetchedAt: 200},
			}}
			select {
			case update := <-window.updates:
				update()
			case <-time.After(time.Second):
				t.Fatal("status batch result was not published")
			}
			view.Frame()
			got := s.taskRequirementMetadataFor(tasks[1]).Metadata
			if got.Status == nil || *got.Status != "待验收" || got.Title != &title || !slices.Equal(got.Participants.QCOwners, metadata.Metadata.Participants.QCOwners) {
				t.Fatalf("refresh did not preserve other metadata: %+v", got)
			}
			if reader.body != body || reader.comments != comments || s.taskUnit.currentTask().id != opened.id {
				t.Fatal("refresh changed selected task, body or comments")
			}
			if s.taskRequirementStatus(tasks[2]) != "待验收" || s.taskRequirementStatus(tasks[3]) != "已验收" ||
				s.taskRequirementStatus(tasks[4]) != "开发中" || s.taskRequirementStatus(changed[5]) == "已终止" ||
				s.requirementUnit.state.taskStatusRefresh.values[tasks[8].id].status != nil {
				t.Fatal("refresh did not fan out duplicates or ignore failed, relinked and deleted tasks")
			}
			if origin.page == "tasks" {
				if !slices.Equal(s.taskIndexRows(false), []int{0, 7, 1}) ||
					!view.HasText("测试 · 1") || !view.HasText("待验收 · 1") || s.taskIndexBrowsingFor(false).search != "支付" {
					t.Fatalf("refresh did not reapply status grouping and the same filter: %v / %v", s.taskIndexRows(false), view.Texts())
				}
			}
			state := s.requirementUnit.state.taskStatusRefresh
			if state.current != nil || !strings.Contains(state.failure, "成功 4 个，失败 1 个") || len(backend.calls) != 0 {
				t.Fatalf("unexpected status refresh outcome %q / %q", state.message, state.failure)
			}
		})
	}
}

func TestTaskRequirementStatusRefreshRejectsOldAccountAndOldMetadata(t *testing.T) {
	s, tasks, _, _ := taskStatusRefreshFixture(t)
	item := tasks[1]
	target := taskRequirementStatusTargetFor(item)
	results := application.RequirementStatuses{Items: []application.RequirementStatusResult{
		{URL: target.url, Status: "待验收", FetchedAt: 200},
	}}
	state := &s.requirementUnit.state.taskStatusRefresh
	for _, change := range []func(){
		func() { s.snapshot.Home = t.TempDir() },
		func() {
			s.settingsUnit.state.settingsCLIStatus = map[string]map[string]any{"meegle": {"userKey": "another-user"}}
		},
	} {
		state.current = &taskRequirementStatusRefresh{targets: []taskRequirementStatusTarget{target}, identity: s.currentRequirementListIdentity(), identityContext: s.currentRequirementIdentityContext()}
		change()
		s.finishTaskRequirementStatusRefresh(state.current, results, nil)
		if s.taskRequirementStatus(item) != "测试中" || state.current != nil {
			t.Fatal("status response escaped its original workspace or account")
		}
	}

	state.current = &taskRequirementStatusRefresh{targets: []taskRequirementStatusTarget{target}, identity: s.currentRequirementListIdentity(), identityContext: s.currentRequirementIdentityContext()}
	s.finishTaskRequirementStatusRefresh(state.current, results, nil)
	metadata := s.requirementUnit.state.taskRequirementMetadata[item.id]
	metadata.Metadata.FetchedAt = 150
	s.retireOlderTaskRequirementStatus(item.id, metadata.Metadata)
	s.setTaskRequirementMetadata(item.id, metadata)
	if s.taskRequirementStatus(item) != "待验收" {
		t.Fatal("an earlier metadata read replaced the batch status")
	}
	metadata.Metadata.Status = refreshTestString("已验收")
	metadata.Metadata.FetchedAt = 250
	s.retireOlderTaskRequirementStatus(item.id, metadata.Metadata)
	s.setTaskRequirementMetadata(item.id, metadata)
	if s.taskRequirementStatus(item) != "已验收" {
		t.Fatal("a newer metadata read did not take precedence")
	}
}

func TestTaskRequirementStatusRefreshWithoutLinks(t *testing.T) {
	s, _, backend, _ := taskStatusRefreshFixture(t)
	s.taskUnit.replaceTasks([]task{{id: "local", title: "本地任务"}}, 0)
	s.startTaskRequirementStatusRefresh()
	state := s.requirementUnit.state.taskStatusRefresh
	if state.current != nil || state.message != "当前工作区没有关联需求的任务" || len(backend.calls) != 0 {
		t.Fatalf("empty workspace triggered a status request: %q", state.message)
	}
}

func TestTaskStatusPreservesNewerStatusWhenDetailsFinishLate(t *testing.T) {
	s, tasks, _, _ := taskStatusRefreshFixture(t)
	item := tasks[1]
	state := &s.requirementUnit.state.taskStatusRefresh
	state.current = &taskRequirementStatusRefresh{targets: []taskRequirementStatusTarget{taskRequirementStatusTargetFor(item)}, identity: s.currentRequirementListIdentity(), identityContext: s.currentRequirementIdentityContext()}
	s.finishTaskRequirementStatusRefresh(state.current, application.RequirementStatuses{Items: []application.RequirementStatusResult{
		{URL: item.requirementURL, Status: "已验收", FetchedAt: 200},
	}}, nil)
	got := s.taskRequirementMetadataFor(item).Metadata
	if got.FetchedAt != 100 || got.StatusFetchedAt != 200 || s.taskRequirementStatus(item) != "已验收" {
		t.Fatalf("status refresh re-dated the full details: %+v", got)
	}
	got.FetchedAt, got.StatusFetchedAt, got.Status = 300, 150, refreshTestString("开发中")
	s.retireOlderTaskRequirementStatus(item.id, got)
	s.setTaskRequirementMetadata(item.id, taskRequirementMetadataState{URL: item.requirementURL, Status: requirementMetadataLoaded, Metadata: got})
	if s.taskRequirementStatus(item) != "已验收" {
		t.Fatal("newer details carrying an older status replaced a successful refresh")
	}
}

func TestTaskStatusManualDuringStartupKeepsCachedResultOnFailure(t *testing.T) {
	s, tasks, backend, window := taskStatusRefreshFixture(t)
	identity := s.ensureRequirementIdentityJobs()
	identity.confirmed, identity.state, identity.identity = true, application.RequirementIdentityAuthenticated, "fixture-account"
	s.observeTaskRequirementStatuses()
	state := &s.requirementUnit.state.taskStatusRefresh
	restore := state.current
	s.startTaskRequirementStatusRefresh()
	s.startTaskRequirementStatusRefresh()
	if restore == nil || state.current != restore || !state.manualRefreshRunning() {
		t.Fatal("manual refresh discarded the startup cache before it could be displayed")
	}
	respond := func(cache bool, item application.RequirementStatusResult) {
		t.Helper()
		select {
		case call := <-backend.calls:
			if (call.Payload["cacheOnly"] == true) != cache {
				t.Fatalf("unexpected status read %+v", call)
			}
		case <-time.After(time.Second):
			t.Fatal("no status read")
		}
		backend.replies <- application.RequirementStatuses{Items: []application.RequirementStatusResult{item}}
		select {
		case update := <-window.updates:
			update()
		case <-time.After(time.Second):
			t.Fatal("missing status response")
		}
	}
	respond(true, application.RequirementStatusResult{URL: tasks[1].requirementURL, Status: "待验收", FetchedAt: 200})
	if !state.manualRefreshRunning() || s.taskRequirementStatus(tasks[1]) != "待验收" {
		t.Fatal("previously saved status hidden during manual refresh")
	}
	respond(false, application.RequirementStatusResult{URL: tasks[1].requirementURL, Error: "超时"})
	s.observeTaskRequirementStatuses()
	if s.taskRequirementStatus(tasks[1]) != "待验收" || state.current != nil || !strings.Contains(state.failure, "超时") {
		t.Fatal("a failed refresh dropped the previous result or initiated another request")
	}
}

func TestTaskStatusManualSupersedesLateBackgroundUpdate(t *testing.T) {
	s, tasks, backend, window := taskStatusRefreshFixture(t)
	queued := func(status string, at int64) func() {
		t.Helper()
		backend.replies <- application.RequirementStatuses{Items: []application.RequirementStatusResult{
			{URL: tasks[1].requirementURL, Status: status, FetchedAt: at},
		}}
		select {
		case update := <-window.updates:
			return update
		case <-time.After(time.Second):
			t.Fatal("missing queued status response")
			return nil
		}
	}
	s.startTaskStatusRead(taskStatusBackground)
	late := queued("开发中", 200)
	s.startTaskRequirementStatusRefresh()
	queued("待验收", 300)()
	revision := s.taskUnit.state.metadataRevision
	late()
	if s.taskRequirementStatus(tasks[1]) != "待验收" || s.taskUnit.state.metadataRevision != revision {
		t.Fatal("delayed background refresh undid a manual refresh")
	}
}

func TestTaskStatusLabelStaysVisibleDuringDetailRead(t *testing.T) {
	s, tasks, _, _ := taskStatusRefreshFixture(t)
	item := tasks[1]
	metadata := s.taskRequirementMetadataFor(item)
	metadata.Status = requirementMetadataLoading
	s.setTaskRequirementMetadata(item.id, metadata)
	if got := s.taskRequirementStatus(item); got != "测试中" {
		t.Fatalf("replaced the last known status while loading: %s", got)
	}
}
