# 用独立的 genbu 排障

先核对环境和服务全名。名称不明确时用 `genbu service-list --keyword "<关键词>"` 核对产线与服务，避免把本地任务 ID 当作平台服务名。

1. 运行 `genbu query-service-pods --summary --traffic <uat|prod> "<服务>"`，按组核对实际 Tag、就绪数和路由权重。混跑时权重属于整个组。未关联目标、数据缺失或查询失败应明确说明。
2. 对照预期 Tag，用 `genbu query-tag "<服务>" "<Tag>"` 核实编译和发布阶段。需要历史、构建日志或配置时分别查看 `genbu help release-history`、`genbu help tag-build-log`、`genbu help query-service-config`，按本机帮助取证。
3. 标出查询时间、环境、服务、运行版本和待核实的差异。配置和日志只引用必要的脱敏片段。

生产排障只读。其他查询和选项以 `genbu help` 为准。
