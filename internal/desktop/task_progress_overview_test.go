package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/taskprogress"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type dashboardTestBackend struct {
	progressTabBackend
	overview chan dashboardTestRead
}
type dashboardTestRead struct {
	ctx     context.Context
	targets []application.TaskProgressTarget
	reply   chan []application.TaskProgressOverviewItem
}

func (b *dashboardTestBackend) ReadTaskProgressOverview(ctx context.Context, targets []application.TaskProgressTarget) ([]application.TaskProgressOverviewItem, error) {
	r := dashboardTestRead{ctx, targets, make(chan []application.TaskProgressOverviewItem, 1)}
	select {
	case b.overview <- r:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case rows := <-r.reply:
		if rows == nil {
			return nil, errors.New("目录不可用")
		}
		return rows, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *dashboardTestBackend) request(t *testing.T) dashboardTestRead {
	t.Helper()
	select {
	case r := <-b.overview:
		return r
	case <-time.After(3 * time.Second):
		t.Fatal("overview read not started")
	}
	return dashboardTestRead{}
}

func sampleWork(items ...string) []application.TaskProgressWork {
	entries := make([]application.TaskProgressWork, len(items))
	for i, item := range items {
		entries[i] = application.TaskProgressWork{ID: fmt.Sprintf("w%d", i+1), Text: item, Recorded: time.Date(2026, 12, 15, 15, 22, 0, 0, time.Local)}
	}
	return entries
}

func dashboardSamples() ([]task, []application.TaskProgressOverviewItem) {
	tasks := []task{
		{id: "wallet", title: "支付渠道配置", status: "待测试", services: []string{"channel-core"}},
		{id: "agreement", title: "免验签约升级", status: "开发中", requirementID: "7820", services: []string{"pay-center"}},
		{id: "history", title: "历史数据清理", status: "进行中"},
		{id: "billing", title: "开卡费用查询", status: "待提测"},
		{id: "report", title: "新渠道日终对账与交易明细导出核对", status: "待验收"},
		{id: "unused", title: "卡片余额提醒", status: "待排期"},
		{id: "closed", title: "已归档的任务", archived: true, status: "已验收"},
	}
	data := []application.TaskProgressOverviewItem{
		{Stage: "UAT 验证", Summary: "新增渠道开关已部署到测试环境。", Next: "补充退款和撤单用例。", Plans: sampleWork("核对渠道列表", "整理退款测试卡")},
		{Stage: "联调中", Summary: "签约和解约流程已跑通。", Next: "收到回执后核对扣款状态。", Blockers: sampleWork("等待渠道侧补发签约回调。"), Plans: sampleWork("回归存量卡解约")},
		{Stage: "验证中", Summary: "存量数据分批处理完成，影响行数与预期一致。", Next: "检查剩余分区的执行时间。"},
		{Stage: "准备提测", Summary: "完成接口改造，已覆盖零费用和手续费减免场景。", Next: "整理测试说明，提交提测。"},
		{Stage: "验收前核对", Summary: "导出明细与流水金额一致。", Blockers: sampleWork("新渠道还未提供跨日账单。", "等待确认账单时区。"), Next: "补充跨日对账记录。"},
		{},
		{Stage: "已完成", Summary: "已核验归档记录。"},
	}
	now := time.Now()
	for i := range data {
		data[i].Target = dashboardTarget(tasks[i])
		if data[i].Stage == "" {
			continue
		}
		data[i].Updated = now.Add(-time.Duration(i*14) * time.Minute)
		data[i].Activity = []application.TaskProgressActivity{
			{At: data[i].Updated, Kind: taskprogress.Update, Label: "更新", Text: data[i].Summary},
			{At: now.Add(-time.Duration(i+25) * time.Hour), Kind: taskprogress.Verify, Label: "验证", Text: "已校验历史记录 " + tasks[i].id},
		}
	}
	return tasks, data
}

func dashboardFixture(t *testing.T, width int, p palette, dark bool) (*app, *dashboardTestBackend, *ui.Tester, []application.TaskProgressOverviewItem) {
	t.Helper()
	b := &dashboardTestBackend{progressTabBackend: progressTabBackend{reads: make(chan progressTabRead, 10)}, overview: make(chan dashboardTestRead, 10)}
	s := newApp(b, Options{Page: "progress", Dark: dark, CapturePath: "isolated-overview"})
	s.loading = false
	tasks, rows := dashboardSamples()
	s.taskUnit.replaceTasks(tasks, 0)
	view := ui.NewTester(func() {
		ui.Current().SetTheme(newDesktopTheme(p, dark))
		pal := desktopPaletteFor(p.classicWhite)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(pal.bg)).Children(func() {
			ui.DynamicOn(func() string { s.desktopState().changes.Get(); return s.page }, func(page string) {
				if page == "progress" {
					s.renderProgressOverview(pal, ui.Current().Size())
				} else if s.tab == taskProgressTab {
					s.renderTaskProgressTab(pal)
				}
			})
		})
	}, float32(width), 730)
	t.Cleanup(func() {
		s.stopDesktopFeatures()
		if err := s.drainForegroundOperations(); err != nil {
			t.Error(err)
		}
	})
	return s, b, view, rows
}

