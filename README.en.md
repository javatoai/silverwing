<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme-brand-dark.png">
    <img src="docs/assets/readme-brand-light.png" width="640" alt="Silverwing">
  </picture>
</h1>

<p align="center">
  <strong>Before Codex finishes, verify the work.</strong><br>
  <sub>Silverwing combines a multi-repository task workspace with a <a href="docs/codex-supervision.en.md">supervision console for Codex agents</a>.</sub>
</p>

<p align="center">
  <a href="https://awesomemygo.dev/apps/silverwing"><img src="https://awesomemygo.dev/badge.svg" height="20" alt="Listed on Awesome MyGo"></a>
  <a href="https://github.com/javatoai/silverwing/releases/latest"><img src="https://img.shields.io/github/v/release/javatoai/silverwing?style=flat&amp;color=2863cc" height="20" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-24744d" height="20" alt="MIT license"></a>
</p>

<p align="center">
  <a href="https://github.com/javatoai/silverwing/releases"><strong>Download</strong></a> ·
  <a href="#independent-codex-supervision">Supervision</a> ·
  <a href="#tour">Tour</a> ·
  <a href="#get-started">Setup</a> ·
  <a href="README.md">简体中文</a>
</p>

> **Version note**  [v0.0.32](https://github.com/javatoai/silverwing/releases/tag/v0.0.32) predates supervision. To try it, [build the Windows portable app](docs/RELEASE.md#build-on-windows) from `master`.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme-banner-dark.png">
    <img src="docs/assets/readme-banner-light.png" width="1280" alt="A sign-in task across multiple repositories with a review asking for a session renewal test">
  </picture>
  <br><sub>Sample task · Unified sign-in · <a href="docs/assets/readme-supervision-review-light.png">View the review at full size</a></sub>
</p>

## Features

### Independent Codex supervision

You ask Codex to fix session expiry and run a regression test. Its final response describes the code change but gives no test result. If the reviewer spots that gap, Silverwing automatically sends a suggestion back to **the same turn in the original conversation**.

> Run the session renewal test and confirm the user stays signed in after expiry.

```mermaid
flowchart TD
    A["Complex task ending"] --> R("Check evidence against the goal")
    B["No progress for 10 min"] --> R
    R -->|Done or awaiting input| N["No follow-up"]
    R -->|Authorized follow-up| S["Suggest a step in the same turn"]
    S -->|Progress| P["Reset count"]
    S -->|Two tries without progress| H["Stop prompting and alert"]
```

- **Supervision is off by default.** The default reviewer is Codex CLI with your subscription. You can also choose DeepSeek. Before a complex task ends, the reviewer checks the response and execution evidence against your goal. Silverwing only suggests steps you have authorized. Suggestions grant no additional permissions.
- **After 10 minutes without meaningful progress**, Silverwing also attempts a review. With Instant Wake connected on Windows, it verifies the task, conversation and active turn before trying to wake that turn automatically with an actionable suggestion. It holds off while tools run, the task is paused or Codex awaits approval or a user decision.
- **Two consecutive attempts without progress** stop automatic follow-ups and trigger an alert. Only attempts that actually run count. Progress resets the counter.

[Enable supervision](#enable-supervision) · [Review scope, models and data](docs/codex-supervision.en.md)

### Multi-repository task workspace

One sign-in change can span an API, a gateway and a web app. Group them in one task, choose a Git worktree or an independent clone for each module, and see branches, local changes and commit history together.

- **Git review** lets you compare a branch with the main branch, inspect uncommitted changes or select a commit range. Click a changed file for a side-by-side diff.
- **Task context** combines global, project group and task instructions in `AGENTS.md`. Launch Codex, Cursor or an IDE from a task, or link an existing Codex session and return directly to it.
- **Worktree requests** can require approval each time or use automatic approval. In automatic mode, `sw` can create workspaces from task settings while the desktop app is closed. Reusing an available branch with the same name is a separate option.

### Task progress and AI collaboration

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme-progress-dark.png">
    <img src="docs/assets/readme-progress-light.png" width="1100" alt="Example overview with three blockers and three to-dos across six tasks">
  </picture>
</p>

- **Progress overview** collects blockers and to-dos across tasks. Orange cards have blockers. Purple cards have only to-dos. An orange card keeps its purple marker when both are present.
- **Task progress** highlights open items, decisions and important conclusions. Expand a short subject to read the evidence. Search includes all entries and their details.
- **The `sw` CLI** lets agents record progress and request workspaces. Run `sw task progress show --json` in a task directory to check its status. Windows can notify you when `sw` successfully adds a blocker or to-do.

### More features

- **Task materials** support Markdown, PDFs, images, tables and diagrams. Search, pin or archive tasks without losing their workspaces.
- **Skills and developer tools** include installing and updating Skills from Git, formatting JSON, comparing text, converting timestamps, working with Base64 and QR codes, and checking local ports.
- **The native desktop app** uses Go and [MyGO](https://github.com/egoist/mygo) and offers light, classic white and dark themes. It runs without a WebView, Electron or a JVM.

## Tour

<table>
  <tr>
    <td width="50%" valign="top"><strong>Supervision settings</strong><br>
      Choose a reviewer and check Instant Wake on Windows.<br><br>
      <a href="docs/assets/readme-supervision-settings-light.png"><img src="docs/assets/readme-supervision-settings-light.png" alt="Reviewer, proxy and Start Codex controls"></a></td>
    <td width="50%" valign="top"><strong>Review results</strong><br>
      See the missing evidence and return to the original chat.<br><br>
      <a href="docs/assets/readme-supervision-review-light.png"><img src="docs/assets/readme-supervision-review-light.png" alt="A suggestion to test session renewal, with verification still pending"></a></td>
  </tr>
  <tr>
    <td valign="top"><strong>Repositories and services</strong><br>
      Organize local repositories and service modules by project group.<br><br>
      <a href="docs/assets/readme-repositories.png"><img src="docs/assets/readme-repositories.png" alt="Local repositories and service groups in Silverwing"></a></td>
    <td valign="top"><strong>Git review</strong><br>
      Explore changed files and read old and new code side by side.<br><br>
      <a href="docs/assets/readme-git-review.png"><img src="docs/assets/readme-git-review.png" alt="A changed-file tree and side-by-side Git diff with highlighted edits"></a></td>
  </tr>
  <tr>
    <td valign="top"><strong>Task materials</strong><br>
      Keep design notes, reference documents and implementation context beside the task.<br><br>
      <a href="docs/assets/readme-materials.png"><img src="docs/assets/readme-materials.png" alt="A task file tree and native Markdown reader with a table and code block"></a></td>
    <td valign="top"><strong>Developer tools</strong><br>
      Work with JSON, timestamps and text comparisons inside the same desktop app.<br><br>
      <a href="docs/assets/readme-developer-tools.png"><img src="docs/assets/readme-developer-tools.png" alt="Silverwing JSON tool with syntax highlighting, line numbers and folding"></a></td>
  </tr>
</table>

<sub>Windows screenshots use sample tasks and a simulated reviewer response. The application interface is currently in Chinese.</sub>

## Get started

### Get the app

| Platform | [Released packages](https://github.com/javatoai/silverwing/releases) | Build from `master` |
| --- | --- | --- |
| Windows x64 | Setup EXE, MSI or portable ZIP | [Build the portable app](docs/RELEASE.md#build-on-windows) |
| macOS Apple silicon | DMG | [Build the app and DMG](docs/RELEASE.md#build-on-macos) |

On Windows, extract the entire portable ZIP to a permanent folder, keep `resources` in place and run `silverwing/silverwing.exe`. The macOS app is ad-hoc signed and has not been notarized by Apple, so macOS may block the first launch. Packages for Intel Macs, Windows ARM and Linux are currently unavailable. [Installation and upgrades](docs/tasks.en.md#install-and-upgrade)

### Create your first task

1. Use the setup wizard to confirm the task root, check Git, add local repositories and optionally install `sw`. Reopen it under **Settings → About → Setup wizard (设置 → 关于 → 安装引导)**.
2. Click **＋** beside search in **Tasks (任务)** and enter a name. Add services and modules and choose a workspace strategy when you need to change code.
3. Open the task in your installed IDE or Codex. With Meegle connected, you can also create a task directly from **Requirements (需求)**.

### Enable supervision

1. Under **Settings → Tasks & Workspaces → Independent Supervision (设置 → 任务与工作区 → 独立监督)**, choose a reviewer and enable **自动审查并续做**.
2. In Codex **Settings → Hooks**, verify the program path and trust Silverwing. Reviews send the current turn’s original goal and necessary evidence to the selected model.
3. For Instant Wake on Windows, turn off **Use proxy (用代理启动)** if you don’t use the local proxy. Start or restart Codex from Silverwing and check that **Instant Wake (即时唤醒)** shows **Connected (已连接)**.
4. Start a new turn in a managed task’s main chat. Open **Codex configuration → Sessions (Codex 配置 → 会话)** to see the latest review or disable supervision for that task.

## Optional integrations

| Integration | Use | Setup |
| --- | --- | --- |
| Codex / Cursor | Open task workspaces and optionally supervise Codex | Install the tools separately. Codex CLI reviews use the desktop app’s ChatGPT sign-in |
| DeepSeek | Alternative reviewer | Configure the local Harness or set `DEEPSEEK_API_KEY` before launch |
| Meegle / Lark Project | Read requirements and comments, create tasks | Configure the Meegle CLI and project account |
| Materials Git sync | Schedule commits, pulls and pushes for task materials | Configure the materials repository and select an existing remote branch |
| Genbu / Dragon | Track Tag builds and UAT status, submit QA approvals | Configure the shared account and check connections under **Settings → Genbu设置** |

## FAQ

**Can I use Silverwing without Codex or Meegle?** Yes. Create a local task, review changes, read materials or use the developer tools. Git workspaces require a local Git installation.

**Why didn’t Codex wake up after 10 minutes?** Check that Silverwing is still running and Instant Wake is connected. Minimizing the window keeps supervision active. Silverwing cannot force a continuation when approval is pending, the turn has changed or the Codex service has stopped responding.

**Is task progress uploaded with materials?** Silverwing stores progress in `process.json` at the task root and excludes it from materials Git sync. Archiving keeps progress. Deleting the entire task directory also removes the local files inside it.

## Documentation

[Supervision guide](docs/codex-supervision.en.md) ([中文原文](docs/codex-supervision.md)) · [Tasks and workspaces](docs/tasks.en.md) · [User and developer knowledge base (Chinese)](doc/Index.md) · [Architecture (Chinese)](docs/ARCHITECTURE.md) · [Native media](docs/NATIVE-MEDIA.md)

## License

Silverwing uses the [MIT License](LICENSE). Third-party dependencies retain their own licenses and copyright notices.
