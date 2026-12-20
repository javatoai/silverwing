package taskprogress

import (
	"strings"
	"testing"
	"time"
)

func TestReaderRowsKeepJournalOrderAndOnlyHighlightCurrentDecisionsAndConclusions(t *testing.T) {
	d := time.Date(2026, 12, 17, 20, 28, 0, 0, time.Local)
	v := View{History: []Entry{
		{ID: "a", Recorded: d, Change: Change{Kind: Decision, Text: "旧决策"}, SupersededBy: "c"},
		{ID: "b", Recorded: d.Add(time.Minute), Change: Change{Kind: Verify, Result: "通过", Text: "实例 50851 的 50% 观察通过"}},
		{ID: "c", Recorded: d.Add(2 * time.Minute), Change: Change{Kind: Decision, Text: "同意逐档放量", RequestID: "approve-50851", Supersedes: "a"}},
		{ID: "d", Recorded: d.Add(3 * time.Minute), Change: Change{Kind: Verify, Result: "观察完毕", Text: "原文不可丢"}},
		{ID: "e", Recorded: d.Add(4 * time.Minute), Change: Change{Kind: Update, Summary: "补录监控信息"}},
	}, Topics: map[string]Topic{
		"b": {Title: "半量观察通过"},
		"d": {Title: "全切正常，查费待外部验证", Highlight: Conclusion},
		"e": {Title: "开始观察", OccurredAt: d.Add(-4*time.Minute - 6*time.Second).Format(time.RFC3339)},
	}}
	rows := v.ReaderRows()
	if len(rows) != 5 || rows[0].ID != "d" || rows[0].Label != "结论" || rows[0].Title != "全切正常，查费待外部验证" || !strings.Contains(rows[0].Body, "原文不可丢") || rows[1].ID != "c" || !rows[1].Key || !rows[0].Key {
		t.Fatalf("reader: %+v", rows)
	}
	for _, row := range rows[2:] {
		if row.Key {
			t.Fatalf("noise in highlights: %+v", row)
		}
	}
	if rows[4].ID != "e" || rows[4].Clock != "20:23" || !strings.Contains(rows[4].TimeNote(), "20:23:54") || !strings.Contains(rows[3].TimeNote(), "记录时间") {
		t.Fatalf("wrong times: %+v", rows)
	}
	if v.Timeline()[0].ID != "e" || v.History[0].ID != "a" {
		t.Fatal("reader changed audit order")
	}
	j := Journal{Entries: v.History}
	byInstance, err := j.SearchWithTopics(Query{Keyword: "50851", Limit: 10}, v.Topics)
	if err != nil || len(byInstance.Matches) != 2 || byInstance.Matches[0].ID != "c" || byInstance.Matches[1].ID != "b" {
		t.Fatalf("instance in text or request ID: %+v %v", byInstance, err)
	}
	page, err := j.SearchWithTopics(Query{Keyword: "半量", Limit: 1}, v.Topics)
	if err != nil || len(page.Matches) != 1 || page.Matches[0].ID != "b" || len(page.MatchTopics) != 1 {
		t.Fatalf("title search: %+v %v", page, err)
	}
}

func TestDiscussionUsesOnlyReliableMessageTimes(t *testing.T) {
	recorded := time.Date(2026, 12, 18, 10, 32, 0, 0, time.Local)
	view := View{History: []Entry{
		{ID: "partial", Recorded: recorded, Change: Change{Kind: Discussion, Time: "昨天上午"}},
		{ID: "actual", Recorded: recorded, Change: Change{Kind: Discussion, Time: "2026-12-17 21:45"}},
		{ID: "explicit", Recorded: recorded, Change: Change{Kind: Discussion, Time: "2026-12-17 22:51"}},
	}, Topics: map[string]Topic{"explicit": {OccurredAt: "2026-12-17 19:00"}}}
	rows := view.ReaderRows()
	if rows[0].ID != "partial" || !rows[0].Occurred.IsZero() || rows[0].Clock != "10:32" ||
		rows[1].ID != "actual" || rows[1].Clock != "21:45" || rows[1].Day != "2026-12-17" ||
		rows[2].ID != "explicit" || rows[2].Clock != "19:00" {
		t.Fatalf("wrong day or time source: %+v", rows)
	}
}

func TestProgressTopicValidationAndFallback(t *testing.T) {
	for _, s := range []string{"2026-12-17 20:23:54", "2026-12-17T20:23:54+08:00", "2026-12-17 20:23"} {
		if _, err := ParseOccurrence(s); err != nil {
			t.Error(s, err)
		}
	}
	for _, s := range []string{"20:23", "昨天", "2026-02-29 12:00"} {
		if _, err := ParseOccurrence(s); err == nil {
			t.Error(s)
		}
	}
	for _, topic := range []Topic{{Title: "a\nb"}, {Title: strings.Repeat("长", 43)}, {Title: " ", Highlight: Conclusion}, {Title: "abc", OccurredAt: "05:06"}, {Title: "标题", Highlight: "unknown"}} {
		if topic.Validate() == nil {
			t.Errorf("invalid topic accepted: %+v", topic)
		}
	}
	row := View{History: []Entry{{ID: "plain", Recorded: time.Now(), Change: Change{Kind: Log, Text: "第一句。更多详情"}}}}.ReaderRows()[0]
	if row.Title != "第一句。" || row.Key || !strings.Contains(row.Body, "更多详情") {
		t.Fatal(row)
	}
}
