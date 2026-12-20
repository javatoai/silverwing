# 任务进展与 Worktree

在任务目录或其 Worktree 中执行。其他目录加 `--task "任务目录名"`，自定义数据目录再加 `--conf-dir "目录"`。任务、需求或分支对不上时先查明原因。

## 任务进展

先读根目录 `AGENTS.md` 及适用规则。新会话、接手任务或上下文压缩后先核对任务和摘要。

```powershell
sw task current --json
sw task progress show --json
```

需要确认历史口径时先按关键词、记录类型或日期检索。默认查当前有效版本，按记录时间倒序，关键词按字面匹配且忽略大小写。日期按本机时间计算并包含首尾两天。默认返回 10 条，长内容展示命中片段。收到 `next_offset` 后可把该值传给 `--offset` 查下一页。

```powershell
sw task progress search "退款" --type decision --limit 5 --json
sw task progress search --type delivery --json
sw task progress search --type discussion --since 2026-12-01 --until 2026-12-14 --json
sw task progress search --id "<记录ID>" --json
```

按 ID 查询会显示单条全文。查到 `superseded_by` 时，沿该 ID 核对最新版本。审计历史才用 `--include-superseded` 或 `sw task progress show --full --json`。引用结论前核对任务、时间、来源和用户最新确认。

Silverwing 对自己确认的操作生成交付记录。独立的 `genbu` 和 `dragon` 执行结果不会自动写回本任务，核实后按需追加事实和回执链接。先查 `--type delivery`，已经记录的工作区添加、测试或生产 Tag 推送、UAT 发布提交和青龙回执无需手工重复追加。提交成功后仍要另查实际版本、就绪情况或审批结果。只读查询、预检和无法定位任务的操作不会写进展。

只用 CLI 维护进展。关键变化发生时更新有变化的字段，不重复记流水账。区分已核实事实与待确认判断。保留原文，按用户明确要求脱敏。群聊只记相关结论。以下命令按实际事件选用，示例不代表任务事实。

更新摘要要带上刚才 `show --json` 返回的 `data.revision`，首次为 `0`。版本冲突时重读，对照最新口径，保留其他会话的修改，再决定是否更新。不要只替换版本号重试。事实、卡点等追加操作独立写入，无需版本号。

```powershell
sw task progress update --if-revision "<读取到的版本>" --stage "开发" --summary "已确认参数范围" --next "补充边界测试"
sw task progress log --text "已复现空值异常" --source "UAT 日志、时间范围和请求标识"
sw task progress plan add --title "补充边界测试" --text "覆盖空值和重复请求" --json
sw task progress plan list --json
sw task progress plan done --id "<计划ID>" --detail "已补单测"
sw task progress decision add --title "空值沿用原行为" --text "保留现有空值处理，确保旧版兼容" --source "已确认的需求评论链接"
sw task progress conclusion add --title "全量观察正常，查费待外部验证" --text "全量观察结束，未发现新增异常。外部请求尚无样本。"
sw task progress discussion add --speaker "<发言人>" --time "<消息时间>" --text "<结论和确认状态>" --link "<原消息链接>"
sw task progress blocker add --title "缺少联调数据" --text "等待可用的联调数据" --json
sw task progress blocker list --json
sw task progress blocker resolve --id "<卡点ID>" --detail "已收到联调样例"
sw task progress verify add --result "通过" --detail "单元测试通过，未做 UAT 实测"
sw task progress correct --id "<当前记录ID>" --text "修正后的完整口径" --source "最新确认依据"
```

- `--title` 写一句不超过 42 字的短主题，保留限制条件，证据和日志放在详情。确认实际事件时间才加 `--occurred-at "YYYY-MM-DD HH:mm:ss"`，否则省略。只有已确认的决策、最终结论或影响后续行动的结果才进关键进展。重要验证在同一条 `verify add` 加 `--conclusion --title "<主题>"` 即可，常规观察不要重复写成结论。
- 写入可加 `--request-id "<本次操作的唯一标识>"`。重试时复用同一标识和内容，新操作使用新标识。默认 5 分钟内重复提交的同一记录会复用原 ID，`duplicate=true` 时无需再写。Windows 仅在成功新增待办或卡点时提醒。
- `correct` 适用于事实、决策、群聊结论和验证。修正验证时可带 `--result`。新记录的 `supersedes` 指向原文。新证据或新一轮验证可直接追加。现状、阶段和下一步用 `update`，没有后续步骤时用 `--clear-next`。
- 完成计划或解决卡点时用对应记录的 `id`。写入失败先复查进展和错误信息，勿直接改文件。`storage=local` 表示原文保存在任务根目录的 `process.json`，本机另存主题索引。用 `sw task progress export` 输出完整 Markdown 到终端。

## 工作区

```powershell
sw worktree doctor --json
sw worktree doctor --service "<服务ID>:<模块ID>" --changes --json
sw task services --json
```

- 改代码前运行 `doctor`。只在任务说明列出、路径与分支已核对且 `diagnosis.can_edit=true` 的工作区改动。先查差异，保留已有修改。命令成功仅表示检查完成，每个模块分别判断。
- `--changes` 只列出所选工作区的相对路径和状态，按需再看对应文件的 diff。检查成功且 `changes` 为空数组才表示未发现改动。检查失败或没有该字段时不能据此判断干净。
- 不可改时查看 `diagnosis.issue` 和 `diagnosis.advice`。有 `diagnosis.conflicts` 时先核对冲突文件和进行中的 Git 操作，不擅自重置或中止。只看关联关系用 `sw worktree list --json`，只读 Git 状态用 `sw worktree status --json`。领先或落后数量以本地跟踪引用为准。
### 申请并等待缺失的工作区

只读调查可以直接查看关联代码。确需修改时，说明缺少的模块和原因，按 `sw task services --json` 的结果处理。

- `data.worktree_auto_approve` 为 false 或缺失时，提前提醒用户在 Silverwing 的通知或「任务分支」中点击「查看申请」确认。
- `data.worktree_auto_approve` 为 true 时，sw 在本机后台创建，桌面可关闭。只有 `data.worktree_auto_reuse` 同时为 true 时才自动复用可用的同名分支。需要人工确认时，提示用户查看原申请，不另建分支或更改设置。

两种模式使用相同命令，多个目标可重复传 `--service`。

```powershell
sw worktree request --service "<服务ID>:<模块ID>" --reason "<必须改动的部分及原因>" --wait --json
```

默认等待 10 分钟。需要更久时加 `--timeout 30m`，命令执行器也要留足时间。关闭表单会保留申请。不传 `--wait` 时命令立即返回，不能据此修改代码。用 `sw worktree list --json` 查看 `data.pending`。`automatic=true` 表示正在自动创建，`review_reason` 说明转人工的原因。

逐项读 `data.results`，包括退出码为 1 时已成功的部分。全部就绪时退出码为 0。

- `ready` 且 `can_edit=true` 时，核对实际 `branch` 和绝对路径 `path`。重新读取任务 `AGENTS.md`、新增工作区的项目规则和目标目录适用的说明，再继续该模块的工作，无需等待用户回复。
- `timeout` 或 `cancelled` 时，先用 `sw worktree list --json` 核对申请编号。若已添加，运行 `sw worktree doctor --json` 核实。还在等待时可用相同目标加 `--wait --json` 继续等待，沿用待处理编号。
- `rejected` 表示用户拒绝，停止对应服务的修改，不自动重提。`invalidated` 时重新核对任务身份和范围。`failed` 时说明具体原因，通过 Silverwing 修复。不要自行切分支、创建工作区或改任务清单。
