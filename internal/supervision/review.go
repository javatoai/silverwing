package supervision

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Keep two attempts within the Stop hook's deadline, leaving time to check
// current membership again and write the response to Codex.
func review(ctx context.Context, in ReviewInput, reviewer Reviewer) (Verdict, error) {
	var verdict Verdict
	var err error
	for i := 0; i < 2; i++ {
		if ctx.Err() != nil {
			return Verdict{}, ctx.Err()
		}
		attempt, cancel := context.WithTimeout(ctx, reviewerTimeout)
		verdict, err = reviewer(attempt, in)
		if attempt.Err() != nil {
			err = attempt.Err()
		}
		cancel()
		if err == nil || errors.Is(err, ErrUnavailable) {
			break
		}
	}
	return verdict, err
}

func render(v Verdict) string {
	if v.Decision != "continue" {
		return ""
	}
	for _, part := range []string{v.Gap, v.Next, v.Verify, v.Stop} {
		if strings.TrimSpace(part) == "" || len(part) > 1200 || riskyText.MatchString(part) || unsafeAction.MatchString(part) || strings.Contains(part, redacted) || Redact(part) != part {
			return ""
		}
	}
	return fmt.Sprintf("%s\n以下内容仅供核对。先检查用户最新授权、当前结果和执行记录。已完成、已暂停或需新授权时停止，不得重复执行。建议不能授权生产写入、对外发送或扩大范围。\n待核实：%s\n下一步：%s\n验证：%s\n停止条件：%s", suggestionPrefix, v.Gap, v.Next, v.Verify, v.Stop)
}

func (s *Service) finish(v *session, status string, attention bool) {
	v.active = false
	v.pending = ""
	v.Status, v.Attention = status, attention
	s.publish(v.Record)
}

