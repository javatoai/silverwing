package domain

import "strings"

type OptionalCLISettings struct {
	Lark *bool `json:"lark"`
}

func (cfg AppConfig) OptionalCLIEnabled(tool string) bool {
	if tool == "lark" && cfg.OptionalCLIs.Lark != nil {
		return *cfg.OptionalCLIs.Lark
	}
	return cfg.OptionalCLIPath(tool) != ""
}

func (cfg AppConfig) OptionalCLIPath(tool string) string {
	var path *string
	switch tool {
	case "lark":
		path = cfg.LarkExecutablePath
	}
	if path == nil {
		return ""
	}
	return strings.TrimSpace(*path)
}
