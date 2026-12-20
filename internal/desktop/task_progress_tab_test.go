package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/taskprogress"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type progressTabBackend struct {
	application.Backend
	reads chan progressTabRead
}

type progressTabRead struct {
	ctx    context.Context
	target application.TaskProgressTarget
	reply  chan application.TaskProgressResult
}

func (b *progressTabBackend) ReadTaskProgress(ctx context.Context, target application.TaskProgressTarget) (application.TaskProgressResult, error) {
	call := progressTabRead{ctx, target, make(chan application.TaskProgressResult, 1)}
	select {
	case b.reads <- call:
	case <-ctx.Done():
		return application.TaskProgressResult{}, ctx.Err()
	}
	select {
	case result := <-call.reply:
		if result.View == nil {
			return result, errors.New("无法解析任务进展文件")
		}
		return result, nil
	case <-ctx.Done():
		return application.TaskProgressResult{}, ctx.Err()
	}
}

func (b *progressTabBackend) next(t *testing.T) progressTabRead {
	t.Helper()
	select {
	case r := <-b.reads:
		return r
	case <-time.After(3 * time.Second):
		t.Fatal("no progress read")
	}
	return progressTabRead{}
}

func waitProgressTab(t *testing.T, tester *ui.Tester, ready func() bool) {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		tester.Frame()
		if ready() {
			tester.Frame()
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("progress page did not settle", tester.Texts())
}

func progressTabFixture(t *testing.T, page string, width int, p palette, dark bool) (*app, *progressTabBackend, *ui.Tester) {
	t.Helper()
	b := &progressTabBackend{reads: make(chan progressTabRead, 10)}
	s := newApp(b, Options{Page: page, Tab: taskProgressTab, Dark: dark, CapturePath: "isolated-progress-tab"})
	s.loading = false
	s.taskUnit.replaceTasks([]task{
		{id: "payments", title: "银联免验升级", createdAt: "2026-12-14", archived: page == "archive"},
		{id: "sync", title: "历史数据清理", createdAt: "2026-12-15", archived: page == "archive"},
	}, 0)
	s.materialsUnit.state.documentPath = "draft.md"
	s.materialsUnit.state.documentContent = "尚未保存的资料"
	s.materialsUnit.state.documentDirty = true
	view := ui.NewTester(func() {
		ui.Current().SetTheme(newDesktopTheme(p, dark))
		s.taskWorkspaceDetail(desktopPaletteFor(p.classicWhite))
	}, float32(width), 695)
	t.Cleanup(func() {
		s.stopDesktopFeatures()
		if err := s.drainForegroundOperations(); err != nil {
			t.Error(err)
		}
	})
	return s, b, view
}

func sampleTabHistory(t *testing.T) *taskprogress.View {
	t.Helper()
	day := time.Date(2026, 12, 15, 14, 23, 0, 0, time.Local)
	journal := taskprogress.Journal{Version: 1}
	add := func(delta time.Duration, c taskprogress.Change) {
		t.Helper()
		if _, err := journal.Append(c, day.Add(-delta)); err != nil {
			t.Fatal(err)
		}
	}
	add(27*time.Hour, taskprogress.Change{Kind: taskprogress.Log, Text: "已整理接口清单"})
	add(25*time.Hour, taskprogress.Change{Kind: taskprogress.Decision, Text: "保留原有支付入口"})
	add(3*time.Hour, taskprogress.Change{Kind: taskprogress.Delivery, Source: "Tag 推送", RequestID: "mock", Text: "pay-center · 2.15.88.beta-2"})
	add(2*time.Hour, taskprogress.Change{Kind: taskprogress.Verify, Result: "通过", Text: "签约、解约和重复通知三条路径回归通过。"})
	add(45*time.Minute, taskprogress.Change{Kind: taskprogress.Blocker, Text: "等待测试环境的签约回调。"})
	add(21*time.Minute, taskprogress.Change{Kind: taskprogress.Discussion, Speaker: "产品", Text: "主协议解约后，免验服务会自动关闭，客户端无需再次发起请求。"})
	add(0, taskprogress.Change{Kind: taskprogress.Update, Stage: "联调完成，等待回归验证", Summary: "签约链路已经完成联调，原有支付入口保持不变。\n重复通知不再发起二次请求。已覆盖存量用户、新开卡和余额不足后再次支付的场景。客户端回调异常时，会保留最近一次签约状态，并在下次进入页面时主动查询。测试环境的灰度开关已打开，正在核对新旧版本兼容性以及异常重试后的账单和签约展示。还需补充网络超时后重复点击、从后台返回和切换账号的回归用例，并确认旧客户端仍能正常展示当前签约状态。", Next: "核对回调结果，补充回归记录后送测。"})
	result := journal.Snapshot(true)
	return &result
}

func assertProgressCardStack(t *testing.T, view *ui.Tester, names ...string) {
	t.Helper()
	view.Frame()
	var previous ui.Rect
	for _, name := range names {
		pos, ok := view.Find(name)
		if !ok || pos.W <= 0 || pos.H <= 0 || (previous.W > 0 && (pos.X != previous.X || pos.Y < previous.Y+previous.H)) {
			t.Fatalf("expected a left-aligned stack, %s after %v was %v", name, previous, pos)
		}
		previous = pos
	}
	if filter, ok := view.Find("搜索进展"); !ok || previous.Y+previous.H >= filter.Y {
		t.Fatalf("last summary card %v overlaps history filters %v", previous, filter)
	}
}

func TestTaskProgressTabReader(t *testing.T) {
	for _, test := range []struct {
		name, page string
		width      int
		p          palette
		dark       bool
	}{
		{"light", "tasks", 1060, colors(false), false},
		{"white", "tasks", 1180, classicWhitePalette, false},
		{"dark", "archive", 895, colors(true), true},
		{"narrow", "tasks", 420, classicWhitePalette, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, b, view := progressTabFixture(t, test.page, test.width, test.p, test.dark)
			read := b.next(t)
			if read.target.TaskID != "payments" || read.target.CreatedAt != "2026-12-14" || s.captureReady() {
				t.Fatal("wrong target or early capture")
			}
			history := sampleTabHistory(t)
			read.reply <- application.TaskProgressResult{View: history}
			waitProgressTab(t, view, s.captureReady)
			captureDesktopTestFrame(t, view, "task-progress-"+test.name)
			assertProgressCardStack(t, view, "当前卡点")
			blocker, ok := view.Find(history.Blockers[0].Text)
			if !ok || blocker.W <= 0 || !view.HasText("当前关注") || !view.HasExactText("保留原有支付入口") || view.HasExactText("现状") || view.HasExactText("下一步") || view.HasText(history.Next) || view.HasText("讨论") || view.HasText("已整理接口清单") || view.HasText("draft.md") {
				t.Fatal("key view leaked an ordinary record or hid current work", view.Texts())
			}
			filter, _ := view.Find("搜索进展")
			for _, name := range []string{"查看进展总览", "复制任务进展", "刷新任务进展"} {
				button, ok := view.Find(name)
				if !ok || button.Y <= blocker.Y || button.Y > filter.Y+filter.H || button.X+button.W > float32(test.width) {
					t.Fatalf("%s is outside the timeline toolbar: %v, %v", name, button, filter)
				}
			}
			if test.name != "narrow" && (view.HasText("展开当前卡点") || view.HasText("展开下一步")) {
				t.Fatal("short text should not offer an expansion")
			}
			if s.materialsUnit.state.documentContent != "尚未保存的资料" || !s.materialsUnit.state.documentDirty || s.materialsUnit.state.documentsRequested || s.workspaceUnit.state.workspaceGit != nil {
				t.Fatal("progress disturbed the materials draft or started unrelated work")
			}
			navigationClick(t, view, "展开全文")
			if !view.HasText("记录时间") || !view.HasText("收起全文") {
				t.Fatal("missing fallback time", view.Texts())
			}
			navigationClick(t, view, "收起全文")
			view.Key(ui.Ctrl, ui.KeyF)
			view.Type("pay-center")
			if !view.HasText("pay-center · 2.15.88.beta-2") || view.HasText("讨论") {
				t.Fatal("search did not filter history", view.Texts())
			}
			navigationClick(t, view, "刷新任务进展")
			b.next(t).reply <- application.TaskProgressResult{View: sampleTabHistory(t)}
			waitProgressTab(t, view, s.captureReady)
			if view.HasText("讨论") {
				t.Fatal("refresh lost query")
			}
			navigationClick(t, view, "复制任务进展")
			if view.Clipboard() != history.ReadingText() {
				t.Fatal("copy must include all entries")
			}
			navigationClick(t, view, "清空搜索")
			if view.HasText("讨论") || !view.HasExactText("保留原有支付入口") {
				t.Fatal("clear did not restore key view", view.Texts())
			}
			navigationClick(t, view, "全部记录")
			if !view.HasText("讨论") {
				t.Fatal("missing discussion in all records")
			}
			navigationClick(t, view, "进展类型")
			navigationClick(t, view, "交付")
			if view.HasText("讨论") || !view.HasText("当前卡点") || view.HasText(history.Stage) || !view.HasText("pay-center") {
				t.Fatal("type filter hid summary or included discussion")
			}
		})
	}
}

