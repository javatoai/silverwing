package desktop

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) settingsSkills(p palette) {
	settingsHelpCardWithActions(p, "Skill 来源", "读取 Git 来源目录后，可预览并安装 Skill。\n\n可添加包含 SKILL.md 的 Git 仓库。", func() {
		s.overflowMenu(p, "skill-sources-more", "更多 Skill 来源操作", false, func(m *overflowMenuBuilder) {
			m.Item("refresh-all", "重新读取所有来源").Icon("refresh").OnChoose(func() {
				s.act("skills.sources/catalog", "", "", "", "", "", nil)
			})
		})
	}, func() {
		sources := ui.NewMemoFunc(func() []map[string]any {
			s.observeSettingsView()
			return s.settingsUnit.state.settingsSkillSources
		}, func(a, b []map[string]any) bool { return reflect.DeepEqual(a, b) })
		ui.Show(func() bool { return len(sources.Get()) == 0 }, func() {
			settingsMuted(p, "还没有 Skill 来源，或尚未读取来源状态。")
		})
		ui.For(sources, func(wrapper map[string]any) string {
			return mapString(mapData(wrapper["source"]), "id")
		}, func(wrapper map[string]any) {
			source := mapData(wrapper["source"])
			status := mapData(wrapper["status"])
			sourceID := mapString(source, "id")
			name := firstNonEmpty(mapString(source, "name"), sourceID)
			skills := mapsFromData(dataValue(status, "skills"))
			ui.Column().Style(style.Width(style.Fill), style.Padding(12), style.Gap(8), style.Background(p.soft), style.Radius(10)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						settingsHelpLabel(p, name, "刷新来源后显示可用 Skill。", 12, 600)
						label(mapString(source, "repositoryUrl"), 10, p.muted).Style(style.SingleLine(true))
						label("来源分支 / 标签："+firstNonEmpty(mapString(source, "ref"), "默认分支"), 10, p.muted).Style(style.Wrap(true)).Selectable()
						roots := stringArray(mustArray(dataValue(status, "discoveredRoots")))
						if len(roots) > 0 {
							label(strings.Join(roots, " · "), 9, p.muted).Style(style.SingleLine(true))
						}
						if errText := skillSourceSnapshotUnavailable(status); errText != "" {
							label(errText, 10, p.amber).Style(style.LineHeight(1.35), style.Wrap(true))
						}
					})
					s.overflowMenu(p, "skill-source-more-"+sourceID, "更多来源操作 · "+name, false, func(m *overflowMenuBuilder) {
						m.Item("refresh", "刷新目录").Icon("refresh").OnChoose(func() {
							s.act("skills.sources/catalog", "", "", "", "", "", map[string]any{"sourceId": sourceID})
						})
						m.Separator()
						m.Item("remove", "移除来源").Icon("delete").Dangerous().OnChoose(func() {
							s.confirmNative("移除 Skill 来源", "将删除 SilverWing 中的仓库缓存和发现记录；已安装的 Skill 不会被卸载。", name, func() {
								s.act("skills.sources/remove", "", "", "", "", "", map[string]any{"sourceId": sourceID, "confirmed": true})
							})
						})
					})
				})
				if len(skills) == 0 {
					settingsMuted(p, "暂无 Skill。")
				}
				for _, skill := range skills {
					skillName := mapString(skill, "name")
					ownership := mapString(skill, "ownership")
					payload, remoteReady := skillSourceActionPayload(sourceID, skillName, status)
					key := sourceID + ":" + skillName
					ui.Row().Style(style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Background(p.surface), style.Radius(8)).Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
							settingsHelpLabel(p, skillName, mapString(skill, "description"), 11, 500)
							label(extensionOwnershipLabel(ownership), 10, p.muted)
							if ownership == "MANAGED" || ownership == "EXTERNAL" {
								origin := skillInstalledOriginText(skill)
								label(origin, 9, p.muted).Style(style.Wrap(true)).Selectable()
							}
						})
						actionButton("skill-preview-"+key, "file", "预览", p, false).Disabled(!remoteReady).OnClick(func() {
							s.act("skills.preview", "", "", "", "", "", payload)
						})
						switch ownership {
						case "MANAGED":
							s.overflowMenu(p, "skill-more-"+key, "更多 Skill 操作 · "+skillName, false, func(m *overflowMenuBuilder) {
								m.Item("update", "更新").Icon("refresh").Disabled(!remoteReady).OnChoose(func() {
									s.confirmNative("更新 Skill", "将备份当前版本，再安装此来源中的更新。", skillName, func() {
										payload["confirmed"] = true
										s.act("skills.update", "", "", "", "", "", payload)
									})
								})
								m.Separator()
								m.Item("uninstall", "卸载").Icon("delete").Dangerous().OnChoose(func() {
									s.confirmNative("卸载 Skill", "将先备份，再删除此来源中由 SilverWing 管理的 Skill。", skillName, func() {
										s.act("skills.remove", "", "", "", "", "", map[string]any{"sourceId": sourceID, "name": skillName, "confirmed": true})
									})
								})
							})
						case "EXTERNAL":
							actionButton("skill-takeover-"+key, "link", "接管", p, false).Disabled(!remoteReady).OnClick(func() {
								s.confirmNative("接管 Skill", "将备份并覆盖当前外部安装版本，之后由 SilverWing 管理更新与卸载。", skillName, func() {
									payload["takeOver"], payload["confirmed"] = true, true
									s.act("skills.install", "", "", "", "", "", payload)
								})
							})
						case "NOT_INSTALLED":
							actionButton("skill-install-"+key, "plus", "安装", p, false).Disabled(!remoteReady).OnClick(func() {
								s.confirmNative("安装 Skill", "将把来源中的 Skill 复制到 ~/.agents/skills。", skillName, func() {
									payload["takeOver"], payload["confirmed"] = false, true
									s.act("skills.install", "", "", "", "", "", payload)
								})
							})
						}
					})
				}
			})
		})
		actionButton("skill-source-add", "plus", "添加来源", p, false).OnClick(func() {
			s.openForm("skills.sources/save", "添加 Skill 来源", "", "", "", "", formField{key: "name", label: "显示名称"}, formField{key: "repositoryUrl", label: "Git 仓库地址"}, formField{key: "ref", label: "分支或标签（可留空）"}, formField{key: "skillRoot", label: "Skills 相对目录", value: "skills"})
		})
	})
}

func (s *app) localSkill(name string) map[string]any {
	for _, skill := range s.settingsUnit.state.settingsLocalSkills {
		if mapString(skill, "name") == name || mapString(skill, "directoryName") == name {
			return skill
		}
	}
	return nil
}

func newSettingsSourceID() string {
	return fmt.Sprintf("source-%x", time.Now().UTC().UnixNano())
}
