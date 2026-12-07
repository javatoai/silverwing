package desktop

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"silverwing-go/internal/domain"
)

var settingsProxyTargets = [...]struct {
	id                 domain.CommandProxyTarget
	title, description string
}{
	{domain.ProxyTargetCodex, "Codex CLI", "AI 命名与 Codex 扩展。"},
}

func (s *app) renderGitEnvironment(p palette) {
	settingsToolStatusRow(p, "Git 版本", firstNonEmpty(mapString(s.settingsUnit.state.settingsGitEnvironment, "gitVersion"), "未读取到"), p.text)
	settingsToolStatusRow(p, "系统用户", firstNonEmpty(mapString(s.settingsUnit.state.settingsGitEnvironment, "systemUser"), "未读取到"), p.text)
	settingsToolStatusRow(p, "全局用户名", gitValueSummary(dataValue(s.settingsUnit.state.settingsGitEnvironment, "globalUserName")), p.text)
	settingsToolStatusRow(p, "全局邮箱", gitValueSummary(dataValue(s.settingsUnit.state.settingsGitEnvironment, "globalUserEmail")), p.text)
	credentialHelpers := gitConfigSummaries(dataValue(s.settingsUnit.state.settingsGitEnvironment, "globalCredentialHelpers"))
	settingsToolStatusRow(p, "凭据助手", firstNonEmpty(strings.Join(credentialHelpers, "\n"), "未配置"), p.text)
	keySettings := gitConfigSummaries(dataValue(s.settingsUnit.state.settingsGitEnvironment, "globalKeyConfig"))
	settingsToolStatusRow(p, "关键配置", firstNonEmpty(strings.Join(keySettings, "\n"), "未配置"), p.text)
	for _, errText := range mapsString(dataValue(s.settingsUnit.state.settingsGitEnvironment, "errors")) {
		settingsToolStatusRow(p, "环境读取错误", errText, p.amber)
	}
}

func gitValueSummary(value any) string {
	data := mapData(value)
	if len(data) == 0 {
		return "未配置"
	}
	return firstNonEmpty(mapString(data, "value"), "未配置") + gitOriginSuffix(data)
}

func gitConfigSummaries(value any) []string {
	entries := mapsFromData(value)
	result := make([]string, 0, len(entries))
	for _, entry := range entries {
		result = append(result, mapString(entry, "key")+"="+mapString(entry, "value")+gitOriginSuffix(entry))
	}
	return result
}

func gitOriginSuffix(entry map[string]any) string {
	origin := mapString(entry, "origin")
	if origin == "" {
		return ""
	}
	return "  [" + origin + "]"
}

