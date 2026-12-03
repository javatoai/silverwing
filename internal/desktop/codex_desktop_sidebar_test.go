package desktop

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"testing"
	"time"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type codexDesktopSidebarTestCall struct {
	ctx    context.Context
	action application.Action
	reply  chan codexDesktopSidebarTestReply
}

type codexDesktopSidebarTestReply struct {
	status application.CodexDesktopStatus
	err    error
}

type codexDesktopSidebarTestBackend struct {
	calls chan codexDesktopSidebarTestCall
}

func (*codexDesktopSidebarTestBackend) Snapshot(context.Context) (application.Snapshot, error) {
	return application.Snapshot{}, errors.New("unexpected snapshot in Codex desktop fixture")
}

func (b *codexDesktopSidebarTestBackend) Dispatch(ctx context.Context, action application.Action) (application.ActionResult, error) {
	call := codexDesktopSidebarTestCall{ctx: ctx, action: action, reply: make(chan codexDesktopSidebarTestReply, 1)}
	select {
	case b.calls <- call:
	case <-ctx.Done():
		return application.ActionResult{}, ctx.Err()
	}
	select {
	case reply := <-call.reply:
		return application.ActionResult{Data: reply.status}, reply.err
	case <-ctx.Done():
		return application.ActionResult{}, ctx.Err()
	}
}

type codexDesktopSidebarFixture struct {
	app      *app
	window   *refreshTestWindow
	backend  *codexDesktopSidebarTestBackend
	ticks    chan time.Time
	nextTick time.Time
	now      time.Time
	interval time.Duration
}

func newCodexDesktopSidebarFixture(t *testing.T) *codexDesktopSidebarFixture {
	t.Helper()
	window := &refreshTestWindow{updates: make(chan func(), 16)}
	backend := &codexDesktopSidebarTestBackend{calls: make(chan codexDesktopSidebarTestCall, 16)}
	s := newApp(backend, Options{Page: "tasks", CapturePath: "isolated-codex-desktop"})
	s.win = &mygo.Window{}
	f := &codexDesktopSidebarFixture{app: s, window: window, backend: backend,
		ticks: make(chan time.Time, 4), now: time.Date(2026, 12, 3, 16, 0, 0, 0, time.Local)}
	s.startCodexDesktopSidebar(window, func(interval time.Duration) (<-chan time.Time, func()) {
		f.interval = interval
		f.nextTick = f.now.Add(interval)
		return f.ticks, func() {}
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.closeCodexDesktopSidebar(ctx); err != nil {
			t.Error(err)
		}
	})
	return f
}

func (f *codexDesktopSidebarFixture) advance(by time.Duration) {
	f.now = f.now.Add(by)
	if !f.now.Before(f.nextTick) {
		f.ticks <- f.nextTick
		f.nextTick = f.now.Add(f.interval)
	}
}

func (f *codexDesktopSidebarFixture) takeCall(t *testing.T, want string) codexDesktopSidebarTestCall {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case call := <-f.backend.calls:
			if call.action.Kind != "codex.desktop."+want {
				t.Fatalf("got %s, want %s", call.action.Kind, want)
			}
			return call
		case update := <-f.window.updates:
			update()
		case <-timeout:
			t.Fatalf("timed out waiting for %s", want)
		}
	}
}

func (f *codexDesktopSidebarFixture) replyStatus(t *testing.T, call codexDesktopSidebarTestCall, status application.CodexDesktopStatus) {
	t.Helper()
	call.reply <- codexDesktopSidebarTestReply{status: status}
	timeout := time.After(2 * time.Second)
	for f.app.codexDesktop.read != nil {
		select {
		case update := <-f.window.updates:
			update()
		case <-timeout:
			t.Fatal("timed out applying Codex desktop status")
		}
	}
	if got := f.app.codexDesktop.status; got.State != status.State || got.Identity != status.Identity {
		t.Fatalf("got status %+v, want %+v", got, status)
	}
}

func (f *codexDesktopSidebarFixture) noCall(t *testing.T) {
	t.Helper()
	select {
	case call := <-f.backend.calls:
		t.Fatalf("unexpected Codex desktop action: %s", call.action.Kind)
	default:
	}
}

func (f *codexDesktopSidebarFixture) sidebarTester(compact, dark bool) *ui.Tester {
	width := 960
	if !compact {
		width = 1440
	}
	return ui.NewTester(func(c *ui.Context) {
		f.app.beginOverflowMenuFrame()
		defer f.app.endOverflowMenuFrame()
		p := setTheme(c, dark)
		ui.Row(c).Fill().AlignItems(ui.Stretch).Background(p.bg).Children(func() {
			f.app.sidebar(c, p, compact)
		})
		f.app.renderConfirmationDialog(c, p)
	}, width, 760)
}

