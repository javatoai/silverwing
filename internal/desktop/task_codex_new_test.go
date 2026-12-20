package desktop

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
)

func TestTaskCodexExplicitNewInMenuAndPicker(t *testing.T) {
	opened := make(chan string, 4)
	read := func(_ context.Context, target application.TaskCodexTarget) (application.TaskCodexSessions, error) {
		return application.TaskCodexSessions{
			Threads: []application.TaskCodexSession{{ID: "bound", Bound: true, Title: "旧的绑定会话"}, {ID: "other", Title: "另一个会话"}},
			Open:    func(_ context.Context, id string) error { opened <- id; return nil },
			New:     func(_ context.Context) error { opened <- target.TaskID + "#blank"; return nil },
		}, nil
	}
	s, view := taskChatFixture(t, 300, classicWhitePalette, false, read)
	check := func() {
		t.Helper()
		waitForTaskChat(t, view, func() bool { return s.taskUnit.state.codexShortcuts.active == nil && len(opened) > 0 })
		if got := <-opened; got != "task-ui#blank" || len(opened) > 0 || s.taskUnit.state.selected != 0 || !s.materialsUnit.state.documentDirty {
			t.Fatal("new chat changed the task or chose an existing thread", got)
		}
	}
	navigationChooseTaskMenu(t, view, "界面体验", "新建 Codex 会话")
	check()
	hoverTaskForChat(t, view, "界面体验")
	navigationClick(t, view, "打开 Codex 会话 · 界面体验")
	waitForTaskChat(t, view, func() bool { return view.HasText("旧的绑定会话") })
	navigationClick(t, view, "新建 Codex 会话")
	check()
}

func TestTaskCodexExplicitNewLookupFailure(t *testing.T) {
	s, view := taskChatFixture(t, 300, classicWhitePalette, false, func(context.Context, application.TaskCodexTarget) (application.TaskCodexSessions, error) {
		return application.TaskCodexSessions{}, errors.New("lookup failed")
	})
	navigationChooseTaskMenu(t, view, "界面体验", "新建 Codex 会话")
	waitForTaskChat(t, view, func() bool { return strings.Contains(s.lastError, "lookup failed") })
	if s.taskUnit.state.codexShortcuts.active != nil || s.taskUnit.state.selected != 0 {
		t.Fatal("failed menu request was not released")
	}
}

func TestTaskFocusReadsCodexOnlyWhenStale(t *testing.T) {
	f := newCodexDesktopSidebarFixture(t)
	f.replyStatus(t, f.takeCall(t, "status"), application.CodexDesktopStatus{State: "stopped"})
	s := f.app
	s.loading = false
	s.page = "progress"
	last := s.codexDesktop.lastRead
	s.refreshVisibleTaskOnFocus(last.Add(time.Second))
	f.noCall(t)
	s.refreshVisibleTaskOnFocus(last.Add(codexFocusReadInterval))
	request := f.takeCall(t, "status")
	s.refreshVisibleTaskOnFocus(last.Add(time.Minute))
	f.noCall(t)
	f.replyStatus(t, request, application.CodexDesktopStatus{State: "stopped"})
	if s.workspaceUnit.state.workspaceGit != nil || s.releaseUnit.state.tagGenbuAutoProbe != nil {
		t.Fatal("focus read launched invisible task jobs")
	}
}