func (s *app) settingsProxy(p palette) {
	settingsHelpCard(p, "网络代理", "仅为启用的目标使用代理，例外地址以逗号分隔。", func() {
		proxy := proxyParts(s.configString("commandProxyUrl"))
		protocol := s.input("setting:proxy-scheme", proxy[0])
		host := s.input("setting:proxy-host", proxy[1])
		port := s.input("setting:proxy-port", proxy[2])
		noProxy := s.input("setting:proxy-no-proxy", s.configString("commandProxyNoProxy"))
		username := s.input("setting:proxy-username", s.configString("commandProxyUsername"))
		password := s.input("setting:proxy-password", s.configString("commandProxyPassword"))
		useAuth := s.configString("commandProxyUsername") != "" || s.configString("commandProxyPassword") != ""
		authentication := s.localSettingBool("proxy-auth-enabled", useAuth)
		passwordVisible := s.localSettingBool("proxy-password-visible", false)
		selectedTargets := stringArray(s.readConfigArray("commandProxyTargets"))
		var targetInputs [len(settingsProxyTargets)]*bool
		for i, item := range settingsProxyTargets {
			id := string(item.id)
			targetInputs[i] = s.settingsBoolInput("proxy-target:"+id, containsString(selectedTargets, id))
		}
		readDraft := func() settingsProxyDraft {
			targets := []string{}
			for index, input := range targetInputs {
				if *input {
					targets = append(targets, string(settingsProxyTargets[index].id))
				}
			}
			return settingsProxyDraft{scheme: *protocol, host: *host, port: *port, noProxy: *noProxy,
				username: *username, password: *password, authentication: *authentication, targets: targets}
		}
		save := func() { s.observeSettingsProxyAutosave(readDraft) }
		save()
		ui.Row().Style(style.Gap(8)).Children(func() {
			label("协议", 11, p.muted).Style(style.Width(48))
			for _, choice := range []string{"http", "https", "socks5"} {
				selected := func() bool {
					s.observeSettingsView()
					return *protocol == choice
				}
				s.settingsBoundChoice(p, "proxy-scheme-"+choice, strings.ToUpper(choice), selected, func() {
					*protocol = choice
					save()
				})
			}
			s.settingsTextInput(host).Placeholder("代理主机").Key("proxy-host").Style(style.Grow(1), style.Height(36)).OnChange(save)
			s.settingsTextInput(port).Placeholder("端口").Key("proxy-port").Style(style.Width(110), style.Height(36)).OnChange(save)
		})
		settingsReveal(ui.Column().Style(style.Gap(5)), p, "不通过代理的地址").Children(func() {
			label("不通过代理的地址", 11, p.muted)
			s.settingsTextInput(noProxy).Placeholder("*.example.com, 192.168.*").Key("proxy-no-proxy").Style(style.Width(style.Fill), style.Height(36)).OnChange(save)
		})
		settingsAuthChanged := func() {
			if !*authentication {
				*passwordVisible = false
			}
			save()
			s.publishSettingsView()
		}
		s.settingsSwitchRow(p, "proxy-auth-enabled", "代理认证", "需要账号密码时启用。", authentication, settingsAuthChanged)
		ui.Row().Style(style.Gap(8)).Disabled(func() bool { s.observeSettingsView(); return !*authentication }).Children(func() {
			s.settingsTextInput(username).Placeholder("账号").Key("proxy-username").Style(style.Grow(1), style.Height(36)).OnChange(save)
			visible := s.settingsBoolSignal(passwordVisible)
			s.settingsTextInput(password).Placeholder("密码").Password(func() bool { return !visible.Get() }).OnChange(save).
				Key("proxy-password").Style(style.Grow(1), style.Height(36)).Label("代理密码")
			ui.DynamicOn(visible.Get, func(shown bool) {
				buttonText := "显示密码"
				if shown {
					buttonText = "隐藏密码"
				}
				actionButton("proxy-password-visibility", "eye", buttonText, p, false).OnClick(func() {
					*passwordVisible = !visible.Peek()
					visible.Set(*passwordVisible)
				})
			})
		})
		settingsReveal(ui.Column(), p, "代理目标").Children(func() {
			label("代理目标", 12, p.text).Style(style.FontWeight(500))
			for index, target := range settingsProxyTargets {
				s.settingsSwitchRow(p, "proxy-target-"+string(target.id), target.title, target.description, targetInputs[index], save)
			}
		})
		ui.Row().Style(style.Gap(8)).Children(func() {
			actionButton("proxy-test", "search", "测试代理", p, false).OnClick(func() {
				s.act("proxy.test", "", "", "", "", "", map[string]any{"url": proxyURL(*host, *port, *protocol)})
			})
			actionButton("proxy-clear", "close", "清除代理", p, false).OnClick(func() {
				*protocol, *host, *port, *noProxy, *username, *password = "http", "", "80", "", "", ""
				*authentication = false
				*passwordVisible = false
				for _, input := range targetInputs {
					*input = false
				}
				save()
				s.publishSettingsView()
			})
		})
	})
}

