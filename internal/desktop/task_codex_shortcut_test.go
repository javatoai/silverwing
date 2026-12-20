package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

type taskChatTestBackend struct {
	*taskMenuBackend
	read func(context.Context, application.TaskCodexTarget) (application.TaskCodexSessions, error)
}

func (b *taskChatTestBackend) ReadTaskCodexSessions(ctx context.Context, target application.TaskCodexTarget) (application.TaskCodexSessions, error) {
	return b.read(ctx, target)
}

func taskChatFixture(t *testing.T, width int, p palette, archived bool, read func(context.Context, application.TaskCodexTarget) (application.TaskCodexSessions, error)) (*app, *ui.Tester) {
	t.Helper()
	s, backend := taskMenuFixture(t)
	s.backend = &taskChatTestBackend{backend, read}
	if archived {
		s.page = "archive"
		s.taskUnit.state.selected = 3
	}
	return s, renderTaskChatSidebar(t, s, width, p)
}

func renderTaskChatSidebar(t *testing.T, s *app, width int, p palette) *ui.Tester {
	t.Helper()
	s.listWidth = float32(width)
	s.dark = p.text == colors(true).text
	view := ui.NewTester(func() {
		ui.Current().SetTheme(newDesktopTheme(p, s.dark))
		s.desktopState().shownListWidth.Set(float32(width))
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.bg)).Children(func() {
			ui.Column().Style(style.Width(style.Px(float32(width))), style.Height(style.Fill)).Children(func() { s.taskIndex(p) })
		})
	}, 730, 430)
	view.Frame()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := s.taskUnit.state.codexShortcuts.close(ctx); err != nil {
			t.Error(err)
		}
	})
	return view
}

func waitForTaskChat(t *testing.T, view *ui.Tester, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if ready() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("Codex shortcut timeout: %v", view.Texts())
}

func hoverTaskForChat(t *testing.T, v *ui.Tester, title string) {
	t.Helper()
	if err := v.Hover(title); err != nil {
		t.Fatal(err)
	}
	v.Frame()
}

func TestTaskCodexShortcutDirectPreservesSelection(t *testing.T) {
	for _, id := range []string{"", "one"} {
		t.Run("id="+id, func(t *testing.T) {
			read := make(chan application.TaskCodexTarget, 3)
			opened := make(chan string, 3)
			s, v := taskChatFixture(t, 264, classicWhitePalette, false, func(_ context.Context, target application.TaskCodexTarget) (application.TaskCodexSessions, error) {
				read <- target
				list := application.TaskCodexSessions{Open: func(_ context.Context, thread string) error { opened <- thread; return nil }}
				if id != "" {
					list.Threads = []application.TaskCodexSession{{ID: id, Title: "唯一会话"}}
				}
				return list, nil
			})
			const shortcut = "打开 Codex 会话 · 界面体验"
			if _, ok := v.Find(shortcut); ok {
				t.Fatal("inactive shortcut always shown")
			}
			const selected = "打开 Codex 会话 · 支付 API 联调"
			if _, ok := v.Find(selected); ok {
				t.Fatal("selection alone should not reveal the shortcut")
			}
			hoverTaskForChat(t, v, "支付 API 联调")
			if _, ok := v.Find(selected); !ok {
				t.Fatal("hover on selected task did not reveal the shortcut")
			}
			hoverTaskForChat(t, v, "界面体验")
			if _, ok := v.Find(selected); ok {
				t.Fatal("shortcut remained visible after leaving the selected task")
			}
			if len(read) > 0 {
				t.Fatal("hover fetched threads")
			}
			if info, ok := v.AccessByRole(ui.RoleButton, shortcut); !ok || !info.Focusable || info.Disabled {
				t.Fatal("Codex shortcut is missing from the native accessibility tree")
			}
			navigationClick(t, v, shortcut)
			waitForTaskChat(t, v, func() bool { return s.taskUnit.state.codexShortcuts.active == nil && len(opened) > 0 })
			target := <-read
			if target.TaskID != "task-ui" || target.Path != s.taskUnit.state.tasks[1].path || <-opened != id || len(read) != 0 || len(opened) != 0 {
				t.Fatalf("wrong shortcut target %+v", target)
			}
			if s.taskUnit.state.selected != 0 || s.tab != 1 || !s.materialsUnit.state.documentDirty || s.materialsUnit.state.documentContent != "保留草稿" || v.HasText("唯一会话") {
				t.Fatal("direct navigation disturbed the current task or opened a picker")
			}
		})
	}
}

