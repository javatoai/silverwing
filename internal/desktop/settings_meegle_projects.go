package desktop

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) settingsMeegleProjects(p palette) {
	settingsHelpCard(p, "Meegle 项目空间", "配置空间 Key 与短名，用于需求列表查询。", func() {
		projects := func() []map[string]any {
			s.observeSettingsView()
			return mapsFromArray(s.configArray("meegleProjects"))
		}
		ui.DynamicOn(func() int { return len(projects()) }, func(count int) {
			current := projects()
			if count == 0 {
				settingsMuted(p, "尚未配置 Meegle 项目空间。")
			}
			observe := func() {
				readDraft := s.settingsMeegleProjectsDraftReader(projects())
				readLatest := func() string {
					encoded, _ := json.Marshal(readDraft())
					return string(encoded)
				}
				s.observeSettingsAutosave("settings:meegle-projects", readLatest(), s.saveSettingsMeegleProjectsAutosave, readLatest)
			}
			observe()
			for index, project := range current {
				id := fmt.Sprint(index)
				key, name := mapString(project, "project_key"), mapString(project, "simple_name")
				ui.Row().Style(style.Gap(7)).Children(func() {
					s.settingsTextInput(s.input("setting:meegle-project-key:"+id, key)).Placeholder("项目 Key").Key("meegle-project-key-"+id).
						Style(style.Grow(1), style.Height(34)).OnChange(observe)
					s.settingsTextInput(s.input("setting:meegle-project-name:"+id, name)).Placeholder("短名").Key("meegle-project-name-"+id).
						Style(style.Grow(1), style.Height(34)).OnChange(observe)
					iconButton("meegle-project-remove-"+id, "delete", "删除项目空间", p).
						Disabled(func() bool { s.observeSettingsView(); return s.busy }).OnClick(func() {
						s.cancelSettingsAutosave("settings:meegle-projects")
						draft := s.settingsMeegleProjectsDraftReader(projects())()
						for _, row := range draft {
							row["project_key"] = strings.TrimSpace(mapString(row, "project_key"))
							row["simple_name"] = strings.TrimSpace(mapString(row, "simple_name"))
						}
						s.saveMeegleProjectSettings(removeMapIndex(draft, index))
					})
				})
			}
		})
		s.settingsMeegleDefaultSprintProject(p)
		ui.Row().Key("meegle-project-add-row").Style(style.Gap(8)).Children(func() {
			button := ui.ButtonBase().Key("meegle-project-add").Style(style.Direction(style.Horizontal), style.Gap(6), style.Height(34), style.Padding(0, 12), style.Radius(17), style.Align(style.Center), style.BorderWidth(1), style.BorderColor(p.line)).Label("添加项目空间").Disabled(func() bool { s.observeSettingsView(); return s.busy })
			button.Children(func() { icon("plus", 15, p.text); label("添加项目空间", 12, p.text) })
			button.OnClick(func() {
				if state := s.settingsUnit.state.meegleProjectCatalog; state != nil && state.pickerOpen {
					s.closeMeegleProjectPicker()
				} else {
					s.openMeegleProjectPicker()
				}
				s.publishSettingsView()
			})
			s.renderMeegleProjectPicker(p, button)
		})
	})
}

func (s *app) settingsMeegleProjectsDraftReader(projects []map[string]any) func() []map[string]any {
	var inputs []struct{ key, name *string }
	for index, project := range projects {
		id := fmt.Sprint(index)
		inputs = append(inputs, struct{ key, name *string }{
			s.input("setting:meegle-project-key:"+id, mapString(project, "project_key")),
			s.input("setting:meegle-project-name:"+id, mapString(project, "simple_name")),
		})
	}
	return func() []map[string]any {
		draft := make([]map[string]any, 0, len(inputs))
		for _, input := range inputs {
			draft = append(draft, map[string]any{"project_key": *input.key, "simple_name": *input.name})
		}
		return draft
	}
}

func (s *app) saveSettingsMeegleProjectsAutosave(value string) {
	var captured []map[string]any
	if err := json.Unmarshal([]byte(value), &captured); err != nil || captured == nil {
		s.lastError = "无法读取 Meegle 项目设置草稿。"
		return
	}
	for _, project := range captured {
		project["project_key"] = strings.TrimSpace(mapString(project, "project_key"))
		project["simple_name"] = strings.TrimSpace(mapString(project, "simple_name"))
	}
	config, err := s.settingsConfigMap()
	if err != nil {
		s.lastError = err.Error()
		return
	}
	config["meegleProjects"] = captured
	s.saveSettingsConfigMap(config, "meegleProjects")
}
