package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const namingStatusButton = "查看 AI 命名预热状态"
const namingStatusDialog = "AI 命名预热状态弹窗"

type namingStatusAttempt struct {
	action application.Action
	result chan namingStatusReply
}

type namingStatusReply struct {
	suggestion domain.RequirementAiNamingSuggestion
	err        error
}

func (a namingStatusAttempt) succeed(folder, suffix string) {
	a.result <- namingStatusReply{suggestion: domain.RequirementAiNamingSuggestion{FolderName: folder, BranchSuffix: suffix}}
}

type namingStatusBackend struct {
	calls    atomic.Int32
	attempts chan namingStatusAttempt
}

func (b *namingStatusBackend) Snapshot(context.Context) (application.Snapshot, error) {
	b.calls.Add(1)
	return application.Snapshot{}, errors.New("unexpected snapshot")
}

func (b *namingStatusBackend) Dispatch(ctx context.Context, action application.Action) (application.ActionResult, error) {
	b.calls.Add(1)
	if action.Kind != "requirements.ai-name" || action.Payload["background"] != true {
		return application.ActionResult{}, errors.New("unexpected non-prewarm dispatch")
	}
	attempt := namingStatusAttempt{action: action, result: make(chan namingStatusReply, 1)}
	select {
	case b.attempts <- attempt:
	case <-ctx.Done():
		return application.ActionResult{}, ctx.Err()
	}
	select {
	case reply := <-attempt.result:
		return application.ActionResult{Data: reply.suggestion}, reply.err
	case <-ctx.Done():
		return application.ActionResult{}, ctx.Err()
	}
}

func (b *namingStatusBackend) next(t *testing.T, id string) namingStatusAttempt {
	t.Helper()
	select {
	case attempt := <-b.attempts:
		if attempt.action.Payload["id"] != id {
			t.Fatalf("expected prewarm for %s, got %v", id, attempt.action.Payload["id"])
		}
		return attempt
	case <-time.After(2 * time.Second):
		t.Fatalf("no prewarm request for %s", id)
		return namingStatusAttempt{}
	}
}

func newNamingStatusFixture(t *testing.T) (*app, *namingStatusBackend) {
	t.Helper()
	t.Setenv("USERPROFILE", t.TempDir())
	backend := &namingStatusBackend{attempts: make(chan namingStatusAttempt, 8)}
	s := &app{page: "requirements", backend: backend, snapshot: application.Snapshot{Home: t.TempDir()}}
	state := &s.requirementUnit.state
	state.requirementsSprints = []requirementSprint{
		{ProjectKey: "fixture", ID: "a", Title: "第一个 Sprint 的较长名称和详细版本说明", Status: "进行中"},
		{ProjectKey: "fixture", ID: "b", Title: "第二个 Sprint", Status: "未开始"},
	}
	state.requirementsSelectedSprintKey = state.requirementsSprints[0].key()
	setNamingStatusConfig(t, s, domain.DefaultAppConfig())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.closeRequirementNamingPreparation(ctx); err != nil {
			t.Error(err)
		}
	})
	return s, backend
}

func setNamingStatusConfig(t *testing.T, s *app, config domain.AppConfig) {
	t.Helper()
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	s.settingsUnit.state.configJSON = string(data)
}

func namingStatusTester(s *app, width int, dark bool) *ui.Tester {
	return ui.NewTester(func() {
		s.observeRequirementNamingPreparation()
		p := setTheme(dark)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.requirementList(p, true) })
		s.observeRequirementListIdentity()
		s.renderRequirementNamingPreparation(p)
	}, float32(width), 500)
}

func namingStatusItem(id, title string) application.Requirement {
	return application.Requirement{ID: id, Title: title, ProjectKey: "fixture", Type: "userstory", URL: "https://project.feishu.cn/fixture/userstory/detail/" + id}
}

func openNamingStatus(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if err := tester.Click(namingStatusButton); err != nil {
		t.Fatal(err)
	}
	if _, open := tester.Find(namingStatusDialog); !open {
		t.Fatal("prewarm status dialog did not open", tester.Texts())
	}
}

