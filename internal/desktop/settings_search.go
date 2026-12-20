package desktop

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/domain"
)

type settingsSearchEntry struct{ page, title, aliases string }

// Labels and aliases only: never index configuration values or credentials.
var settingsSearchEntries = []settingsSearchEntry{
	{"cli-deepseek", "DeepSeek 状态", "DeepSeek Harness 登录 账号 可执行文件 路径 API Key"},
	{"supervision", "Codex 独立监督", "DeepSeek Codex CLI 订阅 审查模型 Loop 自动审查 续做 提示词 停滞 即时唤醒 检查连接 用代理启动 7897"},
	{"dev-tools", "全局默认开发工具", "默认IDE 默认编辑器"},
	{"dev-tools", "允许临时选择开发工具", "临时IDE 切换编辑器"},
	{"dev-tools", "IntelliJ IDEA", "IDEA 路径"},
	{"dev-tools", "WebStorm", "路径"},
	{"dev-tools", "PyCharm", "路径"},
	{"dev-tools", "Visual Studio Code", "VS Code vscode 路径"},
	{"dev-tools", "Android Studio", "路径"},
	{"dev-tools", "DevEco Studio", "路径"},
	{"proxy", "代理认证", "代理账号 代理密码 验证"},
	{"proxy", "不通过代理的地址", "代理例外 no_proxy"},
	{"proxy", "代理目标", "命令目标"},
	{"paths", "同步周期（分钟）", "自动同步周期 时间 间隔"},
	{"paths", "同步分支", "资料Git分支"},
	{"paths", "Git 仓库地址", "远程地址 资料仓库地址 repository"},
	{"project-instructions", "项目资料 Git 自动同步", "项目说明 " + domain.ProjectInstructionsDirectory + " 仓库地址 分支 周期 打开仓库 立即同步"},
	{"tool-visibility", "JSON", "格式化 压缩 转义"},
	{"tool-visibility", "日期时间", "时间戳 转换"},
	{"tool-visibility", "文本对比", "text diff"},
	{"tool-visibility", "杀端口", "端口占用"},
	{"tool-visibility", "Base64", "编码 解码"},
	{"tool-visibility", "二维码", "QR QRCode 生成 识别 扫码"},
	{"tool-visibility", "文字计数", "字数 字符数 汉字数 非空白 行数 字节数"},
	{"task-creation", "开启 AI 生成分支名和文件夹名", "AI命名开关"},
	{"task-creation", "拉取需求列表后自动预热命名", "AI预热"},
	{"tag", "全局 Tag 开关", "启用Tag"},
	{"tag", "允许在任务详情修改测试目标分支", "Tag目标编辑"},
	{"tag", "每任务最多保留 Tag 组", "历史保留数量"},
	{"cli-git", "Git 可执行文件", "gitExecutablePath 命令路径"},
	{"cli-codex", "Codex CLI 可执行文件", "codexExecutablePath 命令路径"},
	{"cli-meegle", "Meegle CLI 可执行文件", "meegleExecutablePath 命令路径"},
	{"cli-lark", "Lark CLI 可执行文件", "larkExecutablePath 命令路径 飞书机器人"},
	{"cli-lark", "Lark CLI 状态", "飞书 机器人 身份"},
	{"cli-lark", "启用 Lark CLI", "可选 CLI 飞书 开关"},
	{platformConnectionsPage, "共用平台账号", platformSettingsSection + " Genbu 设置 平台连接 平台链接 平台账号 密码 登录"},
	{platformConnectionsPage, "Genbu 连接", "genbu 玄武 启用 构建 发布 登录 状态 CLI 可执行文件 命令路径 genbuExecutablePath"},
	{platformConnectionsPage, "Dragon 连接", "dragon 青龙 启用 提测审批 登录 状态 CLI 可执行文件 命令路径 dragonExecutablePath"},
	{"basic", "界面主题", "外观 浅色 经典白色 深色 系统 theme"}, {"basic", "折叠工作空间导航", "最左侧 图标 宽度"},
	{"tool-visibility", "侧边栏展示", "导航 需求 生产发布 服务 Codex 代理启动 入口"},
	{"tool-visibility", "研发工具", "快捷工具 JSON 日期时间 时间戳 文本对比 diff 杀端口 端口占用 Base64 二维码 文字计数"},
	{"task-area", "任务详情工具栏", "Git 路径 提交 推送 终端 Git 工具组 路径工具组"}, {"task-area", "工作区卡片工具栏", "Git 路径 打开文件夹 Git 工具组 路径工具组"}, {"task-area", "需求链接和需求编号复制", "复制图标 信息复制"},
	{"task-paths", "任务目录", "任务根目录 taskRoot 工作区根目录 临时工作区 Tag 生产发布"},
	{"task-creation", "AI 申请 Worktree", "Codex sw 工作区 每次确认 人工审批 自动批准 免授权 自动复用同名分支"},
	{"task-creation", "任务打开工具", "创建后自动打开 Codex 工作区"},
	{"task-creation", "默认分支名规则", "分支名 feature 编号 num ai"}, {"task-creation", "AI 命名", "模型 预热 自动命名 文件夹"},
	{"task-creation", "AI 命名模型", "AI命名 模型"},
	{"paths", "本地仓库目录", "任务资料根目录 资料目录 requirements 研发 选择仓库 解除关联"}, {"paths", "任务角色名", "任务资料子目录 研发 子目录"}, {"paths", "默认展开目录层级", "折叠 目录树"},
	{"paths", "Git 自动同步", "资料同步 自动同步 仓库 分支 周期 立即同步 恢复"},
	{"agents", "全局说明", "AGENTS.md agent 指令 说明文档 markdown"},
	{"git", "Git 状态", "环境 身份 user.name user.email"}, {"git", "分支写保护", "保护分支 master commit push"},
	{"tag", "Tag 设置", "构建 发布 测试目标 分支 保留数量 历史"},
	{"skill-local", "本机 Skill", "本地 已安装 技能 浏览 SKILL.md"}, {"skill-sources", "Skill 来源", "技能 安装 来源 更新 接管 卸载"},
	{"dev-tools", "开发工具", "编辑器 IDE idea webstorm pycharm vscode android deveco 默认 临时 选择 检测 路径"},
	{"cli-git", "Git 状态", "Git 命令 路径 检测 可执行文件"}, {"cli-codex", "Codex CLI 状态", "codex 命令 路径 检测 可执行文件"},
	{"cli-meegle", "Meegle CLI 状态", "meego meegle 飞书 登录 账号 命令 路径 授权"}, {"cli-meegle", "Meegle 项目空间", "meego meegle 飞书 项目 key 短名 sprint 默认空间"},
	{"cli-meegle", "默认 Sprint 团队空间", "meego meegle 默认迭代 default sprint team space"},
	{"proxy", "网络代理", "proxy http https socks5 协议 代理主机 端口 认证 账号 密码 例外 目标 测试 清除"},
	{"config-backup", "配置与备份", "配置源码 手动备份 手动恢复 导入 导出 预览 ZIP backup"},
	{"app-data", "数据目录", "应用数据目录 home 存储 打开 复制 路径"}, {"logs", diagnosticsSettingsSection, "日志 错误 清理 复制 导出 diagnostics"},
	{"about", aboutSettingsSection, "版本 release github 仓库"},
}

