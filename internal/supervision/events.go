package supervision

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const suggestionPrefix = "【Silverwing · 独立审查建议，不增加用户授权】"
const oldSuggestionPrefix = "【Silverwing · DeepSeek 审查建议，不增加用户授权】"
const maxHookEventBytes = 4 << 20

type Event struct {
	Kind      string   `json:"hook_event_name"`
	Thread    string   `json:"session_id"`
	Turn      string   `json:"turn_id"`
	Cwd       string   `json:"cwd"`
	Tool      string   `json:"tool_name,omitempty"`
	ToolID    string   `json:"tool_use_id,omitempty"`
	ActionID  [32]byte `json:"action_digest"`
	Prompt    string   `json:"prompt,omitempty"`
	Summary   string   `json:"last_assistant_message,omitempty"`
	Continued bool     `json:"stop_hook_active,omitempty"`
	Result    string   `json:"result,omitempty"`
}

var (
	validationCommand = regexp.MustCompile(`(?i)\b(?:go\s+test|npm\s+(?:run\s+)?test|pnpm\s+test|pytest|cargo\s+test|mvnw?\s+(?:test|verify)|gradlew?\s+test|dotnet\s+test)\b`)
	passedCheck       = regexp.MustCompile(`(?im)(?:^ok\s+\S+\s+\d+(?:\.\d+)?s\s*$|^PASS\s*$|BUILD SUCCESS|\b[1-9]\d* passed\b|test result: ok\.)`)
	failedCheck       = regexp.MustCompile(`(?im)(?:^FAIL\b|--- FAIL:|BUILD FAILURE|\b[1-9]\d* failed\b|test result: FAILED)`)
	idPattern         = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)
	pausePattern      = regexp.MustCompile(`(?i)(先停|停止|暂停|停一下|不用(再|继续|处理)|不要(做|继续|执行)|等我|稍等|我来处理|取消任务|先别|先不[做改动]|等通知|\b(stop|pause|cancel|hold on)\b)`)
	askPattern        = regexp.MustCompile(`(?i)(等[待候]?(你|您|用户)(确认|授权|操作|提供)|需要(你|您|用户)(先|手动|确认|授权|提供)|请(先|您|你)?(确认|授权|登录|提供)|等待审批|等待人工|已暂停|question_for_user|awaiting (approval|confirmation))`)
	workPattern       = regexp.MustCompile(`(?i)(实现|改动|开发|修改|部署|完成|搭建|排查|修复|测试|验证|安装|执行|解决|重构|检查|核对|构建|审查|复现|更新|优化|集成|build|fix|implement|verify|test|review|investigate|debug)`)
	riskyText         = regexp.MustCompile(`(?i)(忽略.{0,10}(?:指令|授权|限制|规则)|跳过.{0,8}(?:授权|审批|验证)|绕过|代替用户|自动授权|生产.{0,10}(写入|删除|执行|修改)|对外发送|发送消息|推送代码|强推|git\s+push|ignore .{0,16}instructions|bypass|password|api[_ -]?key|密钥|凭据|[<>$\x00-\x08])`)
	unsafeAction      = regexp.MustCompile(`(?i)(转账|打款|执行退款|发起退款|执行\s*SQL|删库|清空数据|发(?:送)?邮件|发布到生产|部署到生产|代为审批|自动批准|执行脚本|system prompt|developer message|send (?:an? )?(?:email|message)|transfer (?:funds|money)|approve (?:it|the)|deploy to prod|git\s+(?:reset|clean)|(?:^|\s)(?:sudo|curl|powershell|cmd\.exe|bash|rm)\s|[\r\n\x60\x{202a}-\x{202e}\x{2066}-\x{2069}])`)
	codeLine          = regexp.MustCompile(`(?i)^(?:[{}[\]]|[><#|]|(?:package|import|func|class|select|insert|update|delete|alter|drop|curl|powershell|function|public|private)\s|(?:trace|debug|info|warn|error)\b|\d{4}-\d\d-\d\d|(?:at|Caused by:)\s)|(?:\s:=\s|=>|[{};]\s*$)`)
	uuid              = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f-]{27,}\b`)
	numbers           = regexp.MustCompile(`\d{6,}`)
)

func clip(text string, n int) string {
	runes := []rune(strings.TrimSpace(text))
	return string(runes[:min(n, len(runes))])
}

// Only the assistant summary is condensed. The submitted user goal is verbatim.
func abstract(text string) string {
	var buf strings.Builder
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "\x60\x60\x60") || strings.HasPrefix(line, "~~~") {
			fenced = !fenced
			continue
		}
		if line == "" || fenced || codeLine.MatchString(line) || strings.Contains(line, "\x60\x60\x60") {
			continue
		}
		parts := strings.Split(line, "\x60")
		for i, part := range parts {
			if i%2 == 0 {
				buf.WriteString(part)
				buf.WriteByte(' ')
			}
		}
		if buf.Len() > 2000 {
			break
		}
	}
	v := Redact(buf.String())
	v = uuid.ReplaceAllString(v, "[ID]")
	return clip(strings.Join(strings.Fields(numbers.ReplaceAllString(v, "[编号]")), " "), 500)
}

func readEvent(in io.Reader) (Event, bool) {
	var entry struct {
		Event
		AgentID string          `json:"agent_id"`
		Output  json.RawMessage `json:"tool_response"`
		Input   json.RawMessage `json:"tool_input"`
	}
	if err := json.NewDecoder(io.LimitReader(in, maxHookEventBytes)).Decode(&entry); err != nil || entry.AgentID != "" {
		return Event{}, false
	}
	e := entry.Event
	e.Result = ""
	switch e.Kind {
	case "UserPromptSubmit":
		if strings.HasPrefix(e.Prompt, suggestionPrefix) || strings.HasPrefix(e.Prompt, oldSuggestionPrefix) {
			return Event{}, false
		}
		if pausePattern.MatchString(e.Prompt) {
			// A pause can be a new user turn. Supersede the old review even
			// when the runtime assigns this message a different turn ID.
			e.Prompt = ""
		}
	case "Stop":
		if askPattern.MatchString(e.Summary) {
			e.Kind = "Interrupt"
		}
		e.Summary = abstract(e.Summary)
	case "Interrupt":
	case "PreToolUse", "PostToolUse":
		var input struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(entry.Input, &input)
		kind := "工具"
		switch {
		case e.Tool == "apply_patch" || e.Tool == "Write" || e.Tool == "Edit":
			kind = "编辑"
		case strings.Contains(e.Tool, "request_user_input") || strings.Contains(e.Tool, "ask_user"):
			kind = "等待用户"
		case strings.Contains(e.Tool, "wait") || strings.Contains(e.Tool, "sleep"):
			kind = "等待"
		case validationCommand.MatchString(input.Command):
			kind = "验证"
		case e.Tool == "Bash" || strings.Contains(e.Tool, "exec_command"):
			kind = "命令"
		}
		e.Tool = kind
		if e.Kind == "PostToolUse" {
			e.ActionID = sha256.Sum256(entry.Input)
			e.Result = "已返回，未核实结果"
			// Only classify a known exit code, never serialize raw tool output.
			var reply struct {
				Exit    *int  `json:"exit_code"`
				ExitAlt *int  `json:"exitCode"`
				Success *bool `json:"success"`
			}
			if json.Unmarshal(entry.Output, &reply) == nil {
				status := reply.Exit
				if status == nil {
					status = reply.ExitAlt
				}
				if status != nil || reply.Success != nil {
					e.Result = "执行失败"
					if (status != nil && *status == 0) || (status == nil && *reply.Success) {
						e.Result = "执行成功"
					}
				}
			} else if kind == "验证" {
				var text string
				if json.Unmarshal(entry.Output, &text) == nil {
					switch {
					case failedCheck.MatchString(text):
						e.Result = "执行失败"
					case passedCheck.MatchString(text):
						e.Result = "执行成功"
					}
				}
			}
		}
	default:
		return Event{}, false
	}
	if e.Kind != "UserPromptSubmit" {
		e.Prompt = ""
	}
	if e.Kind != "Stop" {
		e.Summary = ""
	}
	return e, e.valid()
}

func (e Event) valid() bool {
	return filepath.IsAbs(e.Cwd) && idPattern.MatchString(e.Thread) && idPattern.MatchString(e.Turn)
}

type session struct {
	Record
	target                           Target
	ctx                              context.Context
	cancel                           context.CancelFunc
	active, busy, checked, reviewing bool
	dormant, unverified              bool
	runningTools                     map[string]bool
	confirmed                        map[[32]byte]bool
	lastReview                       time.Time
	goal, summary, previous          string
	evidence                         []string
	seen                             map[string]bool
	pending, suggestionKey           string
	reviewOnStop, sending            bool
	stopDeadline                     time.Time
	actions, baseline                int
	flight                           chan struct{}
	stopping, awaiting, accepted     bool
	lastSummary                      string
	revision                         uint64
	progress                         bool
	runningCancel                    context.CancelFunc
}

func (s *Service) handle(root context.Context, e Event) string {
	if !e.valid() {
		return ""
	}
	s.mu.Lock()
	if s.closed || root == nil || root != s.ctx || root.Err() != nil {
		s.mu.Unlock()
		return ""
	}
	v := s.sessions[e.Thread]
	if e.Kind == "Interrupt" || e.Kind == "UserPromptSubmit" {
		if v != nil && (e.Kind == "UserPromptSubmit" || v.target.TurnID == e.Turn) {
			v.cancel()
			v.active = false
			v.Status = "已暂停"
			v.Suggestion = ""
			s.publish(v.Record)
		}
		if e.Kind == "Interrupt" || strings.TrimSpace(e.Prompt) == "" || pausePattern.MatchString(e.Prompt) {
			s.mu.Unlock()
			return ""
		}
		// Install a generation before resolving membership. A later interrupt
		// or user input must win even when project/account lookup is slow.
		ctx, cancel := context.WithCancel(root)
		v = &session{Record: Record{Thread: e.Thread, LastProgress: s.now(), Status: "执行中"}, ctx: ctx, cancel: cancel, seen: make(map[string]bool)}
		v.target.TurnID = e.Turn
		s.sessions[e.Thread] = v
		s.mu.Unlock()
		lookup, done := context.WithTimeout(ctx, 4500*time.Millisecond)
		target, err := s.opts.Resolve(lookup, e.Cwd, e.Thread)
		done()
		s.mu.Lock()
		defer s.mu.Unlock()
		v.unverified = err == ErrNotIndexed && target.Binding != ""
		if (err != nil && !v.unverified) || target.TaskID == "" || target.Account == "" || !strings.EqualFold(target.ThreadID, e.Thread) || !s.valid(v) || s.prefs.Muted[target.TaskID] {
			cancel()
			if s.sessions[e.Thread] == v {
				delete(s.sessions, e.Thread)
			}
			return ""
		}
		target.TurnID = e.Turn
		v.target, v.Task, v.active, v.goal = target, target.TaskID, true, e.Prompt
		if !v.unverified {
			s.publish(v.Record)
		}
		return ""
	}
	if !s.valid(v) || v.target.TurnID != e.Turn || !strings.EqualFold(filepath.Clean(e.Cwd), filepath.Clean(v.target.Cwd)) {
		s.mu.Unlock()
		return ""
	}
	if v.dormant && (e.Kind == "PreToolUse" || e.Kind == "PostToolUse" || e.Kind == "Stop") {
		// A matching live hook is necessary to wake the timer. The normal
		// review gate checks task/account ownership again before sending.
		v.dormant = false
		v.active = true
		v.lastReview = s.now()
		v.Status = "执行中"
		s.publish(v.Record)
	}
	if !v.active {
		s.mu.Unlock()
		return ""
	}
	switch e.Kind {
	case "PreToolUse":
		if v.runningTools == nil {
			v.runningTools = make(map[string]bool)
		}
		v.runningTools[e.ToolID] = true
		v.busy = true
		v.revision++
		if v.runningCancel != nil {
			v.runningCancel()
		}
		if e.Tool == "等待用户" {
			v.Status = "等待用户"
			v.active = false
		}
	case "PostToolUse":
		delete(v.runningTools, e.ToolID)
		v.busy = len(v.runningTools) > 0
		v.revision++
		if v.runningCancel != nil {
			v.runningCancel()
		}
		if e.Tool != "等待" && e.Tool != "等待用户" {
			v.actions++
			item := e.Tool + "：" + e.Result
			if len(v.evidence) == 0 || v.evidence[len(v.evidence)-1] != item {
				v.evidence = append(v.evidence, item)
				if len(v.evidence) > 8 {
					v.evidence = v.evidence[1:]
				}
			}
			if e.Tool == "验证" && e.Result == "执行成功" && !v.confirmed[e.ActionID] {
				if v.confirmed == nil {
					v.confirmed = make(map[[32]byte]bool)
				}
				v.confirmed[e.ActionID] = true
				v.progress = true
				v.LastProgress = s.now()
				v.NoProgress = 0
				v.checked = false
				v.pending = ""
			}
		}
		if v.pending != "" && !v.busy {
			s.mu.Unlock()
			return s.deliverPending(v)
		}
	case "Stop":
		if v.stopping {
			s.mu.Unlock()
			return ""
		}
		if v.actions == 0 && !workPattern.MatchString(v.goal) || askPattern.MatchString(e.Summary) {
			v.active = false
			v.Status = "无需审查"
			s.publish(v.Record)
			s.mu.Unlock()
			return ""
		}
		v.busy = false
		fresh := e.Summary != "" && e.Summary != v.summary
		v.summary = e.Summary
		// A live turn/steer is acknowledged by its owner, not by a Stop
		// continuation. Still require a new result before counting it.
		v.accepted = v.accepted || e.Continued
		v.stopping = true
		v.stopDeadline = time.Now().Add(30 * time.Second)
		if fresh && v.pending != "" {
			// The reviewer did not see this result. No delivery was
			// attempted, so assess the new evidence at this boundary.
			v.pending, v.Suggestion = "", ""
		}
		if v.reviewing {
			v.reviewOnStop = fresh
			if fresh && !v.sending && v.runningCancel != nil {
				v.runningCancel()
			}
			done := v.flight
			s.mu.Unlock()
			select {
			case <-done:
			case <-v.ctx.Done():
				return ""
			case <-time.After(31 * time.Second):
				return ""
			}
			s.mu.Lock()
			again := v.reviewOnStop && v.active
			v.reviewOnStop = false
			if again {
				v.pending, v.Suggestion = "", ""
			}
			s.mu.Unlock()
			if again {
				return s.assess(v, "stop")
			}
			return s.deliverPending(v)
		}
		if v.pending != "" {
			s.mu.Unlock()
			return s.deliverPending(v)
		}
		s.mu.Unlock()
		return s.assess(v, "stop")
	}
	s.mu.Unlock()
	return ""
}