func waitForNamingStatusText(t *testing.T, s *app, tester *ui.Tester, text string) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		s.observeRequirementNamingPreparation()
		s.observeRequirementListIdentity()
		s.refreshRequirementDesktop()
		tester.Frame()
		if tester.HasText(text) {
			return
		}
	}
	t.Fatalf("expected status %q, got %v", text, tester.Texts())
}

func TestRequirementNamingStatusToolbarAndVisibility(t *testing.T) {
	for _, width := range []int{180, 640} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark-%t", width, dark), func(t *testing.T) {
				s, backend := newNamingStatusFixture(t)
				tester := namingStatusTester(s, width, dark)
				picker, pickerFound := tester.Find("选择 Sprint")
				refresh, refreshFound := tester.Find("刷新当前 Sprint")
				status, statusFound := tester.Find(namingStatusButton)
				if !pickerFound || !refreshFound || !statusFound || picker.X+picker.W > refresh.X || refresh.X+refresh.W > status.X || status.X+status.W > float32(width) || status.W < 34 || refresh.W < 34 {
					t.Fatalf("Sprint picker, refresh or prewarm button is clipped or out of order: %v %v %v", picker, refresh, status)
				}
				if _, open := tester.Find(namingStatusDialog); open {
					t.Fatal("prewarm status opened without user input")
				}
				for _, cfg := range [][2]bool{{false, true}, {true, false}} {
					setNamingStatusConfig(t, s, domain.DefaultAppConfig())
					s.observeRequirementNamingPreparation()
					s.observeRequirementListIdentity()
					s.refreshRequirementDesktop()
					tester.Frame()
					openNamingStatus(t, tester)
					closeButton, found := tester.Find("关闭")
					if !found || closeButton.X+closeButton.W > float32(width) || closeButton.Y+closeButton.H > 500 || !tester.Focused("关闭") {
						t.Fatalf("dialog close button is clipped or unfocused: %v", closeButton)
					}
					config := domain.DefaultAppConfig()
					config.AIRequirementNamingEnabled, config.AIRequirementNamingPrewarmEnabled = cfg[0], cfg[1]
					setNamingStatusConfig(t, s, config)
					s.observeRequirementNamingPreparation()
					s.observeRequirementListIdentity()
					s.refreshRequirementDesktop()
					tester.Frame()
					for _, label := range []string{namingStatusButton, namingStatusDialog} {
						if _, found := tester.Find(label); found {
							t.Fatalf("%s remained visible with config %v", label, cfg)
						}
					}
				}
				if backend.calls.Load() != 0 {
					t.Fatal("viewing an empty queue contacted the backend")
				}
			})
		}
	}
}

