// Package supervision implements opt-in, task-scoped Codex review for Silverwing.
package supervision

import (
	"context"
	"errors"
)

var ErrUnavailable = errors.New("独立审查不可用")

// UserPromptSubmit can run before the first message is indexed. A candidate
// pins identity locally, but is never sufficient to authorize a review.
var ErrNotIndexed = errors.New("尚未确认会话归属")

// Target is resolved locally. It is never sent to the reviewer.
type Target struct {
	ThreadID, TurnID, Cwd, Profile, TaskID, Account, Binding string
}

type ReviewInput struct {
	Goal, Constraints, Summary, Evidence, Previous, Trigger string
}

type Verdict struct {
	Decision, Gap, Next, Verify, Stop string
	Progress                          bool
}

type Reviewer func(context.Context, ReviewInput) (Verdict, error)
type Sender func(context.Context, Target, string) error
