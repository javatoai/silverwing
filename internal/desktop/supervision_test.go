package desktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/supervision"
)

func TestSupervisionSettingsDefaultAndToggle(t *testing.T) {
	const name = "自动审查并续做"
	for _, dark := range []bool{false, true} {
		s := newSettingsCLITabsTestApp(t)
		s.dark = dark
		home := filepath.Join(t.TempDir(), "Codex home")
		opts := supervision.Options{Directory: filepath.Join(s.snapshot.Home, "codex"), CodexHome: home, Exe: filepath.Join(s.snapshot.Home, "Silverwing.exe"),
			Resolve: func(context.Context, string, string) (supervision.Target, error) {
				return supervision.Target{}, supervision.ErrUnavailable
			}}
		s.supervisor = supervision.New(opts)
		t.Cleanup(s.supervisor.Close)
		if err := s.supervisor.Start(); err != nil {
			t.Fatal(err)
		}
		s.navigateSettingsPage("supervision", "")
		tester := ui.NewTester(func() { s.settingsScreen(setTheme(dark)) }, 1024, 785)
		if _, err := os.Stat(home); !os.IsNotExist(err) {
			t.Fatal("opening settings must not install hooks")
		}
		if s.supervisor.Provider() != supervision.ProviderCodex || !tester.HasText("Codex CLI（订阅）") {
			t.Fatal("default reviewer not visible")
		}
		if err := tester.Click("DeepSeek"); err != nil || s.supervisor.Provider() != supervision.ProviderDeepSeek || s.supervisor.Enabled() {
			t.Fatal("could not independently select DeepSeek", err)
		}
		if err := tester.Click("Codex CLI（订阅）"); err != nil || s.supervisor.Provider() != supervision.ProviderCodex {
			t.Fatal("could not select Codex", err)
		}
		for index, want := range []bool{false, true, false} {
			if runtime.GOOS == "windows" && tester.HasText("即时唤醒") != want {
				t.Fatalf("wake status visible at wrong time, enabled=%v", want)
			}
			if runtime.GOOS == "windows" {
				proxy, visible := tester.AccessByRole(ui.RoleSwitch, "用代理启动")
				if visible != want || visible && (!proxy.Checked || !proxy.Focusable) {
					t.Fatalf("unexpected proxy control, enabled=%v, proxy=%+v", want, proxy)
				}
				if visible {
					b := proxy.Bounds
					tester.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
					tester.Frame()
					proxy, visible = tester.AccessByRole(ui.RoleSwitch, "用代理启动")
					if !visible || proxy.Checked || s.supervisor.WakeProxyEnabled() {
						t.Fatal("proxy remained enabled after click", s.lastError)
					}
				}
			}
			toggle, found := tester.AccessByRole(ui.RoleSwitch, name)
			if !found || !toggle.Focusable || toggle.Checked != want || s.supervisor.Enabled() != want || supervision.HooksInstalled(home, opts.Exe) != want {
				t.Fatalf("want enabled %t, control %+v, error %s", want, toggle, s.lastError)
			}
			if index < 2 {
				b := toggle.Bounds
				tester.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
				tester.Frame()
			}
		}
		for _, term := range []string{"Loop", "用代理启动", "7897"} {
			if got := settingsSearch(term); len(got) == 0 || got[0].page != "supervision" {
				t.Fatal(term, got)
			}
		}
	}
}

func newSupervisedSidebarFixture(t *testing.T) *codexDesktopSidebarFixture {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("instant wake is only available on Windows")
	}
	f := newCodexDesktopSidebarFixture(t)
	s := f.app
	root := t.TempDir()
	s.supervisor = supervision.New(supervision.Options{
		Directory: filepath.Join(root, "sw"), CodexHome: filepath.Join(root, "codex"), Exe: filepath.Join(root, "silverwing.exe"),
		Resolve: func(context.Context, string, string) (supervision.Target, error) {
			return supervision.Target{}, supervision.ErrUnavailable
		},
	})
	t.Cleanup(s.supervisor.Close)
	if err := s.supervisor.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	s.supervisionRevision = ui.NewSignal(uint64(0))
	return f
}

func TestSupervisionWakeButtonSendsProxyChoice(t *testing.T) {
	f := newSupervisedSidebarFixture(t)
	stopped := application.CodexDesktopStatus{State: "stopped"}
	f.replyStatus(t, f.takeCall(t, "status"), stopped)
	s := f.app
	view := ui.NewTester(func() { s.wakeConnectionSettings(setTheme(false)) }, 880, 540)
	for _, on := range []bool{true, false} {
		if !on {
			toggle, found := view.AccessByRole(ui.RoleSwitch, "用代理启动")
			if !found {
				t.Fatal("proxy switch missing")
			}
			b := toggle.Bounds
			view.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
			view.Frame()
		}
		if err := view.Click("启动 Codex"); err != nil {
			t.Fatal(err)
		}
		start := f.takeCall(t, "start")
		start.reply <- codexDesktopSidebarTestReply{}
		if start.action.Payload["wake"] != true || start.action.Payload["wakeProxy"] != on {
			t.Fatalf("expected useProxy=%t, got %+v", on, start.action)
		}
		f.replyStatus(t, f.takeCall(t, "status"), stopped)
		view.Frame()
	}
}