func TestRequirementNamingStatusTracksBackgroundQueue(t *testing.T) {
	s, backend := newNamingStatusFixture(t)
	const cachedTitle = "已存在缓存的需求"
	const generatedTitle = "新生成名称的需求"
	cached := namingStatusItem("1001", "【P1-产品-优化-M】"+cachedTitle)
	generated := namingStatusItem("1002", "【P3-项目-新增-M】"+generatedTitle)
	failed := namingStatusItem("1003", "登录失败的需求")
	failed.Type = "bug"
	pending := namingStatusItem("1004", "等待预热的需求")
	pending.Type = "othertask"
	excluded := namingStatusItem("1005", "本次未参与预热的需求")
	cached.Status, generated.Status = "待开发", "进行中"
	failed.Status, pending.Status = "待测试", "待验收"
	excluded.Status = "已验收"
	s.requirementUnit.state.requirements = []application.Requirement{excluded, pending, failed, generated, cached}
	s.startRequirementNamingPreparation([]application.Requirement{cached, generated, failed, pending})
	first := backend.next(t, cached.ID)
	tester := namingStatusTester(s, 1120, false)
	openNamingStatus(t, tester)
	assertNamingStatusRows(t, tester, [][]string{
		{cachedTitle, "预热中", "—"}, {generatedTitle, "排队中", "—"}, {failed.Title, "排队中"},
		{pending.Title, "排队中"}, {excluded.Title, "未参与本次", "—"},
	})
	first.succeed("缓存命中任务名", "from_existing_cache")
	second := backend.next(t, generated.ID)
	waitForNamingStatusText(t, s, tester, "from_existing_cache")
	assertNamingStatusRows(t, tester, [][]string{
		{cachedTitle, "已准备", "缓存命中任务名", "from_existing_cache"}, {generatedTitle, "预热中", "—"},
		{failed.Title, "排队中"}, {pending.Title, "排队中"}, {excluded.Title, "未参与本次"},
	})
	second.succeed("新生成任务名", "freshly_generated_name")
	third := backend.next(t, failed.ID)
	const failure = "测试账号登录已过期"
	third.result <- namingStatusReply{err: errors.New(failure)}
	waitForNamingStatusText(t, s, tester, "命名预热已暂停")
	rows := [][]string{
		{cachedTitle, "已准备", "缓存命中任务名", "from_existing_cache"},
		{generatedTitle, "已准备", "新生成任务名", "freshly_generated_name"},
		{failed.Title, "失败", failure, "—"}, {pending.Title, "排队中"}, {excluded.Title, "未参与本次"},
	}
	assertNamingStatusRows(t, tester, rows)
	texts := tester.Texts()
	modalTexts := texts[slices.Index(texts, namingStatusDialog)+1:]
	for _, text := range []string{"AI 命名预热状态", s.requirementSprintLabel(s.selectedRequirementSprint()), "已准备 2 / 4", "排队 1 项", "失败 1 项"} {
		if slices.Contains(modalTexts, text) {
			t.Fatalf("dialog still displays the removed header or summary text %q", text)
		}
	}
	tester.Key(0, ui.KeyEscape)
	if _, open := tester.Find(namingStatusDialog); open {
		t.Fatal("Escape left the dialog open")
	}
	openNamingStatus(t, tester)
	assertNamingStatusRows(t, tester, rows)
	if backend.calls.Load() != 3 {
		t.Fatal("reopening changed the paused queue or started another request", tester.Texts())
	}
}

func TestRequirementNamingStatusRetryReplacesOnlySelectedRow(t *testing.T) {
	s, backend := newNamingStatusFixture(t)
	const title = "需要重试的需求"
	item := namingStatusItem("1001", "【P1-产品-优化-M】"+title)
	other := namingStatusItem("1002", "保留原名的另一条需求")
	s.requirementUnit.state.requirements = []application.Requirement{item, other}
	s.requirementUnit.state.requirementsLoaded = true
	tester := namingStatusTester(s, 1120, false)
	openNamingStatus(t, tester)
	assertNamingStatusRows(t, tester, [][]string{{title, "未参与本次", "—"}, {other.Title, "未参与本次", "—"}})
	if backend.calls.Load() != 0 {
		t.Fatal("opening prewarm details started a naming request")
	}

	retryNamingStatusItem(t, tester, backend, other.ID, other.Title).succeed("另一条任务名", "other_branch")
	waitForNamingStatusText(t, s, tester, "other_branch")
	retryNamingStatusItem(t, tester, backend, item.ID, title).succeed("初始任务名", "initial_branch")
	waitForNamingStatusText(t, s, tester, "initial_branch")
	assertNamingStatusRows(t, tester, [][]string{{title, "已准备", "初始任务名", "initial_branch"}, {other.Title, "已准备", "另一条任务名", "other_branch"}})

	failed := retryNamingStatusItem(t, tester, backend, item.ID, title)
	waitForNamingStatusText(t, s, tester, "重试中")
	assertNamingStatusRows(t, tester, [][]string{{title, "初始任务名", "initial_branch"}, {other.Title, "已准备", "另一条任务名", "other_branch"}})
	busy := namingStatusBounds(t, tester, "重试中")
	tester.ClickAt(ui.Point{X: busy.X + busy.W/2, Y: busy.Y + busy.H/2})
	const failure = "这次生成名称失败"
	failed.result <- namingStatusReply{err: errors.New(failure)}
	waitForNamingStatusText(t, s, tester, failure)
	assertNamingStatusRows(t, tester, [][]string{{title, failure, "初始任务名", "initial_branch"}, {other.Title, "已准备", "另一条任务名", "other_branch"}})

	retryNamingStatusItem(t, tester, backend, item.ID, title).succeed("更新后的任务名", "updated_branch")
	waitForNamingStatusText(t, s, tester, "updated_branch")
	if tester.HasText("initial_branch") || tester.HasText(failure) || backend.calls.Load() != 4 {
		t.Fatal("retry kept stale results, or scheduled a duplicate", tester.Texts())
	}
	assertNamingStatusRows(t, tester, [][]string{{title, "已准备", "更新后的任务名", "updated_branch"}, {other.Title, "已准备", "另一条任务名", "other_branch"}})
}

