package taskprogress

import (
	"errors"
	"time"
)

const retryWindow = 5 * time.Minute

// Record is called on the merged journal while holding the task write lock.
// The original ID and timestamp form the receipt for a retried CLI command.
func (j *Journal) Record(c Change, now time.Time) (Entry, bool, error) {
	c, err := j.prepare(c)
	if err != nil {
		return Entry{}, false, err
	}
	if c.RequestID != "" {
		for _, e := range j.Entries {
			if e.RequestID == c.RequestID {
				if e.Change != c {
					return Entry{}, false, errors.New("--request-id 已用于其他内容，请核对原请求或更换标识")
				}
				e.SupersededBy = j.replacements()[e.ID]
				return e, true, nil
			}
		}
	} else if e, found := j.retry(c, now); found {
		e.SupersededBy = j.replacements()[e.ID]
		return e, true, nil
	}
	e, err := j.appendPrepared(c, now)
	return e, false, err
}

func (j Journal) prepare(c Change) (Change, error) {
	if err := c.Validate(); err != nil {
		return Change{}, err
	}
	if c.Kind == Correct {
		fixed, err := j.correction(c)
		if err != nil {
			return Change{}, err
		}
		return fixed, fixed.Validate()
	}
	if c.Supersedes != "" {
		return Change{}, errors.New("修正已有内容请使用 correct")
	}
	return c, nil
}

func (j Journal) retry(c Change, now time.Time) (Entry, bool) {
	closed := map[string]bool{}
	for i := len(j.Entries) - 1; i >= 0; i-- {
		e := j.Entries[i]
		switch c.Kind {
		case Plan, Blocker:
			if e.Kind == Done || e.Kind == Resolve {
				closed[e.Target] = true
			}
		case Done, Resolve:
			// A completion has a unique target regardless of its age.
		default:
			if c.Supersedes == "" && now.Sub(e.Recorded) > retryWindow {
				return Entry{}, false
			}
		}
		if e.Change == c && !closed[e.ID] {
			return e, true
		}
		// Returning to an earlier state after another change is intentional.
		if c.Kind == Update && e.Kind == Update &&
			(c.Summary != "" && e.Summary != "" || c.Stage != "" && e.Stage != "" ||
				(c.Next != "" || c.ClearNext) && (e.Next != "" || e.ClearNext)) {
			break
		}
	}
	return Entry{}, false
}

func correctable(kind string) bool {
	switch kind {
	case Log, Decision, Discussion, Verify:
		return true
	}
	return false
}

func (j Journal) correction(c Change) (Change, error) {
	for _, e := range j.Entries {
		if e.ID != c.Supersedes {
			continue
		}
		if !correctable(e.Kind) {
			return Change{}, errors.New("只能修正进展、决策、讨论和验证。现状用 update，计划和卡点用对应命令处理")
		}
		c.Kind = e.Kind
		if c.Result != "" && e.Kind != Verify {
			return Change{}, errors.New("--result 只适用于修正验证结果")
		}
		if e.Kind == Verify && c.Result == "" {
			c.Result = e.Result
		}
		if e.Kind == Discussion {
			c.Speaker, c.Link, c.Time = e.Speaker, e.Link, e.Time
		}
		if c.Text == e.Text && c.Result == e.Result && (c.Source == "" || c.Source == e.Source) {
			return Change{}, errors.New("修正内容与原记录相同")
		}
		return c, nil
	}
	return Change{}, errors.New("未找到要修正的记录，请核对当前任务和记录 ID")
}

func (j Journal) replacements() map[string]string {
	replaced := map[string]string{}
	for _, e := range j.Entries {
		if e.Supersedes != "" {
			replaced[e.Supersedes] = e.ID
		}
	}
	return replaced
}
