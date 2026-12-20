# Tasks and workspaces

[Back to the README](../README.en.md) · [中文使用指南](../doc/日常使用/06-任务与工作区管理.md)

## Install and upgrade

Check [GitHub Releases](https://github.com/javatoai/silverwing/releases) for available packages. This guide covers `master`. If **Independent Supervision (独立监督)** is missing, check the version in **Settings → About (设置 → 关于)**. Version v0.0.32 predates this feature. [Build the portable app on Windows](RELEASE.md#build-on-windows) from `master` and follow the [supervision guide](codex-supervision.en.md).

- **Windows x64** supports Setup EXE, MSI and portable ZIP. For the ZIP, extract the whole folder to a permanent location and keep `resources` beside `silverwing.exe`.
- **Apple silicon** uses a DMG. Copy the entire application to Applications. The app has an ad-hoc signature without Developer ID signing or Apple notarization. If macOS blocks it, verify the source before using Privacy & Security to allow it.
- **Manual upgrades** should use the same package type. Keep your task data, close Silverwing, install the new build and verify its version and task paths. If you move the executable, recheck the Silverwing hook paths in Codex.
- **First run** lets you choose a task root, check Git, add repositories and optionally install `sw`. To reopen the wizard, use **设置 → 关于 → 安装引导**. To install the CLI later, use **设置 → Silverwing CLI**.

## Create a task

Select **＋** beside the search field in **Tasks (任务)**. A name is sufficient for investigation, notes or document work. To start from a Meegle requirement, connect the project account, select the item in **Requirements (需求)** and choose **Create task from requirement (基于需求创建任务)**.

For a code change, add repositories under **Services (服务)**, confirm the main branch and choose a workspace strategy for each module. A Git worktree shares the repository’s objects and branches. An independent clone has its own Git repository and tracks a selected remote branch. A task can mix both strategies. Check the actual paths and branches in **Task branches (任务分支)**.

Each task directory contains `silverwing.json` for metadata and a generated `AGENTS.md` for instructions. Progress is stored locally in `process.json` once recorded. View it read-only in **Task files (任务文件)** and use `sw task progress` for updates.

Tasks created without a requirement keep documents in `.workspace/materials/docs` and temporary files in `.workspace/materials/temp`. Both locations stay outside requirement materials Git sync. Use **Link requirement (关联需求)** from the task context menu or **Requirement details (需求详情)** later. Linking preserves the existing documents, notes and workspaces in place.

## Find and switch tasks

Search by task name, requirement ID, loaded requirement title, link, project group, branch or service. Search ignores letter case and requires every space-separated term to match. Active and archived lists remember their own search and scroll position for the current session. Pinning survives restarts. Pinned matches appear once, above other matches.

| Focus | Keys | Action |
| --- | --- | --- |
| Search field | `↑` / `↓` | Focus the last / first visible task |
| Search field | `Enter` / `Esc` | Open the first match / clear the query |
| Task list | `↑` / `↓`, `Home` / `End` | Move between tasks or go to the first / last task |
| Task list | `Enter` or `Space` | Open the focused task |
| Task list | `Esc` | Return to search |

Right-clicking or pinning a task keeps the current selection. Context actions target the row you clicked. Depending on the task and tools, you can open Codex, merge main branches in a batch, open materials, archive, restore or delete. New tasks appear in view automatically.

## Review worktree requests

Under **设置 → 任务与工作区 → 创建与命名 → AI 申请 Worktree**, the default is **Confirm every time (每次确认)**. The task row and **Task branches (任务分支)** show pending requests even after the notification disappears.

**Auto-approve (自动批准)** lets `sw worktree request` handle new requests using the task configuration while Silverwing is closed. **Automatically reuse a matching branch (自动复用同名分支)** is a separate choice for available local or remote branches. Changing modes does not approve pending requests. Tasks without a default branch require manual review.

## Check progress and return to Codex

Run these read-only commands from the task directory or one of its worktrees.

```sh
sw task current --json
sw task progress show --json
sw task progress search "session" --json
```

**Progress overview (进展总览)** shows open blockers and to-dos across tasks. **Task progress (任务进展)** shows open items above decisions and important conclusions. Expand a subject for details or search all entries, including collapsed text. On Windows, successfully adding a new to-do or blocker through `sw` can trigger a notification even with Silverwing closed. Windows notification settings still apply.

To check whether a suggested follow-up ran, open **Codex 配置 → 会话**, then **打开原聊天**. [Read a sample review](codex-supervision.en.md#read-a-review).

## Archive or delete

Archiving keeps the task directory, workspaces, materials and progress. Restore a task from **View archive (查看归档)** to return it to the active list. The archive stays open with its filters intact. Deleting the entire task directory also deletes the local materials and progress inside it. Check the paths before confirming permanent deletion.