func TestProgressDashboardCardsAndFilters(t *testing.T) {
	for _, test := range []struct {
		name  string
		width int
		p     palette
		dark  bool
	}{
		{"light", 1260, colors(false), false}, {"white", 1010, classicWhitePalette, false}, {"dark", 1180, colors(true), true}, {"narrow", 390, classicWhitePalette, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, b, view, rows := dashboardFixture(t, test.width, test.p, test.dark)
			read := b.request(t)
			if len(read.targets) != len(rows) || s.captureReady() {
				t.Fatal("incomplete selection or early capture")
			}
			slices.Reverse(rows)
			read.reply <- rows
			waitProgressTab(t, view, s.captureReady)
			captureDesktopTestFrame(t, view, "overview-"+test.name)
			if view.HasText("已归档的任务") || !view.HasText("免验签约升级") || !view.HasText("卡点 2") || !view.HasText("暂无进展记录") {
				t.Fatal(view.Texts())
			}
			navigationClick(t, view, progressBlocked)
			assertDashboardWorkTab(t, view, test.p, progressBlocked)
			if !view.HasText("3 条 · 涉及 2 个任务") || view.HasText("支付渠道配置") || !view.HasText("等待确认账单时区") {
				t.Fatal("blocker filter", view.Texts())
			}
			captureDesktopTestFrame(t, view, "overview-blockers-"+test.name)
			navigationClick(t, view, progressPlanned)
			assertDashboardWorkTab(t, view, test.p, progressPlanned)
			if !view.HasText("核对渠道列表") || view.HasText("待确认账单时区") || !view.HasText("3 条 · 涉及 2 个任务") {
				t.Fatal("todo filter", view.Texts())
			}
			captureDesktopTestFrame(t, view, "overview-plans-"+test.name)
			navigationClick(t, view, progressAll)
			view.Key(ui.Ctrl, ui.KeyF)
			view.Type("PAY-CENTER 7820")
			if !view.HasText("免验签约升级") || !view.HasText("匹配 1 个任务") || view.HasText("支付渠道配置") {
				t.Fatal("search", view.Texts())
			}
			navigationClick(t, view, "最新动态")
			if !view.HasText("已校验历史记录 agreement") || !view.HasText("最近 2 条") {
				t.Fatal("recent activity", view.Texts())
			}
			navigationClick(t, view, "清空搜索")
			if !view.HasText("最近 10 条") {
				t.Fatal("aggregated events", view.Texts())
			}
			captureDesktopTestFrame(t, view, "overview-feed-"+test.name)
			navigationClick(t, view, "未记录")
			if !view.HasText("暂无进展记录") || view.HasText("免验签约升级") {
				t.Fatal("missing", view.Texts())
			}
			navigationClick(t, view, progressAll)
			navigationClick(t, view, "任务范围")
			navigationClick(t, view, "全部任务")
			if !view.HasText("7") || !view.HasText("已归档的任务") {
				t.Fatal("including archive", view.Texts())
			}
			if len(b.overview) != 0 {
				t.Fatal("filter triggered disk read")
			}
		})
	}
}

