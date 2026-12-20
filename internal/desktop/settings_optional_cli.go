package desktop

import (
	"encoding/json"
	"strconv"

	"silverwing-go/internal/application"
)

func (s *app) settingsOptionalCLISwitch(p palette, tool, title string) {
	key := "optional-cli-" + tool
	settingsSwitchRowWithControl(p, "启用 "+title, "发送飞书消息。", func() {
		s.settingsBoundSwitchControl(key, "启用 "+title, false, func() bool { return s.optionalCLIScope(tool).enabled }, func(value bool) {
			s.saveSettingsConfigFields(application.ConfigFieldsUpdate{ObjectFields: map[string]map[string]json.RawMessage{
				"optionalCLIs": {tool: json.RawMessage(strconv.FormatBool(value))},
			}})
		}).Disabled(func() bool { s.observeSettingsView(); return s.busy })
	})
}

func (s *app) settingsOptionalCLIStatus(p palette, tool string) {
	status := s.optionalCLIStatus(tool)
	state, color := "检测中…", p.muted
	switch status.Phase {
	case application.OptionalCLIAvailable:
		state, color = "可用", p.green
	case application.OptionalCLIUnavailable:
		state, color = "不可用", p.amber
	case application.OptionalCLIDisabled:
		state = "已停用"
	}
	settingsToolStatusRow(p, "命令状态", state, color)
	if status.Version != "" {
		settingsToolStatusRow(p, "版本", status.Version, p.text)
	}
	if status.Source != "" {
		settingsToolStatusRow(p, "来源", cliStatusSourceLabel(status.Source), p.text)
	}
	if status.Error != "" {
		settingsToolStatusRow(p, "检测错误", status.Error, p.amber)
	}
}
