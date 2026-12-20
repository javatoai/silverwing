# AGENTS 与任务说明

[返回知识库目录](../Index.md)

Silverwing 在任务根目录生成 `AGENTS.md`，集中说明需求、资料目录、工作区修改范围和共享规则来源。通过任务目录打开外部 Agent 时，可以从这份文件开始了解任务。

## 全局说明与项目资料

在 **设置 → 资料与说明 → 全局说明** 编辑全局 Markdown。页面自动保存，可从更多操作中重新读取、复制说明或显示文件位置。若外部编辑器同时修改了同一文件，按提示接受磁盘版本或确认覆盖。

- **全局说明**适用于当前配置管理的任务。任务 `AGENTS.md` 列出全局说明文件的实际路径。
- **项目资料**在 **设置 → 资料与说明 → 项目资料** 配置。配置后，任务 `AGENTS.md` 会指向对应 Git 仓库中的 `project-materials/AGENTS.md`。项目资料中的规则与用户本地全局规则冲突时，以用户本地全局规则为准。
- 开始任务前，外部 Agent 必须完整阅读任务根目录的 `AGENTS.md` 和适用的规则文件，并按其中的指导开展分析、实现和验证。已打开的会话何时重新读取，由所用 Agent 决定。
- 资料缺失、过期或按优先级处理后仍有歧义时，指出具体文件、待确认事项和影响。等待确认期间，可以核对已有依据和整理方案，待业务口径确认后再开始开发。
- 从任务的实际使用入口验证主流程和关键边界。界面改动核对实际页面，逻辑改动运行相关测试，并在交付时说明验证结果和仍待验证的事项。

可从以下短例子起步，再按团队习惯调整：

```markdown
# 研发协作规则

## 修改范围
- 只修改任务根 `AGENTS.md` 列出的可改 Worktree。
- 其他本地仓库仅用于阅读，不直接修改或提交。
- 不把密钥、令牌或真实用户数据写入代码和说明。

## 验证方式
- 先阅读目标模块现有说明和脚本，再选择相关验证命令。
- 不猜测未记录的启动步骤；无法验证时明确说明原因。

## 交付说明
- 汇报改动文件、验证命令和结果、尚未解决的问题。
- Git 写操作前先检查当前分支和工作区状态。
```

## 任务说明

新建任务、创建预览和重新生成使用同一份任务说明模板。创建任务时，点击 **查看生成说明** 可只读预览根 `AGENTS.md`。创建后，在 **任务文件** 中打开。已有任务可右键点击左侧的任务行，选择 **重新生成任务说明**。

在任务目录和其 Worktree 内运行 `sw task current --json`，能核对当前任务、需求链接和分支。从其他目录运行时加 `--task "任务目录名"`。在独立数据目录中工作时，所有命令使用同一个 `--conf-dir`。

### 任务进展

进展统一通过 `sw task progress` 维护。新会话或上下文压缩后，先用 `show --json` 查看现状，再按需检索。关键进展变化时只更新变动字段，群聊结论附上时间、发言人和原消息链接。本机进展保留原文，按用户明确要求脱敏。

「任务进展」上方只列未解决的卡点和待办。下方默认显示决策、最终结论和影响后续行动的重要结果。「全部记录」保留更新、讨论、常规验证及修正前的原文。搜索会查找全部记录的主题和详情。

`--title` 用一句话写清发生了什么，最多 42 字。保留影响后续行动的限制条件，实例号、日志和验证过程放进详情。有可靠的事件时间时用 `--occurred-at` 传入完整日期和时间。可以用本地时间或带时区的 RFC3339 格式。不确定时省略，界面将使用记录时间。常规验证只记一次，重要验证直接带 `--conclusion`，无需再写一条结论。

「需求」按需求链接汇总未归档任务的未解决卡点和待办。鼠标悬停在列表数量上可看摘要。详情页每类默认列出最近两条的时间和短主题，点右侧箭头展开查看全部事项及详情。时间优先使用事件发生时间，缺失时用记录时间。关联多个任务时会标明来源。「进展总览」导航角标统计所有未归档任务的待办条数。

```powershell
sw task progress show --json
sw task progress search "接口" --type decision --since 2026-12-01 --until 2026-12-14 --json
sw task progress search --id "<记录ID>" --json
sw task progress search --type delivery --json
sw task progress update --if-revision "<读取到的版本>" --summary "已核实接口行为" --stage "开发" --next "补充边界测试"
sw task progress verify add --result "通过" --detail "本机单测覆盖空输入和重复请求"
sw task progress decision add --title "按阶段放量" --text "每阶段确认正常后，才进入下一阶段"
sw task progress log --title "开始全量观察" --occurred-at "2026-12-17 20:23:54" --text "旧版本已停止接收请求"
sw task progress conclusion add --title "全量观察正常，查费仍待外部验证" --text "全量观察期间未发现新增异常，尚无外部调用样本"
sw task progress verify add --conclusion --title "支付回调验签失败，暂停放量" --result "失败" --detail "新版本首笔回调未通过验签"
sw task progress correct --id "<结论记录ID>" --conclusion --title "修正后的短主题" --text "修正后的完整结论" --source "已确认的需求评论"
sw task progress show --full --json
sw task progress --help
```

