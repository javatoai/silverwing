package supervision

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"silverwing-go/internal/process"
)

func TestCodexReviewerOnlyAllowsVerifiedSubscription(t *testing.T) {
	for _, auth := range []string{"Logged in using an API key - sk-fixture", "Not logged in", "Logged in using ChatGPT\nother", ""} {
		calls := 0
		_, err := runCodexReview(context.Background(), filepath.Join(t.TempDir(), "codex.exe"), t.TempDir(), reviewerMessages{Input: "private-goal"}, func(_ context.Context, s process.Spec) (process.Result, error) {
			calls++
			if !slices.Equal(s.Arguments, []string{"login", "status"}) || len(s.Stdin) > 0 {
				t.Fatal("sent goal before checking login")
			}
			return process.Result{Stderr: auth}, nil
		})
		if !errors.Is(err, ErrUnavailable) || calls != 1 || strings.Contains(err.Error(), "sk-fixture") {
			t.Fatal("wrong authentication allowed or exposed", err)
		}
	}
}

func TestCodexReviewerIsolatedExec(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(home, "codex.exe")
	goal := "  测试订单号：123456789012345678\n~~~go\nexample()\n~~~\n" + strings.Repeat("内容", 500) + " \n"
	var dir string
	var calls int
	v, err := reviewWithProvider(context.Background(), ReviewInput{Goal: goal, Summary: "token=sample-hidden"}, func(ctx context.Context, msgs reviewerMessages) ([]byte, error) {
		return runCodexReview(ctx, exe, home, msgs, func(_ context.Context, s process.Spec) (process.Result, error) {
			calls++
			if s.Env["CODEX_HOME"] != home || s.Executable != exe || !slices.Contains(s.RemoveEnv, "CODEX_API_KEY") || !slices.Contains(s.RemoveEnv, "OPENAI_API_KEY") || !slices.Contains(s.RemoveEnv, "OPENAI_BASE_URL") {
				t.Fatal("unsafe CLI profile")
			}
			if calls == 1 {
				dir = s.Directory
				return process.Result{Stderr: "Logged in using ChatGPT\r\n"}, nil
			}
			args := strings.Join(s.Arguments, " ")
			for _, flag := range []string{"exec --ephemeral", "--ignore-user-config", "--disable hooks", "--sandbox read-only", "--disable shell_tool", "--disable multi_agent_v2", `forced_login_method="chatgpt"`, `model_provider="openai"`} {
				if !strings.Contains(args, flag) {
					t.Fatal("missing flag", flag)
				}
			}
			data, err := os.ReadFile(filepath.Join(dir, "verdict.json"))
			if err != nil || !json.Valid(data) || s.Directory != dir || strings.Contains(args, "12345678") || !strings.HasSuffix(string(s.Stdin), msgs.Input) {
				t.Fatal("schema or input handling")
			}
			var payload reviewerPayload
			if json.Unmarshal([]byte(msgs.Input), &payload) != nil || payload.Goal != goal || strings.Contains(payload.Summary, "sample-hidden") {
				t.Fatal("incorrect reviewer data")
			}
			return process.Result{Stdout: syntheticReviewAnswer}, nil
		})
	})
	if err != nil || v.Decision != "continue" || calls != 2 {
		t.Fatal(err, v.Decision)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("left review directory behind")
	}
}

func TestLiveCodexSubscriptionReview(t *testing.T) {
	if os.Getenv("SILVERWING_TEST_CODEX_REVIEW") != "1" {
		t.Skip("requires a signed-in desktop ChatGPT account")
	}
	v, err := ReviewCodex(context.Background(), ReviewInput{Goal: "计算 2 加 3 的结果，只需给出数字。", Summary: "5", Trigger: "stop"})
	if err != nil || v.Decision != "complete" {
		t.Fatal(err, v.Decision)
	}
}

func TestLiveCodexSubscriptionStopLoop(t *testing.T) {
	if os.Getenv("SILVERWING_TEST_CODEX_REVIEW") != "1" {
		t.Skip("requires a signed-in desktop ChatGPT account")
	}
	loop := testLoop(t, nil)
	submit := func(kind, prompt, summary string, continued bool) string {
		e := eventFor(loop, kind)
		e.Prompt, e.Summary, e.Continued = prompt, summary, continued
		data, _ := json.Marshal(e)
		return HookClient(loop.opts.CodexHome, strings.NewReader(string(data)))
	}
	submit("UserPromptSubmit", "请完成两道计算题，分别给出 2 加 3 和 6 加 7 的结果。", "", false)
	answer := submit("Stop", "", "第一题等于 5，第二题尚未计算。", false)
	var reply struct {
		Decision string
		Reason   string
	}
	if json.Unmarshal([]byte(answer), &reply) != nil || reply.Decision != "block" || !strings.HasPrefix(reply.Reason, suggestionPrefix) {
		t.Fatal("missing actionable review in synthetic Stop hook")
	}
	if submit("Stop", "", "第一题等于 5，第二题等于 13。", true) != "{}" {
		t.Fatal("completed answer should be released")
	}
	if records := loop.Records("task-1"); len(records) != 1 || records[0].Status != "已达标" {
		t.Fatal("final verdict not verified")
	}
}
