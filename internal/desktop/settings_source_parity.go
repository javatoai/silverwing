package desktop

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func (s *app) settingsMeegleDefaultSprintProject(p palette) {
	selectedLabel := func() string {
		s.observeSettingsView()
		key := s.configString("meegleDefaultSprintProjectKey")
		if key == "" {
			return "未指定"
		}
		for _, project := range mapsFromArray(s.configArray("meegleProjects")) {
			if mapString(project, "project_key") == key {
				return meegleProjectLabel(project)
			}
		}
		return key
	}
	settingsHelpLabel(p, "默认 Sprint 团队空间", "多个 Sprint 同时进行时，优先选择此空间中唯一进行中的 Sprint；仍有多个时手动选择。", 12, 600)
	button := ui.ButtonBase().Key("meegle-default-sprint-project-picker").Style(style.Direction(style.Horizontal),
		style.Height(36), style.Width(style.Fill), style.Padding(0, 12), style.Gap(8), style.Radius(8),
		style.BorderWidth(1), style.BorderColor(p.line), style.Background(p.surface)).Label(selectedLabel)
	button.Children(func() {
		ui.Text(selectedLabel).Style(style.FontSize(11), style.TextColor(p.text), style.Grow(1), style.SingleLine(true))
		icon("chevron-down", 14, p.muted)
	})
	button.Menu(func(menu *ui.Menu) {
		selectedKey := s.configString("meegleDefaultSprintProjectKey")
		menu.Item("未指定").Disabled(s.busy || selectedKey == "").OnClick(func() {
			s.saveConfigField("meegleDefaultSprintProjectKey", nil)
		})
		for _, project := range mapsFromArray(s.configArray("meegleProjects")) {
			projectKey := strings.TrimSpace(mapString(project, "project_key"))
			projectLabel := meegleProjectLabel(project)
			menu.Item(projectLabel).Disabled(s.busy || projectKey == selectedKey).OnClick(func() {
				s.saveConfigField("meegleDefaultSprintProjectKey", nullableString(projectKey))
			})
		}
	})
}

func meegleProjectLabel(project map[string]any) string {
	name := strings.TrimSpace(mapString(project, "simple_name"))
	key := strings.TrimSpace(mapString(project, "project_key"))
	if name == "" {
		return key
	}
	if key == "" {
		return name
	}
	return name + " · " + key
}

func (s *app) saveMeegleProjectSettings(projects []map[string]any) {
	s.saveMeegleProjectSettingsWithPickerToken(projects, "", "")
}

func (s *app) saveMeegleProjectSettingsWithPickerToken(projects []map[string]any, token, projectKey string) bool {
	current := mapsFromArray(s.configArray("meegleProjects"))
	if token == "" && s.settingsAutosaveDraftPending("settings:meegle-projects") {
		draft := s.settingsMeegleProjectsDraftReader(current)()
		for _, project := range projects {
			for index, saved := range current {
				if mapString(project, "project_key") == mapString(saved, "project_key") {
					project["project_key"], project["simple_name"] = draft[index]["project_key"], draft[index]["simple_name"]
					break
				}
			}
		}
	}
	for _, project := range projects {
		project["project_key"] = strings.TrimSpace(mapString(project, "project_key"))
		project["simple_name"] = strings.TrimSpace(mapString(project, "simple_name"))
	}
	config, err := s.settingsConfigMap()
	if err != nil {
		s.lastError = err.Error()
		if state := s.settingsUnit.state.meegleProjectCatalog; token != "" && state != nil {
			state.pickerSaveError = "添加项目空间失败：" + err.Error()
		}
		return false
	}
	config["meegleProjects"] = projects
	if token == "" {
		s.cancelSettingsAutosave("settings:meegle-projects")
		s.saveSettingsConfigMap(config, "meegleProjects")
		return true
	}
	if s.busy {
		s.lastError = "当前有操作正在执行，请等待完成或取消后重试。"
		if state := s.settingsUnit.state.meegleProjectCatalog; state != nil {
			state.pickerSaveError = "添加失败：当前有操作正在执行，请稍后重试。"
		}
		return false
	}
	baseline, err := s.settingsConfigMap()
	if err != nil {
		s.lastError = err.Error()
		if state := s.settingsUnit.state.meegleProjectCatalog; state != nil {
			state.pickerSaveError = "添加项目空间失败：" + err.Error()
		}
		return false
	}
	update, err := settingsConfigFieldsUpdate(baseline, config, []string{"meegleProjects"})
	if err != nil {
		s.lastError = "无法编码设置：" + err.Error()
		if state := s.settingsUnit.state.meegleProjectCatalog; state != nil {
			state.pickerSaveError = s.lastError
		}
		return false
	}
	if len(update.Fields)+len(update.ObjectFields) == 0 {
		if state := s.settingsUnit.state.meegleProjectCatalog; state != nil {
			state.pickerSaveError = "所选项目空间没有产生可保存的配置变化。"
		}
		return false
	}
	s.act("config.fields.save", "", "", "", "", "", map[string]any{
		"update":                            update,
		"meegleProjectPickerSaveToken":      token,
		"meegleProjectPickerSaveProjectKey": projectKey,
	})
	return true
}