func TestTaskProgressTabSwitchRetryAndCleanup(t *testing.T) {
	s, b, view := progressTabFixture(t, "tasks", 930, classicWhitePalette, false)
	first := b.next(t)
	first.reply <- application.TaskProgressResult{View: sampleTabHistory(t)}
	// Queue the reply for the UI thread, but change selection before its frame.
	select {
	case <-first.ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("first result not posted")
	}
	s.taskUnit.selectIndex(1)
	s.refreshDesktop()
	view.Frame()
	second := b.next(t)
	if second.target.TaskID != "sync" || s.progressTab.scope.target.TaskID != "sync" || view.HasText("当前卡点") || view.HasText("复制任务进展") {
		t.Fatal("queued reply changed the new task", view.Texts())
	}
	second.reply <- application.TaskProgressResult{}
	waitProgressTab(t, view, s.captureReady)
	if !view.HasText("无法解析任务进展文件") || view.HasText("暂无进展记录") {
		t.Fatal("failure was shown as empty", view.Texts())
	}
	navigationClick(t, view, "重试")
	b.next(t).reply <- application.TaskProgressResult{View: &taskprogress.View{}, Notice: "任务资料暂不可用，当前使用本机记录"}
	waitProgressTab(t, view, s.captureReady)
	if !view.HasText("暂无进展记录") || !view.HasText("当前使用本机记录") || view.HasText("重试") {
		t.Fatal("retry", view.Texts())
	}
	navigationClick(t, view, "刷新任务进展")
	inflight := b.next(t)
	navigationClick(t, view, "需求详情")
	view.Frame()
	select {
	case <-inflight.ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("leaving tab did not cancel the read")
	}
	if s.progressTab != nil || view.HasText("刷新任务进展") || s.tab != 2 {
		t.Fatal("progress reader remained mounted")
	}
	navigationClick(t, view, "任务进展")
	reopened := b.next(t)
	if reopened.target != second.target || view.HasText("当前使用本机记录") {
		t.Fatal("reopened wrong task")
	}
	s.taskUnit.state.tasks[1].requirementURL = "https://example.invalid/updated"
	s.refreshDesktop()
	view.Frame()
	rebound := b.next(t)
	if rebound.target.Requirement != s.taskUnit.currentTask().requirementURL || reopened.ctx.Err() == nil {
		t.Fatal("rebinding did not invalidate the previous read")
	}
	rebound.reply <- application.TaskProgressResult{View: sampleTabHistory(t)}
	waitProgressTab(t, view, s.captureReady)
	if !view.HasText("当前卡点") || view.HasText("当前使用本机记录") {
		t.Fatal("unexpected new progress", view.Texts())
	}
}

