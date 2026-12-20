# 核对 Git 交付

运行 `sw tag status --batch "<批次 ID>"`，核对任务、服务、模块、Tag 和提交。需要交叉验证时，在对应仓库运行 `git ls-remote --tags <remote> refs/tags/<tag> 'refs/tags/<tag>^{}'`，附注 Tag 使用解引用后的提交。

远端缺失、提交不一致或无法连接时，记录已有证据并停下。Git 记录不能证明构建、部署或实际运行版本。生产发布须由人在桌面确认。