func TestProgressDashboardTaskCardTints(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    palette
		dark bool
	}{{"light", colors(false), false}, {"white", classicWhitePalette, false}, {"dark", colors(true), true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, b, view, rows := dashboardFixture(t, 1630, tc.p, tc.dark)
			b.request(t).reply <- rows
			waitProgressTab(t, view, s.captureReady)
			p := dashboardPalette(tc.p)
			lowestContrast := 21.0
			type paint struct{ bg, edge style.Color }
			sample := func(title string, hover bool) paint {
				t.Helper()
				r, ok := view.Find("查看任务进展 " + title)
				if !ok {
					t.Fatal("missing card", title)
				}
				pt := ui.Point{}
				if hover {
					pt = r.Center()
				}
				view.MoveTo(pt)
				frame := view.Image()
				at := func(x, y float32) style.Color {
					c := frame.RGBAAt(int(x+.5), int(y+.5))
					return style.RGB(c.R, c.G, c.B)
				}
				bg := at(r.X+6, r.Center().Y)
				if bg != at(r.X+r.W-7, r.Center().Y) {
					t.Error("tint must cover both sides of the card", title)
				}
				for _, ink := range []style.Color{p.text, p.muted, p.amber, p.purple} {
					a, b := srgbRelativeLuminance(ink), srgbRelativeLuminance(bg)
					ratio := (max(a, b) + .05) / (min(a, b) + .05)
					lowestContrast = min(lowestContrast, ratio)
					if ratio < 4.5 {
						t.Errorf("%s hover=%t contrast %.2f", title, hover, ratio)
					}
				}
				return paint{bg, at(r.Center().X, r.Y)}
			}

			const both, blocked, planned = "免验签约升级", "新渠道日终对账与交易明细导出核对", "支付渠道配置"
			neutral := paint{p.surface, p.line}
			for _, title := range []string{"历史数据清理", "卡片余额提醒"} {
				if got := sample(title, false); got != neutral {
					t.Fatalf("ordinary or empty card %s changed: %+v, want %+v", title, got, neutral)
				}
			}
			orange, purple := sample(blocked, false), sample(planned, false)
			if orange.bg.R <= orange.bg.G || orange.bg.G <= orange.bg.B || purple.bg.B <= purple.bg.R || purple.bg.R <= purple.bg.G ||
				orange.edge == purple.edge || orange.edge == p.line || purple.edge == p.line {
				t.Fatalf("expected distinct orange and purple cards: %+v, %+v", orange, purple)
			}
			if sample(both, false) != orange || !view.HasText("待办 1") {
				t.Fatal("the blocker should take precedence without hiding the todo")
			}
			for _, title := range []string{both, planned} {
				before, over := sample(title, false), sample(title, true)
				if over.bg == before.bg || over.edge == before.edge || over.bg == sample("历史数据清理", true).bg {
					t.Error("hover lost the work color or did not highlight the border", title)
				}
			}
			view.Key(ui.Ctrl, ui.KeyF)
			view.Type("回归存量卡解约")
			if sample(both, false) != orange || view.HasText(planned) {
				t.Fatal("searching the todo should not hide the unresolved blocker")
			}
			navigationClick(t, view, "清空搜索")
			refresh := func(want paint) {
				t.Helper()
				navigationClick(t, view, "刷新进展总览")
				b.request(t).reply <- slices.Clone(rows)
				waitProgressTab(t, view, s.captureReady)
				if got := sample(both, false); got != want {
					t.Fatalf("card did not follow outstanding work: %+v, want %+v", got, want)
				}
			}
			rows[1].Blockers = nil
			refresh(purple)
			rows[1].Plans = nil
			refresh(neutral)
			t.Logf("minimum card text contrast %.2f:1", lowestContrast)
		})
	}
}

