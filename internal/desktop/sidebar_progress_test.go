package desktop

import (
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestProgressDashboardSidebarAndReturn(t *testing.T) {
	b := &dashboardTestBackend{progressTabBackend: progressTabBackend{reads: make(chan progressTabRead, 8)}, overview: make(chan dashboardTestRead, 8)}
	s := newApp(b, Options{Page: "tasks", Tab: taskProgressTab, TabExplicit: true, CapturePath: "isolated-overview"})
	s.loading = false
	tasks, rows := dashboardSamples()
	rows[6].Plans = sampleWork("归档待办")
	s.taskUnit.replaceTasks(tasks, 0)
	view := ui.NewTester(func() {
		ui.Current().SetTheme(nativeClassicWhiteTheme())
		s.renderDesktopContent(classicWhitePalette, s.desktopState())
	}, 1698, 800)
	t.Cleanup(func() {
		s.stopDesktopFeatures()
		if err := s.drainForegroundOperations(); err != nil {
			t.Error(err)
		}
	})
	find := func(name string) ui.Rect {
		t.Helper()
		r, ok := view.Find(name)
		if !ok {
			t.Fatalf("missing %s on %s", name, s.page)
		}
		return r
	}
	startup := b.request(t)
	nav := find("进展总览")
	view.ClickAt(nav.Center())
	searchAtStartup := find("搜索任务、服务或进展")
	if searchAtStartup.Y != find(progressAll).Y || s.progressOverview.pending || len(b.overview) != 0 {
		t.Fatal("opening during startup queued another read or misplaced the toolbar")
	}
	startup.reply <- rows
	const three = "未归档任务待办 3 条"
	waitProgressTab(t, view, func() bool { _, ok := view.Find(three); return ok })
	if find("搜索任务、服务或进展") != searchAtStartup || len(b.overview) != 0 {
		t.Fatal("finishing the startup read shifted the toolbar or requested data twice")
	}
	navigationClick(t, view, "任务")
	badge := find(three)
	if badge.X < nav.X || badge.Y < nav.Y || badge.Center().X <= nav.Center().X || badge.X+badge.W > nav.X+nav.W || badge.Center().Y >= nav.Center().Y {
		t.Fatalf("badge %+v not at top right of %+v", badge, nav)
	}
	view.ClickAt(badge.Center())
	if s.page != "progress" {
		t.Fatal("the badge intercepted the navigation click")
	}
	// Hold the read open. Check the first frame before another layout or reply.
	card := "查看任务进展 支付渠道配置"
	initial, search := find(card), find("搜索任务、服务或进展")
	if search.Y != find(progressAll).Y || initial.X <= find("查看任务进展 免验签约升级").X {
		t.Fatalf("first frame used the narrow layout: search %+v card %+v", search, initial)
	}
	req := b.request(t)
	before := s.progressOverview.rows.Peek()
	captureDesktopTestFrame(t, view, "nav-return")
	// The native window reapplies a local snapshot shortly after every page
	// entry. Republishing equivalent tasks used to clear the already visible grid.
	s.taskUnit.replaceTasks(slices.Clone(tasks), 0)
	s.refreshDesktop()
	view.Frame()
	if req.ctx.Err() != nil || find(card) != initial || find("搜索任务、服务或进展") != search {
		t.Fatal("the first frame shifted while reading")
	}
	req.reply <- slices.Clone(rows)
	waitProgressTab(t, view, s.captureReady)
	if s.progressOverview.rows.Peek() != before || find(card) != initial || len(b.overview) != 0 {
		t.Fatal("unchanged refresh rebuilt the cards or duplicated the read")
	}
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("核对渠道列表")
	if find(three) != badge || view.HasText("免验签约升级") {
		t.Fatal("search changed the workspace badge or lost its filter")
	}
	navigationClick(t, view, "任务")
	if find(three) != badge {
		t.Fatal("leaving the overview removed the badge")
	}
	view.ClickAt(nav.Center())
	if !view.HasText("支付渠道配置") || view.HasText("免验签约升级") {
		t.Fatal("lost the filtered cards on return")
	}
	b.request(t).reply <- nil
	waitProgressTab(t, view, s.captureReady)
	if find(three) != badge || !view.HasText("支付渠道配置") || !view.HasText("刷新失败，显示上次结果") {
		t.Fatal("temporary read failure cleared the last known result")
	}
	navigationClick(t, view, "刷新进展总览")
	rows[0].Plans, rows[1].Plans = nil, nil
	b.request(t).reply <- rows
	waitProgressTab(t, view, s.captureReady)
	if _, ok := view.Find(three); ok || s.progressOverview.rows.Peek().activePlans != 0 {
		t.Fatal("completed plans or blockers still count")
	}
	if _, ok := view.Find("未归档任务待办 0 条"); ok {
		t.Fatal("empty badge should be hidden")
	}
}

func TestProgressDashboardBadgeThemesAndIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    palette
		dark bool
	}{{"light", colors(false), false}, {"white", classicWhitePalette, false}, {"dark", colors(true), true}} {
		t.Run(tc.name, func(t *testing.T) {
			b := &dashboardTestBackend{overview: make(chan dashboardTestRead, 4)}
			s := newApp(b, Options{Page: "tasks", CapturePath: "isolated-badge"})
			s.loading = false
			tasks, rows := dashboardSamples()
			s.taskUnit.replaceTasks(tasks, 0)
			rows[0].Plans = slices.Repeat(rows[0].Plans, 6)
			compact := ui.NewSignal(true)
			view := ui.NewTester(func() {
				ui.Current().SetTheme(newDesktopTheme(tc.p, tc.dark))
				ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
					s.renderSidebar(desktopPaletteFor(tc.p.classicWhite), compact.Get)
				})
			}, 180, 750)
			t.Cleanup(func() {
				s.stopDesktopFeatures()
				if err := s.drainForegroundOperations(); err != nil {
					t.Error(err)
				}
			})
			settled := func() bool { return s.progressOverview != nil && s.progressOverview.settled() }
			b.request(t).reply <- rows
			waitProgressTab(t, view, settled)
			const label = "未归档任务待办 13 条"
			shell := s.desktopState()
			badgeFill := func(text string) [3]uint8 {
				t.Helper()
				r, ok := view.Find(text)
				if !ok {
					t.Fatalf("missing sidebar count %q", text)
				}
				// Sample the padding beside the number, clear of the glyphs.
				c := view.Image().RGBAAt(int(r.X)-2, int(r.Center().Y))
				return [3]uint8{c.R, c.G, c.B}
			}
			for _, collapsed := range []bool{true, false} {
				compact.Set(collapsed)
				view.Frame()
				r, ok := view.Find(label)
				nav, found := view.Find("进展总览")
				if !ok || !found || r.W < r.H || r.X < nav.X || r.Y < nav.Y || r.X+r.W > nav.X+nav.W || r.Center().X <= nav.Center().X || (collapsed && (r.Y+r.H > nav.Center().Y || r.X+r.W != nav.X+nav.W-1 || r.Y != nav.Y+1)) || (!collapsed && r.Center().Y != nav.Center().Y) || !view.HasText("13") {
					t.Fatalf("badge %+v outside navigation %+v", r, nav)
				}
				captureDesktopTestFrame(t, view, fmt.Sprintf("badge-%s-%t", tc.name, collapsed))
				tasksText := shell.navigation.Peek().tasks
				selected, idle := badgeFill(tasksText), badgeFill("13")
				route := shell.route.Peek()
				shell.route.Set(desktopRoute{page: "progress"})
				view.Frame()
				if got, want := badgeFill("13"), selected; got != want {
					t.Errorf("selected progress badge %v differs from tasks %v (compact=%t)", got, want, collapsed)
				}
				if got, want := idle, badgeFill(tasksText); got != want {
					t.Errorf("idle progress badge %v differs from tasks %v (compact=%t)", got, want, collapsed)
				}
				shell.route.Set(route)
				view.Frame()
			}
			rows[0].Plans = nil
			s.progressOverview.receiveTab(rows[0])
			waitProgressTab(t, view, settled)
			const one = "未归档任务待办 1 条"
			if _, ok := view.Find(one); !ok {
				t.Fatal("live change did not update the badge")
			}
			s.progressOverview.refresh()
			stale := b.request(t)
			tasks[1].archived = true
			s.taskUnit.replaceTasks(tasks, 0)
			s.refreshDesktop()
			view.Frame()
			if _, ok := view.Find(one); ok || stale.ctx.Err() == nil {
				t.Fatal("archive did not invalidate the previous task set")
			}
			stale.reply <- rows
			b.request(t).reply <- rows
			waitProgressTab(t, view, settled)
			if s.progressOverview.rows.Peek().activePlans != 0 {
				t.Fatal("archived task was counted")
			}
			s.progressOverview.refresh()
			stale = b.request(t)
			s.snapshot.ProfileID = "other"
			s.refreshDesktop()
			view.Frame()
			if _, ok := view.Find(one); ok || stale.ctx.Err() == nil {
				t.Fatal("previous account badge or read is still live")
			}
			stale.reply <- rows
			b.request(t).reply <- rows[2:]
			waitProgressTab(t, view, settled)
			if s.progressOverview.rows.Peek().activePlans != 0 {
				t.Fatal("plans leaked across profiles")
			}
		})
	}
}

func TestProgressDashboardKeepsNewerTabDuringReload(t *testing.T) {
	s, b, view, rows := dashboardFixture(t, 1050, classicWhitePalette, false)
	b.request(t).reply <- rows
	waitProgressTab(t, view, s.captureReady)
	d := s.progressOverview
	d.reload(true)
	outstanding := b.request(t)
	newer := rows[0]
	newer.Blockers = sampleWork("新卡点")
	newer.Plans = nil
	d.receiveTab(newer)
	if d.rows.Peek().activePlans != 1 {
		t.Fatal("open tab update should take effect immediately")
	}
	outstanding.reply <- rows
	waitProgressTab(t, view, func() bool { return d.settled() || len(b.overview) > 0 })
	if len(b.overview) != 0 || d.rows.Peek().activePlans != 1 || !view.HasText("新卡点") {
		t.Fatal("stale read replaced a newer tab result or started a redundant read")
	}
}
