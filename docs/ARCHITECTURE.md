# 架构与职责边界

Silverwing 是基于 Go 与 MyGO 的原生桌面工作台。桌面在进程内调用应用层，本地功能不依赖 HTTP 服务、WebView 或 JVM。开发版保留仓库、隔离工作区、任务与交付能力。

## 代码与依赖方向

| 包 | 职责 |
| --- | --- |
| `cmd/silverwing` | 参数解析、组装应用与桌面入口 |
| `internal/desktop` | MyGO 视图与输入、功能 controller/state、窗口适配和异步结果回写 |
| `internal/application` | 进程内操作边界、typed 请求与结果、Snapshot、服务组装和兼容 Action 路由 |
| `internal/domain` | 持久模型、枚举和业务规则；依赖纯文本/值模块，不依赖编辑器、界面或基础设施 |
| `internal/workspace` / `internal/delivery` | Git 仓库、隔离工作区、任务生命周期、Tag 交付与可选 Genbu 状态 |
| `internal/documents` | 资料目录与权限、文件操作、准备计划、读写及草稿；消费需求来源接口 |
| `internal/requirementprovider` | `Meegle` 适配器；执行远端 CLI、解码响应并实现 `documents.RequirementProvider` |
| `internal/editor` | 编辑器运行时 part ID、查找/撤销、Mermaid 和自动保存状态；保留纯 Markdown API 的兼容包装 |
| `internal/markdowntext` | Markdown AST、Frontmatter、源区间、表格、围栏、阅读投影及评论图片算法；仅使用标准库、Goldmark 与 YAML v3 |
| `internal/filelanguage` | 中性的语言枚举、文件名映射和源码编辑覆盖规则 |
| `internal/taskmenu` | 任务右键菜单的命令、排列顺序、可见性和可用条件 |
| `internal/materialbrowser` | 任务和项目共用的资料来源、权限解析、文档保存及草稿接口 |
| `internal/productionbuild` | 生产 Tag 预检、请求归属、进度、一次性发布衔接和结果判定 |
| `internal/production` | 远端基线核对、Git 操作、批次锁、发布记录及推送恢复 |
| `internal/asyncjob` | 与业务、窗口无关的作业登记、取消、完成、等待和关闭后回写门禁 |
| `internal/productprofile` | 本分支固定的名称、edition、默认目录、安装标识和发布渠道 |
| `internal/media` | PDFium、图片与媒体资源 |
| `internal/integrations` | 需求列表、内容、评论、身份与缓存；资料准备协议由 requirementprovider 适配 |
| `internal/platform` / `internal/executable` / `internal/process` | 本机能力、可执行文件发现与外部进程运行 |
| `internal/storage` | 配置分片、任务清单、锁、原子写入、备份与恢复 |
| `internal/tools` | JSON、时间、文本对比和端口操作 |
| `internal/architecture` | 仅用标准库解析源码，检查明确的职责依赖方向 |

```mermaid
flowchart TD
    entry[cmd/silverwing] --> ui[desktop]
    entry --> app[application]
    ui --> app
    app --> model[domain]
    app --> docs[documents]
    app --> tasks[workspace]
    app --> source[requirementprovider]
    source --> docs
    docs --> model
    model --> text[markdowntext]
    editor[editor] --> text
    ui --> language[filelanguage]
```

MyGO 固定为 v0.10.0，使用 `third_party/mygo` 的本地源码。字体回退、输入法、菜单、剪贴板及绘制由框架负责；本地扩展和升级注意事项见 [MYGO-PATCHES.md](../third_party/MYGO-PATCHES.md)。

## 功能单元与应用边界

`desktop` 在同一包内按功能持有显式 controller 和私有 state。任务、资料、需求、设置和工具分别由 `taskController`、`materialsController`、`requirementController`、`settingsController`、`toolsController` 管理；controller 不保存 `*app`、窗口、Backend 或通用宿主，只通过窄 view/cleanup ports 协作。功能状态与已拆分的取消、停止、等待清理方法由对应 controller 拥有；仍需窗口能力的方法通过窄 ports 调用。

原生窗口、渲染入口、Snapshot 合并、跨功能协调和反馈仍由 `app` 负责，少量视图桥接方法委托 controller。当前边界没有把所有 render 方法移出 `app`，也没有把每个文件变成独立 Go 包。

