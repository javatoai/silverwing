package desktop

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/taskprogress"
)

func TestTaskProgressSearchOnlyReference(t *testing.T) {
	s, b, view := progressTabFixture(t, "tasks", 980, colors(false), false)
	v := taskprogress.View{History: []taskprogress.Entry{{
		ID: "record", Recorded: time.Now(),
		Change: taskprogress.Change{Kind: taskprogress.Decision, Text: "允许继续放量", RequestID: "rollout-50851"},
	}}}
	b.next(t).reply <- application.TaskProgressResult{View: &v}
	waitProgressTab(t, view, s.captureReady)
	if view.HasText("50851") {
		t.Fatal("internal IDs should not clutter the reading view")
	}
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("50851")
	if !view.HasText("匹配 1 / 1") || !view.HasText("请求 ID rollout-50851") {
		t.Fatal("missing reference-only hit", view.Texts())
	}
	navigationClick(t, view, "展开全文")
	if !view.HasText("请求 ID rollout-50851") || !view.HasText("允许继续放量") {
		t.Fatal("details do not explain the match", view.Texts())
	}
}

func TestTaskProgressSearchRestoresReadingPosition(t *testing.T) {
	s, b, view := progressTabFixture(t, "tasks", 980, colors(false), false)
	j := taskprogress.Journal{Version: 1}
	at := time.Date(2026, 12, 17, 19, 0, 0, 0, time.Local)
	topics := map[string]taskprogress.Topic{}
	add := func(when time.Time, kind, title, text, occurred string) {
		t.Helper()
		e, err := j.Append(taskprogress.Change{Kind: kind, Text: text}, when)
		if err != nil {
			t.Fatal(err)
		}
		topics[e.ID] = taskprogress.Topic{Title: title, OccurredAt: occurred}
	}
	for i := range 46 {
		add(at.Add(time.Duration(i)*time.Minute), taskprogress.Decision, fmt.Sprintf("简短决策 %02d", i), fmt.Sprintf("具体内容 %02d", i), "")
	}
	add(at.Add(88*time.Minute), taskprogress.Log, "开始全量观察", "实例 50851 已全切", "2026-12-17 20:23:54")
	add(at.Add(89*time.Minute), taskprogress.Log, "复查实际请求", "查验 50851 流量", "")
	v := j.Snapshot(true)
	v.Topics = topics
	b.next(t).reply <- application.TaskProgressResult{View: &v}
	waitProgressTab(t, view, s.captureReady)
	if view.HasText("全量观察") || view.HasText("具体内容") || !view.HasText("简短决策 45") {
		t.Fatal(view.Texts())
	}
	rect := func(label string) ui.Rect {
		t.Helper()
		r, ok := view.Find(label)
		if !ok {
			t.Fatal("missing", label)
		}
		return r
	}
	area := rect("进展记录")
	view.Scroll(area.Center(), 0, 5000)
	navigationClick(t, view, "查看更多记录")
	view.Scroll(area.Center(), 0, 5000)
	before := rect("简短决策 01")
	if before.Y < area.Y || before.Y+before.H > area.Y+area.H {
		t.Fatal("did not reach final page", before, area)
	}
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("50851")
	if !view.HasText("匹配 2 / 48") || !view.HasExactText("20:23") || view.HasExactText("20:28") || view.HasText("简短决策") {
		t.Fatal("search failed to include hidden details by occurrence", view.Texts())
	}
	navigationClick(t, view, "清空搜索")
	view.Frame()
	if got := rect("简短决策 01"); got != before || view.HasText("全量观察") {
		t.Fatal("clearing search lost the original key view or scroll", before, got)
	}
	navigationClick(t, view, "全部记录")
	navigationClick(t, view, "进展类型")
	navigationClick(t, view, "决策")
	navigationClick(t, view, "展开全文")
	view.Scroll(area.Center(), 0, 280)
	previous := rect("简短决策 38")
	view.Key(ui.Ctrl, ui.KeyF)
	view.Type("全量观察")
	if !view.HasText("匹配 1 / 48") {
		t.Fatal("active type filter prevented searching an ordinary record", view.Texts())
	}
	navigationClick(t, view, "展开全文")
	if !view.HasText("发生时间 2026-12-17 20:23:54") || !view.HasText("记录时间 2026-12-17 20:28:00") || !view.HasText("实例 50851 已全切") {
		t.Fatal("missing event detail", view.Texts())
	}
	view.Key(ui.Ctrl, ui.KeyF)
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if got := rect("简短决策 38"); got != previous || view.HasText("全量观察") || !view.HasText("具体内容 45") {
		t.Fatal("type selection, expanded row or position lost on Esc", previous, got)
	}
}