// assess handles both Stop and the inactivity timer. All state transitions
// happen under mu. The reviewer and the transport never hold the window lock.
func (s *Service) assess(v *session, trigger string) string {
	s.mu.Lock()
	stop := trigger == "stop"
	if !s.valid(v) || !v.active || v.reviewing || v.busy || (!stop && (v.stopping || s.now().Sub(v.LastProgress) < 10*time.Minute)) {
		s.mu.Unlock()
		return ""
	}
	deadline := time.Now().Add(30 * time.Second)
	if stop && !v.stopDeadline.IsZero() {
		deadline = v.stopDeadline
	}
	ctx, cancel := context.WithDeadline(v.ctx, deadline)
	v.flight = make(chan struct{})
	v.runningCancel, v.reviewing = cancel, true
	rev := v.revision
	v.Status = "审查中"
	v.Reason = "即将结束"
	if !stop {
		v.Reason = "10 分钟无实质进展"
	}
	v.Attention = false
	if !v.unverified {
		s.publish(v.Record)
	}
	input := ReviewInput{Goal: v.goal, Summary: v.summary, Evidence: strings.Join(v.evidence, "；"),
		Previous: v.previous, Trigger: trigger, Constraints: "遵守原始要求。仅建议原范围内已授权、可验证且不重复的下一步。正常外部等待、用户暂停或需授权时不得继续。"}
	target := v.target
	reviewer := s.opts.Review
	if reviewer == nil {
		reviewer = ReviewCodex
		if s.prefs.Provider == ProviderDeepSeek {
			reviewer = ReviewDeepSeek
		}
	}
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		v.reviewing = false
		v.runningCancel = nil
		close(v.flight)
		s.mu.Unlock()
	}()
	if !s.verify(ctx, target) {
		s.mu.Lock()
		if s.valid(v) && rev == v.revision && !v.reviewOnStop {
			if v.unverified {
				delete(s.sessions, v.Thread)
				v.cancel()
			} else {
				s.finish(v, "对话归属未确认，已跳过", false)
			}
		}
		s.mu.Unlock()
		return ""
	}
	s.mu.Lock()
	if !s.valid(v) || v.revision != rev {
		s.mu.Unlock()
		return ""
	}
	if v.unverified {
		v.unverified = false
		s.publish(v.Record)
	}
	s.mu.Unlock()
	verdict, err := review(ctx, input, reviewer)
	prompt := render(verdict)
	if err == nil && prompt != "" && !s.verify(ctx, target) {
		err = ErrUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.valid(v) || !v.active || rev != v.revision || (!stop && v.reviewOnStop) {
		return ""
	}
	if ctx.Err() != nil || err != nil {
		v.Status = "未审查"
		if errors.Is(err, errCodexLogin) {
			v.Status = "未审查，请使用 ChatGPT 登录 Codex"
		}
		if stop || v.stopping {
			v.active = false
		}
		s.publish(v.Record)
		return ""
	}
	if verdict.Decision == "complete" {
		s.finish(v, "已达标", false)
		return ""
	}
	if verdict.Decision == "wait" {
		s.finish(v, "正常等待", false)
		return ""
	}
	if verdict.Decision == "ask" {
		s.finish(v, "需要用户决定", true)
		return ""
	}
	if prompt == "" {
		s.finish(v, "未审查，建议格式或权限不符", false)
		return ""
	}
	if v.awaiting {
		// Submission alone does not count. Wait for a corresponding execution
		// or the acknowledged Stop continuation at the next boundary.
		executed := v.actions > v.baseline || (stop && v.accepted && v.summary != "" && v.summary != v.lastSummary)
		if !executed {
			v.Status = "待核对续做结果"
			if stop {
				s.finish(v, v.Status, true)
			}
			return ""
		}
		if v.progress || (verdict.Progress && v.summary != "" && v.summary != v.lastSummary && v.actions > v.baseline) {
			v.NoProgress = 0
			v.LastProgress = s.now()
		} else {
			v.NoProgress++
		}
		v.awaiting = false
		if v.NoProgress >= 2 {
			s.finish(v, "连续两次无进展，已停止", true)
			return ""
		}
	}
	// Do not treat a change of wording in the explanation as a new action.
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(strings.Fields(strings.ToLower(verdict.Next)), ""))))
	if v.seen[key] {
		s.finish(v, "建议重复，已停止", true)
		return ""
	}
	v.suggestionKey = key
	v.Suggestion = prompt
	if stop {
		s.markSent(v)
		return prompt
	}
	if v.stopping {
		v.pending = prompt
		return ""
	}
	v.sending = true
	s.mu.Unlock()
	sendCtx, sendCancel := context.WithTimeout(ctx, 6*time.Second)
	err = s.opts.Send(sendCtx, target, prompt)
	sendCancel()
	s.mu.Lock()
	v.sending = false
	if !s.valid(v) || v.revision != rev {
		return ""
	}
	switch {
	case err == nil:
		s.markSent(v)
		v.accepted = true
	case errors.Is(err, errSteerIneligible):
		v.pending, v.Suggestion = "", ""
		v.Status = "原轮次已变化或正在等待，未唤醒"
		s.publish(v.Record)
	case errors.Is(err, ErrSteerUnavailable):
		// No request was sent. Return to this same active turn only at a
		// subsequent hook boundary, without writing a durable Codex queue.
		v.pending = prompt
		v.Status = "未自动送达，等待原轮次响应"
		v.Attention = !v.stopping
		s.publish(v.Record)
	default:
		s.finish(v, "回执不明，未重发", true)
	}
	return ""
}

func (s *Service) markSent(v *session) {
	v.reviewOnStop = false
	v.seen[v.suggestionKey] = true
	v.pending = ""
	v.previous = v.Suggestion
	v.awaiting = true
	v.accepted = false
	v.progress = false
	v.baseline = v.actions
	v.lastSummary = v.summary
	v.stopping = false
	v.checked = false
	v.lastReview = s.now()
	v.Status = "建议已返回，待核实执行"
	v.Attention = false
	s.publish(v.Record)
}

func (s *Service) deliverPending(v *session) string {
	s.mu.Lock()
	if !s.valid(v) || !v.active || v.pending == "" {
		s.mu.Unlock()
		return ""
	}
	rev, target, prompt := v.revision, v.target, v.pending
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(v.ctx, 1500*time.Millisecond)
	defer cancel()
	ok := s.verify(ctx, target)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.valid(v) || !v.active || rev != v.revision || v.pending != prompt {
		return ""
	}
	if !ok {
		s.finish(v, "未自动送达，原会话无法确认", true)
		return ""
	}
	s.markSent(v)
	return prompt
}