| 单元 | 已形成的边界 | 保留的兼容或宿主责任 |
| --- | --- | --- |
| Markdown 与语言 | `markdowntext` 提供纯源文本算法；`filelanguage.Language` / `FromPath` / `SourceEditorOverride` 提供中性语法映射 | `editor` 保留运行时状态与原 API 包装，workspace 的旧语言 API 保留 alias / wrapper |
| 资料与任务组装 | `RequirementProvider.Resolve` / `Title` 注入需求事实；`TaskApplicationDependencies` 和 `NewTaskApplicationServiceWithDependencies` 显式注入任务协作者 | 默认适配器和具体服务的选择集中在 composition；旧构造入口保留兼容 |
| 应用操作 | `TaskCreator` / `TaskLifecycle` / `TaskMaterials` / `TaskTools`、`DeveloperTools`、`RequirementReader` 提供 typed 消费接口和 `OperationResult[T]` | `Action` / `Dispatch` 保留兼容及动态 CLI、扩展路由；已有入口委托相同业务方法 |
| 桌面功能 | controller 持有功能 state 与局部生命周期 | app 保留渲染、原生窗口和跨功能协调 |
| 异步基础 | `asyncjob.Group` / `Lease` 负责登记、关闭、取消和等待，`Post` 只接受窄排队函数 | 已接入 `tool_jobs.go` / `cli_jobs.go`；资料屏障、账号身份与不可取消操作策略仍由调用方处理 |
| 产品身份 | `productprofile/current.go` 是本分支唯一的固定身份源 | 三个分支仍按原功能边界裁剪，不提供运行时 edition 切换 |
任务资料和项目资料共用 `materialsController`。`internal/materialbrowser` 只依赖标准库和 `documents`。任务适配器从当前选择和任务索引获取资料来源，项目适配器在检出期间使用固定来源，不创建临时任务。变更目录、分支或绑定时，旧面板先捕获输入，再退出和清理。两种来源各自持有标签页、阅读位置、文件操作与自动保存状态。文件树、创建位置和编辑权限使用同一份权限描述，最终写入仍由应用层检查。

控制器在窗口线程读取 `Sources`，将读取时的目录、文档身份、基准哈希和编码交给 `Store`。后台保存不查询当前选中项。项目适配器使用独立的检出锁，退出后只允许旧身份的草稿写入和清理。任务说明保存通过独立回调接入，项目资料不具备该能力。

任务资料和项目资料中的可写 Markdown 使用原生 `markdown.Editor` 实时预览，整篇共享一个 Buffer、输入客户端与撤销历史；光标所在内容显示必要语法，表格与代码块支持原位编辑，Mermaid 保留源码编辑入口。阅读和源码模式保留同一编辑会话，保存使用同版本的原文保真快照。已有只读的任务说明、AGENTS、Skills、Git 等入口继续使用 `markdown.View`，保留查找、原文复制、图片权限、链接及 Mermaid 渲染。详见 [TEXT-EDITOR-AND-FILE-TREE.md](TEXT-EDITOR-AND-FILE-TREE.md)。

`DescribeAction(kind)` 的 `ActionDescriptor` 集中表达标签、任务菜单作用域、刷新、反馈、专用结果与取消属性。描述符供呈现和调度使用，不替代业务操作、路径授权或后台身份校验。

资料树、快速查找、右键目标和复制路径消费独立的文档投影与选择值模型，显式传入根目录、文档、排序和展开状态。树的可见范围、快速查找的原始遍历顺序、文件操作的后代去重及复制路径的完整选择分别保留各自规则。实际文件操作仍在应用与资料层核对任务、目录身份和权限。

任务创建与追加工作区共用模块草稿的默认值、远程引用同步和目标分支编辑规则；仓库选择器、校验反馈、预检失效及任务身份继续由各入口管理。服务命令表单先采集输入，再通过独立值单元校验并组装配置；模块命令与初始化命令保留各自的目录、默认值和字段合同，JSON 模式仍按原协议解析。

typed 请求在兼容转换时保留捕获的任务路径、创建时间、配置与资料身份。任务变更仍在原有锁和校验边界内重新核对上下文；界面上可见或 Snapshot 中可写，不等于执行时已经获权。

## 资料来源与权限

`documents.PreparationService` 负责本地计划、身份核对、锁和文件写入，通过 `RequirementProvider` 获取来源身份与标题。Meegle 的命令、超时、参数和 JSON 解码集中在 `internal/requirementprovider/meegle.go`，documents 不构造远端需求命令。

`documents.MaterialsDescriptor` 统一提供 `Kind`、`ReadRoot`、`OwnedRoot`、`TemporaryRoot`、`CanWrite`、`CanSync` 及 `Readable` / `Writable` 判定。`application.MaterialsPermissions` 是该类型的 alias，Snapshot 暴露经过身份核对的瞬态描述，不改变任务清单格式。