func TestSupervisionCompactSettingsRestart(t *testing.T) {
	for _, tc := range []struct {
		width float32
		dark  bool
	}{{1340, false}, {860, true}} {
		f := newSupervisedSidebarFixture(t)
		s := f.app
		s.page, s.loading, s.dark = "settings", false, tc.dark
		s.snapshot.Home = t.TempDir()
		s.settingsUnit.state.configJSON = "{}"
		t.Cleanup(s.settingsUnit.stopSettingsAutosave)
		s.navigateSettingsPage("supervision", "")
		running := application.CodexDesktopStatus{State: "running", Identity: "verified-desktop"}
		f.replyStatus(t, f.takeCall(t, "status"), running)
		v := ui.NewTester(func() {
			p := setTheme(tc.dark)
			s.settingsScreen(p)
			s.renderConfirmationDialog(p)
		}, tc.width, 640)
		name := fmt.Sprintf("supervision-%d", int(tc.width))
		captureDesktopTestFrame(t, v, name+"-restart")
		for _, title := range []string{"即时唤醒", "未连接", "127.0.0.1:7897", "用代理启动", "检查连接", "重启 Codex"} {
			if !v.HasText(title) {
				t.Fatal("missing", title)
			}
		}
		if v.HasText("何时继续任务") || v.HasText("启动 Codex") {
			t.Fatal("redundant rules or duplicate action")
		}
		restart, ok := v.AccessByRole(ui.RoleButton, "重启 Codex")
		if !ok || !restart.Focusable || restart.Bounds.W > 160 || restart.Bounds.X+restart.Bounds.W > tc.width {
			t.Fatalf("expected an inline restart button, got %+v", restart)
		}
		if err := v.Click("重启 Codex"); err != nil || s.confirmationDialog == nil {
			t.Fatal("restart did not ask for confirmation", err)
		}
		f.noCall(t)
		if err := v.Click("取消"); err != nil {
			t.Fatal(err)
		}
		f.noCall(t)
		for range 2 {
			if err := v.Click("重启 Codex"); err != nil {
				t.Fatal(err)
			}
		}
		call := f.takeCall(t, "restart")
		call.reply <- codexDesktopSidebarTestReply{}
		if call.action.Payload["wake"] != true || call.action.Payload["wakeProxy"] != true || call.action.Payload["identity"] != running.Identity {
			t.Fatalf("settings did not preserve the confirmed restart: %+v", call.action)
		}
		f.replyStatus(t, f.takeCall(t, "status"), application.CodexDesktopStatus{State: "stopped"})
		v.Frame()
		captureDesktopTestFrame(t, v, name+"-start")
		if !v.HasText("启动 Codex") || v.HasText("重启 Codex") {
			t.Fatal("launch action did not follow desktop status")
		}
	}
}

func TestSupervisionWakeAlreadyConnectedAndUnknown(t *testing.T) {
	f := newSupervisedSidebarFixture(t)
	f.replyStatus(t, f.takeCall(t, "status"), application.CodexDesktopStatus{State: "unknown"})
	s := f.app
	connected := ui.NewTester(func() {
		s.wakeConnectionControls(setTheme(false), s.codexDesktop, true)
	}, 420, 90)
	if !connected.HasText("已连接") || connected.HasText("启动 Codex") || connected.HasText("重启 Codex") || !connected.HasText("检查连接") {
		t.Fatal("connected session should offer a non-disruptive check")
	}
	v := ui.NewTester(func() { s.wakeConnectionSettings(setTheme(false)) }, 490, 230)
	if v.HasText("启动 Codex") || v.HasText("重启 Codex") {
		t.Fatal("unknown desktop status should not offer to change the process")
	}
	if err := v.Click("检查连接"); err != nil {
		t.Fatal(err)
	}
	v.Frame()
	if _, exists := v.AccessByRole(ui.RoleButton, "检查连接"); !v.HasExactText("正在检查连接…") || exists {
		t.Fatal("check was not de-duplicated")
	}
	f.replyStatus(t, f.takeCall(t, "status"), application.CodexDesktopStatus{State: "stopped"})
	v.Frame()
	if !v.HasText("启动 Codex") || !v.HasText("检查连接") || s.lastMessage != "Codex 未运行，请先启动" {
		t.Fatal("retry should offer launch once the desktop is confirmed stopped")
	}
	f.noCall(t)
}

