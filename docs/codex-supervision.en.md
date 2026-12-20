# Independent Codex supervision

[Back to the README](../README.en.md) · [简体中文](codex-supervision.md)

This guide covers `master`. Version v0.0.32 predates supervision. Follow the [Windows build instructions](RELEASE.md#build-on-windows) to create a portable build.

Supervision is off by default. Upgrades keep your preference. If you have never selected a reviewer, Silverwing uses Codex CLI with your subscription. With supervision off, Silverwing registers no supervision hooks, starts no review timers, collects no review input, makes no reviewer calls and sends no suggestions.

## Turn supervision on or off

1. Extract the entire portable package to a permanent directory and open Silverwing. Go to **Settings → Tasks & Workspaces → Independent Supervision (设置 → 任务与工作区 → 独立监督)**, or search Settings for `Loop`.
2. Choose a **Reviewer (审查模型)** and enable **Automatic review and continuation (自动审查并续做)**. Silverwing merges five event hooks into the current Windows user’s `.codex/hooks.json`. In Codex **Settings → Hooks**, check the executable path and trust the hooks when prompted. Untrusted hooks will not run. Check the path again if you move Silverwing.
3. On Windows, look at **Instant Wake (即时唤醒)**. If Codex isn’t running, select **Start Codex (启动 Codex)**. If you launched it normally, finish any work in progress, then select **Restart Codex (重启 Codex)** and confirm. Wait for **Connected (已连接)**. While supervision is on, starting or restarting Codex from the Silverwing sidebar also enables Instant Wake.
4. Start a new turn in a managed task’s Codex chat. Under **Codex configuration → Sessions (Codex 配置 → 会话)** you can see the latest review, return to the original chat or turn off **Supervise this task (监督此任务)** without affecting other tasks.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/readme-supervision-settings-dark.png">
  <img src="assets/readme-supervision-settings-light.png" width="620" alt="Windows supervision settings with automatic review enabled before Codex starts">
</picture>

The example shows a disconnected session with the proxy off. **Use proxy (用代理启动)** defaults to on. Disable it before launch if you don’t run the corresponding local proxy.

Turning off the main switch stops supervision and removes the hooks Silverwing added. Closing the main window stops timers, reviews and suggestions but keeps your preference. Minimizing the window keeps supervision running. Neither action cancels work Codex has already started.

## Read a review

Suppose you ask Codex to fix session expiry and run a regression test. Codex reports a code change. The reviewer flags the missing test result. This example uses a simulated reviewer response in a desktop UI test.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/readme-supervision-review-dark.png">
  <img src="assets/readme-supervision-review-light.png" width="640" alt="A review asks for the session renewal test to verify that the user stays signed in after expiry">
</picture>

**Suggestion returned, execution unverified (建议已返回，待核实执行)** means the suggestion went back to the original turn. Select **Open original chat (打开原聊天)** to check whether Codex ran the regression test and whether the result demonstrates automatic renewal after expiry.

## Instant Wake on Windows

**Check connection (检查连接)** detects the desktop app again, performs a handshake with the local Instant Wake service and verifies the Codex home directory. It does not read chats, send prompts, call a model or restart Codex. A successful check confirms the connection. Silverwing still verifies the task and turn before each follow-up.

When Codex is launched normally on Windows, a service that owns standard input and output may be handling the conversation. A control socket can remain on disk without a listener. Review before completion still works in that situation. A suggestion may have to wait for an outstanding model request to return.

Instant Wake creates a dedicated local connection for the current desktop session. Silverwing and the desktop app connect to the same bundled Codex service. The connection uses Windows named pipes and local Unix domain sockets. It checks the user, Windows session, process path and package identity. It opens no TCP listener and leaves the system environment, installed files and login credentials untouched.

**Use proxy (用代理启动)** defaults to on, including for upgrades that have no saved preference. Settings and the sidebar share this switch. Silverwing first checks `http://127.0.0.1:7897`. When it is reachable, Codex and its local service use this proxy, bypassing it for loopback requests. Before restarting, Silverwing checks the port and verifies the process you confirmed. If the port is unreachable, it leaves the existing process running. Start your proxy or disable this option and try again.

With the switch off, Instant Wake still works. The new process receives no explicit proxy and inherits no proxy environment variables. Silverwing saves the choice immediately and applies it on the next Instant Wake start or restart. It leaves the current session, normal launches and system proxy settings alone. Turning off supervision restores the sidebar’s usual network proxy settings. **Stop Codex (停止 Codex)** only closes Codex.

After Silverwing exits, the helper can only relay local traffic for the running Codex session. It cannot review tasks or generate suggestions. It exits with Codex. To use Instant Wake again, launch Codex from the Silverwing sidebar or the supervision settings. Switching tasks or starting a new chat during that session requires no additional launch. If an update breaks the connection or a desktop-only plugin is missing, quit Codex and open it normally from Windows.

## When Silverwing suggests more work

- Only main conversations for the current account that are explicitly linked to a task or belong to its registered project are eligible. A matching directory alone is insufficient. Archived chats, subagents and temporary chats are excluded.
- When a complex task is about to finish, the reviewer compares the goal, proposed response and execution evidence. If evidence is missing and the next step is already authorized, the `Stop` hook returns a suggestion to the same turn. Codex must recheck authorization, prior actions and stopping conditions.
- After 10 minutes without meaningful progress, Silverwing attempts a review. It holds off while a tool runs, while awaiting approval or a user decision, or when the user has paused the task. It checks the account, directory, conversation, active turn and waiting state before using [turn/steer](https://learn.chatgpt.com/docs/app-server#steer-an-active-turn) to reach the original turn. A stalled model request need not return first. If ownership or the turn changes, the suggestion is discarded. An uncertain delivery is never retried. Silverwing leaves queued user messages intact, does not interrupt the task and does not open a new conversation. It cannot wake a crashed or completely unresponsive Codex service.
- Two consecutive follow-up attempts that actually run without progress stop automatic prompting and trigger an alert. Progress resets the counter. There is no overall turn limit. Repeated advice or a lack of actionable next steps stops prompting earlier. A transient failure gets at most one retry within the 30-second review budget. If that fails, the status is **Not reviewed (未审查)** and the turn may finish normally.
- Suggestions do not grant permissions. Production writes, financial operations and sending messages still require user authorization.

## Reviewers

**Codex CLI (subscription)** uses the CLI bundled with Codex Desktop and the current user’s ChatGPT sign-in. This is independent of the general command path under **Command line & accounts (命令行与账号) → Codex**. Each review checks the sign-in method and runs in a temporary read-only session with hooks disabled. If Silverwing cannot verify a ChatGPT sign-in, it skips the review without falling back to an API key or DeepSeek. Your ChatGPT account determines usage limits and overage settings.

**DeepSeek** can use the local Harness or `DEEPSEEK_API_KEY` from the environment in which Silverwing started. Under **Settings → Command line & accounts → DeepSeek (设置 → 命令行与账号 → DeepSeek)**, check the Harness version and login or detect the environment variable. **Check again (重新检测)** checks local configuration only and cannot verify the remote quota. Select DeepSeek in the supervision settings. Choosing a reviewer does not enable supervision. Silverwing tries the local Harness first and uses the existing environment variable only if that route is unavailable. Silverwing does not store the key.

## Data and recovery

During a review, the selected model receives the **original user goal for the current turn** of a managed task. Identifiers, paths, code blocks, line breaks and any sensitive text in that goal are preserved. Constraints, the response summary, tool outcome categories and the previous suggestion are length-limited and redacted. The full conversation and raw tool output are excluded. Disable supervision before starting any task that must not be sent for review.

On a normal close, Windows uses the current user’s DPAPI protection to save essential in-progress state. After a restart, recovery requires a record less than 24 hours old and a new event for the same turn. Silverwing verifies ownership again before sending a suggestion. Recovery files exclude pending suggestions and suggestions whose delivery was uncertain.
