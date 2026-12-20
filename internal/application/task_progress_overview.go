package application

import (
	"context"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/taskprogress"
)

// The overview can show the latest 50 events across any selection. Retaining
// more per task cannot change those results. Full journals stay in the reader.
const ProgressActivityLimit = 50

type TaskProgressActivity struct {
	ID                string
	At                time.Time
	Kind, Label, Text string
}

// TaskProgressWork keeps journal identity even if two open items have identical text.
type TaskProgressWork struct {
	ID, Title, Text    string
	Recorded, Occurred time.Time
}

type TaskProgressOverviewItem struct {
	Target               TaskProgressTarget
	Updated              time.Time
	Stage, Summary, Next string
	Blockers, Plans      []TaskProgressWork
	Activity             []TaskProgressActivity
	Notice, Failure      string
}

// Use a single read-only configuration snapshot. Each manifest is validated
// independently so that a deleted task or corrupt journal only affects its card.
func (a *App) ReadTaskProgressOverview(ctx context.Context, targets []TaskProgressTarget) ([]TaskProgressOverviewItem, error) {
	if len(targets) == 0 {
		return nil, ctx.Err()
	}
	var cfg domain.AppConfig
	err := waitForTaskLock(ctx, func() error {
		var err error
		cfg, err = a.cliTaskConfig(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	rows := make([]TaskProgressOverviewItem, 0, len(targets))
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := TaskProgressOverviewItem{Target: target}
		t, err := a.loadTaskInConfig(cfg, TaskLocation{TaskID: target.TaskID})
		if err == nil {
			var result TaskProgressResult
			result, err = t.readProgressFor(ctx, target)
			if err == nil {
				row = result.OverviewItem(target)
			}
		}
		if err != nil {
			row.Failure = err.Error()
		}
		rows = append(rows, row)
	}
	return rows, ctx.Err()
}

// OverviewItem also lets an open task tab refresh the shared projections
// from its completed read, without reading the journal a second time.
func (result TaskProgressResult) OverviewItem(target TaskProgressTarget) TaskProgressOverviewItem {
	row := TaskProgressOverviewItem{Target: target, Notice: result.Notice}
	row.summarize(result.View)
	return row
}

func (r *TaskProgressOverviewItem) summarize(v *taskprogress.View) {
	if v == nil || v.Updated == nil {
		return
	}
	r.Updated, r.Stage, r.Summary, r.Next = *v.Updated, v.Stage, v.Summary, v.Next
	work := func(e taskprogress.Entry) TaskProgressWork {
		return TaskProgressWork{ID: e.ID, Title: v.ItemTitle(e), Text: e.Text, Recorded: e.Recorded, Occurred: v.ItemOccurrence(e)}
	}
	for _, e := range v.Blockers {
		r.Blockers = append(r.Blockers, work(e))
	}
	for _, e := range v.Plans {
		r.Plans = append(r.Plans, work(e))
	}
	for i, row := range v.Timeline() {
		e := v.History[len(v.History)-1-i]
		if e.SupersededBy != "" {
			continue
		}
		r.Activity = append(r.Activity, TaskProgressActivity{ID: row.ID, At: e.Recorded, Kind: row.Kind, Label: row.Label, Text: row.Body})
		if len(r.Activity) == ProgressActivityLimit {
			break
		}
	}
}