func TestProgressDashboardCardLayout(t *testing.T) {
	s, b, view, rows := dashboardFixture(t, 1630, classicWhitePalette, false)
	b.request(t).reply <- rows
	waitProgressTab(t, view, s.captureReady)
	box := func(name string) ui.Rect {
		t.Helper()
		r, ok := view.Find(name)
		if !ok {
			t.Fatalf("missing %s", name)
		}
		return r
	}
	// Four different bodies in the first row: both kinds, blocker, plan, neither.
	cards := s.progressOverview.rows.Peek().project(progressDashboardFilters{}).cards
	first := box("查看任务进展 " + cards[0].item.title)
	for _, card := range cards[1:4] {
		r := box("查看任务进展 " + card.item.title)
		if r.Y != first.Y || r.H != first.H {
			t.Errorf("uneven task cards: first %+v, %s %+v", first, card.item.id, r)
		}
	}
	second := box("查看任务进展 " + cards[4].item.title)
	if second.Y <= first.Y+first.H || second.H >= first.H {
		t.Errorf("shorter rows must stay compact: first %+v, second %+v", first, second)
	}
	for _, width := range []float32{1630, 1120, 925, 810, 390} {
		view.Resize(width, 730)
		view.Frame()
		all := box(progressAll)
		for _, name := range []string{progressAll, progressBlocked, progressPlanned, progressToday, progressMissing, progressRecent} {
			r := box(name)
			if r.H < 44 || r.H != all.H || r.W < 96 || r.W < all.W-1 || r.W > all.W+1 || r.X < 0 || r.X+r.W > width {
				t.Errorf("width %.0f: %s card %+v, first %+v", width, name, r, all)
			}
			if width >= 810 && r.Y != all.Y {
				t.Errorf("width %.0f: %s should be on the same row", width, name)
			}
		}
		search, last := box("搜索任务、服务或进展"), box(progressRecent)
		if width >= 1120 {
			if search.Y != all.Y || search.H != all.H || search.X <= last.X+last.W {
				t.Errorf("misaligned search at width %.0f: %+v, last card %+v", width, search, last)
			}
		} else if search.Y <= last.Y+last.H {
			t.Errorf("search overlaps category cards at width %.0f", width)
		}
	}
	// The entire surface is a target, including the empty space beside the label.
	blocked := box(progressBlocked)
	view.ClickAt(ui.Point{X: blocked.X + 6, Y: blocked.Y + blocked.H/2})
	if !view.Checked(progressBlocked) || !view.HasText("3 条 · 涉及 2 个任务") {
		t.Fatal("clicking the edge of a category card did not filter the list")
	}
	if err := view.Focus(progressPlanned); err != nil {
		t.Fatal(err)
	}
	view.Key(0, ui.KeySpace)
	if !view.Checked(progressPlanned) || !view.HasText("核对渠道列表") {
		t.Fatal("keyboard activation did not select the todo card")
	}
	navigationClick(t, view, progressAll)
	view.Resize(1630, 730)
	view.Frame()
	short := box("查看任务进展 " + cards[3].item.title)
	view.ClickAt(ui.Point{X: short.Center().X, Y: short.Y + short.H - 6})
	if s.page != "tasks" || s.tab != taskProgressTab || s.taskUnit.currentTask().id != cards[3].item.id {
		t.Fatal("the stretched area of the task card must open its progress")
	}
}

func TestProgressDashboardIncompleteRow(t *testing.T) {
	s, b, view, rows := dashboardFixture(t, 1630, classicWhitePalette, false)
	now := time.Now()
	for i := range rows {
		if !rows[i].Updated.IsZero() {
			rows[i].Updated = now
		}
	}
	b.request(t).reply <- rows
	waitProgressTab(t, view, s.captureReady)
	navigationClick(t, view, progressToday)
	cards := s.progressOverview.rows.Peek().project(s.progressBrowsing.progressDashboardFilters).cards
	if len(cards) != 5 {
		t.Fatalf("expected five updates, got %d", len(cards))
	}
	bounds := func(i int) ui.Rect {
		t.Helper()
		r, ok := view.Find("查看任务进展 " + cards[i].item.title)
		if !ok {
			t.Fatalf("missing task %s", cards[i].item.id)
		}
		return r
	}
	for _, layout := range []struct{ width, columns int }{{925, 2}, {1120, 3}, {1630, 4}} {
		view.Resize(float32(layout.width), 730)
		view.Frame()
		for i := layout.columns; i < len(cards); i++ {
			first, current := bounds(i%layout.columns), bounds(i)
			if current.Y <= first.Y || current.X != first.X || current.W != first.W {
				t.Errorf("%d columns, item %d: got %+v, first row %+v", layout.columns, i, current, first)
			}
		}
	}
	captureDesktopTestFrame(t, view, "overview-today")
	first := bounds(0)
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type(cards[4].item.title)
	if r := bounds(4); r.X != first.X || r.W != first.W {
		t.Errorf("a single search result changed column width: got %+v, want %+v", r, first)
	}
}