更新摘要时，将刚才 `show --json` 返回的 `data.revision` 传给 `--if-revision`。首次为 `0`。其他会话已经更新摘要时，旧写入会失败，请重新阅读并合并内容。追加事件不会改变摘要版本。相同 `--request-id` 的原样重试仍可获取原回执。

整理已有历史时，先用 `sw task progress show --full --json` 读取全部原文。将 `data` 中的 `task`、`created_at`、`journal_sha256` 和按记录 ID 索引的 `topics` 保存为一个 JSON 对象。每个主题包含 `title`，可选 `occurred_at`、`highlight`（`decision` 或 `conclusion`）。经核实已被后续口径替代的旧决策可用 `historical: true` 从重点移出。用 `sw task progress organize --file <文件路径>` 导入，已变化的原文须重新核对。仅提供需要整理的 ID 即可。主题保存在当前应用数据目录的 `progress-topics` 中，归档任务也能整理，原文及归档状态保持不变。

检索按本地记录日期过滤，包含起止两天。关键词按字面匹配，忽略英文大小写。默认按时间倒序返回最多 10 条摘要，可用 `--limit` 调整数量，按 `next_offset` 传入 `--offset` 翻页。`--full` 返回完整内容。指定 `--id` 可查看原文和修正关系。

用 `correct` 追加修正进展、决策、讨论或验证，保留原记录。默认摘要和检索只展示有效内容，加 `--include-superseded` 可检索历史版本。写入时可用 `--request-id` 标识同一次操作，重试时沿用原标识和内容。未指定标识时，相同记录默认在 5 分钟内去重。未关闭的同名计划和卡点可直接复用，完成后可重新提出。

Silverwing 将已确认、能归属到任务的操作写入 `delivery`。工作区添加记录分支和基线，测试和生产 Tag 记录推送与提交号。在生产页可查看待补记的批次和原因。修复任务清单后，选择原批次补记进展。生产 Tag 仍须匹配实际合入且归属明确的功能分支。

桌面任务内执行 UAT 发布或青龙提测时，会记录已确认的提交回执。用独立 `genbu` 或 `dragon` 操作后，可在对应任务目录执行以下命令。也可以通过 `--task` 指定任务目录名。

UAT 补记前，运行 `sw tag history --task <任务目录名>`，按服务和已推送的 Tag 找到对应的「操作 ID」。不要填批次号或发布单号。

```text
sw task progress delivery uat --operation <本任务已推送的Tag操作ID> --json
sw task progress delivery uat --operation <本任务已推送的Tag操作ID> --ready --json
sw task progress delivery dragon --approval <青龙审批单ID> --json
```

UAT 命令以任务的 Tag 操作 ID 找到服务和精确 Tag，向 Genbu 核对版本记录及 UAT 流水线的执行状态和时间。`--ready` 还会核对目标 Group、计划副本数与实际就绪的 Pod。可用 `sw tag status --help` 核对 Git 远端查询的参数。

青龙命令从 Silverwing 当前共享账号的提测列表读取审批单，核对所属需求、应用及创建时间。同一需求和应用匹配多个任务时，只有持有原提测回执的任务可以补记。首次核验后，本机保存审批归属摘要，避免同一审批被记到其他任务。连续核对相同状态只记一次，审批退回后再进入相同状态会保留新的记录。

两条补记命令只读取平台并更新本机记录。状态仍未知时先查证，保存进展失败时仅重试补记。

首次写入时在任务根目录创建小写的 `process.json`，与 `silverwing.json` 同级。桌面端、CLI 和自动交付记录共用这一份本机文件，不参与资料 Git 同步。「任务文件」可只读查看原文。「任务资料」不再提供进展预览。`sw task progress export` 将 Markdown 输出到终端，无需额外维护文件。

升级后打开桌面端，会按记录 ID 合并本任务原有的正式资料和 `.workspace/materials/docs` 下的旧进展文件。回读核对成功后，原本机文件和确认未跟踪的旧资料文件移入本机迁移备份。已跟踪的资料文件保留原位。遇到文件损坏、归属不明或记录冲突时，保留原文件并提示。

### Worktree 检查与申请