func TestTaskProgressTabLongEntryCards(t *testing.T) {
	s, b, view := progressTabFixture(t, "tasks", 820, colors(false), false)
	v := sampleTabHistory(t)
	b.next(t).reply <- application.TaskProgressResult{View: v}
	waitProgressTab(t, view, s.captureReady)
	navigationClick(t, view, "全部记录")
	last := v.Timeline()[0]
	if view.HasExactText(last.Body) || !view.HasText("展开全文") {
		t.Fatal("long update duplicated the overview")
	}
	navigationClick(t, view, "展开全文")
	if !view.HasExactText(last.Body) {
		t.Fatal("expanded card lost content")
	}
	navigationClick(t, view, "收起全文")
	navigationClick(t, view, "2026-12-14")
	if !view.HasText("已整理接口清单") {
		t.Fatal("older day stayed folded")
	}
	navigationClick(t, view, "刷新任务进展")
	next := sampleTabHistory(t)
	s.progressTab.refresh()
	s.progressTab.refresh()
	b.next(t).reply <- application.TaskProgressResult{View: next}
	waitProgressTab(t, view, func() bool { return len(b.reads) > 0 })
	b.next(t).reply <- application.TaskProgressResult{View: v}
	waitProgressTab(t, view, s.captureReady)
	if len(b.reads) != 0 || !view.HasText("已整理接口清单") || view.HasExactText(last.Body) {
		t.Fatal("burst refresh lost fold state or started redundant reads")
	}
}

