<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme-brand-dark.png">
    <img src="docs/assets/readme-brand-light.png" width="640" alt="Silverwing">
  </picture>
</h1>

<p align="center">
  <strong>在 Codex 结束前，核对任务是否真的完成。</strong><br>
  <sub>Silverwing 是多仓库任务工作台，也是 <a href="docs/codex-supervision.md">Codex 智能体监督台</a>。</sub>
</p>

<p align="center">
  <a href="https://awesomemygo.dev/apps/silverwing"><img src="https://awesomemygo.dev/badge.svg" height="20" alt="已收录于 Awesome MyGo"></a>
  <a href="https://github.com/javatoai/silverwing/releases/latest"><img src="https://img.shields.io/github/v/release/javatoai/silverwing?style=flat&amp;color=2863cc" height="20" alt="最新发布版本"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-24744d" height="20" alt="MIT 许可证"></a>
</p>

<p align="center">
  <a href="https://github.com/javatoai/silverwing/releases"><strong>下载</strong></a> ·
  <a href="#codex-独立监督">独立监督</a> ·
  <a href="#界面导览">界面导览</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="README.en.md">English</a>
</p>

> **版本提示**　[v0.0.32](https://github.com/javatoai/silverwing/releases/tag/v0.0.32) 未包含独立监督。要体验这项功能，请从 `master` [构建 Windows 便携版](docs/RELEASE.md#build-on-windows)。

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme-banner-dark.png">
    <img src="docs/assets/readme-banner-light.png" width="1280" alt="统一登录任务的多个仓库，以及独立监督回送的会话续期测试建议">
  </picture>
  <br><sub>示例任务「统一登录体验」 · <a href="docs/assets/readme-supervision-review-light.png">放大查看审查建议</a></sub>
</p>

## 核心功能

### Codex 独立监督

你要求 Codex 修复会话过期问题并运行回归测试。它准备结束时，只汇报了代码改动。若审查发现缺少测试结果，Silverwing 会自动把建议发回**原对话的同一轮**。

> 运行会话续期测试，确认过期后无需重新登录。

```mermaid
flowchart TD
    A["复杂任务即将结束"] --> R("对照目标审查答复与证据")
    B["10 分钟无实质进展"] --> R
    R -->|证据充分或需用户决定| N["不催办"]
    R -->|缺证据且已有授权| S["回送建议到原轮次"]
    S -->|有进展| P["计数清零"]
    S -->|连续两次续做无进展| H["停止催办并提醒"]
```

- **独立监督默认关闭**。审查模型默认使用 Codex CLI（订阅），也可选择 DeepSeek。复杂任务结束前，模型会对照目标核查答复和执行证据。Silverwing 只回送已获授权的下一步，建议不会增加 Codex 的权限。
- **连续 10 分钟没有实质进展**时也会尝试审查。在 Windows 上连接「即时唤醒」后，Silverwing 会核对任务和对话，确认原轮次仍在运行且有可执行建议，再尝试自动唤醒。运行工具、等待审批或用户决定、暂停期间都不催办。
- **连续两次续做都无进展**时，Silverwing 会停止催办并提醒你。只统计实际执行的续做，有进展就重新计数。

[开启监督](#开启独立监督) · [审查范围、模型与数据说明](docs/codex-supervision.md)

### 多仓库任务工作台

一个登录需求可能同时涉及接口服务、网关和前端。把它们放进一个任务，为各模块选择 Git Worktree 或独立克隆，在同一处查看分支、未提交文件和提交历史。

- **Git 审阅**可对比主分支、查看本地改动或选择提交范围。点击变更文件即可左右对照。
- **任务上下文**将全局、项目组和任务说明汇总到 `AGENTS.md`。从任务打开 Codex、Cursor 或 IDE，也可以关联已有的 Codex 会话，直接回到原对话。
- **工作区申请**可设为每次确认或自动批准。自动模式下，`sw` 在桌面端关闭时也能按任务配置创建工作区。是否自动复用未被占用的同名分支可单独设置。

### 任务进展与 AI 协作

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme-progress-dark.png">
    <img src="docs/assets/readme-progress-light.png" width="1100" alt="进展总览示例，六个任务中有三条卡点和三条待办">
  </picture>
</p>

- **进展总览**跨任务汇总卡点和待办。橙色卡片有卡点，紫色卡片只有待办。两者并存时保留紫色待办标记。
- **任务进展**优先显示待处理事项、决策和重要结论。展开短主题查看证据，搜索会覆盖全部记录和详情。
- **`sw` 命令行**让 AI 能记录进展、申请工作区。在任务目录运行 `sw task progress show --json` 查看现状。通过 `sw` 成功新增待办或卡点时，Windows 可发出桌面通知。

### 更多功能

- **任务资料**支持 Markdown、PDF、图片、表格和图表。任务可搜索、置顶和归档，归档保留工作区。
- **Skill 与研发工具**支持从 Git 安装和更新 Skill，内置 JSON 格式化、文本对比、时间戳转换、Base64、二维码和端口查询等工具。
- **原生桌面**使用 Go 和 [MyGO](https://github.com/egoist/mygo) 构建，支持浅色、经典白和深色主题，无需 WebView、Electron 或 JVM。

## 界面导览

<table>
  <tr>
    <td width="50%" valign="top"><strong>监督设置</strong><br>
      选择审查模型，检查 Windows 即时唤醒连接。<br><br>
      <a href="docs/assets/readme-supervision-settings-light.png"><img src="docs/assets/readme-supervision-settings-light.png" alt="独立监督设置，含审查模型、代理和启动 Codex 按钮"></a></td>
    <td width="50%" valign="top"><strong>审查结果</strong><br>
      查看证据缺口和验证建议，返回原聊天。<br><br>
      <a href="docs/assets/readme-supervision-review-light.png"><img src="docs/assets/readme-supervision-review-light.png" alt="建议已返回，待核实执行，附会话续期测试和停止条件"></a></td>
  </tr>
  <tr>
    <td valign="top"><strong>仓库与服务</strong><br>
      按项目组组织本机仓库与服务模块。<br><br>
      <a href="docs/assets/readme-repositories.png"><img src="docs/assets/readme-repositories.png" alt="Silverwing 本机仓库、服务和项目组管理界面"></a></td>
    <td valign="top"><strong>Git 审阅</strong><br>
      从变更文件树定位代码，左右对比修改前后的内容。<br><br>
      <a href="docs/assets/readme-git-review.png"><img src="docs/assets/readme-git-review.png" alt="带变更文件树、增删行和行内高亮的左右 Git 差异界面"></a></td>
  </tr>
  <tr>
    <td valign="top"><strong>任务资料</strong><br>
      将设计说明、参考文档和实施上下文放在任务旁边。<br><br>
      <a href="docs/assets/readme-materials.png"><img src="docs/assets/readme-materials.png" alt="任务资料文件树与原生 Markdown 阅读器，展示表格和代码块"></a></td>
    <td valign="top"><strong>研发工具</strong><br>
      在同一个桌面应用中处理 JSON、时间戳和文本差异。<br><br>
      <a href="docs/assets/readme-developer-tools.png"><img src="docs/assets/readme-developer-tools.png" alt="Silverwing JSON 工具，包含语法着色、行号和折叠入口"></a></td>
  </tr>
</table>

<sub>界面截图来自 Windows，使用示例数据和模拟审查答复。应用界面目前为中文。</sub>

## 快速开始

### 获取应用

| 平台 | [已发布安装包](https://github.com/javatoai/silverwing/releases) | 从 `master` 构建 |
| --- | --- | --- |
| Windows x64 | Setup EXE、MSI 或免安装 ZIP | [构建便携版](docs/RELEASE.md#build-on-windows) |
| macOS Apple silicon | DMG | [构建应用与 DMG](docs/RELEASE.md#build-on-macos) |

Windows 便携版请完整解压到固定目录，保留 `resources`，再运行 `silverwing/silverwing.exe`。macOS 应用采用 ad-hoc 签名，未经 Apple 公证，首次打开可能被拦截。暂不提供 Intel Mac、Windows ARM 或 Linux 安装包。[安装与升级](doc/入门与基础/02-安装与升级.md)

### 创建第一个任务

1. 在安装引导中确认任务根目录、检查 Git、添加本地仓库，按需安装 `sw`。可从 **设置 → 关于 → 安装引导** 重新进入。
2. 在 **任务** 页点击搜索框旁的 **＋**，填写任务名称即可开始。要修改代码时，添加服务和模块并选择工作区策略。
3. 在任务中打开已安装的 IDE 或 Codex。接入 Meegle 后，也可以从 **需求** 页直接创建任务。

### 开启独立监督

1. 在 **设置 → 任务与工作区 → 独立监督** 选择审查模型，打开 **自动审查并续做**。
2. 在 Codex 的 **设置 → Hooks** 核对程序路径并信任 Silverwing。审查时会向所选模型发送本轮目标原文和必要证据。
3. 在 Windows 上，若不使用本机代理，先关闭 **用代理启动**。从 Silverwing 启动或重启 Codex，确认 **即时唤醒** 显示 **已连接**。
4. 在受管任务的主对话中新开一轮工作。到 **Codex 配置 → 会话** 查看最近的审查结果，或单独关闭该任务的监督。

## 可选集成

| 集成 | 用途 | 准备工作 |
| --- | --- | --- |
| Codex / Cursor | 打开任务工作区，Codex 可额外开启监督 | 单独安装相应工具。Codex CLI 审查使用桌面端的 ChatGPT 登录 |
| DeepSeek | 作为可选审查模型 | 配置本机 Harness 或在启动前设置 `DEEPSEEK_API_KEY` |
| Meegle / 飞书项目 | 查看需求和评论，从需求建任务 | 配置 Meegle CLI 和项目账号 |
| 资料 Git 同步 | 定时提交、拉取和推送任务资料 | 配置资料仓库并选择已有远程分支 |
| Genbu / Dragon | 查看 Tag 构建及 UAT 状态，提交青龙提测审批 | 在 **设置 → Genbu设置** 配置共用账号并检查连接 |

## 常见问题

**不用 Codex 或飞书项目也能用吗？** 可以。直接创建本地任务，使用 Git 审阅、任务资料和研发工具。管理 Git 工作区需要本机安装 Git。

**为什么 10 分钟后没有自动唤醒？** 先检查 Silverwing 主窗口是否仍在运行，以及即时唤醒是否已连接。最小化仍可监督。若正在等待审批、轮次已变化或 Codex 服务已失去响应，系统不会强行续做。

**进展会随任务资料上传吗？** 任务进展保存在任务根目录的 `process.json`，不参与 Silverwing 的资料 Git 同步。归档保留进展，删除整个任务目录会一并删除其中的本地文件。

## 文档

[独立监督指南](docs/codex-supervision.md)（[English](docs/codex-supervision.en.md)） · [任务与工作区](doc/日常使用/06-任务与工作区管理.md) · [使用与开发知识库](doc/Index.md) · [架构说明](docs/ARCHITECTURE.md) · [原生媒体（英文）](docs/NATIVE-MEDIA.md)

## 开源协议

Silverwing 使用 [MIT License](LICENSE)。第三方依赖保留各自的许可证和版权声明。