改代码前运行 `sw worktree doctor --json`，可用 `--service "服务ID:模块ID"` 限定范围。命令只读本地状态，最多并行检查三个工作区，同一次检查复用主仓库身份。加 `--changes` 时，`changes` 提供相对路径和状态，不包含文件内容。检查失败时不把未知当成干净。逐一核对任务范围、路径和分支，仅在 `diagnosis.can_edit=true` 的工作区修改，保留已有改动。检查成功只表示拿到了结果。遇到异常，查看 `diagnosis.issue`、`diagnosis.advice` 和冲突文件 `diagnosis.conflicts`。

`sw worktree list --json` 列出任务工作区和待确认申请。`sw worktree status --json` 查询本地 Git 状态。主仓库和任务外的仓库只读，具体路径由 `sw task services --json` 按需提供。

在 **设置 → 任务与工作区 → 创建与命名 → AI 申请 Worktree** 中选择批准方式。设置适用于当前本机配置下的新申请，已有的待确认申请仍由你处理。

- **每次确认** 是默认方式。Codex 提交前提醒你在 Silverwing 确认。同批申请合并提醒，点击 **查看申请** 核对模块、分支和基线，也可从 **任务分支** 打开。关闭表单保留申请，**忽略申请** 拒绝该项。
- **自动批准** 由 sw 按任务分支和模块配置在本机创建工作区，桌面可关闭。**自动复用同名分支** 默认关闭，遇到同名分支转人工确认。开启后可复用未被占用的本地或远端同名分支。已在其他工作区检出的分支仍需手动改选。

缺少必须修改的工作区时，Codex 先用 `sw task services --json` 读取 `data.worktree_auto_approve` 和 `data.worktree_auto_reuse`。两种方式均运行 `sw worktree request --service "服务ID:模块ID" --reason "需要修改该模块的原因" --wait --json`。可重复传 `--service`。用 `sw worktree list --json` 查看 `data.pending`，其中 `automatic=true` 表示自动创建中，`review_reason` 说明转人工原因。

`--wait` 默认等 10 分钟，可用 `--timeout 30m` 调整。不带 `--wait` 立即返回。超时或中断只结束等待，先用 `sw worktree list --json` 核对待处理编号。重复指定同一目标将复用编号。回执按编号在本机保存 24 小时，过期后按需清理。

`data.results` 逐项返回编号、状态、实际分支、绝对路径和能否编辑。只有 `ready` 且 `can_edit=true` 时，重读任务说明和新增工作区的适用规则后继续。全部通过返回 0，存在失败或未完成项返回 1。用户拒绝后停止对应修改。

```text
<任务目录>/
├─ AGENTS.md
└─ .workspace/
   └─ HANDOFF.md    # 仅有 Agent CLI 交接上下文时出现
```

| 文件 | 用途 | 如何维护 |
| --- | --- | --- |
| 根目录 `AGENTS.md` | 列出需求链接、资料目录、可改 Worktree、其他仓库的只读边界、共享规则路径及任务交接入口。 | 系统更新 `silverwing:instructions` 和 `silverwing:materials` 两个区，保留区外的手写内容。应用内只读。 |
| `.workspace/HANDOFF.md` | Agent CLI 创建任务时的交接记录，包含目标、范围、已验证事实、风险和建议下一步。 | 任务清单带交接上下文时生成，根 `AGENTS.md` 会提示读取。 |

根据 `AGENTS.md` 中的 Worktree 表格确认当前任务允许修改的范围。

本轮需要修改代码，而当前任务没有可改动的工作区或已有工作区覆盖不足时，Agent 先结合需求、现有资料和只读代码，判断需要修改的项目、服务和模块，说明缺少哪些工作区、补充理由和受阻的改动，并请用户在 Silverwing 当前任务中补齐。等待期间可以继续分析和整理方案。

在 **任务分支** 页，使用 **为任务添加服务** 添加未关联的服务，或在已有服务的工作区卡片上使用 **添加模块**。已有工作区目录缺失或无效时，使用 **修复工作区**。增删服务或模块后，重新读取更新后的任务说明，再修改相关代码。

资料管理区列出本人配置的资料子目录和 `temp` 的完整路径。其他同级目录属于团队成员，Agent 可以自行查找和阅读相关资料。这些同级目录在任务上下文中为只读，Git 同步仍遵守资料仓库的跟踪和忽略规则。

## 源码索引

- 文件内容生成及交接模板见 `internal/workspace/agent_documents.go`。
- 创建预览见 `internal/workspace/task_agent_preview.go` 和 `internal/desktop/task_creation_generated_preview.go`。
- 说明的读写路径见 `internal/application/instruction_actions.go`。

相关阅读：[第一个多仓库任务](../入门与基础/05-第一个多仓库任务.md)、[任务与工作区管理](../日常使用/06-任务与工作区管理.md)、[IDE 与 Agent 配置](13-IDE与Agent配置.md)、[外部 CLI 与 Codex 集成](../技术架构/26-外部CLI与Codex集成.md)。