开发版同时识别 ANNUAL 和 LOCAL 资料布局；LOCAL 不授予同步能力。NONE 或身份无法确认的描述不授予写入、同步权限。后台文件操作仍重新读取任务、配置和资料 scope，再检查路径、锁与摘要；Snapshot 描述不能作为授权凭据。

开发版另外持有 workspace / release controller，分别管理工作区和交付状态；QA 与产品版没有这两类业务能力。

## 编辑与持久化

MyGO 固定为 v0.10.0，使用 `third_party/mygo` 的本地源码。输入法、字体回退、菜单、剪贴板和绘制由框架负责；本地补丁见 [MYGO-PATCHES.md](../third_party/MYGO-PATCHES.md)。

资料与 Skills 复用 FileTree 的展示与输入组件。普通文本和代码复用 TextEditor；宿主持有文档身份、草稿、权限、保存和冲突状态。成功保存不重建 Buffer。普通资料文本上限为含 BOM 的 3 MiB，开发工具单个输入上限为 2 MiB。

任务说明、Skills 等只读场景通过公共 MarkdownReader 使用 MyGO `markdown.View` 与 `DefaultCodeBlock`，原文预览使用只读 TextEditor，不加载或改写草稿。可写任务资料通过公共 MarkdownEditor 提供原位编辑，实时、源码和预览共享同一个 Buffer 与撤销历史，保存保留原始 Markdown。详见 [TEXT-EDITOR-AND-FILE-TREE.md](TEXT-EDITOR-AND-FILE-TREE.md)。

普通文本保留 UTF-8 BOM 和混合换行，使用 `materials-text-drafts.json` 与 650ms 防抖自动保存，组合输入期间暂停落盘。写入前重新验证任务及资料身份、根目录、普通文件、符号链接或 junction 和基线摘要，再原子替换；失败或冲突保留草稿。

配置保存使用锁、分片提交与恢复日志。设置输入由 UI 线程合并并串行保存，回显保护尚未提交的输入。任务根切换提供迁移、直接切换和取消，只有确认后的业务操作改变目录。

资料请求捕获任务、目录与文档身份，过期结果不能覆盖新页面。切换、重命名、删除及退出仍由相应功能的输入回收、保存租约与屏障协调。阅读位置缓存仅用于浏览位置和选区，不作为文件内容或草稿来源。

## 桌面与 sw 入口

- 桌面通过 `application.OpenDesktop` 加载或创建用户配置，启动时核对任务说明中的目录。命令行完成参数校验后，由 `cmd/sw/profile.go` 解析数据目录并调用 `application.OpenCommands`。两者共用实例身份、存储和服务装配。命令行需要已有的实例标识，打开时不遍历任务或改写 `AGENTS.md`。
- `Commands` 按 Tag、服务、UAT 和 Dragon 暴露使用方需要的接口。命令行负责参数、输出格式和退出码。桌面保留窗口状态、任务归属和确认交互。旧宿主可经 `Dispatch` 调用同一套操作。
- Pod、配置和远端 Tag 查询复用服务解析与并发限制。等待前、取得名额后和返回前核对服务、仓库和配置，平台连接校验账号。桌面配置原文只供本地查看，命令行始终走脱敏读取。
- UAT 预检与提交分开调用。批量发布按任务身份、批次和有序成员核对预检凭据。命令行的批次凭据编解码和桌面的回执展示各自在入口处理。
- 测试 Tag 的桌面批量入口和命令行共用 `delivery.TagTask` 的批次计划。确认后在任务锁内复核整批提交和远端，登记全部操作后才开始推送。桌面队列按分支前后依赖和仓库资源调度。单工作区构建仍直接执行。青龙保留原提测回执，按服务 ID 对照提交时清单与当前清单，展示增减、改名和原先未勾选的服务。旧回执缺少提交时清单时仅展示可核实的差异。

## 任务菜单和前台操作

`internal/taskmenu` 只依赖标准库。`task_context_menu.go` 将命令渲染为 MyGO 菜单。`task_menu_commands.go` 在点击时按原任务重新计算可用条件，执行对应命令。`task_context_action.go` 保存任务身份和配置范围，取得后端执行权后再次检查，回写时只接受当前范围或本次归档、恢复、删除产生的合法变化。

`actions.go` 先分流到各功能的独立队列。需要串行执行的操作交给 `foreground_operation.go`，按以下顺序收尾。

