package desktop

import (
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/taskprogress"

	"github.com/egoist/mygo/ui"
)

func TestTaskProgressMarkdown(t *testing.T) {
	const note = "# 任务进展\n\n## 12 月 14 日 · 订单核查\n\n" +
		"| 项目 | 核实结果 |\n| --- | --- |\n" +
		"| 订单 | `TEST-001`，**确认成功**。 |\n" +
		"| 服务端 | 申请已提交，等待下一笔交易的回执。 |"
	const source = "任务资料 · 12-14 11:09"
	j := taskprogress.Journal{Version: 1}
	if _, err := j.Append(taskprogress.Change{Kind: taskprogress.Log, Text: note, Source: source}, time.Now()); err != nil {
		t.Fatal(err)
	}
	history := j.Snapshot(true)
	if !strings.Contains(history.ReadingText(), note+" · "+source) {
		t.Fatal("plain text copy lost original Markdown or metadata")
	}
	for _, test := range []struct {
		name  string
		width int
		p     palette
		dark  bool
	}{
		{"light", 980, colors(false), false},
		{"white", 420, classicWhitePalette, false},
		{"dark", 730, colors(true), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, b, v := progressTabFixture(t, "tasks", test.width, test.p, test.dark)
			b.next(t).reply <- application.TaskProgressResult{View: &history}
			waitProgressTab(t, v, s.captureReady)
			navigationClick(t, v, "全部记录")
			if !v.HasText("订单核查") || v.HasText("# 任务进展") || v.HasText("核实结果") {
				t.Fatal("wanted a compact preview of the headings", v.Texts())
			}
			navigationClick(t, v, "展开全文")
			v.Frame()
			captureDesktopTestFrame(t, v, "progress-md-"+test.name)
			left, l := v.Find("项目")
			right, r := v.Find("核实结果")
			last, ok := v.Find("服务端")
			meta, m := v.Find(source)
			toggle, c := v.Find("收起全文")
			if !l || !r || !ok || !m || !c || right.X <= left.X || right.Y != left.Y || right.X+right.W > toggle.X || meta.Y < last.Y+last.H || toggle.X+toggle.W > float32(test.width) {
				t.Fatalf("table, metadata or toggle misplaced: %v %v %v %v %v %v", left, right, last, meta, toggle, v.Texts())
			}
			if v.HasText("| ---") || v.HasText("**确认成功**") || !v.HasText("TEST-001") || !v.HasText("确认成功") {
				t.Fatal("Markdown was not rendered", v.Texts())
			}
			navigationClick(t, v, "收起全文")
			v.Key(ui.Ctrl, ui.KeyF)
			v.Type("TEST-001")
			if !v.HasText("TEST-001") || v.HasText("| ---") || !v.HasText("展开全文") {
				t.Fatal("hidden search hit missing from preview", v.Texts())
			}
		})
	}
}

func TestTaskProgressMarkdownVerifyRecord(t *testing.T) {
	const note = "## 复测\n\n- **已通过**\n- `A-01`"
	entry := taskprogress.Entry{ID: "n1", Change: taskprogress.Change{
		Kind: taskprogress.Verify, Result: "通过", Text: note, Source: "本地 · 复测",
	}}
	row := (taskprogress.View{History: []taskprogress.Entry{entry}}).ReaderRows()[0]
	expanded := map[string]bool{}
	v := ui.NewTester(func() { progressRecordCard(setTheme(false), row, "", expanded) }, 540, 300)
	navigationClick(t, v, "展开全文")
	if !expanded[row.ID] || !v.HasExactText("通过") || !v.HasExactText(entry.Source) || !v.HasText("已通过") || v.HasText("## 复测") {
		t.Fatal("missing Markdown or metadata in the progress tab", v.Texts())
	}
	navigationClick(t, v, "收起全文")
	if expanded[row.ID] || v.HasText("已通过") {
		t.Fatal("document row did not collapse")
	}
}

func TestTaskProgressMarkdownPlainLogs(t *testing.T) {
	for _, text := range []string{"UAT pay-center 1.2.3 已发布，订单 a_b_c", "https://example.org/path?a=b#link", "code=200 | OK\nstatus: success"} {
		if _, ok := progressMarkdownPreview(taskprogress.TimelineRow{Body: text, Text: text}, ""); ok {
			t.Errorf("misclassified log %q as Markdown", text)
		}
	}
}