func assertDashboardWorkTab(t *testing.T, view *ui.Tester, p palette, kind string) {
	t.Helper()
	view.MoveTo(ui.Point{})
	box, ok := view.Find(kind)
	if !ok {
		t.Fatal("missing tab", kind)
	}
	// MyGO's default selection paint can override an otherwise correct palette.
	bg := view.Image().RGBAAt(int(box.X+5), int(box.Y+9))
	ink, fill, _ := dashboardWorkColors(dashboardPalette(p), kind)
	if bg.R != fill.R || bg.G != fill.G || bg.B != fill.B {
		t.Fatalf("%s tab painted %v instead of %v", kind, bg, fill)
	}
	a, b := srgbRelativeLuminance(ink), srgbRelativeLuminance(ink.Alpha(.09).Over(fill))
	if ratio := (max(a, b) + .05) / (min(a, b) + .05); ratio < 4.5 {
		t.Errorf("%s counter contrast %.2f", kind, ratio)
	}
}

func TestProgressDashboardOpenAndReturn(t *testing.T) {
	for _, archive := range []bool{false, true} {
		t.Run(fmt.Sprint(archive), func(t *testing.T) {
			s, b, view, rows := dashboardFixture(t, 1020, classicWhitePalette, false)
			b.request(t).reply <- rows
			waitProgressTab(t, view, s.captureReady)
			s.tab = 0
			if s.taskTabNeedsWorkspaceGit() {
				t.Fatal("hidden task tab must not start workspace queries")
			}
			wantID, wantTitle, wantPage, wantFilter := "agreement", "免验签约升级", "tasks", progressActive
			if archive {
				wantID, wantTitle, wantPage, wantFilter = "closed", "已归档的任务", "archive", progressArchived
				navigationClick(t, view, "任务范围")
				navigationClick(t, view, progressArchived)
			}
			view.Key(ui.Ctrl, ui.KeyF)
			view.Type(wantID)
			navigationClick(t, view, "查看任务进展 "+wantTitle)
			view.Frame()
			if s.page != wantPage || s.tab != taskProgressTab || s.taskUnit.currentTask().id != wantID || s.progressOverview != nil {
				t.Fatalf("page=%s tab=%d task=%s", s.page, s.tab, s.taskUnit.currentTask().id)
			}
			r := b.next(t)
			if r.target.TaskID != wantID {
				t.Fatal(r.target)
			}
			r.reply <- application.TaskProgressResult{View: sampleTabHistory(t)}
			waitProgressTab(t, view, s.captureReady)
			navigationClick(t, view, "查看进展总览")
			view.Frame()
			b.request(t).reply <- rows
			waitProgressTab(t, view, s.captureReady)
			if s.progressBrowsing.category != wantFilter || !view.HasText(wantTitle) || !view.HasText("匹配 1 个任务") || s.progressBrowsing.query != wantID {
				t.Fatal("selection or filters lost", view.Texts())
			}
		})
	}
}

func TestProgressDashboardRefreshIdentityAndErrors(t *testing.T) {
	s, b, view, rows := dashboardFixture(t, 1200, classicWhitePalette, false)
	stale := b.request(t)
	s.progressOverview.refresh()
	if len(b.overview) != 0 {
		t.Fatal("overlapping read")
	}
	s.snapshot.ProfileID = "different"
	s.refreshDesktop()
	view.Frame()
	select {
	case <-stale.ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("old profile read still running")
	}
	stale.reply <- rows
	b.request(t).reply <- nil
	waitProgressTab(t, view, s.captureReady)
	if view.HasText("免验签约升级") || !view.HasText("目录不可用") {
		t.Fatal("wrong profile", view.Texts())
	}
	navigationClick(t, view, "重试")
	rows[1].Target.CreatedAt = "other"
	rows[2].Failure = "任务进展格式不正确"
	b.request(t).reply <- rows
	waitProgressTab(t, view, s.captureReady)
	if !view.HasText("任务进展格式不正确") || !view.HasText("任务已变更") || view.HasText("等待渠道侧补发") {
		t.Fatal("per-row failures", view.Texts())
	}
	navigationClick(t, view, progressFailed)
	if view.HasText("支付渠道配置") || !view.HasText("任务进展格式不正确") || !view.HasText("任务已变更") {
		t.Fatal("failure filter", view.Texts())
	}
	navigationClick(t, view, progressAll)
	navigationClick(t, view, "刷新进展总览")
	next := b.request(t)
	s.progressOverview.refresh()
	s.progressOverview.refresh()
	_, updated := dashboardSamples()
	updated[1].Blockers = nil
	next.reply <- updated
	waitProgressTab(t, view, func() bool { return len(b.overview) > 0 })
	b.request(t).reply <- updated
	waitProgressTab(t, view, s.captureReady)
	if len(b.overview) != 0 || view.HasText("等待渠道侧补发") || view.HasText("任务已变更") {
		t.Fatal(view.Texts())
	}
}

