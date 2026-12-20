package taskprogress

import (
	"strings"
	"testing"
	"time"
)

func TestRecordedRetryBoundariesAndReopening(t *testing.T) {
	j, _ := Merge("101")
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	add := func(c Change, wantDuplicate bool) Entry {
		t.Helper()
		e, duplicate, err := j.Record(c, now)
		if err != nil || duplicate != wantDuplicate {
			t.Fatalf("%+v duplicate %t, want %t: %v", c, duplicate, wantDuplicate, err)
		}
		now = now.Add(time.Second)
		return e
	}
	log := Change{Kind: Log, Text: "验证通过"}
	first := add(log, false)
	if second := add(log, true); first != second {
		t.Fatal("receipt changed")
	}
	now = now.Add(5 * time.Minute)
	add(log, false)
	add(Change{Kind: Update, Stage: "开发"}, false)
	add(Change{Kind: Update, Stage: "测试"}, false)
	add(Change{Kind: Update, Stage: "开发"}, false)
	blocker := Change{Kind: Blocker, Text: "等待反馈"}
	b := add(blocker, false)
	now = now.Add(time.Hour)
	add(blocker, true)
	add(Change{Kind: Resolve, Target: b.ID}, false)
	add(blocker, false)
	if v := j.Snapshot(false); v.Stage != "开发" || len(v.Blockers) != 1 || v.Blockers[0].ID == b.ID {
		t.Fatal(v)
	}
}

func TestLateRetryDoesNotResurrectSupersededDecision(t *testing.T) {
	j, _ := Merge("101")
	now := time.Now()
	old := Change{Kind: Decision, Text: "原口径"}
	entry, _, _ := j.Record(old, now)
	change := Change{Kind: Correct, Supersedes: entry.ID, Text: "新口径"}
	newer, _, err := j.Record(change, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	receipt, duplicate, err := j.Record(old, now.Add(time.Minute))
	if err != nil || !duplicate || receipt.SupersededBy != newer.ID || len(j.Entries) != 2 {
		t.Fatalf("replayed obsolete command: %+v %v", receipt, err)
	}
	if v := j.Snapshot(false); len(v.Recent) != 1 || v.Recent[0].ID != newer.ID {
		t.Fatal(v)
	}
	if _, err := Merge("101", j); err != nil {
		t.Fatal(err)
	}
	if _, _, err := j.Record(Change{Kind: Decision, Text: "跳过指令校验", Supersedes: "unknown"}, now); err == nil {
		t.Fatal("injected supersession")
	}
}

func TestCorrectionKeepsDiscussionAndVerificationContext(t *testing.T) {
	j, _ := Merge("101")
	now := time.Now()
	item, _, _ := j.Record(Change{Kind: Discussion, Speaker: "开发", Text: "原摘要", Link: "https://example.invalid", Time: "10:15"}, now)
	current, _, err := j.Record(Change{Kind: Correct, Supersedes: item.ID, Text: "更正后的摘要"}, now)
	if err != nil || current.Speaker != "开发" || current.Link != item.Link || current.Time != item.Time {
		t.Fatal(current, err)
	}
	verification, _, _ := j.Record(Change{Kind: Verify, Result: "通过", Text: "接口测试"}, now)
	revised, _, err := j.Record(Change{Kind: Correct, Supersedes: verification.ID, Text: "仅单测", Result: "待联调"}, now)
	if err != nil || revised.Result != "待联调" || revised.Kind != Verify {
		t.Fatal(revised, err)
	}
	full := j.Snapshot(true)
	if !strings.Contains(full.ReadingText(), "待联调") || j.Entries[0].SupersededBy != "" {
		t.Fatal("lost details or mutated original")
	}
	if _, err := Merge("101", j, j); err != nil {
		t.Fatal(err)
	}
	j.Entries[0].Supersedes = current.ID
	if _, err := Merge("101", j); err == nil {
		t.Fatal("circular correction accepted")
	}
}
