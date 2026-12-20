package taskprogress

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Since is inclusive and Before is exclusive, both relative to the recording
// time. A group message's original time is free text, not a second clock.
type Query struct {
	Keyword, Kind, ID string
	Since, Before     time.Time
	Limit, Offset     int
	IncludeSuperseded bool
	Full              bool
}

type SearchResult struct {
	Matches     []Entry          `json:"matches"`
	MatchTopics map[string]Topic `json:"match_topics,omitempty"`
	NextOffset  int              `json:"next_offset,omitempty"`
}

func (q Query) Validate() error {
	switch q.Kind {
	case "", Update, Log, Plan, Done, Decision, Discussion, Blocker, Resolve, Verify, Delivery, Conclusion:
	default:
		return errors.New("--type 可用 update、log、delivery、plan、done、decision、conclusion、discussion、blocker、resolve、verify")
	}
	if q.Limit < 1 || q.Limit > 100 || q.Offset < 0 {
		return errors.New("--limit 请填 1 到 100，--offset 不能小于 0")
	}
	if !q.Before.IsZero() && !q.Since.IsZero() && !q.Since.Before(q.Before) {
		return errors.New("--since 不能晚于 --until")
	}
	if !utf8.ValidString(q.Keyword) || utf8.RuneCountInString(q.Keyword) > 4096 {
		return errors.New("关键词需为有效文本，最多 4096 字")
	}
	return nil
}

// Search works from the newest event back, formatting only the requested
// page. Looking up an explicit ID always includes its full audit information.
func (j Journal) Search(q Query) (SearchResult, error) {
	return j.SearchWithTopics(q, nil)
}

func (j Journal) SearchWithTopics(q Query, topics map[string]Topic) (SearchResult, error) {
	out := SearchResult{Matches: []Entry{}}
	if err := q.Validate(); err != nil {
		return out, err
	}
	replaced := j.replacements()
	needle := strings.ToLower(q.Keyword)
	skip := q.Offset
	for i := len(j.Entries) - 1; i >= 0; i-- {
		e := j.Entries[i]
		topic, annotated := topics[e.ID]
		if q.ID != "" && q.ID != e.ID || q.Kind != "" && q.Kind != e.Kind && q.Kind != topic.Highlight ||
			!q.Since.IsZero() && e.Recorded.Before(q.Since) ||
			!q.Before.IsZero() && !e.Recorded.Before(q.Before) {
			continue
		}
		e.SupersededBy = replaced[e.ID]
		if e.SupersededBy != "" && !q.IncludeSuperseded && q.ID == "" {
			continue
		}
		fields := []*string{&e.Text, &e.Summary, &e.Stage, &e.Next, &e.Source, &e.Speaker, &e.Link, &e.Time, &e.Result}
		found := needle == "" || strings.Contains(strings.ToLower(topic.Title), needle) ||
			strings.Contains(strings.ToLower(e.ID), needle) || strings.Contains(strings.ToLower(e.RequestID), needle)
		for _, field := range fields {
			if found || strings.Contains(strings.ToLower(*field), needle) {
				found = true
				break
			}
		}
		if !found {
			continue
		}
		if skip > 0 {
			skip--
			continue
		}
		if len(out.Matches) == q.Limit {
			out.NextOffset = q.Offset + q.Limit
			break
		}
		if !q.Full && q.ID == "" {
			for _, field := range fields {
				*field = excerpt(*field, needle)
			}
		}
		out.Matches = append(out.Matches, e)
		if annotated {
			if out.MatchTopics == nil {
				out.MatchTopics = make(map[string]Topic)
			}
			out.MatchTopics[e.ID] = topic
		}
	}
	return out, nil
}

func excerpt(text, needle string) string {
	return excerptAround(text, needle, 260)
}

func excerptAround(text, needle string, width int) string {
	if len(text) <= width || utf8.RuneCountInString(text) <= width {
		return text
	}
	runes := []rune(text)
	start := 0
	size := max(width, utf8.RuneCountInString(needle))
	if needle != "" {
		lower := strings.ToLower(text)
		if at := strings.Index(lower, needle); at >= 0 {
			padding := (size - utf8.RuneCountInString(needle)) / 2
			start = max(0, min(utf8.RuneCountInString(lower[:at])-padding, len(runes)-size))
		}
	}
	end := min(len(runes), start+size)
	s := string(runes[start:end])
	if start > 0 {
		s = "…" + s
	}
	if end < len(runes) {
		s += "…"
	}
	return s
}
