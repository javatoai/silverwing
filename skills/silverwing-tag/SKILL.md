---
name: silverwing-tag
description: 在 Silverwing 管理的任务中，用 sw 查任务和服务、维护进展、检查或申请 Git Worktree、预检并批量构建测试 Tag、处理合并冲突、续接操作和核对远端提交。日常交付或生产（PROD）、测试（UAT）排障时，通过独立的 genbu 查询构建日志、运行版本、Pod、分组流量和配置，按授权发布 UAT 或重启 Pod，青龙提测与审批查询使用独立的 dragon。
---

# Silverwing 研发操作

按当前步骤读取对应参考。跨平台时带上核实过的服务名、环境、实际 Tag 和需求链接。

| 目标 | 入口与参考 |
| --- | --- |
| 定位任务、查阅和更新进展、检查改动、申请缺失的工作区 | [sw 任务进展与工作区](references/task-worktree.md) |
| 预检、构建测试 Tag、处理冲突、续接操作、核对 Git 推送 | [sw 测试 Tag](references/tag-build.md) |
| 排查 PROD 或 UAT 问题，查看运行版本、流量、配置和构建结果 | [genbu 只读查询](references/read-only.md) |
| 发布 UAT、重启 Pod 和验证就绪情况 | [genbu 发布与重启](references/uat.md) |
| 提交青龙提测、查审批和回执 | [dragon 提测](references/dragon.md) |

- `sw` 默认读取桌面端数据目录。使用自定义目录时，全程给 `sw` 指定同一个 `--conf-dir "<目录>"`。独立命令各自读取本机配置。
- 需修改缺失的工作区时，先查 `sw task services --json`。仅在 `data.worktree_auto_approve` 不为 true 时提前提醒用户到 Silverwing 确认。运行 `sw worktree request` 并加 `--wait --json`。自动创建转人工时提示用户查看原申请。就绪后重读任务说明和项目规则。
- 查询可直接执行。推送、发布、重启、提测分别遵守用户授权范围。回执不明时先核对原操作。独立命令缺失时说明缺少哪个工具，保留桌面操作入口。
