package supervision

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"silverwing-go/internal/codexdesktop"
	"silverwing-go/internal/process"
)

var errCodexLogin = fmt.Errorf("%w，请使用 ChatGPT 登录 Codex", ErrUnavailable)

const codexVerdictSchema = `{
  "type": "object", "additionalProperties": false,
  "properties": {
    "decision": {"type": "string", "enum": ["complete","continue","wait","ask"]},
    "gap": {"type":"string"}, "next": {"type":"string"},
    "verify": {"type":"string"}, "stop": {"type":"string"},
    "progress": {"type":"boolean"}
  },
  "required":["decision","gap","next","verify","stop","progress"]
}`

// ReviewCodex deliberately uses the Desktop bundle and its ChatGPT profile.
// PATH and the user's general CLI setting can point to an API-key wrapper.
func ReviewCodex(ctx context.Context, input ReviewInput) (Verdict, error) {
	return reviewWithProvider(ctx, input, func(ctx context.Context, messages reviewerMessages) ([]byte, error) {
		exe, err := codexdesktop.BundledCLI(ctx)
		if err != nil {
			return nil, ErrUnavailable
		}
		return runCodexReview(ctx, exe, DesktopHome(), messages, process.NewRunner().Run)
	})
}

func runCodexReview(ctx context.Context, exe, home string, messages reviewerMessages, run func(context.Context, process.Spec) (process.Result, error)) ([]byte, error) {
	if !filepath.IsAbs(home) || !filepath.IsAbs(exe) {
		return nil, ErrUnavailable
	}
	dir, err := os.MkdirTemp("", "silverwing-codex-review-")
	if err != nil {
		return nil, errReviewerRequest
	}
	defer os.RemoveAll(dir)
	spec := process.Spec{
		Executable: exe, Directory: dir,
		Env: map[string]string{"CODEX_HOME": home, "OTEL_SDK_DISABLED": "true"},
		RemoveEnv: []string{
			"CODEX_API_KEY", "OPENAI_API_KEY", "CODEX_ACCESS_TOKEN", "OPENAI_BASE_URL", "OPENAI_ORG_ID", "OPENAI_PROJECT_ID",
			"CODEX_APP_SERVER_WS_URL", "CODEX_APP_SERVER_FORCE_CLI", "CODEX_CLI_PATH", "CODEX_SQLITE_HOME",
			"CODEX_THREAD_ID", "CODEX_SESSION_ID", "CODEX_INTERNAL_ORIGINATOR_OVERRIDE", "__COMPAT_LAYER", "DEEPSEEK_API_KEY",
		},
		Arguments: []string{"login", "status"}, Timeout: 4 * time.Second,
		MaxStdoutBytes: 4096, MaxStderrBytes: 4096, KillOnOutputLimit: true,
	}
	// Never include login diagnostics, which can contain key fragments, in UI or logs.
	status, err := run(ctx, spec)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || !status.Successful() || status.StderrTruncated || status.StdoutTruncated ||
		strings.TrimSpace(status.Stderr+"\n"+status.Stdout) != "Logged in using ChatGPT" {
		return nil, errCodexLogin
	}
	schema := filepath.Join(dir, "verdict.json")
	if os.WriteFile(schema, []byte(codexVerdictSchema), 0600) != nil {
		return nil, errReviewerRequest
	}
	spec.Arguments = []string{
		"exec", "--ephemeral", "--ignore-user-config", "--skip-git-repo-check", "--sandbox", "read-only", "--no-subagents",
		"--disable", "hooks", "--disable", "plugins", "--disable", "apps", "--disable", "memories",
		"--disable", "shell_tool", "--disable", "unified_exec", "--disable", "multi_agent_v2",
		"-c", `forced_login_method="chatgpt"`, "-c", `model_provider="openai"`,
		"-c", `approval_policy="never"`, "-c", "project_doc_max_bytes=0", "-c", `web_search="disabled"`,
		"--model", "gpt-6-luna", "-c", `model_reasoning_effort="low"`,
		"--output-schema", schema, "--color", "never", "-",
	}
	spec.Stdin = []byte(messages.System + "\n禁止调用工具、读取本机文件或执行任务。只审查下列 JSON 中的内容。\n" + messages.Input)
	spec.Timeout = reviewerTimeout
	spec.MaxStdoutBytes = reviewerResponseLimit
	// CLI may echo its stdin to stderr. Discard all diagnostics, even on failure.
	spec.MaxStderrBytes = len(spec.Stdin) + (64 << 10)
	result, err := run(ctx, spec)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || !result.Successful() || result.StdoutTruncated || result.StderrTruncated {
		return nil, errReviewerRequest
	}
	return []byte(result.Stdout), nil
}