func (s *app) settingsGit(p palette) {
	c := ui.Current()
	settingsHelpCardWithActions(p, "Git 状态", "本机 Git 与全局身份配置。", func() {
		s.overflowMenu(p, "settings-git-more", "更多 Git 操作", false, func(menu *overflowMenuBuilder) {
			menu.Item("refresh", "刷新 Git 状态").Icon("refresh").Disabled(s.busy).OnChoose(func() {
				s.act("git.environment", "", "", "", "", "", nil)
			})
			menu.Separator()
			menu.Item("copy-result", "复制结果").Icon("copy").Disabled(mapString(s.settingsUnit.state.settingsGitEnvironment, "copyText") == "").OnChoose(func() {
				s.copyTextToClipboard(c, mapString(s.settingsUnit.state.settingsGitEnvironment, "copyText"), "")
			})
			status := s.settingsUnit.state.settingsCLIStatus["git"]
			resolved := firstNonEmpty(mapString(s.settingsUnit.state.settingsGitEnvironment, "gitExecutable"), mapString(status, "command"), mapString(status, "commandPath"))
			s.settingsCLICommandMenuItems(menu, "git", resolved)
		})
	}, func() {
		type gitView struct {
			cli         settingsCLIStatusViewKey
			environment string
		}
		ui.DynamicOn(func() gitView {
			data, _ := json.Marshal(s.settingsUnit.state.settingsGitEnvironment)
			return gitView{s.settingsCLIStatusViewKey("git"), string(data)}
		}, func(gitView) {
			gitStatus, gitColor := settingsToolAvailability(s.settingsUnit.state.settingsCLIStatus["git"], p)
			if _, checked := s.settingsUnit.state.settingsCLIStatus["git"]["installed"].(bool); !checked && strings.TrimSpace(mapString(s.settingsUnit.state.settingsGitEnvironment, "gitVersion")) != "" {
				gitStatus, gitColor = "可用", p.green
			}
			settingsToolStatusRow(p, "命令状态", gitStatus, gitColor)
			if message := s.settingsUnit.state.settingsCLIErrors["git"]; message != "" {
				settingsToolStatusRow(p, "检测错误", message, p.amber)
			}
			if source := mapString(s.settingsUnit.state.settingsCLIStatus["git"], "source"); source != "" {
				settingsToolStatusRow(p, "来源", cliStatusSourceLabel(source), p.text)
			}
			if len(s.settingsUnit.state.settingsGitEnvironment) == 0 {
				settingsToolStatusRow(p, "Git 环境", "未检查", p.muted)
			} else {
				s.renderGitEnvironment(p)
			}
		})
	})
	s.settingsCLIDependency(p, "git", "Git 命令配置")
	settingsHelpCard(p, "分支写保护", "匹配实际分支完整名称，忽略大小写。\n\n启用后会禁用受保护分支上的 Commit、Push、Commit & Push，以及需要写入分支的测试 Tag 流程。", func() {
		branches := ui.NewMemoFunc(func() []string {
			s.observeSettingsView()
			return stringArray(s.configArray("blockedGitWriteBranches"))
		}, slices.Equal[[]string])
		ui.For(branches, func(branch string) string { return branch }, func(branch string) {
			ui.Row().Style(style.Height(32), style.Padding(0, 10), style.Gap(8), style.Background(p.soft), style.Radius(8)).Children(func() {
				label(branch, 11, p.text).Style(style.Grow(1))
				iconButton("protected-branch-remove-"+branch, "close", "移除写保护分支", p).OnClick(func() {
					s.saveConfigField("blockedGitWriteBranches", removeString(branches.Peek(), branch))
				})
			})
		})
		value := s.input("setting:blocked-git-branch", "")
		add := func() {
			branch, list := strings.TrimSpace(*value), branches.Peek()
			if branch != "" && !containsFold(list, branch) {
				s.saveConfigField("blockedGitWriteBranches", append(list, branch))
				*value = ""
				s.publishSettingsView()
			}
		}
		ui.Row().Style(style.Gap(8)).Children(func() {
			s.settingsTextInput(value).Placeholder("例如 master").OnSubmit(add).Key("blocked-git-branch").Style(style.Grow(1), style.Height(36))
			actionButton("blocked-git-branch-add", "plus", "添加", p, false).OnClick(add)
		})
	})
}

func (s *app) settingsBranchNaming(p palette) {
	settingsHelpCard(p, "分支名设置", "{num} 表示需求编号，{ai} 表示 AI 英文描述；没有 {ai} 时不会追加描述。", func() {
		s.settingsTextRow(p, "defaultBranchPrefix", "默认分支名规则", "例如 feature/{num}_{ai}", false, func(value string) {
			value = strings.TrimSpace(value)
			if strings.ContainsAny(value, " \t\r\n") {
				s.lastError = "默认分支名前缀不能包含空白字符。"
				return
			}
			s.saveConfigField("defaultBranchPrefix", value)
		})
	})
}

func (s *app) settingsTag(p palette) {
	settingsHelpCard(p, "Tag 设置", "全局开关会影响 Tag 导航、构建入口与其他 Tag 配置。", func() {
		s.settingsSwitch(p, "tagEnabled", "全局 Tag 开关", "启用后显示 Tag 页面、构建入口与 Tag 配置。", false)
		s.settingsSwitch(p, "allowTaskTagTargetEditing", "允许在任务详情修改测试目标分支", "修改只影响当前任务对应模块。", false)
		maxGroups := s.input("setting:tagHistoryMaxGroups", fmt.Sprint(s.configInt("tagHistoryMaxGroups", 3)))
		observe := func() {
			s.autosaveSettingsInput("settings:tagHistoryMaxGroups", maxGroups, func(value string) {
				count, err := parseBoundedInt(value, 1, 1000)
				if err != nil {
					s.lastError = "Tag 组保留数量必须在 1 到 1000 之间。"
					return
				}
				s.saveConfigField("tagHistoryMaxGroups", count)
			})
		}
		observe()
		ui.Column().Style(style.Gap(4)).Children(func() {
			settingsHelpLabel(p, "每任务最多保留 Tag 组", "按最近更新时间保留，超过后清理最旧的整组记录。范围：1–1000。", 11, 400)
			s.settingsTextInput(maxGroups).Placeholder("1 到 1000").Key("tag-history-max-groups").Style(style.Width(180), style.Height(36)).OnChange(observe)
		})
	})
}