func TestRequirementNamingStatusRetryPromotesQueuedRow(t *testing.T) {
	s, backend := newNamingStatusFixture(t)
	first := namingStatusItem("1001", "正在自动预热的需求")
	second := namingStatusItem("1002", "仍在正常排队的需求")
	third := namingStatusItem("1003", "需要提前重试的需求")
	items := []application.Requirement{first, second, third}
	s.requirementUnit.state.requirements = items
	s.startRequirementNamingPreparation(items)
	active := backend.next(t, first.ID)
	tester := namingStatusTester(s, 1120, false)
	openNamingStatus(t, tester)
	if err := tester.Click("重试 " + third.Title); err != nil {
		t.Fatal(err)
	}
	waitForNamingStatusText(t, s, tester, "等待重试")
	if backend.calls.Load() != 1 {
		t.Fatal("explicit retry started while an automatic request was in progress")
	}
	waiting := namingStatusBounds(t, tester, "等待重试")
	tester.ClickAt(ui.Point{X: waiting.X + waiting.W/2, Y: waiting.Y + waiting.H/2})
	active.succeed("自动生成任务名", "auto_branch")
	retry := backend.next(t, third.ID)
	if retry.action.Payload["force"] != true {
		t.Fatal("promoted row did not bypass the cache")
	}
	retry.succeed("优先重试任务名", "priority_retry_branch")
	remaining := backend.next(t, second.ID)
	if remaining.action.Payload["force"] == true {
		t.Fatal("explicit retry changed the next automatic job")
	}
	remaining.succeed("后续自动任务名", "next_auto_branch")
	waitForNamingStatusText(t, s, tester, "next_auto_branch")
	if backend.calls.Load() != 3 {
		t.Fatal("retrying a queued row scheduled duplicate work")
	}
}

func retryNamingStatusItem(t *testing.T, tester *ui.Tester, backend *namingStatusBackend, id, title string) namingStatusAttempt {
	t.Helper()
	if err := tester.Click("重试 " + title); err != nil {
		t.Fatal(err)
	}
	attempt := backend.next(t, id)
	if attempt.action.Payload["force"] != true {
		t.Fatalf("retry for %s did not bypass the cache", id)
	}
	return attempt
}

func assertNamingStatusRows(t *testing.T, tester *ui.Tester, rows [][]string) {
	t.Helper()
	texts := tester.Texts()
	dialogStart := slices.Index(texts, namingStatusDialog)
	if dialogStart < 0 {
		t.Fatal("prewarm modal is not visible")
	}
	rowTexts := texts[dialogStart+1:]
	for i, row := range rows {
		start := slices.Index(rowTexts, row[0])
		if start < 0 {
			t.Fatalf("missing or out-of-order row %q in %v", row[0], rowTexts)
		}
		rowTexts = rowTexts[start+1:]
		end := len(rowTexts)
		if i+1 < len(rows) {
			end = slices.Index(rowTexts, rows[i+1][0])
			if end < 0 {
				t.Fatalf("row %q should follow %q", rows[i+1][0], row[0])
			}
		}
		for _, value := range row[1:] {
			if !slices.Contains(rowTexts[:end], value) {
				t.Fatalf("row %q omitted %q: %v", row[0], value, rowTexts[:end])
			}
		}
		rowTexts = rowTexts[end:]
	}
}