func TestProgressDashboardProjection(t *testing.T) {
	tasks, rows := dashboardSamples()
	now := time.Date(2026, 12, 15, 0, 10, 0, 0, time.Local)
	for i := range rows {
		if !rows[i].Updated.IsZero() {
			rows[i].Updated = now.Add(-time.Duration(20*i) * time.Minute)
		}
		if len(rows[i].Activity) > 0 {
			rows[i].Activity[0].At = rows[i].Updated
			rows[i].Activity[1].At = now.Add(-time.Duration(48+i) * time.Hour)
		}
	}
	rows[5].Failure = "权限不足"
	d := newDashboardSnapshot(tasks, rows, now)
	r := d.project(progressDashboardFilters{})
	if r.count[progressAll] != 6 || r.count[progressFailed] != 1 || r.count[progressMissing] != 0 || r.count[progressToday] != 1 || r.count[progressBlocked] != 3 || r.count[progressPlanned] != 3 {
		t.Fatal(r.count)
	}
	if r.cards[0].item.id != "agreement" || r.cards[1].item.id != "report" || r.cards[2].item.id != "wallet" {
		t.Fatal("active blockers must come first")
	}
	r = d.project(progressDashboardFilters{query: "新渠道 时区", filter: progressBlocked})
	if len(r.groups) != 1 || len(r.groups[0].items) != 1 || r.groups[0].items[0].ID != "w2" || r.count[progressBlocked] != 1 {
		t.Fatal("task and entry search", r)
	}
	resolved := slices.Clone(rows)
	resolved[1].Blockers = nil
	r = newDashboardSnapshot(tasks, resolved, now).project(progressDashboardFilters{})
	if r.count[progressBlocked] != 2 || r.cards[0].item.id != "report" || r.cards[1].item.id != "wallet" || r.cards[2].item.id != "agreement" {
		t.Fatal("resolution did not update count and order")
	}
	r = d.project(progressDashboardFilters{filter: progressToday})
	if len(r.cards) != 1 || r.cards[0].item.id != "wallet" {
		t.Fatal(r.cards)
	}
	r = d.project(progressDashboardFilters{query: "历史记录 agreement", filter: progressRecent})
	if len(r.activity) != 1 || !strings.Contains(r.activity[0].Text, "已校验") {
		t.Fatal("event search", r.activity)
	}
	for i := 0; i < 60; i++ {
		rows[1].Activity = append(rows[1].Activity, application.TaskProgressActivity{At: now.Add(time.Duration(i+1) * time.Second)})
	}
	r = newDashboardSnapshot(tasks, rows, now).project(progressDashboardFilters{category: progressAll, filter: progressRecent})
	if len(r.activity) != application.ProgressActivityLimit || r.activity[0].At != now.Add(time.Minute) {
		t.Fatal("activity order and limit")
	}
}

