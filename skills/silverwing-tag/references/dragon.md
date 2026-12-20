# 用独立的 dragon 处理青龙提测

优先读取本机 `dragon-cli` Skill，具体参数以 `dragon help test-approval` 及对应子命令帮助为准。

- 先用 `dragon test-approval query` 按需求或编号核对已有审批，知道审批 ID 时用 `dragon test-approval detail "<审批ID>"` 查详情。
- 提交前核对需求链接、应用清单、实际 Tag 和验证结论。获得提测授权后按 `dragon help test-approval create` 办理。
- 回读审批编号、链接和当前状态。结果不明确时先查询，避免重复提交。需要同步需求评论时单独核对授权。