func TestRequirementNamingStatusFollowsScope(t *testing.T) {
	s, backend := newNamingStatusFixture(t)
	tester := namingStatusTester(s, 640, true)
	state := &s.requirementUnit.state
	first := namingStatusItem("1001", "第一个 Sprint 的需求")
	state.requirements = []application.Requirement{first}
	s.startRequirementNamingPreparation(state.requirements)
	backend.next(t, first.ID).succeed("第一轮的缓存名", "first_sprint_name")
	openNamingStatus(t, tester)
	waitForNamingStatusText(t, s, tester, "first_sprint_name")

	s.activateRequirementSprint(state.requirementsSprints[1].key())
	s.observeRequirementNamingPreparation()
	s.observeRequirementListIdentity()
	s.refreshRequirementDesktop()
	tester.Frame()
	if _, open := tester.Find(namingStatusDialog); open {
		t.Fatal("switching Sprint kept the old status dialog open")
	}
	openNamingStatus(t, tester)
	if !tester.HasText("等待当前 Sprint 需求加载") || tester.HasText("first_sprint_name") || tester.HasText(first.Title) {
		t.Fatal("new Sprint reused the previous Sprint progress", tester.Texts())
	}
	s.activateRequirementSprint(state.requirementsSprints[0].key())
	s.observeRequirementNamingPreparation()
	s.observeRequirementListIdentity()
	s.refreshRequirementDesktop()
	tester.Frame()
	openNamingStatus(t, tester)
	if !tester.HasText("first_sprint_name") {
		t.Fatal("returning before a new list result lost the queue's own Sprint progress", tester.Texts())
	}
	s.activateRequirementSprint(state.requirementsSprints[1].key())
	s.observeRequirementNamingPreparation()
	s.observeRequirementListIdentity()
	s.refreshRequirementDesktop()
	tester.Frame()
	openNamingStatus(t, tester)

	state.requirementsLoaded = true
	s.startRequirementNamingPreparation(nil)
	waitForNamingStatusText(t, s, tester, "暂无可预热的需求")
	second := namingStatusItem("1002", "第二个 Sprint 的待缓存需求")
	state.requirements = []application.Requirement{second}
	s.startRequirementNamingPreparation(state.requirements)
	backend.next(t, second.ID).succeed("第二轮的缓存名", "second_sprint_name")
	waitForNamingStatusText(t, s, tester, "second_sprint_name")
	if tester.HasText("first_sprint_name") {
		t.Fatal("replacing the Sprint exposed results from the previous Sprint")
	}

	config := domain.DefaultAppConfig()
	config.AIRequirementNamingModel = "fixture-new-model"
	setNamingStatusConfig(t, s, config)
	s.observeRequirementNamingPreparation()
	s.observeRequirementListIdentity()
	s.refreshRequirementDesktop()
	tester.Frame()
	if _, open := tester.Find(namingStatusDialog); open {
		t.Fatal("switching model kept obsolete progress visible")
	}
	backend.next(t, second.ID)
	openNamingStatus(t, tester)
	assertNamingStatusRows(t, tester, [][]string{{second.Title, "预热中", "—"}})
	if tester.HasText("second_sprint_name") {
		t.Fatal("new model reused the previous model progress", tester.Texts())
	}

	s.settingsUnit.state.settingsCLIStatus = map[string]map[string]any{"meegle": {"userKey": "fixture-new-account"}}
	s.observeRequirementNamingPreparation()
	s.observeRequirementListIdentity()
	s.refreshRequirementDesktop()
	tester.Frame()
	if _, open := tester.Find(namingStatusDialog); open {
		t.Fatal("switching account kept obsolete progress visible")
	}
	openNamingStatus(t, tester)
	if tester.HasText("预热中") || tester.HasText(second.Title) || tester.HasText("second_sprint_name") || backend.calls.Load() != 3 {
		t.Fatal("new account reused the previous account progress or started work from the status dialog", tester.Texts())
	}
}