func TestTaskProgressReaderFiltersAndRefresh(t *testing.T) {
	for _, theme := range []string{"light", "dark", "white"} {
		t.Run(theme, func(t *testing.T) {
			journal := taskprogress.Journal{Version: 1}
			day := time.Date(2026, 12, 14, 15, 12, 0, 0, time.Local)
			add := func(at time.Time, c taskprogress.Change) {
				t.Helper()
				if _, err := journal.Append(c, at); err != nil {
					t.Fatal(err)
				}
			}
			add(day.Add(-26*time.Hour), taskprogress.Change{Kind: taskprogress.Log, Text: "旧记录"})
			add(day.Add(-3*time.Hour), taskprogress.Change{Kind: taskprogress.Update, Stage: "联调", Summary: "接口改造已完成，等待回归验证", Next: "核对 UAT 流量和就绪状态"})
			add(day.Add(-2*time.Hour), taskprogress.Change{Kind: taskprogress.Blocker, Text: "等待测试账号开通"})
			add(day.Add(-time.Hour), taskprogress.Change{Kind: taskprogress.Delivery, Source: "UAT 发布", RequestID: "mock", Text: "pay-center · 3.11.5.beta-2 · 已提交"})
			add(day, taskprogress.Change{Kind: taskprogress.Discussion, Speaker: "产品", Text: "灰度期间保留原有入口。" + strings.Repeat("核对支付结果，覆盖已退款和重复通知场景。", 9) + "Alpha[测]"})
			width := 1080
			p := colors(theme == "dark")
			if theme == "white" {
				width, p = 680, classicWhitePalette
			}
			s, b, tester := progressTabFixture(t, "tasks", width, p, theme == "dark")
			var full string
			apply := func() {
				v := journal.Snapshot(true)
				full = v.ReadingText()
				b.next(t).reply <- application.TaskProgressResult{View: &v}
				waitProgressTab(t, tester, s.captureReady)
			}
			apply()
			click := func(name string) {
				t.Helper()
				if err := tester.Click(name); err != nil {
					t.Fatal(err)
				}
			}
			if dir := os.Getenv("SW_PROGRESS_PREVIEW_DIR"); dir != "" {
				f, err := os.Create(filepath.Join(dir, "reader-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, tester.Image()); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if !tester.HasText("暂无关键进展") || tester.HasText("展开全文") || tester.HasText("现状") || tester.HasText("下一步") {
				t.Fatal("non-key records on initial display", tester.Texts())
			}
			click("全部记录")
			if !tester.HasText("进展记录") || !tester.HasText("当前卡点") || tester.HasText("旧记录") || !tester.HasText("展开全文") {
				t.Fatal("missing summary, folding or long entry")
			}
			click("展开全文")
			if !tester.HasText("收起全文") {
				t.Fatal("not expanded")
			}
			click("收起全文")
			click("2026-12-14")
			if tester.HasText("展开全文") || !tester.HasText("当前卡点") {
				t.Fatal("folded summary with day")
			}
			click("2026-12-13")
			if !tester.HasText("旧记录") {
				t.Fatal("day did not expand")
			}
			tester.Key(ui.Ctrl, ui.KeyF)
			tester.Type("alpha[测]")
			if tester.HasText("旧记录") || !tester.HasText("展开全文") {
				t.Fatal("filter did not find hidden literal")
			}
			add(day.Add(time.Minute), taskprogress.Change{Kind: taskprogress.Log, Text: "后台新记录"})
			click("刷新任务进展")
			apply()
			tester.Frame()
			if tester.HasText("后台新记录") || !tester.HasText("展开全文") {
				t.Fatal("live refresh lost keyword")
			}
			tester.Key(ui.Ctrl, ui.KeyF)
			tester.Key(0, ui.KeyEscape)
			if tester.HasText("后台新记录") || !tester.HasText("旧记录") {
				t.Fatal("search reset changed folded dates", tester.Texts())
			}
			click("2026-12-14")
			if !tester.HasText("后台新记录") {
				t.Fatal("live entry not shown")
			}
			click("进展类型")
			click("交付")
			if tester.HasText("后台新记录") || !tester.HasText("pay-center") || !tester.HasText("当前卡点") {
				t.Fatal("type filter")
			}
			click("复制任务进展")
			if tester.Clipboard() != full {
				t.Fatal("full unfiltered progress must be copied")
			}
		})
	}
}
