// Package productionbuild owns one foreground Tag request and its single-use
// authority to continue from a fresh preparation to publication.
package productionbuild

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"

	"silverwing-go/internal/production"
)

type PrepareRequest struct {
	BatchID string
	Target  production.Target
}

type PublishRequest struct {
	BatchID, Token string
	Confirmed      bool
}

type Result struct {
	Message string
	Report  production.Report
}

// Backend is the complete application surface used by a new build.
type Backend interface {
	PrepareProductionTag(context.Context, PrepareRequest) (Result, error)
	PublishProductionTag(context.Context, PublishRequest) (Result, error)
}

// Scope is captured at dispatch. Preview is compared by identity: even an
// equal replacement invalidates the observation that authorized this request.
type Scope struct {
	Selection                          production.Selection
	BatchID, Branch, Home, ConfigScope string
	Generation                         uint64
	Preview                            *production.Preview
}

// The owner serializes events and completion. Execute reads only the immutable
// command, so revoking the next step never interrupts an in-flight write.
type Controller struct {
	started                atomic.Bool
	scope                  Scope
	target                 production.Target
	publish                *PublishRequest
	previousToken          string
	invalidTarget          bool
	auto, revoked, settled bool
	createdTag             string
}

func Prepare(scope Scope, batch production.Batch, auto bool) *Controller {
	c := &Controller{scope: scope, target: batch.Target, auto: auto}
	// Preserve the target the user actually saw, even if a list reload
	// replaced the batch under a retained control.
	c.invalidTarget = batch.ID != scope.BatchID || batch.Ended || (scope.Preview != nil && scope.Preview.Target != batch.Target)
	if batch.TagPlan != nil {
		c.previousToken = batch.TagPlan.Token
	}
	return c
}

func Publish(scope Scope, target production.Target, request PublishRequest) *Controller {
	return &Controller{scope: scope, target: target, publish: &request}
}

func (c *Controller) Preparing() bool { return c.publish == nil }