func TestCodexDesktopSidebarPollingYieldsToManualDetection(t *testing.T) {
	f := newCodexDesktopSidebarFixture(t)
	stopped := application.CodexDesktopStatus{State: "stopped"}
	f.replyStatus(t, f.takeCall(t, "status"), stopped)
	if f.interval != time.Minute {
		t.Fatalf("poll interval = %v", f.interval)
	}
	f.advance(59 * time.Second)
	f.noCall(t)
	f.advance(time.Second)
	periodic := f.takeCall(t, "status")

	v := f.sidebarTester(true, false)
	if err := v.Click("启动 Codex"); err != nil {
		t.Fatal(err)
	}
	manual := f.takeCall(t, "status")
	if periodic.ctx.Err() != context.Canceled {
		t.Fatal("manual detection did not retire the pending timer read")
	}
	if err := v.Click("正在检测 Codex…"); err != nil {
		t.Fatal(err)
	}
	f.noCall(t)
	f.replyStatus(t, manual, application.CodexDesktopStatus{State: "running", Identity: "external"})
	v.Frame()
	if !v.HasText("重启 Codex") || !v.HasText("停止 Codex") {
		t.Fatal("stale stopped icon did not detect the external launch")
	}
	f.noCall(t)

	f.advance(time.Minute)
	f.replyStatus(t, f.takeCall(t, "status"), stopped)
	v.Frame()
	if v.HasText("重启 Codex") {
		t.Fatal("timer read left actions for an exited Codex instance")
	}
	f.noCall(t)
}

func TestCodexDesktopSidebarClickAfterExternalExitDoesNotStart(t *testing.T) {
	f := newCodexDesktopSidebarFixture(t)
	f.replyStatus(t, f.takeCall(t, "status"), application.CodexDesktopStatus{State: "running", Identity: "old"})
	v := f.sidebarTester(true, false)
	if err := v.Click("Codex 正在运行"); err != nil {
		t.Fatal(err)
	}
	stopped := application.CodexDesktopStatus{State: "stopped"}
	f.replyStatus(t, f.takeCall(t, "status"), stopped)
	v.Frame()
	f.noCall(t)
	if err := v.Click("启动 Codex"); err != nil {
		t.Fatal(err)
	}
	f.replyStatus(t, f.takeCall(t, "status"), stopped)
	f.takeCall(t, "start").reply <- codexDesktopSidebarTestReply{}
	f.replyStatus(t, f.takeCall(t, "status"), application.CodexDesktopStatus{State: "running", Identity: "new"})
	v.Frame()
	if _, visible := v.Find("Codex 正在运行"); !visible {
		t.Fatal("post-start detection did not update the icon")
	}
	f.noCall(t)
}