func TestTaskCodexShortcutPicker(t *testing.T) {
	for _, test := range []struct {
		name     string
		p        palette
		width    int
		archived bool
	}{
		{"light", colors(false), 246, false}, {"white", classicWhitePalette, 220, false}, {"dark", colors(true), 139, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			opened := make(chan string, 3)
			title := strings.Repeat("长会话标题", 12)
			s, v := taskChatFixture(t, test.width, test.p, test.archived, func(_ context.Context, target application.TaskCodexTarget) (application.TaskCodexSessions, error) {
				if target.Archived != test.archived {
					return application.TaskCodexSessions{}, errors.New("wrong archive scope")
				}
				return application.TaskCodexSessions{Threads: []application.TaskCodexSession{
					{ID: "a", Title: title, UpdatedAt: time.Now()}, {ID: "b", Title: "上次调试", Bound: true, UpdatedAt: time.Now().Add(-time.Hour)},
				}, Open: func(_ context.Context, id string) error { opened <- id; return nil }}, nil
			})
			shortcut := "打开 Codex 会话 · " + s.taskUnit.currentTask().title
			hoverTaskForChat(t, v, s.taskUnit.currentTask().title)
			r, ok := v.Find(shortcut)
			if !ok || r.X < 0 || r.X+r.W > float32(test.width) {
				t.Fatalf("shortcut bounds %+v", r)
			}
			navigationClick(t, v, shortcut)
			waitForTaskChat(t, v, func() bool { return v.HasText("2 个会话") })
			first, ok := v.Find(title)
			last, ok2 := v.Find("上次调试")
			captureDesktopTestFrame(t, v, "task-codex-"+test.name)
			if !ok || !ok2 || !v.HasText("已关联") || first.Y+first.H > last.Y || first.X < float32(test.width) || first.X+first.W > 730 || first.W != last.W || len(opened) != 0 {
				t.Fatalf("bad cards: %+v %+v %v", first, last, v.Texts())
			}
			visible := taskIndexTextCount(v, "上次调试")
			v.MoveTo(last.Center())
			v.Advance(800 * time.Millisecond)
			if taskIndexTextCount(v, "上次调试") != visible {
				t.Fatal("short chat title shown twice on hover")
			}
			v.Key(0, ui.KeyEscape)
			v.Frame()
			if v.HasText("上次调试") || len(opened) > 0 {
				t.Fatal("Escape opened a conversation")
			}
			hoverTaskForChat(t, v, s.taskUnit.currentTask().title)
			navigationClick(t, v, shortcut)
			waitForTaskChat(t, v, func() bool { return v.HasText("2 个会话") })
			v.Key(0, ui.KeyDown)
			if !v.Focused("上次调试") {
				t.Fatal("arrow did not reach second card")
			}
			v.Key(0, ui.KeyEnter)
			waitForTaskChat(t, v, func() bool { return len(opened) > 0 })
			if <-opened != "b" {
				t.Fatal("wrong card")
			}
		})
	}
}

func TestTaskCodexShortcutPinnedAtNarrowWidths(t *testing.T) {
	for _, width := range []int{108, 220} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			s, backend := taskMenuFixture(t)
			s.backend = &taskChatTestBackend{taskMenuBackend: backend}
			task := s.taskUnit.state.tasks[0]
			task.requirementURL = "https://example.invalid/task/1"
			s.taskUnit.state.tasks[0] = task
			title, status := "【P1】 标题", "开发中"
			s.setTaskRequirementMetadata(task.id, taskRequirementMetadataState{
				URL: task.requirementURL, Status: requirementMetadataLoaded,
				Metadata: requirementMetadata{Status: &status, Title: &title},
			})
			s.setTaskPinned(task, true)
			v := renderTaskChatSidebar(t, s, width, classicWhitePalette)
			hoverTaskForChat(t, v, task.title)
			button, ok := v.Find("打开 Codex 会话 · " + task.title)
			if !ok || button.X < 50 || button.X+button.W > float32(width)-16 {
				t.Fatalf("no room for the name or status: %+v", button)
			}
			if width == 108 {
				if v.HasText("P1") {
					t.Fatal("priority crowded the task name out of the minimum sidebar")
				}
			} else {
				priority, hasPriority := v.Find("P1 第一周必须上线")
				badge, hasStatus := v.Find(status)
				if !hasPriority || !hasStatus || badge.W < 32 || priority.X < button.X+button.W || badge.X < priority.X+priority.W {
					t.Fatalf("expected Codex, priority, status in order: %+v, %+v, %+v", button, priority, badge)
				}
			}
		})
	}
}