func TestSupervisionSidebarFollowsLaunchSettings(t *testing.T) {
	f := newSupervisedSidebarFixture(t)
	stopped := application.CodexDesktopStatus{State: "stopped"}
	running := application.CodexDesktopStatus{State: "running", Identity: "current"}
	f.replyStatus(t, f.takeCall(t, "status"), stopped)
	v := f.sidebarTester(true, false)
	click := func(label string) {
		t.Helper()
		if err := v.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	finish := func(call codexDesktopSidebarTestCall, status application.CodexDesktopStatus) {
		t.Helper()
		call.reply <- codexDesktopSidebarTestReply{}
		f.replyStatus(t, f.takeCall(t, "status"), status)
		v.Frame()
	}
	for _, tc := range []struct{ enabled, proxy bool }{{true, true}, {true, false}, {false, false}} {
		if !tc.enabled {
			if err := f.app.supervisor.SetEnabled(false); err != nil {
				t.Fatal(err)
			}
		} else if err := f.app.supervisor.SetWakeProxyEnabled(tc.proxy); err != nil {
			t.Fatal(err)
		}
		checkLaunch := func(call codexDesktopSidebarTestCall) {
			t.Helper()
			p := call.action.Payload
			if tc.enabled && (p["wake"] != true || p["wakeProxy"] != tc.proxy) ||
				!tc.enabled && (p["wake"] != nil || p["wakeProxy"] != nil) || f.app.codexDesktop.waking != tc.enabled {
				t.Fatalf("wrong launch for %+v: %+v", tc, call.action)
			}
		}
		click("Codex 未运行")
		click("启动 Codex")
		start := f.takeCall(t, "start")
		checkLaunch(start)
		finish(start, running)
		click("Codex 正在运行")
		click("重启 Codex")
		dialog := f.app.confirmationDialog
		if dialog == nil || strings.Contains(dialog.Detail, "即时唤醒") != tc.enabled ||
			strings.Contains(dialog.Detail, "127.0.0.1:7897") != tc.proxy {
			t.Fatalf("incorrect confirmation: %+v", dialog)
		}
		f.noCall(t)
		click("取消")
		f.noCall(t)
		click("Codex 正在运行")
		click("重启 Codex")
		click("重启 Codex")
		restart := f.takeCall(t, "restart")
		checkLaunch(restart)
		if restart.action.Payload["identity"] != running.Identity || restart.action.Payload["confirmed"] != true {
			t.Fatal("lost restart confirmation")
		}
		finish(restart, running)
		click("Codex 正在运行")
		click("停止 Codex")
		stop := f.takeCall(t, "close")
		if stop.action.Payload["identity"] != running.Identity || stop.action.Payload["wake"] != nil || stop.action.Payload["wakeProxy"] != nil {
			t.Fatalf("stop should never select a launch mode: %+v", stop.action)
		}
		finish(stop, stopped)
	}
}

func TestSupervisionTaskToggleRespectsIdentity(t *testing.T) {
	s := newSettingsCLITabsTestApp(t)
	cwd := t.TempDir()
	s.taskUnit.state.tasks = []task{{id: "task", createdAt: "created", path: cwd}}
	s.taskUnit.state.selected = 0
	identity := codexAIIdentity{home: s.snapshot.Home, taskID: "task", taskCreatedAt: "created", taskPath: cwd, cwd: cwd}
	state := &codexAIState{Open: true, identity: identity}
	s.toolsUnit.state.codexAI = state
	s.supervisor = supervision.New(supervision.Options{
		Directory: filepath.Join(s.snapshot.Home, "codex"), CodexHome: filepath.Join(s.snapshot.Home, "isolated"),
		Exe: filepath.Join(s.snapshot.Home, "Silverwing.exe"),
		Resolve: func(context.Context, string, string) (supervision.Target, error) {
			return supervision.Target{}, supervision.ErrUnavailable
		},
	})
	defer s.supervisor.Close()
	if err := s.supervisor.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	key := supervision.TaskKey("task", "created")
	other := supervision.TaskKey("task", "other")
	tester := ui.NewTester(func() { s.taskSupervision(setTheme(false), state) }, 780, 520)
	for i, want := range []bool{true, false, true, true} {
		toggle, found := tester.AccessByRole(ui.RoleSwitch, "监督此任务")
		if !found || toggle.Checked != want || s.supervisor.TaskEnabled(key) != want || !s.supervisor.TaskEnabled(other) {
			t.Fatalf("step %d, toggle %+v, error %s", i, toggle, s.lastError)
		}
		if i == 2 {
			s.taskUnit.state.tasks[0].createdAt = "other"
		}
		if i < 3 {
			b := toggle.Bounds
			tester.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
			tester.Frame()
		}
	}
}
