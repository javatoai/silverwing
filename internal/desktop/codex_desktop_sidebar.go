package desktop

import (
	"context"
	"runtime"
	"sync"
	"time"

	"silverwing-go/internal/application"
)

const (
	codexDesktopPollInterval     = time.Minute
	codexDesktopReadTimeout      = 15 * time.Second
	codexDesktopOperationTimeout = 45 * time.Second
)

type codexDesktopSidebarWindow interface {
	Update(func())
	IsDestroyed() bool
}

type codexDesktopReadIntent uint8

const (
	codexDesktopReadPeriodic codexDesktopReadIntent = iota
	codexDesktopReadRetry
	codexDesktopReadSettled
	codexDesktopReadWake
)

type codexDesktopRead struct {
	intent codexDesktopReadIntent
	cancel context.CancelFunc
}

// The UI thread owns all sidebar fields. The context only cancels discovery
// and status reads. A restart may need to start a new process
// after it has already exited the old one, so it has its own deadline.
type codexDesktopSidebar struct {
	window        codexDesktopSidebarWindow
	watch         context.Context
	stop          context.CancelFunc
	workers       sync.WaitGroup
	status        application.CodexDesktopStatus
	read          *codexDesktopRead
	lastRead      time.Time
	action        string
	waking        bool
	failure       string
	menuRequested bool
}

func (s *app) startCodexDesktopSidebar(window codexDesktopSidebarWindow, newTicker func(time.Duration) (<-chan time.Time, func())) {
	if s.codexDesktop != nil || s.backend == nil || window == nil || window.IsDestroyed() {
		return
	}
	if newTicker == nil {
		if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
			return
		}
		newTicker = func(interval time.Duration) (<-chan time.Time, func()) {
			ticker := time.NewTicker(interval)
			return ticker.C, ticker.Stop
		}
	}
	watch, stop := context.WithCancel(context.Background())
	state := &codexDesktopSidebar{window: window, watch: watch, stop: stop}
	s.codexDesktop = state
	ticks, stopTicker := newTicker(codexDesktopPollInterval)
	state.workers.Go(func() {
		defer stopTicker()
		for {
			select {
			case <-watch.Done():
				return
			case _, open := <-ticks:
				if !open || window.IsDestroyed() {
					return
				}
				window.Update(func() { s.readCodexDesktopStatus(state, codexDesktopReadPeriodic) })
			}
		}
	})
	s.readCodexDesktopStatus(state, codexDesktopReadPeriodic)
}

func (s *app) stopCodexDesktopSidebar() {
	if state := s.codexDesktop; state != nil {
		state.stop()
		state.menuRequested = false
		s.publishCodexDesktopSidebar()
	}
}