func TestTaskCodexShortcutLateResultAndRetry(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	requests := make(chan string, 5)
	opened := make(chan string, 5)
	retry := make(chan struct{})
	s, v := taskChatFixture(t, 252, colors(false), false, func(ctx context.Context, target application.TaskCodexTarget) (application.TaskCodexSessions, error) {
		requests <- target.TaskID
		if target.TaskID == "task-api" {
			select {
			case <-release:
			case <-ctx.Done():
			}
		} else {
			select {
			case <-retry:
			default:
				return application.TaskCodexSessions{}, errors.New("无法读取会话")
			}
		}
		return application.TaskCodexSessions{Threads: []application.TaskCodexSession{{ID: "unique"}}, Open: func(_ context.Context, id string) error { opened <- target.TaskID; return nil }}, nil
	})
	const first = "打开 Codex 会话 · 支付 API 联调"
	hoverTaskForChat(t, v, "支付 API 联调")
	navigationClick(t, v, first)
	navigationClick(t, v, first)
	waitForTaskChat(t, v, func() bool { return len(requests) > 0 })
	hoverTaskForChat(t, v, "界面体验")
	navigationClick(t, v, "打开 Codex 会话 · 界面体验")
	waitForTaskChat(t, v, func() bool { return v.HasText("无法读取会话") })
	if len(opened) != 0 || len(requests) != 2 {
		t.Fatal("stale response, duplicate click or spurious new chat")
	}
	close(retry)
	navigationClick(t, v, "重试")
	waitForTaskChat(t, v, func() bool { return len(opened) > 0 && s.taskUnit.state.codexShortcuts.active == nil })
	if <-opened != "task-ui" || len(opened) > 0 || len(requests) != 3 {
		t.Fatal("retry opened the wrong task")
	}
}

func TestTaskCodexShortcutKeyboardAndLongList(t *testing.T) {
	opened := make(chan string, 2)
	s, v := taskChatFixture(t, 240, classicWhitePalette, false, func(_ context.Context, target application.TaskCodexTarget) (application.TaskCodexSessions, error) {
		var rows []application.TaskCodexSession
		for i := range 14 {
			rows = append(rows, application.TaskCodexSession{ID: fmt.Sprint(i), Title: fmt.Sprintf("第 %d 条会话", i+1)})
		}
		return application.TaskCodexSessions{Threads: rows, Open: func(_ context.Context, id string) error { opened <- id; return nil }}, nil
	})
	navigationClick(t, v, "搜索任务")
	v.Key(0, ui.KeyDown)
	v.Key(0, ui.KeyDown)
	v.Key(0, ui.KeyTab)
	v.Frame()
	if !v.Focused("打开 Codex 会话 · 界面体验") {
		t.Fatalf("Tab did not enter the focused task shortcut: %v", v.Texts())
	}
	v.Key(0, ui.KeyEnter)
	waitForTaskChat(t, v, func() bool { return v.HasText("14 个会话") })
	for range 13 {
		v.Key(0, ui.KeyDown)
	}
	v.Advance(300 * time.Millisecond)
	last, ok := v.Find("第 14 条会话")
	if !ok || !v.Focused("第 14 条会话") || last.Y < 0 || last.Y+last.H > 430 {
		t.Fatalf("last card not in view: %+v", last)
	}
	v.Key(0, ui.KeyEnter)
	waitForTaskChat(t, v, func() bool { return len(opened) > 0 })
	if <-opened != "13" || s.taskUnit.state.selected != 0 {
		t.Fatal("keyboard click changed task selection or chose wrong chat")
	}
}

func TestTaskCodexShortcutRejectsReusedRow(t *testing.T) {
	started, canceled, opened := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s, v := taskChatFixture(t, 260, colors(false), false, func(ctx context.Context, _ application.TaskCodexTarget) (application.TaskCodexSessions, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return application.TaskCodexSessions{Open: func(context.Context, string) error { close(opened); return nil }}, nil
	})
	hoverTaskForChat(t, v, "支付 API 联调")
	navigationClick(t, v, "打开 Codex 会话 · 支付 API 联调")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("query not started")
	}
	s.taskUnit.state.tasks[0].createdAt = "new incarnation"
	s.refreshDesktop()
	v.Frame()
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("stale lookup not canceled")
	}
	v.Frame()
	select {
	case <-opened:
		t.Fatal("late lookup opened a draft")
	default:
	}
}