func (s *app) saveSettingsCLIPath(key, value string) {
	config, err := s.settingsConfigMap()
	if err != nil {
		s.lastError = err.Error()
		return
	}
	normalized := strings.TrimSpace(value)
	config[key] = nullableString(normalized)
	tool := map[string]string{"meegleExecutablePath": "meegle"}[key]
	if tool != "" {
		if s.busy {
			s.lastError = "当前有操作正在执行，请等待完成或取消后重试。"
			return
		}
		raw, err := json.Marshal(config[key])
		if err != nil {
			s.lastError = "无法编码设置：" + err.Error()
			return
		}
		update := application.ConfigFieldsUpdate{Fields: map[string]json.RawMessage{key: raw}}
		s.act("config.fields.save", "", "", "", "", "", map[string]any{
			"update": update, "settingsCLIPathSave": settingsCLIPathSaveScope{Tool: tool, Path: normalized, Home: s.snapshot.Home},
		})
		return
	}
	s.saveSettingsConfigMap(config, key)
}

type settingsCLIPathSaveScope struct{ Tool, Path, Home string }

// Called after the successful save's snapshot is applied. Authentication and
// status requests must capture the new command/home, never the previous draft.
func (s *app) afterSettingsCLIPathSave(action application.Action) {
	if action.Kind != "config.fields.save" || s.page != "settings" {
		return
	}
	scope, ok := action.Payload["settingsCLIPathSave"].(settingsCLIPathSaveScope)
	if !ok || scope.Tool != "meegle" || scope.Home != s.snapshot.Home || !s.settingsCLIPageActive(scope.Tool) {
		return
	}
	key := scope.Tool + "ExecutablePath"
	update, ok := action.Payload["update"].(application.ConfigFieldsUpdate)
	if !ok || len(update.Fields) != 1 || len(update.ObjectFields) != 0 || update.Fields[key] == nil || s.configString(key) != scope.Path {
		return
	}
	var requested *string
	if json.Unmarshal(update.Fields[key], &requested) != nil || (requested == nil && scope.Path != "") || (requested != nil && strings.TrimSpace(*requested) != scope.Path) {
		return
	}
	s.act("cli.status", "", "", "", "", "", map[string]any{"tool": scope.Tool, "force": true})
}

func (s *app) settingsRequirementCopyIcons(p palette) {
	s.settingsBoundSwitch(p, "showTaskAreaRequirementCopyIcons", "需求链接和需求编号复制", "显示需求链接与需求编号旁的复制图标。", func() bool {
		return s.configBool("showTaskAreaCopyIcons", true) && s.configBool("showTaskAreaRequirementCopyIcons", true)
	}, func(value bool) {
		config, err := s.settingsConfigMap()
		if err != nil {
			s.lastError = err.Error()
			return
		}
		config["showTaskAreaCopyIcons"] = true
		config["showTaskAreaRequirementCopyIcons"] = value
		s.saveSettingsConfigMap(config, "showTaskAreaCopyIcons", "showTaskAreaRequirementCopyIcons")
	})
}