func TestRequirementNamingDetailLayoutsAndScrolling(t *testing.T) {
	const height = 500
	for _, width := range []int{480, 1120} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark-%t", width, dark), func(t *testing.T) {
				s, backend := newNamingStatusFixture(t)
				items := make([]application.Requirement, 20)
				for i := range items {
					items[i] = namingStatusItem(fmt.Sprint(1100+i), fmt.Sprintf("命名明细的需求 %02d", i))
				}
				items[0].Title = strings.Repeat("长标题先展示需求范围和验收说明", 5)
				s.requirementUnit.state.requirements = items
				first, last := items[0], items[len(items)-1]
				s.startRequirementNamingPreparation([]application.Requirement{first, last})
				folder := strings.Repeat("长中文任务名", 8)
				suffix := strings.Repeat("long_branch_suffix_", 6) + "final"
				backend.next(t, first.ID).succeed(folder, suffix)
				backend.next(t, last.ID).succeed("最后一个需求的任务名", "last_visible_name")
				tester := namingStatusTester(s, width, dark)
				openNamingStatus(t, tester)
				waitForNamingStatusText(t, s, tester, suffix)

				panel := namingStatusBounds(t, tester, namingStatusDialog)
				body := namingStatusBounds(t, tester, "命名预热明细")
				close := namingStatusBounds(t, tester, "关闭")
				if panel.X < 0 || panel.Y < 0 || panel.X+panel.W > float32(width) || panel.Y+panel.H > height ||
					body.Y < panel.Y || body.Y+body.H > close.Y || close.Y+close.H > panel.Y+panel.H {
					t.Fatalf("dialog regions overlap or escape the viewport: panel=%+v body=%+v close=%+v", panel, body, close)
				}
				cn := namingStatusBounds(t, tester, "中文任务名")
				en := namingStatusBounds(t, tester, "英文分支后缀")
				cnValue := namingStatusBounds(t, tester, folder)
				enValue := namingStatusBounds(t, tester, suffix)
				for _, value := range []ui.Rect{cnValue, enValue} {
					if value.X < body.X || value.X+value.W > body.X+body.W {
						t.Fatalf("long naming value overflows its list: value=%+v body=%+v", value, body)
					}
				}
				if width == 1120 {
					title := namingStatusBounds(t, tester, "需求标题")
					status := namingStatusBounds(t, tester, "缓存状态")
					action := namingStatusBounds(t, tester, "操作")
					if !(title.X < status.X && status.X < cn.X && cn.X < en.X && en.X < action.X && action.Y+action.H <= body.Y && cnValue.X < enValue.X) {
						t.Fatal("wide dialog does not align its five columns above the list")
					}
				} else if !(cn.Y < cnValue.Y && cnValue.Y < en.Y && en.Y < enValue.Y) {
					t.Fatal("narrow dialog does not stack the labeled values")
				}

				tester.Scroll(ui.Point{X: body.X + body.W/2, Y: body.Y + body.H/2}, 0, 10000)
				waitForNamingStatusText(t, s, tester, "last_visible_name")
				lastValue := namingStatusBounds(t, tester, "last_visible_name")
				lastRetry := namingStatusBounds(t, tester, "重试 "+last.Title)
				if lastValue.Y < body.Y || lastValue.Y+lastValue.H > body.Y+body.H {
					t.Fatalf("scrolling did not reveal the last result: value=%+v body=%+v", lastValue, body)
				}
				if lastRetry.X < body.X || lastRetry.X+lastRetry.W > body.X+body.W || lastRetry.Y < body.Y || lastRetry.Y+lastRetry.H > body.Y+body.H {
					t.Fatalf("last retry button is outside the scrolled list: action=%+v body=%+v", lastRetry, body)
				}
				if width == 1120 && lastRetry.X < lastValue.X+lastValue.W || width == 480 && lastRetry.Y < lastValue.Y+lastValue.H {
					t.Fatalf("last retry button overlaps the branch suffix: action=%+v value=%+v", lastRetry, lastValue)
				}
				if namingStatusBounds(t, tester, namingStatusDialog) != panel || namingStatusBounds(t, tester, "关闭") != close {
					t.Fatal("list scrolling moved the dialog or close button")
				}
				if width == 1120 && namingStatusBounds(t, tester, "中文任务名") != cn {
					t.Fatal("list scrolling moved the column headings")
				}
				if err := tester.Click("关闭"); err != nil {
					t.Fatal(err)
				}
				if _, open := tester.Find(namingStatusDialog); open || backend.calls.Load() != 2 {
					t.Fatal("close left the dialog open or changed the queue")
				}
			})
		}
	}
}

func namingStatusBounds(t *testing.T, tester *ui.Tester, name string) ui.Rect {
	t.Helper()
	bounds, ok := tester.Find(name)
	if !ok || bounds.W <= 0 || bounds.H <= 0 {
		t.Fatalf("expected visible %q, got %+v", name, bounds)
	}
	return bounds
}
