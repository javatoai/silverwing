# 用独立的 genbu 发布或重启 UAT

- 发布前用 `genbu query-tag "<服务>" "<实际 Tag>"` 核实编译成功。批量交付逐项核对构建结果和服务映射。
- 查看 `genbu help release-pods` 或 `genbu help redeploy-pods`。先用 `genbu release-pods uat "<服务>" "<Tag>" --dry-run` 或 `genbu redeploy-pods uat "<服务>" --dry-run` 核对目标。**省略 `--dry-run` 会提交操作。**
- 仅在目标唯一、预览符合预期且用户已授权时，按本机帮助执行并等待结果。回执不确定先核对发布记录和 Pod，避免重复提交。
- 用 [只读查询](read-only.md) 核对实际 Tag、就绪数和流量。区分提交、部署和就绪，按任务记录已核实的结果。