func (s *app) settingsLogs(p palette) {
	c := ui.Current()
	settingsHelpCard(p, "", "", func() {
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			actionButton("logs-refresh", "refresh", "刷新日志", p, false).OnClick(func() {
				s.act("logs.list", "", "", "", "", "", map[string]any{"filter": "recent"})
			})
			actionButton("logs-open-folder", "folder", "打开日志目录", p, false).OnClick(func() {
				s.act("system.logs", "", "", "", "", "", nil)
			})
			ui.Spacer()
			s.settingsLogsClearButton(p)
			s.overflowMenu(p, "logs-more", "更多日志操作", false, func(menu *overflowMenuBuilder) {
				menu.Item("refresh-status", "刷新本地状态").Icon("refresh").OnChoose(func() {
					s.act("task.refresh", "", "", "", "", "", nil)
				})
				menu.Item("copy-latest", "复制最新错误").Icon("copy").Disabled(len(s.settingsUnit.state.settingsLogEntries) == 0).OnChoose(func() {
					if entries := s.settingsUnit.state.settingsLogEntries; len(entries) > 0 {
						s.copyTextToClipboard(c, formatLogEntry(entries[0]), "最新错误已复制")
					}
				})
				menu.Item("copy-all", "复制全部错误").Icon("copy").Disabled(len(s.settingsUnit.state.settingsLogEntries) == 0).OnChoose(func() {
					if entries := s.settingsUnit.state.settingsLogEntries; len(entries) > 0 {
						s.copyTextToClipboard(c, formatLogEntries(entries), "错误日志已复制")
					}
				})
				menu.Item("export", "导出诊断信息").Icon("save").OnChoose(func() {
					s.chooseSavePath("导出诊断信息", filepath.Join(s.snapshot.Home, "silverwing-diagnostics.zip"), []mygo.FileFilter{{Name: "压缩文件", Extensions: []string{"zip"}}}, func(path string) {
						s.act("diagnostics.export", "", "", "", path, "", nil)
					})
				})
			})
		})
		type logRow struct{ timestamp, event, message string }
		rows := ui.NewMemoFunc(func() []logRow {
			s.observeSettingsView()
			result := make([]logRow, 0, len(s.settingsUnit.state.settingsLogEntries))
			for _, entry := range s.settingsUnit.state.settingsLogEntries {
				result = append(result, logRow{firstNonEmpty(mapString(entry, "timestamp"), "未知时间"), mapString(entry, "event"), mapString(entry, "message")})
			}
			return result
		}, slices.Equal[[]logRow])
		ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
			settingsMuted(p, "暂无错误记录。")
		}, func() {
			type indexedLog struct {
				index int
				row   logRow
			}
			ui.ForStore(func() []indexedLog {
				list := rows.Get()
				items := make([]indexedLog, len(list))
				for i, row := range list {
					items[i] = indexedLog{i, row}
				}
				return items
			}, func(item indexedLog) int { return item.index }, func(item *ui.Store[indexedLog]) {
				ui.Column().Key(fmt.Sprintf("log-entry-%d", item.Peek().index)).Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(4), style.Background(p.soft), style.Radius(8)).Children(func() {
					ui.Text(func() string { row := item.Get().row; return row.timestamp + " · " + row.event }).
						Style(style.FontSize(10), style.TextColor(p.muted), style.SingleLine(true))
					ui.Text(func() string { return item.Get().row.message }).
						Style(style.FontSize(11), style.TextColor(p.text), style.LineHeight(1.45)).Selectable()
				})
			})
		})
	})
}

func (s *app) settingsDraftPath(key string) *string {
	return s.input("setting:"+key, s.configString(key))
}

func (s *app) settingsProxyDraftValue(key, value string) *string {
	return s.input("setting:"+key, value)
}

func proxyParts(raw string) [3]string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return [3]string{"http", "", "80"}
	}
	if endpoint, err := url.Parse(raw); err == nil && endpoint.Scheme != "" && endpoint.Host != "" {
		return [3]string{strings.ToLower(endpoint.Scheme), endpoint.Hostname(), endpoint.Port()}
	}
	return [3]string{"http", raw, "80"}
}

func proxyURL(host, port, scheme string) string {
	host, port = strings.TrimSpace(host), strings.TrimSpace(port)
	if host == "" {
		return ""
	}
	if scheme == "" {
		scheme = "http"
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	return strings.ToLower(scheme) + "://" + net.JoinHostPort(host, port)
}

func formatLogEntry(entry map[string]any) string {
	return strings.TrimSpace(strings.Join([]string{
		firstNonEmpty(mapString(entry, "timestamp"), "未知时间") + " · " + mapString(entry, "event"),
		mapString(entry, "message"),
	}, "\n"))
}

func formatLogEntries(entries []map[string]any) string {
	lines := make([]string, 0, len(entries)*2)
	for _, entry := range entries {
		if value := formatLogEntry(entry); value != "" {
			lines = append(lines, value)
		}
	}
	return strings.Join(lines, "\n\n")
}
