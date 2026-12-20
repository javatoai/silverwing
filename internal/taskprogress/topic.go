package taskprogress

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Topics are local reading aids. Never add them to Change or Entry: the v1
// journal is strict and its original content determines replay and correction.
const Conclusion = "conclusion"
const TitleLimit = 42

type Topic struct {
	Title      string `json:"title,omitempty"`
	OccurredAt string `json:"occurred_at,omitempty"`
	Highlight  string `json:"highlight,omitempty"`
	Historical bool   `json:"historical,omitempty"` // Explicitly replaced by a later decision in legacy prose.
}

func ParseOccurrence(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, time.DateTime, "2006-01-02 15:04"} {
		if at, err := time.ParseInLocation(layout, value, time.Local); err == nil && !at.IsZero() {
			return at, nil
		}
	}
	return time.Time{}, errors.New("--occurred-at 请使用本地时间 YYYY-MM-DD HH:mm[:ss] 或带时区的 RFC3339 日期时间")
}

func (t Topic) Validate() error {
	if t.Title != strings.TrimSpace(t.Title) || !utf8.ValidString(t.Title) || utf8.RuneCountInString(t.Title) > TitleLimit ||
		strings.IndexFunc(t.Title, unicode.IsControl) >= 0 || strings.ContainsAny(t.Title, "\u2028\u2029") {
		return errors.New("--title 需为不超过 42 字的单行主题，首尾不能有空格")
	}
	if t.Highlight != "" && t.Highlight != Conclusion && t.Highlight != Decision {
		return errors.New("关键进展只能标为 decision 或 conclusion")
	}
	if t.Highlight != "" && t.Title == "" {
		return errors.New("请用 --title 提供一句关键进展主题")
	}
	if t.OccurredAt != "" {
		_, err := ParseOccurrence(t.OccurredAt)
		return err
	}
	return nil
}

// ShortTitle handles legacy and automatic records that have no curated title.
// It never infers a decision, outcome or event time from prose.
func ShortTitle(text string) string {
	line := []rune(SentencePreview(text, "", TitleLimit))
	if len(line) > TitleLimit {
		return string(line[:TitleLimit-1]) + "…"
	}
	return string(line)
}

func (v View) ItemTitle(e Entry) string {
	if title := v.Topics[e.ID].Title; title != "" {
		return title
	}
	return ShortTitle(e.Text)
}

// ItemOccurrence leaves unknown timestamps unset so readers can distinguish
// a recorded time from a known event time. Never infer a date from prose.
func (v View) ItemOccurrence(e Entry) time.Time {
	occurrence := v.Topics[e.ID].OccurredAt
	if occurrence == "" && e.Kind == Discussion {
		occurrence = strings.TrimSpace(e.Time)
	}
	if occurrence == "" {
		return time.Time{}
	}
	at, _ := ParseOccurrence(occurrence)
	return at
}

func (r TimelineRow) EventTime() time.Time {
	if !r.Occurred.IsZero() {
		return r.Occurred
	}
	return r.Recorded
}

func (r TimelineRow) TimeNote() string {
	record := "记录时间 " + r.Recorded.Local().Format(time.DateTime)
	if r.Occurred.IsZero() {
		return record
	}
	return "发生时间 " + r.Occurred.Local().Format(time.DateTime) + "  ·  " + record
}

// ReaderRows sorts only the task page. The overview and CLI still use
// recording order for pagination, offsets, revisions and cross-task activity.
func (v View) ReaderRows() []TimelineRow {
	rows := v.Timeline()
	for i := range rows {
		r := &rows[i]
		e := v.History[len(v.History)-1-i]
		topic := v.Topics[e.ID]
		r.Recorded = e.Recorded
		r.RequestID = e.RequestID
		r.Occurred = v.ItemOccurrence(e)
		if !r.Occurred.IsZero() {
			when := r.Occurred.Local()
			r.Day, r.Clock = when.Format(time.DateOnly), when.Format("15:04")
		}
		r.DisplayKind = e.Kind
		if topic.Highlight != "" {
			r.DisplayKind = topic.Highlight
			r.Label = strings.Replace(r.Label, e.Label(), (Entry{Change: Change{Kind: r.DisplayKind}}).Label(), 1)
		}
		if topic.Historical && e.SupersededBy == "" {
			r.Label += "（已被修正）"
		}
		r.Key = e.SupersededBy == "" && !topic.Historical && (r.DisplayKind == Decision || r.DisplayKind == Conclusion)
		r.Title = topic.Title
		if r.Title == "" {
			switch {
			case e.Summary != "":
				r.Title = ShortTitle(e.Summary)
			case e.Text != "":
				r.Title = ShortTitle(e.Text)
			default:
				r.Title = ShortTitle(r.Body)
			}
		}
	}
	slices.SortStableFunc(rows, func(a, b TimelineRow) int { return b.EventTime().Compare(a.EventTime()) })
	return rows
}