func (s *app) closeCodexDesktopSidebar(ctx context.Context) error {
	state := s.codexDesktop
	if state == nil {
		return nil
	}
	state.stop()
	done := make(chan struct{})
	go func() {
		state.workers.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *app) codexDesktopCurrent(state *codexDesktopSidebar) bool {
	return state != nil && s.codexDesktop == state && state.watch.Err() == nil && !state.window.IsDestroyed()
}

func (s *app) readCodexDesktopStatus(state *codexDesktopSidebar, intent codexDesktopReadIntent) {
	if !s.codexDesktopCurrent(state) || state.action != "" {
		return
	}
	if state.read != nil {
		if intent == codexDesktopReadPeriodic || state.read.intent != codexDesktopReadPeriodic {
			return
		}
		state.read.cancel()
	}
	previous := state.status
	ctx, cancel := context.WithTimeout(state.watch, codexDesktopReadTimeout)
	read := &codexDesktopRead{intent: intent, cancel: cancel}
	state.read = read
	state.lastRead = time.Now()
	s.publishCodexDesktopSidebar()
	backend, window, loop := s.backend, state.window, s.supervisor
	if intent == codexDesktopReadWake {
		s.publishSupervision()
	}
	state.workers.Go(func() {
		defer cancel()
		checkWake := intent == codexDesktopReadWake && loop != nil
		connected := checkWake && loop.CheckWakeConnection(ctx) == nil
		result, err := backend.Dispatch(ctx, application.Action{Kind: "codex.desktop.status"})
		status, ok := result.Data.(application.CodexDesktopStatus)
		if err != nil || !ok || status.State == "" {
			status = application.CodexDesktopStatus{State: "unknown", Message: "无法检测 Codex 桌面端"}
			if err != nil {
				status.Message = err.Error()
			}
		}
		if state.watch.Err() != nil || window.IsDestroyed() {
			return
		}
		s.postDesktop(window, func() {
			if s.codexDesktopCurrent(state) && state.read == read {
				state.read = nil
				state.status = status
				s.applyCodexDesktopStatus(state, intent, previous)
				s.publishCodexDesktopSidebar()
				if checkWake && s.supervisor == loop && loop.Enabled() {
					switch {
					case connected && loop.WakeConnected():
						s.lastMessage = "即时唤醒已连接"
					case status.State == "stopped":
						s.lastMessage = "Codex 未运行，请先启动"
					case status.State == "running":
						s.lastMessage = "即时唤醒未连接，请在任务结束后重启 Codex"
					default:
						s.lastMessage = "未能确认即时唤醒连接，请稍后重试"
					}
					s.refreshDesktop()
				}
			}
		})
	})
}

func (s *app) applyCodexDesktopStatus(state *codexDesktopSidebar, intent codexDesktopReadIntent, previous application.CodexDesktopStatus) {
	if s.supervisor != nil && s.supervisor.Enabled() {
		s.publishSupervision()
	}
	if intent == codexDesktopReadRetry && !s.settingsUnit.state.settingsPickerBusy && state.status.State != "unsupported" {
		s.setCodexDesktopMenu(true)
		return
	}
	if previous.State != state.status.State || previous.Identity != state.status.Identity {
		s.setCodexDesktopMenu(false)
	}
}

// Both the settings button and sidebar follow the same preference. The
// connection itself disappears on exit, so it cannot select the next launch.
type codexDesktopLaunchMode struct {
	wake, proxy bool
}

func (s *app) codexDesktopLaunchMode() codexDesktopLaunchMode {
	if runtime.GOOS == "windows" && s.supervisor != nil && s.supervisor.Enabled() {
		return codexDesktopLaunchMode{wake: true, proxy: s.supervisor.WakeProxyEnabled()}
	}
	return codexDesktopLaunchMode{}
}

func (s *app) runCodexDesktopOperation(state *codexDesktopSidebar, operation, identity string) {
	if !s.codexDesktopCurrent(state) || state.action != "" {
		return
	}
	if state.read != nil {
		state.read.cancel()
		state.read = nil
	}
	s.setCodexDesktopMenu(false)
	state.action, state.failure = operation, ""
	action := application.Action{Kind: "codex.desktop." + operation}
	if identity != "" {
		action.Payload = map[string]any{"identity": identity, "confirmed": true}
	}
	if operation == "start" || operation == "restart" {
		if mode := s.codexDesktopLaunchMode(); mode.wake {
			if action.Payload == nil {
				action.Payload = make(map[string]any)
			}
			action.Payload["wake"], action.Payload["wakeProxy"] = true, mode.proxy
			state.waking = true
			s.publishSupervision()
		}
	}
	backend, window := s.backend, state.window
	s.publishCodexDesktopSidebar()
	s.refreshDesktop()
	state.workers.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), codexDesktopOperationTimeout)
		defer cancel()
		_, err := backend.Dispatch(ctx, action)
		if state.watch.Err() != nil || window.IsDestroyed() {
			return
		}
		s.postDesktop(window, func() {
			if !s.codexDesktopCurrent(state) {
				return
			}
			state.action = ""
			state.failure = errorString(err)
			if state.waking {
				state.waking = false
				s.publishSupervision()
				s.refreshDesktop()
			}
			s.readCodexDesktopStatus(state, codexDesktopReadSettled)
		})
	})
}