1. 在窗口线程暂停资料监听和新文件操作。删除任务时，`task_terminal_delete.go` 只阻止同一工作区、任务根和任务 ID 新建终端。
2. 后台等待文件操作和相关终端退出。`materials_operation.go` 核对已完成的文件变化，准备目录迁移及仓库切换所需的草稿保存。文件重命名的草稿只由资料文件队列处理。
3. 取得后端执行权，复核任务，执行操作。`action_snapshot.go` 按操作声明决定是否回读快照。删除、迁移或来源保存可能已落盘时，按需使用有超时的独立读取。进入后端前失败的请求跳过刷新。
4. 在窗口线程核对结果归属，处理草稿和快照，恢复文件操作与监听，最后通知批量删除队列。关窗时 `asyncjob.Group` 停止新请求，并等待已登记的操作释放资源。未送达的结果只清理保存凭据，不再更新界面。

## 生产 Tag 构建

点击构建时，桌面捕获服务、批次、分支、预览、工作空间、配置和请求序号。每次预检与发布各有一个 `productionbuild.Controller`。控制器消费 `Backend` 的 `PrepareProductionTag` 和 `PublishProductionTag`。应用层实现这两个方法，旧 `production.prepare-tag` 与 `production.publish` 动作解析参数后调用相同方法，批次文件格式不变。

- 预检只获取新计划。控制器消费一次结果，桌面合并批次后再核对当前计划的令牌、Tag 和提交。只有当前页面上用户发起的有效预检可以继续发布。切走再切回、取消、重新载入旧计划都不会再次授权写入。
- 保存本地 Tag 后，进度中的 `CreatedTag` 允许立即复制。进度只更新生产页和通知。请求完成时恢复全局协调，并由正式记录或待恢复的推送状态接管显示。已经发出的推送在切换批次后只更新原批次。
- 生产页使用 `asyncjob.Group` 跟踪前台请求、后台查询和差异加载。切换工作空间时 `CancelAll` 取消现有请求并保留退出等待，关闭窗口时 `Close` 停止登记，`Wait` 等待实际清理。显式取消和后台清理分别记录，避免排队中的成功结果在用户取消后继续发布。

控制器测试见 `internal/productionbuild/controller_test.go`。运行 `go test ./internal/desktop -run '^TestProductionTagProgressRefresh$' -count=3 -v` 可核对每 1,000 条模拟推送进度触发的页面刷新次数和回调耗时。计时不包含 Git、网络或窗口绘制。

2026-12-14 在同一 Windows 工作区测量，三次耗时取中位数。测试断言刷新范围，耗时只用于观察。

| 1,000 条进度 | 桌面全局刷新 | 生产页更新 | 回调总耗时中位数 |
| --- | ---: | ---: | ---: |
| 改造前 | 1,000 | 1,000 | 8.95 ms |
| 改造后 | 0 | 1,000 | 1.03 ms |

## 异步生命周期

`asyncjob.Group.Begin(ctx, Options{CancelOnClose: ...})` 返回 `Lease`。lease 提供 Context、Cancel、Done、Complete、Err 和 Wait；Complete 幂等。Group 的 Close 禁止新登记，并取消被标记为可取消的作业，Wait 等待登记作业完成并保留清理错误。

`Group.Post` 不依赖 MyGO，只接受 `func(func()) bool` 排队函数。关闭后拒绝入队，已经排队的回调在执行时再次检查关闭状态。窗口适配器仍负责确认回调、检查视图/任务/账号身份、处理失效窗口以及操作是否允许取消；公共 tracker 不自动替换现有请求或授予执行权限。

当前共享生命周期已接入三版 `desktop/tool_jobs.go` 与 `desktop/cli_jobs.go`：Begin / Complete 取代通用运行登记，Close + Wait 管理退出登记边界与后台清理。工具端口终止保持隐藏、关闭时不取消；CLI 仍先执行后端原子取消变更，再取消并等待轮询。当前请求、token、home/path/账号身份及授权变更的退出约束保留在桌面适配器，资料屏障与保存租约保留原生命周期。

## 性能单元与失效边界

展示缓存由功能 owner 持有，按明确发布版本失效，不参与执行授权。JSON 共享原文坐标索引、投影与搜索结果；资料目录共享不可变 catalog、排序与路径索引；任务和服务列表通过数据版本复用过滤投影，并只构建可见行。相同 slice 内容改变后仍需重新发布，配置索引绑定当前 JSON source，异步需求元数据通过 setter 发布独立值。

`SnapshotFor` 只读取页面需要的集合，原 `Snapshot` 保留完整读取。设置页只在 home/config 相同的情况下合并最新 UI 集合；配置变化时回退完整读取。任务定点读取继续在磁盘上验证目录、清单、schema 与创建身份，展示缓存不替代这些检查。

