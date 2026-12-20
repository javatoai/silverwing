package taskprogress

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestJournalRecoveryAndDigest(t *testing.T) {
	local, _ := Merge("101")
	now := time.Now()
	add := func(j *Journal, c Change) Entry {
		t.Helper()
		now = now.Add(time.Second)
		e, err := j.Append(c, now)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	add(&local, Change{Kind: Update, Stage: "开发", Summary: "已核实", Next: "自测"})
	plan := add(&local, Change{Kind: Plan, Text: "本地验证"})
	block := add(&local, Change{Kind: Blocker, Text: "等待联调"})
	add(&local, Change{Kind: Decision, Text: "保留原状态", Source: "需求评论"})
	shared, err := Merge("101", local)
	if err != nil {
		t.Fatal(err)
	}
	add(&shared, Change{Kind: Done, Target: plan.ID})
	add(&shared, Change{Kind: Resolve, Target: block.ID, Text: "环境已就绪"})
	add(&shared, Change{Kind: Update, Next: "交付"})
	add(&local, Change{Kind: Discussion, Speaker: "研发", Text: "采用现有接口", Link: "https://example.invalid/msg"})
	for range 6 {
		add(&local, Change{Kind: Log, Text: "进展"})
	}
	result, err := Merge("101", local, shared, local)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := Merge("101", local, result)
	if err != nil || !reflect.DeepEqual(repeated, result) {
		t.Fatal("repeated recovery duplicated history", err)
	}
	view := result.Snapshot(false)
	if view.Stage != "开发" || view.Next != "交付" || view.Summary != "已核实" || len(view.Blockers) != 0 || len(view.Plans) != 0 || len(view.Recent) != 4 || view.History != nil {
		t.Fatalf("bad digest %+v", view)
	}
	if len(result.Snapshot(true).History) != 14 {
		t.Fatalf("history: %+v", result.Entries)
	}
	if timeline := result.Snapshot(true).ReadingText(); !strings.Contains(timeline, "完成  ·  本地验证") || !strings.Contains(timeline, "已解决  ·  等待联调 · 环境已就绪") {
		t.Fatal("closed work is missing from timeline", timeline)
	}
	for _, change := range []Change{{Kind: Done, Target: plan.ID}, {Kind: Resolve, Target: plan.ID}, {Kind: Update}, {Kind: Log}, {Kind: Discussion, Text: "missing speaker"}, {Kind: Verify, Text: "missing result"}} {
		if _, err := result.Append(change, now); err == nil {
			t.Fatalf("accepted %+v", change)
		}
	}
	if _, err := Merge("102", local); err == nil {
		t.Fatal("unrelated requirement merged")
	}
	local.Entries[0].Summary = "conflict"
	if _, err := Merge("101", local, shared); err == nil {
		t.Fatal("conflicting IDs merged")
	}
}

func TestJournalDigestNeverChangesHistory(t *testing.T) {
	j, _ := Merge("101")
	detail := strings.Repeat("核对🙂", 500)
	for _, c := range []Change{{Kind: Update, Next: "核对结果"}, {Kind: Log, Text: detail}, {Kind: Update, ClearNext: true}} {
		if _, err := j.Append(c, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	v := j.Snapshot(false)
	if !v.HasMore || len(v.Recent) != 1 || v.Next != "" || !strings.HasSuffix(v.Recent[0].Text, "…") || len([]rune(v.Recent[0].Text)) != 261 {
		t.Fatal("digest did not clear the next step or bound lengthy entries")
	}
	if full := j.Snapshot(true); full.HasMore || len(full.History) != 3 || full.History[1].Text != detail || full.Next != "" {
		t.Fatal("history lost during display")
	}
}
