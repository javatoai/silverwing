package desktop

import "silverwing-go/internal/materialbrowser"

func (s *app) materialsWithPermissions() materialbrowser.Source {
	src := s.currentMaterials()
	if src.Permissions.Kind != "" {
		return src
	}
	var subdirectory string
	if config, err := s.readCurrentAppConfig(); err == nil && config.RequirementMaterialsSubdirectory != nil {
		subdirectory = *config.RequirementMaterialsSubdirectory
	}
	return src.WithLegacyPermissions(subdirectory)
}

func (s *app) materialsWritable(path string, allowRoot bool) bool {
	return s.materialsWithPermissions().Permissions.Writable(path, allowRoot)
}

func (s *app) materialsDefaultDirectory() string {
	return s.materialsWithPermissions().DefaultDirectory()
}

func (s *app) requireMaterialsWritable(path string, allowRoot bool) bool {
	if s.materialsWritable(path, allowRoot) {
		return true
	}
	s.lastError = "该资料目录只允许读取和复制，请在正式资料目录或 temp 中操作。"
	return false
}