外部读取复用显式操作的短生命周期会话：Codex 一次操作共用一个 app-server；需求图片批次共享有界字节缓存，但每条评论保留各自的权属、后置身份核验与 sidecar。Tag 同一轮只共享本地候选快照，各仓库的查询、取消和下一轮调度独立。没有跨账号的 URL 全局缓存或隐式写入重放。

PDF 按页让出全文索引执行权，渲染队列只保留当前页面需求；图片通过有界加载池共享不可变结果。进程内预览采用独立 RGBA，PNG API 保持可用。Markdown 预览作业登记到现有 `asyncjob.Group`，关闭先取消再等待实际清理；每个 app 的 Mermaid 初始化 owner 在这些作业之后关闭。媒体预算与不可中断的 native 阶段见 [NATIVE-MEDIA.md](NATIVE-MEDIA.md)。

## 产品身份与数据隔离

`internal/productprofile/current.go` 只保存本分支的字面量身份，`profile.go` 提供默认目录、edition 检查和发布渠道函数。`buildinfo.ProductName` 保留兼容 alias。配置或数据迁移不由 profile 自动执行。

| 分支身份 | 默认 home | 默认任务根 | 默认资料根 | 持久 edition |
| --- | --- | --- | --- | --- |
| Silverwing | `~/silverwing` | `~/tasks` | 未配置 | 沿用无 edition 的开发版格式 |
| silverwing-qa | `~/silverwing-qa` | `<home>/tasks` | `<home>/materials` | 严格校验 `qa` |
| silverwing-product | `~/silverwing-product` | `<home>/tasks` | `<home>/materials` | 严格校验 `product` |

Go 运行时与安装资源以 `internal/productprofile/current.go` 为固定产品身份的唯一来源：Windows 构建使用 `scripts/product-profile.ps1`，macOS 的 `scripts/build-macos.sh` 使用本机 sed 读取；原生构建不新增 Python 依赖，`scripts/product_profile.py` 用于 CI 标签校验和发布脚本。`CurrentProductVersion` 仍定义在 `internal/domain/models.go`，CI 使用 profile 的发布前缀校验版本标签。现有各版触发范围、安装标识与发布目标保持各自原有边界。

开发版已保存的自定义任务根优先。显式 `--home` 不改变开发版默认 `~/tasks` 的约定；开发验证必须同时隔离 home、任务根与资料根。

## 自动化依赖门禁

```shell
go test ./internal/architecture
```

该命令只用标准库读取源码 AST，不启动桌面、不执行外部 CLI，也不递归调用 go test。检查覆盖 `internal` 和 `cmd/sw` 下全部非 `_test.go` 源文件，包括其他 GOOS 和未启用 build tag 的文件；排除 testdata、vendor、隐藏目录和嵌套模块，因此 Windows 与 macOS 上判定相同。

- domain 不反向依赖 editor、application、desktop 或基础设施；本模块内只消费 domain 和纯模块。
- markdowntext、filelanguage、asyncjob、productprofile 不依赖业务或框架；markdowntext 单独允许 Goldmark 和 YAML v3，仅用于 Markdown 与 Frontmatter 解析。
- application 不依赖 desktop 或 MyGO。
- productionbuild 只允许导入标准库和 internal/production。桌面窗口、MyGO 和动态分发器留在适配层。
- `cmd/sw` 不导入桌面、MyGO 或存储包，不直接构造应用和动态操作。使用 `OpenCommands` 返回的接口。
- documents 不依赖具体 requirementprovider、integrations 或远端进程协议。media、storage、本机剪贴板/回收站依赖保持合法；直接字面量远端 CLI 入口另有 AST 检查。
- 声明公共 TextEditor 与语言映射入口的源码不依赖 workspace，使用 filelanguage；检查不要求三版使用相同文件名。

门禁用独立 fixture 验证违规 import、合法消费者、平台文件、来源适配器和本机命令边界。它不做全程序数据流或运行时授权分析，也不限制文件行数、接口数量和功能规模；业务测试及真实桌面验证仍按变更风险执行。

`.github/workflows/native-build.yml` 在已有 Windows x64 / macOS arm64 构建矩阵的 Go 设置之后运行该门禁。原生构建、打包、上传和发布步骤保持原有流程；打包与许可证要求见 [RELEASE.md](RELEASE.md)，PDF 与图表边界见 [NATIVE-MEDIA.md](NATIVE-MEDIA.md)。