func TestProgressDashboardWorkViews(t *testing.T) {
	s, b, view, rows := dashboardFixture(t, 1630, classicWhitePalette, false)
	now := time.Now()
	rows[4].Blockers = sampleWork(strings.Repeat("等待新渠道补充漏单详情和渠道流水，", 7)+"核对十笔历史记录。", "等待确认账单时区。", "复核跨日账单。")
	rows[0].Updated = now.Add(-48 * time.Hour)
	rows[2].Updated = now
	rows[2].Activity[0].At = now
	b.request(t).reply <- rows
	waitProgressTab(t, view, s.captureReady)
	captureDesktopTestFrame(t, view, "overview-priorities")
	for _, name := range []string{"卡点 3", "回归存量卡解约", "核对渠道列表", "待办 2"} {
		if !view.HasText(name) {
			t.Fatalf("missing %s: %v", name, view.Texts())
		}
	}
	for _, hidden := range []string{"等待确认账单时区。", "整理退款测试卡", rows[0].Next, rows[0].Summary, "核对十笔历史记录。"} {
		if view.HasText(hidden) {
			t.Fatalf("verbose card %s: %v", hidden, view.Texts())
		}
	}
	cards := s.progressOverview.rows.Peek().cards
	if cards[0].item.id != "agreement" || cards[1].item.id != "report" || cards[2].item.id != "wallet" || cards[3].item.id != "history" {
		t.Fatal("blockers first, then open plans, preserving update order within groups")
	}
	navigationClick(t, view, "最新动态")
	navigationClick(t, view, progressBlocked)
	if !view.HasText("复核跨日账单。") || !view.HasText("4 条 · 涉及 2 个任务") || view.HasText("已校验历史记录") || view.HasText("核对渠道列表") || view.HasText(rows[4].Stage) {
		t.Fatal("blocker details hidden or mixed with other items", view.Texts())
	}
	captureDesktopTestFrame(t, view, "overview-blocker-detail")
	navigationClick(t, view, progressPlanned)
	if !view.HasText("回归存量卡解约") || !view.HasText("整理退款测试卡") || view.HasText("等待渠道侧") {
		t.Fatal("missing plans", view.Texts())
	}
	navigationClick(t, view, progressAll)
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("复核跨日")
	if !view.HasText("复核跨日账单。") || !view.HasText("匹配 1 个任务") || view.HasText("回归存量卡解约") {
		t.Fatal("hidden search match", view.Texts())
	}
	navigationClick(t, view, progressBlocked)
	if !view.HasText("1 条 · 涉及 1 个任务") || view.HasText("等待确认账单时区。") {
		t.Fatal("unrelated work item in filtered group", view.Texts())
	}
	navigationClick(t, view, "清空搜索")
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("十笔历史记录")
	if !view.HasText("十笔历史记录") || !view.HasText("1 条 · 涉及 1 个任务") || view.HasText("复核跨日") {
		t.Fatal("late keyword not shown", view.Texts())
	}
	navigationClick(t, view, "清空搜索")
	navigationClick(t, view, "刷新进展总览")
	_, closed := dashboardSamples()
	for i := range closed {
		closed[i].Blockers = nil
		closed[i].Plans = nil
	}
	b.request(t).reply <- closed
	waitProgressTab(t, view, s.captureReady)
	if !view.HasText("暂无卡点") || view.HasText("复核跨日账单。") {
		t.Fatal("closed items remained visible", view.Texts())
	}
}

func TestProgressDashboardWorkExpansion(t *testing.T) {
	s, b, view, rows := dashboardFixture(t, 1260, classicWhitePalette, false)
	const preview = "等待复测样本。"
	const original = preview + "核实迁卡订单后，再确认跨设备的 CPLC 是否变更。"
	rows[4].Blockers = sampleWork(preview+"第一条细节。", original)
	rows[1].Blockers = sampleWork(preview + "另一个任务的记录。")
	rows[4].Plans = sampleWork("等审批。另一种事项。", preview+"另一种事项。")
	b.request(t).reply <- rows
	waitProgressTab(t, view, s.captureReady)
	navigationClick(t, view, progressBlocked)
	if view.HasText("核实迁卡订单") || view.HasText("第一条细节") || !view.HasText("3 条 · 涉及 2 个任务") {
		t.Fatal(view.Texts())
	}
	key := dashboardWorkKey{rows[4].Target, progressBlocked, "w2"}
	choice := "新渠道日终对账与交易明细导出核对 卡点 第 2 条，" + preview
	if err := view.Focus(choice); err != nil {
		t.Fatal(err)
	}
	view.Key(0, ui.KeyEnter)
	if !view.HasText(original) || view.HasText("第一条细节") || !s.progressBrowsing.expanded[key] || !view.Focused(choice) {
		t.Fatal("keyboard expansion", view.Texts())
	}
	navigationClick(t, view, "复制记录 ID w2")
	if view.Clipboard() != "w2" || !s.progressBrowsing.expanded[key] {
		t.Fatal("copying ID must leave the exact item open", view.Texts())
	}
	if err := view.Focus(choice); err != nil {
		t.Fatal(err)
	}
	captureDesktopTestFrame(t, view, "overview-open")
	view.Key(0, ui.KeySpace)
	if view.HasText(original) || len(s.progressBrowsing.expanded) != 0 {
		t.Fatal("keyboard collapse", view.Texts())
	}
	navigationClick(t, view, choice)
	if !view.HasText(original) {
		t.Fatal("pointer expansion", view.Texts())
	}
	navigationClick(t, view, original)
	if view.HasText(original) {
		t.Fatal("click on expanded text did not collapse")
	}
	navigationClick(t, view, choice)
	navigationClick(t, view, progressPlanned)
	if view.HasText("另一种事项") || view.HasText(original) {
		t.Fatal("entry id leaked across tabs", view.Texts())
	}
	navigationClick(t, view, progressBlocked)
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("pay-center")
	if !view.HasText("1 条 · 涉及 1 个任务") || view.HasText("另一个任务的记录") {
		t.Fatal("filtered group", view.Texts())
	}
	navigationClick(t, view, "清空搜索")
	if !view.HasText(original) {
		t.Fatal("filter lost expansion", view.Texts())
	}
	unavailable := slices.Clone(rows)
	unavailable[4] = application.TaskProgressOverviewItem{Target: rows[4].Target, Failure: "资料暂不可用"}
	navigationClick(t, view, "刷新进展总览")
	b.request(t).reply <- unavailable
	waitProgressTab(t, view, s.captureReady)
	if !s.progressBrowsing.expanded[key] || view.HasText(original) || !view.HasText("1 条 · 涉及 1 个任务") {
		t.Fatal("temporary read failure shouldn't close or display an unreadable entry", view.Texts())
	}
	refreshed := slices.Clone(rows)
	refreshed[4].Updated = time.Now()
	refreshed[4].Blockers = slices.Clone(rows[4].Blockers)
	slices.Reverse(refreshed[4].Blockers)
	navigationClick(t, view, "刷新进展总览")
	b.request(t).reply <- refreshed
	waitProgressTab(t, view, s.captureReady)
	if !view.HasText(original) || view.HasText("第一条细节") || len(s.progressBrowsing.expanded) != 1 {
		t.Fatal("reorder lost identity", view.Texts())
	}
	resolved := slices.Clone(refreshed)
	resolved[4].Blockers = resolved[4].Blockers[1:]
	navigationClick(t, view, "刷新进展总览")
	b.request(t).reply <- resolved
	waitProgressTab(t, view, s.captureReady)
	if view.HasText(original) || !view.HasText("2 条 · 涉及 2 个任务") || len(s.progressBrowsing.expanded) != 0 {
		t.Fatal("resolved work persisted", view.Texts())
	}
}