func settingsSearch(query string) []settingsSearchEntry {
	var exact, results []settingsSearchEntry
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return results
	}
	titleQuery := strings.Join(words, " ")
	for _, entry := range settingsSearchEntries {
		text := entry.title + " " + entry.aliases
		// Genbu and Dragon share a settings page. Its legacy name belongs
		// to the common-account entry, not to each platform's CLI aliases.
		if entry.page != platformConnectionsPage {
			section, _ := settingsSectionForPage(entry.page)
			text = section.name + " " + text
		}
		text = strings.ToLower(text)
		compact := strings.ReplaceAll(text, " ", "")
		matches := true
		for _, word := range words {
			if !strings.Contains(text, word) && !strings.Contains(compact, word) {
				matches = false
				break
			}
		}
		if matches {
			if strings.EqualFold(entry.title, titleQuery) {
				exact = append(exact, entry)
			} else {
				results = append(results, entry)
			}
		}
	}
	return append(exact, results...)
}

func (s *app) openSettingsSearchResult(entry settingsSearchEntry) {
	if s.navigateSettingsPage(entry.page, entry.title) {
		s.settingsUnit.state.settingsSearchQuery = ""
	}
}

func (s *app) renderSettingsContent(p palette, view *settingsView) {
	state := &s.settingsUnit.state
	if state.settingsContentScrolls == nil {
		state.settingsContentScrolls = make(map[string]*ui.ScrollState)
	}
	key := s.settingsContentKey()
	scroll := state.settingsContentScrolls[key]
	if scroll == nil {
		scroll = ui.NewScrollState()
		state.settingsContentScrolls[key] = scroll
	}
	bottom := func() float32 {
		if view.reveal.Get().title != "" {
			return 96
		}
		return 0
	}
	content := ui.ScrollView().Key("settings-content-"+key).Style(style.Grow(1), style.MinHeight(0), style.Gap(14), style.Padding(0), style.PaddingBottom(bottom)).TrackScroll(scroll)
	stopReveal := func() {
		if target := view.reveal.Peek(); target.pending {
			view.markRevealHandled(target)
		}
	}
	content.OnScroll(func(ui.ScrollEvent) bool {
		stopReveal()
		return false
	})
	content.OnPointer(func(event ui.PointerEvent) {
		if event.Kind == ui.PointerPress {
			stopReveal()
		}
	})
	interaction := ui.Untrack(scroll.InteractionVersion)
	ui.Watch(scroll.InteractionVersion, func(current, _ uint64) {
		if current != interaction {
			interaction = current
			stopReveal()
		}
	})
	ui.Watch(content.FocusWithin, func(focused, _ bool) {
		if focused {
			stopReveal()
		}
	})
	if settingsSearchWholePage(state.settingsPage) {
		ui.Watch(view.reveal.Get, func(target, _ settingsRevealTarget) {
			if target.pending && target.ready && !view.revealHandled(target) {
				scroll.ScrollTo(0, 0)
				view.markRevealHandled(target)
			}
		})
	}
	content.Children(func() { s.settingsPageContent(p) })
}

func settingsSearchWholePage(page string) bool {
	switch page {
	case "logs", "about", "app-data":
		return true
	}
	return false
}