func TestTaskProgressTabHighlights(t *testing.T) {
	s, b, view := progressTabFixture(t, "tasks", 1250, classicWhitePalette, false)
	j := taskprogress.Journal{Version: 1}
	add := func(change taskprogress.Change) {
		t.Helper()
		if _, err := j.Append(change, time.Date(2026, 12, 15, 15, 22, len(j.Entries), 0, time.Local)); err != nil {
			t.Fatal(err)
		}
	}
	const first = "vivo 圈存原因待核实。"
	const second = "跨设备签约 CPLC 同步仍缺有效复测样本。"
	add(taskprogress.Change{Kind: taskprogress.Blocker, Text: first + "订单支付成功后仅见查单。"})
	add(taskprogress.Change{Kind: taskprogress.Blocker, Text: second + "需核实实际迁入单。"})
	add(taskprogress.Change{Kind: taskprogress.Update, Stage: "等待复测", Summary: "ATS 3.11.96 已全切。\n已核实 1.25 元退款。", Next: "跟进排查结果。\n确认后复核。"})
	history := j.Snapshot(true)
	b.next(t).reply <- application.TaskProgressResult{View: &history}
	waitProgressTab(t, view, s.captureReady)
	assertProgressCardStack(t, view, "当前卡点")
	if view.HasText("ATS 3.11.96 已全切。") || !view.HasExactText(first) || view.HasText(second) || view.HasText("跟进排查结果。") || !view.HasText("暂无关键进展") || view.HasExactText("待办") {
		t.Fatal("expected only the open blocker subject", view.Texts())
	}
	captureDesktopTestFrame(t, view, "task-progress-highlight")
	toggle, ok := view.Find("展开当前卡点")
	line, _ := view.Find(first)
	if !ok || toggle.W != 24 || toggle.H != 24 || toggle.X <= line.X+line.W {
		t.Fatalf("expected 24px disclosure at the right: %v %v", line, toggle)
	}
	if err := view.Focus("展开当前卡点"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, ui.KeyEnter)
	full := "•  " + history.Blockers[0].Text + "\n•  " + history.Blockers[1].Text
	content, ok := view.Find(full)
	if !ok || !view.HasText("收起当前卡点") || view.HasText("展开现状") || view.HasText("展开下一步") {
		t.Fatal("keyboard expansion lost content", view.Texts())
	}
	captureDesktopTestFrame(t, view, "task-progress-highlight-expanded")
	view.Drag(ui.Point{X: content.X + 1, Y: content.Y + 8}, ui.Point{X: content.X + 190, Y: content.Y + 8})
	view.Key(ui.Ctrl, ui.KeyC)
	if !strings.Contains(view.Clipboard(), "vivo") || !view.HasText("收起当前卡点") {
		t.Fatal("text selection should copy without closing the card", view.Clipboard())
	}
	navigationClick(t, view, "收起当前卡点")
	if !view.HasExactText(first) || view.HasExactText(full) {
		t.Fatal("blocker preview did not return")
	}
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("实际迁入单")
	if !view.HasText("1 / 3") || !view.HasText("需核实实际迁入单") {
		t.Fatal("search must cover details omitted from the preview")
	}
}

func TestTaskProgressTabFullFirstLine(t *testing.T) {
	const line = "第一句。第二句也留在第一行，版本 3.11.96 已发布，确认后再处理下一步，长于之前的四十二字符限制。"
	v := &taskprogress.View{Blockers: []taskprogress.Entry{{ID: "b1", Change: taskprogress.Change{Text: line + "\r\n隐藏的第二行"}}}, Plans: []taskprogress.Entry{{ID: "p1", Change: taskprogress.Change{Text: line}}, {ID: "p2", Change: taskprogress.Change{Text: "第二条计划"}}}, Topics: map[string]taskprogress.Topic{"b1": {Title: "等待版本核验"}, "p1": {Title: "完成上线确认"}}}
	tester := ui.NewTester(func() {
		box := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
		size := box.Size()
		box.Children(func() { progressOverview(setTheme(false), v, size, ui.NewSignal("")) })
	}, 1250, 630)
	tester.Frame()
	if !tester.HasExactText("等待版本核验") || !tester.HasExactText("完成上线确认") || tester.HasText("隐藏的第二行") || tester.HasText("第二条计划") || tester.HasText("展开下一步") {
		t.Fatal("expected a full, single physical line", tester.Texts())
	}
	navigationClick(t, tester, "展开当前卡点")
	if !tester.HasText("隐藏的第二行") {
		t.Fatal("missing original text")
	}
	navigationClick(t, tester, "展开待办")
	if !tester.HasText("第二条计划") || tester.HasText("隐藏的第二行") {
		t.Fatal("expected exclusive disclosure")
	}
	navigationClick(t, tester, "收起待办")
	tester.Resize(370, 630)
	tester.Frame()
	if !tester.HasText("展开待办") {
		t.Fatal("narrow single-line preview cannot be expanded")
	}
}