func TestCodexDesktopSidebarPlacementAndConfirmation(t *testing.T) {
	for _, compact := range []bool{false, true} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("compact=%t/dark=%t", compact, dark), func(t *testing.T) {
				f := newCodexDesktopSidebarFixture(t)
				status := application.CodexDesktopStatus{State: "running", Identity: "confirmed"}
				f.replyStatus(t, f.takeCall(t, "status"), status)
				v := f.sidebarTester(compact, dark)
				row, ok := v.Find("Codex 正在运行")
				settings, settingsFound := v.Find("设置")
				if !ok || !settingsFound || row.Y+row.H+4 != settings.Y {
					t.Fatalf("Codex %+v is not directly above Settings %+v", row, settings)
				}
				v.Move(row.X+row.W/2, row.Y+row.H/2)
				hoverRestart, hoverRestartFound := v.Find("重启 Codex")
				hoverStop, hoverStopFound := v.Find("停止 Codex")
				if !hoverRestartFound || !hoverStopFound || hoverRestart.X < row.X+row.W || hoverStop.X != hoverRestart.X || hoverStop.Y < hoverRestart.Y+hoverRestart.H {
					t.Fatalf("unexpected right-side panel: restart=%+v stop=%+v", hoverRestart, hoverStop)
				}
				v.Move(400, 80)
				for i := 0; i < 12 && !v.Focused("Codex 正在运行"); i++ {
					v.Key(0, ui.KeyTab)
				}
				if !v.Focused("Codex 正在运行") {
					t.Fatal("Codex sidebar control has no keyboard focus")
				}
				v.Key(0, ui.KeyDown)
				f.replyStatus(t, f.takeCall(t, "status"), status)
				v.Frame()
				restart, exists := v.Find("重启 Codex")
				closeButton, closeExists := v.Find("停止 Codex")
				if !exists || !closeExists || restart != hoverRestart || closeButton != hoverStop {
					t.Fatalf("keyboard did not open the same panel as hover: restart=%+v stop=%+v", restart, closeButton)
				}
				captureDesktopTestFrame(t, v, fmt.Sprintf("codex-sidebar-menu-%t-dark-%t", compact, dark))
				if !v.Focused("重启 Codex") {
					t.Fatal("Codex menu did not focus its first item")
				}
				v.Key(0, ui.KeyEscape)
				if v.HasText("重启 Codex") || v.HasText("停止 Codex") || !v.Focused("Codex 正在运行") {
					t.Fatal("Escape did not close the panel and restore focus to its trigger")
				}
				v.Key(0, ui.KeyDown)
				f.replyStatus(t, f.takeCall(t, "status"), status)
				v.Frame()
				v.Key(0, ui.KeyEnter)
				if !v.Focused("取消") || !v.HasText("这会退出当前 Codex 桌面端，可能中断正在进行的任务。") {
					t.Fatal("restart confirmation missing safe default or task warning")
				}
				if runtime.GOOS == "windows" && !v.HasText("如果 Codex 关闭窗口后仍在后台运行，Silverwing 会结束该后台实例。") {
					t.Fatal("restart confirmation omitted the Windows background exit behavior")
				}
				v.Key(0, ui.KeyEnter)
				if f.app.confirmationDialog != nil {
					t.Fatal("keyboard cancel did not close confirmation")
				}
				f.noCall(t)

				if err := v.Click("Codex 正在运行"); err != nil {
					t.Fatal(err)
				}
				f.replyStatus(t, f.takeCall(t, "status"), status)
				v.Frame()
				clickedRestart, clickedRestartFound := v.Find("重启 Codex")
				clickedStop, clickedStopFound := v.Find("停止 Codex")
				if !clickedRestartFound || !clickedStopFound || clickedRestart != hoverRestart || clickedStop != hoverStop {
					t.Fatalf("click did not open the same panel as hover: restart=%+v stop=%+v", clickedRestart, clickedStop)
				}
				if err := v.Click("停止 Codex"); err != nil {
					t.Fatal(err)
				}
				if !v.Focused("取消") {
					t.Fatal("close did not default to cancellation")
				}
				if err := v.Click("停止 Codex"); err != nil {
					t.Fatal(err)
				}
				shutdown := f.takeCall(t, "close")
				if shutdown.action.Payload["identity"] != status.Identity || shutdown.action.Payload["confirmed"] != true {
					t.Fatalf("close did not bind the actual confirmed instance: %+v", shutdown.action)
				}
				shutdown.reply <- codexDesktopSidebarTestReply{err: errors.New("等待 Codex 退出超时")}
				refresh := f.takeCall(t, "status")
				f.replyStatus(t, refresh, status)
				if f.app.codexDesktop.failure != "等待 Codex 退出超时" {
					t.Fatal("operation failure was lost during status refresh")
				}
			})
		}
	}
}

