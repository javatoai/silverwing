package taskprogress

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func (e Entry) Label() string {
	return map[string]string{
		Update: "更新", Plan: "计划", Done: "完成", Log: "进展", Delivery: "交付", Decision: "决策",
		Discussion: "讨论", Verify: "验证", Blocker: "卡点", Resolve: "已解决", Conclusion: "结论",
	}[e.Kind]
}

func (e Entry) Details() []string {
	parts, _ := e.details()
	return parts
}

// Keep the note separate from attribution even when both contain " · ".
func (e Entry) details() ([]string, int) {
	var parts []string
	for _, value := range []string{e.Stage, e.Summary, e.Time, e.Speaker, e.Result} {
		if value != "" {
			parts = append(parts, value)
		}
	}
	textIndex := len(parts)
	for _, value := range []string{e.Text, e.Source, e.Link} {
		if value != "" {
			parts = append(parts, value)
		}
	}
	if e.Next != "" {
		parts = append(parts, "下一步 "+e.Next)
	} else if e.ClearNext {
		parts = append(parts, "已清除下一步")
	}
	return parts, textIndex
}

// ReadingText renders plain text so pasted chat, logs and URLs remain inert
// and selectable. The CLI and the reader project the same journal.
func (v View) ReadingText() string {
	if v.Updated == nil {
		return "暂无任务进展"
	}
	var b strings.Builder
	for _, item := range [][2]string{{"阶段", v.Stage}, {"现状", v.Summary}, {"下一步", v.Next}} {
		if item[1] != "" {
			fmt.Fprintf(&b, "%s  ·  %s\n", item[0], item[1])
		}
	}
	for _, group := range []struct {
		name    string
		entries []Entry
	}{{"当前卡点", v.Blockers}, {"未完成计划", v.Plans}} {
		if len(group.entries) > 0 {
			fmt.Fprintf(&b, "\n%s  ·  %d\n", group.name, len(group.entries))
			for _, e := range group.entries {
				fmt.Fprintf(&b, "•  %s\n", e.Text)
			}
		}
	}
	fmt.Fprintf(&b, "\n进展记录  ·  %d\n", len(v.History))
	day := ""
	for _, row := range v.Timeline() {
		if row.Day != day {
			day = row.Day
			fmt.Fprintf(&b, "\n%s\n", day)
		}
		fmt.Fprintf(&b, "%s  %s  ·  %s\n", row.Clock, row.Label, row.Body)
	}
	return strings.TrimSpace(b.String())
}

// TimelineRow is a display projection. Closure entries include the original
// work item even if it falls on a different day or outside the current filter.
type TimelineRow struct {
	ID, Day, Clock, Kind, Label, Body string
	BeforeText, Text, AfterText       string    `json:"-"`
	Title, DisplayKind                string    `json:"-"`
	RequestID                         string    `json:"-"`
	Key                               bool      `json:"-"`
	Recorded, Occurred                time.Time `json:"-"`
}

func (v View) Timeline() []TimelineRow {
	work := make(map[string]string)
	for _, e := range v.History {
		if e.Kind == Plan || e.Kind == Blocker {
			work[e.ID] = e.Text
		}
	}
	rows := make([]TimelineRow, 0, len(v.History))
	for i := len(v.History) - 1; i >= 0; i-- {
		e := v.History[i]
		when := e.Recorded.Local()
		label := e.Label()
		if e.SupersededBy != "" {
			label += "（已被修正）"
		} else if e.Supersedes != "" {
			label += "（修正）"
		}
		details, textIndex := e.details()
		if target := work[e.Target]; target != "" {
			details = append([]string{target}, details...)
			textIndex++
		}
		if e.Kind == Delivery {
			details = []string{e.Source, e.Text}
			textIndex = 1
		}
		row := TimelineRow{ID: e.ID, Day: when.Format(time.DateOnly), Clock: when.Format("15:04"), Kind: e.Kind, Label: label, Body: strings.Join(details, " · ")}
		if e.Text != "" {
			row.BeforeText = strings.Join(details[:textIndex], " · ")
			row.Text = e.Text
			row.AfterText = strings.Join(details[textIndex+1:], " · ")
		}
		rows = append(rows, row)
	}
	return rows
}

// Preview places a literal search hit in the visible portion of a long note.
func (r TimelineRow) Preview(query string) string {
	text := r.Body
	if strings.Count(text, "\n") > 2 {
		text = strings.Join(strings.Fields(text), " ")
	}
	return excerptAround(text, strings.ToLower(strings.TrimSpace(query)), 108)
}

// SentencePreview keeps a complete first sentence when possible. A search
// inside a later sentence takes precedence over the opening line.
func SentencePreview(text, query string, width int) string {
	text = strings.TrimSpace(text)
	first := text
	needle := strings.ToLower(strings.TrimSpace(query))
	for i, r := range text {
		end := i + utf8.RuneLen(r)
		switch r {
		case '\r', '\n':
			end = i
		case '。', '！', '？':
		case '.', '!', '?':
			// Don't split versions, amounts, hostnames or URL parameters.
			if next, _ := utf8.DecodeRuneInString(text[end:]); end < len(text) && !unicode.IsSpace(next) {
				continue
			}
		default:
			continue
		}
		first = text[:end]
		break
	}
	if needle != "" && !strings.Contains(strings.ToLower(first), needle) && strings.Contains(strings.ToLower(text), needle) {
		first = text
	}
	return excerptAround(strings.Join(strings.Fields(first), " "), needle, width)
}
