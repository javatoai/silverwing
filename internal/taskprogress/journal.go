// Package taskprogress models one task's append-only progress. The same events
// are used for the compact CLI view and to reconcile offline and shared copies.
package taskprogress

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	Update     = "update"
	Log        = "log"
	Delivery   = "delivery" // confirmed Silverwing operations, never a user-authored command
	Plan       = "plan"
	Done       = "done"
	Decision   = "decision"
	Discussion = "discussion"
	Blocker    = "blocker"
	Resolve    = "resolve"
	Verify     = "verify"
	Correct    = "correct" // command only, stored under the original record kind
)

type Change struct {
	Kind       string `json:"kind"`
	RequestID  string `json:"request_id,omitempty"`
	Supersedes string `json:"supersedes,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Stage      string `json:"stage,omitempty"`
	Next       string `json:"next,omitempty"`
	ClearNext  bool   `json:"clear_next,omitempty"`
	Text       string `json:"text,omitempty"`
	Target     string `json:"target,omitempty"`
	Source     string `json:"source,omitempty"`
	Speaker    string `json:"speaker,omitempty"`
	Link       string `json:"link,omitempty"`
	Time       string `json:"time,omitempty"`
	Result     string `json:"result,omitempty"`
}

type Entry struct {
	ID           string    `json:"id"`
	Recorded     time.Time `json:"recorded_at"`
	SupersededBy string    `json:"superseded_by,omitempty"` // derived in read views only
	Change
}

type Journal struct {
	Version     int     `json:"version"`
	Requirement string  `json:"requirement,omitempty"`
	Entries     []Entry `json:"entries"`
}

type View struct {
	Topics   map[string]Topic `json:"topics,omitempty"`
	Summary  string           `json:"summary"`
	Stage    string           `json:"stage"`
	Next     string           `json:"next"`
	Updated  *time.Time       `json:"updated_at,omitempty"`
	Plans    []Entry          `json:"plans"`
	Blockers []Entry          `json:"blockers"`
	Recent   []Entry          `json:"recent,omitempty"`
	HasMore  bool             `json:"has_more,omitempty"`
	History  []Entry          `json:"history,omitempty"`
}

// Validate rejects empty operations before a caller needs to open a profile.
func (c Change) Validate() error {
	if c.RequestID != "" && (!utf8.ValidString(c.RequestID) || len(c.RequestID) > 128 || strings.TrimSpace(c.RequestID) != c.RequestID || strings.ContainsAny(c.RequestID, "\r\n\t\x00")) {
		return errors.New("--request-id 需为不超过 128 字节的单行标识，首尾不能有空格")
	}
	for _, s := range []string{c.Text, c.Source, c.Speaker, c.Link, c.Time, c.Result, c.Summary, c.Stage, c.Next, c.Target, c.Supersedes} {
		if !utf8.ValidString(s) || strings.ContainsRune(s, 0) || utf8.RuneCountInString(s) > 4096 {
			return errors.New("进展字段需为有效文本，每项最多 4096 字")
		}
	}
	switch c.Kind {
	case Correct:
		if strings.TrimSpace(c.Supersedes) == "" || strings.TrimSpace(c.Text) == "" {
			return errors.New("请用 --id 指定原记录，并用 --text 提供修正后的完整内容")
		}
	case Update:
		if c.ClearNext && c.Next != "" {
			return errors.New("--next 和 --clear-next 不能同时使用")
		}
		if !c.ClearNext && strings.TrimSpace(c.Summary+c.Stage+c.Next) == "" {
			return errors.New("请提供 --summary、--stage 或 --next")
		}
	case Done, Resolve:
		if strings.TrimSpace(c.Target) == "" {
			return errors.New("请提供要完成的记录 --id")
		}
	case Discussion, Verify, Plan, Blocker, Decision, Log, Delivery:
		if c.Kind == Delivery && (c.Source == "" || c.RequestID == "") {
			return errors.New("交付记录缺少来源或操作标识")
		}
		if strings.TrimSpace(c.Text) == "" {
			return errors.New("请填写记录内容")
		}
		if c.Kind == Discussion && strings.TrimSpace(c.Speaker) == "" {
			return errors.New("请用 --speaker 指明发言人")
		}
		if c.Kind == Verify && strings.TrimSpace(c.Result) == "" {
			return errors.New("请用 --result 填写验证结果")
		}
	default:
		return errors.New("未知任务进展操作")
	}
	return nil
}

// Merge is non-destructive. An offline file stays in place after recovery, so
// repeated merges must keep both history and completion IDs stable.
func Merge(requirement string, journals ...Journal) (Journal, error) {
	out := Journal{Version: 1, Requirement: requirement, Entries: []Entry{}}
	seen := map[string]Entry{}
	requests := map[string]bool{}
	for _, j := range journals {
		if j.Version != 1 || j.Entries == nil {
			return Journal{}, errors.New("任务进展格式或版本不受支持，请检查原文件")
		}
		if j.Requirement != "" && j.Requirement != requirement {
			return Journal{}, errors.New("进展所属需求与当前任务不一致，已保留原文件")
		}
		for _, e := range j.Entries {
			if e.ID == "" || e.Recorded.IsZero() || e.Change.Validate() != nil || e.Kind == Correct || e.SupersededBy != "" {
				return Journal{}, errors.New("任务进展含无效记录，已保留原文件")
			}
			if previous, ok := seen[e.ID]; ok {
				if previous.Change != e.Change || !previous.Recorded.Equal(e.Recorded) {
					return Journal{}, fmt.Errorf("任务进展记录 %s 存在冲突，已保留原文件", e.ID)
				}
				continue
			}
			if e.RequestID != "" {
				if requests[e.RequestID] {
					return Journal{}, errors.New("进展中存在不同记录复用同一 --request-id，已保留原文件")
				}
				requests[e.RequestID] = true
			}
			seen[e.ID] = e
			out.Entries = append(out.Entries, e)
		}
	}
	slices.SortStableFunc(out.Entries, func(a, b Entry) int { return a.Recorded.Compare(b.Recorded) })
	// Corrections can only refer backwards, even for equal timestamps.
	clear(seen)
	replaced := map[string]string{}
	for _, e := range out.Entries {
		if id := e.Supersedes; id != "" {
			old, ok := seen[id]
			if !ok || old.Kind != e.Kind || !correctable(old.Kind) || replaced[id] != "" {
				return Journal{}, fmt.Errorf("进展记录 %s 的修正关系异常，已保留原文件", e.ID)
			}
			replaced[id] = e.ID
		}
		seen[e.ID] = e
	}
	return out, nil
}

func (j *Journal) Append(c Change, now time.Time) (Entry, error) {
	if c.RequestID != "" {
		e, _, err := j.Record(c, now)
		return e, err
	}
	c, err := j.prepare(c)
	if err != nil {
		return Entry{}, err
	}
	return j.appendPrepared(c, now)
}

func (j *Journal) appendPrepared(c Change, now time.Time) (Entry, error) {
	if now.IsZero() || len(j.Entries) > 0 && now.Before(j.Entries[len(j.Entries)-1].Recorded) {
		return Entry{}, errors.New("当前时间早于已有进展，请核对本机时间后重试")
	}
	if c.Supersedes != "" {
		for _, e := range j.Entries {
			if e.Supersedes == c.Supersedes {
				return Entry{}, fmt.Errorf("该记录已被修正，请核对最新记录 %s 后再操作", e.ID)
			}
		}
	}
	switch c.Kind {
	case Done, Resolve:
		want := Plan
		if c.Kind == Resolve {
			want = Blocker
		}
		found := false
		for _, e := range j.Entries {
			if e.ID == c.Target && e.Kind == want {
				found = true
			}
			if e.Kind == c.Kind && e.Target == c.Target {
				return Entry{}, errors.New("该记录已处理，无需重复操作")
			}
		}
		if !found {
			return Entry{}, errors.New("未找到对应的待处理记录，请先查询当前进展")
		}
	}
	e := Entry{ID: rand.Text()[:12], Recorded: now.UTC(), Change: c}
	j.Entries = append(j.Entries, e)
	return e, nil
}

// Revision follows only summary updates, including clears and an intentional
// return to an earlier value. Independent facts never invalidate a reader.
func (j Journal) Revision() string {
	for i := len(j.Entries) - 1; i >= 0; i-- {
		if j.Entries[i].Kind == Update {
			return j.Entries[i].ID
		}
	}
	return "0"
}

// Snapshot always includes unresolved work. A busy log cannot push out the
// latest decision, verification or group discussion.
func (j Journal) Snapshot(full bool) View {
	v := View{Plans: []Entry{}, Blockers: []Entry{}}
	replaced := j.replacements()
	closed := map[string]bool{}
	recent := map[string]int{}
	nextSet := false
	for i := len(j.Entries) - 1; i >= 0; i-- {
		e := j.Entries[i]
		if v.Updated == nil {
			v.Updated = &e.Recorded
		}
		if replaced[e.ID] != "" {
			continue
		}
		switch e.Kind {
		case Update:
			if v.Summary == "" {
				v.Summary = e.Summary
			}
			if v.Stage == "" {
				v.Stage = e.Stage
			}
			if !nextSet && (e.Next != "" || e.ClearNext) {
				nextSet = true
				v.Next = e.Next
			}
		case Done, Resolve:
			closed[e.Target] = true
		case Plan:
			if !closed[e.ID] {
				v.Plans = append(v.Plans, e)
			}
		case Blocker:
			if !closed[e.ID] {
				v.Blockers = append(v.Blockers, e)
			}
		default:
			if full {
				continue
			}
			if recent[e.Kind] >= 2 {
				v.HasMore = true
				continue
			}
			const previewLength = 260
			if utf8.RuneCountInString(e.Text) > previewLength {
				e.Text = string([]rune(e.Text)[:previewLength]) + "…"
				v.HasMore = true
			}
			v.Recent = append(v.Recent, e)
			recent[e.Kind]++
		}
	}
	slices.Reverse(v.Plans)
	slices.Reverse(v.Blockers)
	if full {
		v.History = slices.Clone(j.Entries)
		for i, e := range v.History {
			v.History[i].SupersededBy = replaced[e.ID]
		}
	}
	return v
}