func (c *Controller) Execute(ctx context.Context, backend Backend) (Result, error) {
	if !c.started.CompareAndSwap(false, true) {
		return Result{}, errors.New("本次构建请求已执行，请重新检查")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if c.invalidTarget || c.scope.BatchID == "" || c.scope.Selection != c.target.Selection {
		return Result{}, errors.New("生产发布目标已变化，请重新检查")
	}
	if c.Preparing() {
		return backend.PrepareProductionTag(ctx, PrepareRequest{BatchID: c.scope.BatchID, Target: c.target})
	}
	if c.publish.BatchID != c.scope.BatchID || !c.publish.Confirmed {
		return Result{}, errors.New("请重新确认生产发布批次")
	}
	return backend.PublishProductionTag(ctx, *c.publish)
}

// Revoke is permanent even if the user immediately navigates back.
func (c *Controller) Revoke() bool {
	if c == nil || !c.auto || c.revoked || c.settled {
		return false
	}
	c.revoked = true
	return true
}

func (c *Controller) Current(now Scope) bool {
	return !c.settled && c.scope == now
}

func (c *Controller) Progress(now Scope, event production.Progress) (production.Progress, bool) {
	if !c.Current(now) || event.Selection != now.Selection || event.BatchID != now.BatchID {
		return production.Progress{}, false
	}
	if c.Preparing() && event.Step == 5 {
		event.Step = 6
	}
	if event.Step != 6 {
		return production.Progress{}, false
	}
	if !c.Preparing() && event.CreatedTag != "" {
		c.createdTag = event.CreatedTag
	}
	return event, true
}

func (c *Controller) CreatedTag() string { return c.createdTag }

type Outcome struct {
	// A completed write may refresh only its original batch after navigation.
	// Apply controls the selected view's preview, feedback and continuation.
	Apply                    bool
	Batch                    *production.Batch
	Preview                  *production.Preview
	Message                  string
	Err                      error
	BaselineFailed, Prepared bool
	Continue                 bool
}

// Finish consumes the receipt once. Do not let a stale or foreign batch enter
// the history cache, even when this request no longer has write authority.
func (c *Controller) Finish(now Scope, current *production.Batch, visible, canceled bool, result Result, err error) Outcome {
	if c.settled {
		return Outcome{}
	}
	c.settled = true
	c.createdTag = ""
	if current == nil || current.ID != c.scope.BatchID || current.Target != c.target {
		return Outcome{}
	}
	b, p := result.Report.Batch, result.Report.Preview
	if (b != nil && (b.ID != current.ID || b.Target != c.target || !CanReplace(*current, *b))) || (p != nil && p.Target != c.target) {
		return Outcome{}
	}
	if now != c.scope {
		if !c.Preparing() && now.BatchID != c.scope.BatchID && now.Home == c.scope.Home && now.ConfigScope == c.scope.ConfigScope &&
			now.Generation == c.scope.Generation && now.Selection == c.scope.Selection && err == nil {
			return Outcome{Batch: b}
		}
		return Outcome{}
	}
	if c.Preparing() && (current.Intent != nil || current.Ended || (b != nil && b.ReleaseSHA != current.ReleaseSHA)) {
		return Outcome{}
	}
	// Cancellation after a read has returned but before its queued callback
	// must still stop publication. A completed push remains authoritative.
	if c.Preparing() && canceled && err == nil {
		err = context.Canceled
	}
	out := Outcome{Apply: true, Batch: b, Message: result.Message, Err: err}
	if err != nil {
		if b != nil {
			// A failed save may return attempted changes. Preserve confirmed
			// history while keeping the saved pending push available for retry.
			saved := *b
			saved.Branches = current.Branches
			out.Batch = &saved
		}
		out.BaselineFailed = errors.Is(err, production.ErrProductionBaselineUnavailable) || c.Preparing() && (p == nil || p.ProductionSHA == "")
		if c.Preparing() || out.BaselineFailed {
			out.Preview = p
		}
		return out
	}
	out.Preview = p
	if c.invalidTarget || !c.Preparing() || c.revoked || publication(p, b) == nil {
		return out
	}
	if c.auto && b.TagPlan.Token == c.previousToken {
		return out
	}
	if current.TagPlan != nil && current.TagPlan.Token != c.previousToken && current.TagPlan.Token != b.TagPlan.Token {
		return Outcome{}
	}
	out.Prepared = true
	out.Continue = c.auto && visible
	return out
}

// CanReplace is shared with the list cache so continuation cannot use a
// receipt rejected by the cache.
func CanReplace(existing, incoming production.Batch) bool {
	if existing.Ended != incoming.Ended {
		return incoming.Ended
	}
	oldTime, _ := time.Parse(time.RFC3339Nano, existing.UpdatedAt)
	newTime, _ := time.Parse(time.RFC3339Nano, incoming.UpdatedAt)
	return !newTime.Before(oldTime)
}

// Publication also checks a retained control against the latest cached plan.
func Publication(preview *production.Preview, prepared production.Batch, current *production.Batch) *PublishRequest {
	request := publication(preview, current)
	if request == nil || prepared.Target != current.Target || prepared.ID != current.ID || prepared.Ended || prepared.Intent != nil ||
		!PlanCurrent(preview, &prepared) || prepared.ReleaseSHA != current.ReleaseSHA ||
		current.TagPlan.Token != prepared.TagPlan.Token || current.TagPlan.Tag != prepared.TagPlan.Tag {
		return nil
	}
	return request
}

func publication(preview *production.Preview, b *production.Batch) *PublishRequest {
	if b == nil || b.ID == "" || b.InitialSHA == "" || b.Ended || b.Intent != nil || !PlanCurrent(preview, b) {
		return nil
	}
	plan := b.TagPlan
	if plan.Token == "" || plan.Tag == "" || plan.Preview.Target != b.Target || plan.Commit == "" || plan.Commit != b.ReleaseSHA {
		return nil
	}
	return &PublishRequest{BatchID: b.ID, Token: plan.Token, Confirmed: true}
}

func PlanCurrent(observed *production.Preview, b *production.Batch) bool {
	if b == nil || b.TagPlan == nil || observed == nil || observed.ProductionSHA == "" {
		return false
	}
	p := b.TagPlan
	expectedVersions, actualVersions := slices.Clone(p.Preview.ProductionCandidates), slices.Clone(observed.ProductionCandidates)
	slices.Sort(expectedVersions)
	slices.Sort(actualVersions)
	return p.Preview.Target == observed.Target && p.Preview.ProductionTag == observed.ProductionTag &&
		p.Preview.ProductionSHA == observed.ProductionSHA && p.Preview.RuntimeAvailable == observed.RuntimeAvailable &&
		slices.Equal(expectedVersions, actualVersions) && p.MainSHA == observed.MainSHA && p.Commit == observed.ReleaseSHA
}