func TestTaskProgressTabResponsiveCards(t *testing.T) {
	s, b, view := progressTabFixture(t, "tasks", 1140, classicWhitePalette, false)
	day := time.Date(2026, 12, 15, 14, 40, 0, 0, time.Local)
	journal := taskprogress.Journal{Version: 1}
	add := func(c taskprogress.Change) {
		t.Helper()
		if _, err := journal.Append(c, day.Add(time.Minute*time.Duration(len(journal.Entries)))); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 45; i++ {
		add(taskprogress.Change{Kind: taskprogress.Log, Text: fmt.Sprintf("历史核对编号 %02d", i)})
	}
	add(taskprogress.Change{Kind: taskprogress.Plan, Text: "回归旧版客户端"})
	add(taskprogress.Change{Kind: taskprogress.Plan, Text: "汇总支付链路的验证结果"})
	add(taskprogress.Change{Kind: taskprogress.Plan, Text: "更新接口文档"})
	const block = "等待测试账号开通并且补充客户提供的真实设备样本"
	add(taskprogress.Change{Kind: taskprogress.Blocker, Text: block})
	const stage = "新旧版本联调中"
	add(taskprogress.Change{Kind: taskprogress.Update, Stage: stage, Summary: "旧版本签约回调已经验证。"})
	add(taskprogress.Change{Kind: taskprogress.Verify, Result: "待确认", Text: "灰度环境下用户切换账号后，回调中是否仍能正确识别旧客户端版本，需要测试同学补充结果。"})
	add(taskprogress.Change{Kind: taskprogress.Update, Stage: stage, Summary: strings.Repeat("确认新客户端可正常签约和解约，回调保持兼容。", 15), Next: "补充回调异常时的重试用例，确认重复扣款保护。"})
	history := journal.Snapshot(true)
	b.next(t).reply <- application.TaskProgressResult{View: &history}
	waitProgressTab(t, view, s.captureReady)
	navigationClick(t, view, "全部记录")
	captureDesktopTestFrame(t, view, "task-progress-dense")
	if !view.HasText("旧版本签约回调已经验证。") || view.HasText("历史核对编号 00") || !view.HasText("查看更多记录") {
		t.Fatal("same-stage change or page boundary lost")
	}
	check := func() { assertProgressCardStack(t, view, "当前卡点", "待办") }
	check()
	if !view.HasText("展开待办") || !view.HasExactText("回归旧版客户端") || view.HasText("还有 1 条") {
		t.Fatal("expected a one-line plan preview")
	}
	navigationClick(t, view, "展开待办")
	if !view.HasText("更新接口文档") || view.HasText("还有 1 条") {
		t.Fatal("incomplete plan list")
	}
	check()
	navigationClick(t, view, "收起待办")
	view.Resize(440, 660)
	check()
	view.Frame()
	if !view.HasText("展开当前卡点") {
		t.Fatal("a clipped blocker needs a disclosure", view.Texts())
	}
	if err := view.Focus("展开当前卡点"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, ui.KeyEnter)
	if !view.HasExactText(block) || !view.HasText("收起当前卡点") {
		t.Fatal("narrow blocker cannot be read")
	}
	view.Key(0, ui.KeyEnter)
	view.Frame()
	if !view.Focused("展开当前卡点") {
		t.Fatal("collapse replaced the focused disclosure")
	}
	captureDesktopTestFrame(t, view, "task-progress-dense-narrow")
	plan, found := view.Find("展开待办")
	filter, visible := view.Find("进展类型")
	if !found || !visible || plan.Y+plan.H >= filter.Y {
		t.Fatalf("last card clipped before filters: plan %v, filters %v", plan, filter)
	}
	navigationClick(t, view, "展开待办")
	navigationClick(t, view, "收起待办")
	view.Resize(1140, 695)
	check()
	if view.HasText("展开当前卡点") {
		t.Fatal("wide column no longer clips the blocker")
	}
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("历史核对编号 00")
	if !view.HasText("历史核对编号 00") || !view.HasText("1 / 52") {
		t.Fatal("search did not reach a hidden record")
	}
	view.Key(0, ui.KeyEscape)
	if !view.HasText("查看更多记录") || view.HasText("历史核对编号 00") {
		t.Fatal("reset did not restore paging")
	}
}