func TestProgressDashboardWorkReturnScroll(t *testing.T) {
	s, b, view, rows := dashboardFixture(t, 470, colors(true), true)
	var entries []string
	for i := range 18 {
		entries = append(entries, fmt.Sprintf("核对记录 %02d。补充说明。", i))
	}
	rows[1].Blockers = sampleWork(entries...)
	rows[4].Blockers = sampleWork("核对记录。保留原文。")
	b.request(t).reply <- rows
	waitProgressTab(t, view, s.captureReady)
	navigationClick(t, view, progressBlocked)
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("核对记录")
	s.progressBrowsing.scroll.ScrollTo(0, 2000)
	view.Frame()
	navigationClick(t, view, "核对记录。")
	view.Frame()
	y := s.progressBrowsing.scroll.Y()
	if y <= 0 || !view.HasText("保留原文") {
		t.Fatal("not scrolled or expanded", y, view.Texts())
	}
	navigationClick(t, view, "查看任务进展 新渠道日终对账与交易明细导出核对")
	view.Frame()
	req := b.next(t)
	if req.target != rows[4].Target {
		t.Fatal("wrong task", req.target)
	}
	req.reply <- application.TaskProgressResult{View: sampleTabHistory(t)}
	waitProgressTab(t, view, s.captureReady)
	navigationClick(t, view, "查看进展总览")
	view.Frame()
	b.request(t).reply <- rows
	waitProgressTab(t, view, s.captureReady)
	view.Frame()
	if got := s.progressBrowsing.scroll.Y(); got != y || s.progressBrowsing.query != "核对记录" || s.progressBrowsing.filter != progressBlocked || !view.HasText("保留原文") {
		t.Fatalf("return lost context: scroll %.1f want %.1f, filters %+v", got, y, s.progressBrowsing.progressDashboardFilters)
	}
	navigationClick(t, view, "清空搜索")
	if got := s.progressBrowsing.scroll.Y(); got != 0 {
		t.Fatalf("new query kept old offset: %.1f", got)
	}
	s.snapshot.ProfileID = "replacement"
	s.refreshDesktop()
	view.Frame()
	b.request(t).reply <- rows
	waitProgressTab(t, view, s.captureReady)
	if s.progressBrowsing.filter != "" || len(s.progressBrowsing.expanded) != 0 || view.HasText("保留原文") {
		t.Fatal("profile inherited prior reading state")
	}
}
