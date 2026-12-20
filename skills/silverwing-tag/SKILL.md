---
name: silverwing-tag
description: 在 Silverwing 管理的任务中，用 sw 查任务和服务、维护进展、检查或申请 Git Worktree、预检并批量构建测试 Tag、处理合并冲突、续接操作和核对远端提交。
---

# Silverwing 研发操作

按当前步骤读取对应参考，先核对任务、服务、仓库和分支。

| 目标 | 入口与参考 |
| --- | --- |
| 定位任务、查阅和更新进展、检查改动、申请缺失的工作区 | [sw 任务进展与工作区](references/task-worktree.md) |
| 预检、构建测试 Tag、处理冲突、续接操作、核对 Git 推送 | [sw 测试 Tag](references/tag-build.md) |
| 查询推送结果、排查 Tag 提交不一致 | [Git 只读核验](references/read-only.md) |

- `sw` 默认读取桌面端数据目录。使用自定义目录时，全程给 `sw` 指定同一个 `--conf-dir "<目录>"`。独立命令各自读取本机配置。
- 需修改缺失的工作区时，先查 `sw task services --json`。仅在 `data.worktree_auto_approve` 不为 true 时提前提醒用户到 Silverwing 确认。运行 `sw worktree request` 并加 `--wait --json`。自动创建转人工时提示用户查看原申请。就绪后重读任务说明和项目规则。
- 查询可直接执行。推送前确认用户授权范围。回执不明时先核对原操作。独立命令缺失时说明缺少哪个工具，保留桌面操作入口。