func TestCodexDesktopSidebarHoverActions(t *testing.T) {
	for _, compact := range []bool{true, false} {
		t.Run(fmt.Sprintf("compact=%t", compact), func(t *testing.T) {
			f := newCodexDesktopSidebarFixture(t)
			running := application.CodexDesktopStatus{State: "running", Identity: "desktop-instance"}
			f.replyStatus(t, f.takeCall(t, "status"), running)
			v := f.sidebarTester(compact, !compact)
			trigger, found := v.Find("Codex 正在运行")
			if !found || v.HasText("重启 Codex") || v.HasText("停止 Codex") {
				t.Fatal("hover actions must start hidden")
			}
			center := trigger.Y + trigger.H/2
			v.Move(trigger.X+trigger.W/2, center)
			restart, hasRestart := v.Find("重启 Codex")
			stop, hasStop := v.Find("停止 Codex")
			if !hasRestart || !hasStop || restart.X < trigger.X+trigger.W || stop.X != restart.X || stop.Y < restart.Y+restart.H {
				t.Fatalf("actions did not appear in order in a column to the right: restart=%+v stop=%+v", restart, stop)
			}
			if v.Focused("重启 Codex") || v.Focused("停止 Codex") {
				t.Fatal("hover moved keyboard focus")
			}
			v.Move(trigger.X+trigger.W+1, center)
			v.Move(restart.X+restart.W/2, restart.Y+restart.H/2)
			v.Move(stop.X+stop.W/2, stop.Y+stop.H/2)
			if !v.HasText("重启 Codex") || !v.HasText("停止 Codex") {
				t.Fatal("actions closed when moving the pointer from the icon")
			}
			captureDesktopTestFrame(t, v, fmt.Sprintf("codex-hover-actions-compact-%t", compact))
			f.noCall(t)
			v.Move(stop.X+stop.W+36, center)
			if v.HasText("重启 Codex") || v.HasText("停止 Codex") {
				t.Fatal("hover panel did not hide when the pointer left")
			}
			for _, operation := range []struct{ label, kind, nextState string }{
				{"重启 Codex", "restart", "running"},
				{"停止 Codex", "close", "stopped"},
			} {
				v.Move(trigger.X+trigger.W/2, center)
				if err := v.Click(operation.label); err != nil {
					t.Fatal(err)
				}
				if f.app.confirmationDialog == nil || f.app.confirmationDialog.Title != operation.label+"？" || !v.Focused("取消") {
					t.Fatalf("%s did not prompt for confirmation", operation.label)
				}
				f.noCall(t)
				if err := v.Click(operation.label); err != nil {
					t.Fatal(err)
				}
				call := f.takeCall(t, operation.kind)
				if call.action.Payload["identity"] != running.Identity || call.action.Payload["confirmed"] != true {
					t.Fatalf("%s did not bind the confirmed instance: %+v", operation.label, call.action)
				}
				call.reply <- codexDesktopSidebarTestReply{}
				next := running
				if operation.nextState == "stopped" {
					next = application.CodexDesktopStatus{State: "stopped"}
				}
				f.replyStatus(t, f.takeCall(t, "status"), next)
				v.Frame()
			}
			v.Move(trigger.X+trigger.W/2, center)
			if v.HasText("重启 Codex") || v.HasText("停止 Codex") {
				t.Fatal("stopped Codex exposed lifecycle actions on hover")
			}
			f.noCall(t)
		})
	}
}

func TestCodexDesktopSidebarUnknownAndConfirmedOperationDrain(t *testing.T) {
	f := newCodexDesktopSidebarFixture(t)
	unknown := application.CodexDesktopStatus{State: "unknown", Message: "无法读取进程"}
	f.replyStatus(t, f.takeCall(t, "status"), unknown)
	v := f.sidebarTester(true, false)
	if err := v.Click("无法检测 Codex"); err != nil {
		t.Fatal(err)
	}
	f.replyStatus(t, f.takeCall(t, "status"), unknown)
	v.Frame()
	if !v.HasText(unknown.Message) {
		t.Fatal("detection failure reason missing")
	}
	if err := v.Click("重新检测"); err != nil {
		t.Fatal(err)
	}
	running := application.CodexDesktopStatus{State: "running", Identity: "installed"}
	f.replyStatus(t, f.takeCall(t, "status"), running)
	v.Frame()
	if err := v.Click("重启 Codex"); err != nil {
		t.Fatal(err)
	}
	next := application.CodexDesktopStatus{State: "running", Identity: "replacement"}
	f.advance(time.Minute)
	f.replyStatus(t, f.takeCall(t, "status"), next)
	v.Frame()
	if f.app.confirmationDialog != nil {
		t.Fatal("stale restart confirmation did not close after the process changed")
	}
	f.noCall(t)
	if err := v.Click("Codex 正在运行"); err != nil {
		t.Fatal(err)
	}
	f.replyStatus(t, f.takeCall(t, "status"), next)
	v.Frame()
	if err := v.Click("重启 Codex"); err != nil {
		t.Fatal(err)
	}
	if err := v.Click("重启 Codex"); err != nil {
		t.Fatal(err)
	}
	restart := f.takeCall(t, "restart")
	if restart.action.Payload["identity"] != next.Identity {
		t.Fatal("restart did not bind the actual confirmed instance")
	}
	f.app.stopCodexDesktopSidebar()
	if restart.ctx.Err() != nil {
		t.Fatal("closing Silverwing interrupted the confirmed restart")
	}
	restart.reply <- codexDesktopSidebarTestReply{}
	// Shutdown waits for the confirmed action and cancels the poll.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := f.app.closeCodexDesktopSidebar(ctx); err != nil {
		t.Fatal(err)
	}
	f.noCall(t)
}
