package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) requirementForURL(url string) (application.Requirement, bool) {
	url = strings.TrimSpace(url)
	if url == "" {
		return application.Requirement{}, false
	}
	for _, requirement := range s.requirementUnit.state.requirements {
		if strings.TrimSpace(requirement.URL) == url && requirement.WorkItem.ID != "" {
			return requirement, true
		}
	}
	return application.Requirement{}, false
}

func (s *app) replicaRepositories(p palette) {
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Padding(16, 28, 28, 8), style.Gap(14)).Children(func() {
		s.serviceList(p)
	})
}

func (s *app) serviceList(p palette) {
	shell := s.desktopState()
	ui.DynamicOn(func() string {
		_ = shell.changes.Get()
		return s.snapshot.Home
	}, func(string) { s.renderServiceCatalog(p, shell) })
}

func (s *app) renderServiceCatalog(p palette, shell *desktopShell) {
	const searchKey = "service-search"
	value := s.input(searchKey, "")
	query := ui.NewSignal(*value)
	ui.Watch(query.Get, func(text, _ string) { *value = text })
	browsing := &s.workspaceUnit.state.serviceList
	if browsing.scroll == nil || browsing.scrollHome != s.snapshot.Home {
		browsing.scroll, browsing.scrollHome = ui.NewScrollState(), s.snapshot.Home
	}
	items := ui.NewMemoFunc(func() []string {
		_ = shell.changes.Get()
		filtered := browsing.project(s.serviceCatalog(), s.settingsUnit.state.configJSON, query.Get(), s.serviceEnabled)
		ids := make([]string, 0, len(filtered))
		for _, service := range filtered {
			ids = append(ids, service.ID)
		}
		return ids
	}, slices.Equal)
	hasServices := func() bool {
		_ = shell.changes.Get()
		return len(s.serviceCatalog().ordered) != 0
	}
	runtimeVisible := func() bool {
		return hasServices() && s.integrationReady("genbu") && !s.workspaceUnit.state.serviceReorderMode
	}
	catalog := ui.Column().Key("service-catalog").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Gap(10))
	size := catalog.Size()
	catalog.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.TextInput(query).Placeholder("按仓库名称或本地路径筛选").Key(searchKey).
				Style(style.Grow(1), style.MinWidth(0), style.Height(36))
			ui.Show(runtimeVisible, func() {
				label("运行环境", 12, p.muted).Style(style.NoWrap(true))
				ui.DynamicOn(func() string {
					_ = shell.changes.Get()
					return s.catalogRuntimeEnvironment()
				}, func(environment string) {
					renderServiceEnvironmentTabs(p, "catalog-runtime-environments", "运行环境", environment, func(value string) {
						s.selectCatalogRuntimeEnvironment(value)
						s.refreshDesktop()
					})
				})
			})
			action("repository-add", "plus", "添加仓库", p, true).OnClick(s.serviceAction(s.openRepositoryBatchDialog))
			ui.Show(func() bool {
				_ = shell.changes.Get()
				return len(s.serviceCatalog().ordered) > 1
			}, func() {
				ui.DynamicOn(func() bool {
					_ = shell.changes.Get()
					return s.busy
				}, func(busy bool) {
					s.overflowMenu(p, "repository-more", "仓库操作", busy, func(m *overflowMenuBuilder) {
						text := "调整顺序"
						if s.workspaceUnit.state.serviceReorderMode {
							text = "完成排序"
						}
						m.Item("service-reorder-toggle", text).Icon("sort").OnChoose(s.serviceAction(func() {
							s.workspaceUnit.state.serviceReorderMode = !s.workspaceUnit.state.serviceReorderMode
						}))
					})
				})
			})
		})

		ui.Column().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			ui.Show(func() bool { return len(items.Get()) != 0 }, func() {
				browsing.list = ui.List(items, func(id string) string { return id }, func(id string, row ui.ListRow) {
					s.renderServiceCatalogRow(p, shell, id, runtimeVisible, func() bool { return size.Get().Width < serviceCatalogDirectActionsMinWidth })
					ui.Show(func() bool { return row.Index() < len(items.Get())-1 }, func() { ui.Divider() })
				}).Style(style.Grow(1), style.MinHeight(0))
				browsing.list.Key("service-list").TrackScroll(browsing.scroll)
			}, func() {
				ui.Show(hasServices, func() {
					emptyPanel(p, "没有匹配的仓库", "请调整仓库名称或本地路径筛选条件。")
				}, func() {
					emptyPanel(p, "还没有仓库", "添加一个或多个本地 Git 仓库。")
				})
			})
		})
	})
}

func (s *app) serviceAction(run func()) func() {
	return func() {
		defer s.refreshDesktop()
		run()
	}
}

func (s *app) renderServiceCatalogRow(p palette, shell *desktopShell, id string, runtimeVisible, compact func() bool) {
	current := func() application.Service {
		_ = shell.changes.Get()
		service, _ := s.serviceCatalog().service(id)
		return service
	}
	repositoryTitle := func() string {
		name, root := s.repositoryDetails(current().RepositoryID)
		return firstNonEmpty(root, name, "仓库路径未配置")
	}
	ui.Row().Key("service-row-"+id).Style(style.Width(style.Fill), style.Padding(12, 9), style.Gap(11), style.Align(style.Center)).Children(func() {
		icon("repo", 18, p.blue)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(func() string { return current().Name }).Style(style.FontSize(13), style.TextColor(p.text), style.FontWeight(600), style.SingleLine(true))
			ui.Text(repositoryTitle).Style(style.FontSize(11), style.TextColor(p.muted), style.SingleLine(true)).TruncateStart().Tooltip(repositoryTitle)
			ui.Text(func() string { return fmt.Sprintf("%d 个模块", len(current().Modules)) }).
				Style(style.FontSize(10), style.TextColor(p.muted), style.SingleLine(true))
		})
		ui.Show(func() bool { _ = shell.changes.Get(); return !s.serviceEnabled(id) }, func() { pill("已停用", p) })
		ui.Show(func() bool {
			_ = shell.changes.Get()
			return s.workspaceUnit.state.serviceReorderMode
		}, func() {
			s.renderServiceReorderActions(p, shell, id)
		}, func() {
			type actionState struct {
				name, environment, reason       string
				runtime, compact, busy, uatBusy bool
			}
			ui.DynamicOn(func() actionState {
				service := current()
				config := s.readServiceConfig(id)
				return actionState{service.Name, s.catalogRuntimeEnvironment(), catalogRuntimeDisabledReason(config),
					runtimeVisible() && mapBool(config, "genbuProbeEnabled", false), compact(),
					s.busy, s.taskServicesUnit.uatWriteRunning()}
			}, func(view actionState) {
				s.renderServiceCatalogActions(p, id, view.name, view.environment, view.reason,
					view.runtime, view.compact, view.busy, view.uatBusy)
			})
		})
	})
}

func (s *app) renderServiceReorderActions(p palette, shell *desktopShell, id string) {
	neighbor := func(delta int) string {
		_ = shell.changes.Get()
		browsing := &s.workspaceUnit.state.serviceList
		browsing.refreshOrder(s.serviceCatalog(), s.settingsUnit.state.configJSON, s.serviceEnabled)
		position, ok := browsing.positions[id]
		next := position + delta
		if !ok || next < 0 || next >= len(browsing.services) ||
			(position < browsing.enabledCount) != (next < browsing.enabledCount) {
			return ""
		}
		return browsing.services[next].ID
	}
	for _, entry := range []struct {
		delta      int
		key, label string
		angle      float32
	}{{-1, "up", "上移", -90}, {1, "down", "下移", 90}} {
		ui.Show(func() bool { return neighbor(entry.delta) != "" }, func() {
			serviceMoveAction("service-"+entry.key+"-"+id, entry.label, entry.angle, p).OnClick(s.serviceAction(func() {
				if adjacent := neighbor(entry.delta); adjacent != "" {
					s.moveService(id, adjacent)
				}
			}))
		})
	}
}

func serviceMoveAction(key, title string, rotation float32, p palette) ui.Element {
	return ui.ButtonBase().Key(key).Style(style.Direction(style.Horizontal), style.Height(30), style.Gap(5), style.Padding(0, 8), style.Radius(8), style.Align(style.Center),
		style.BorderWidth(1), style.BorderColor(p.line), style.Background(p.surface), style.Hover(style.Background(p.soft))).
		Label(title).Tooltip(title).Children(func() {
		ui.Icon(icons["arrow"]).Style(style.Width(13), style.Height(13), style.NoShrink(true), style.TextColor(p.muted), style.Rotate(rotation))
		label(title, 10, p.text).Style(style.SingleLine(true))
	})
}

func (s *app) repositoryDetails(repositoryID string) (name, path string) {
	if repository, found := s.serviceCatalog().repositories[repositoryID]; found {
		return repository.Name, repository.RootPath
	}
	return repositoryID, ""
}

func (s *app) serviceEnabled(serviceID string) bool {
	return mapBool(s.readServiceConfig(serviceID), "enabled", true)
}

func (s *app) moveService(serviceID, adjacentID string) {
	config, err := s.settingsConfigMap()
	if err != nil {
		s.lastError = err.Error()
		return
	}
	services, _ := config["services"].([]any)
	current, adjacent := -1, -1
	for position, item := range services {
		switch mapString(mapData(item), "id") {
		case serviceID:
			current = position
		case adjacentID:
			adjacent = position
		}
	}
	if current < 0 || adjacent < 0 || mapBool(mapData(services[current]), "enabled", true) != mapBool(mapData(services[adjacent]), "enabled", true) {
		return
	}
	services[current], services[adjacent] = services[adjacent], services[current]
	s.saveSettingsConfigMap(config, "services")
}

func servicePosition(services []application.Service, id string) int {
	for index, service := range services {
		if service.ID == id {
			return index
		}
	}
	return -1
}

func serviceAddFields() []formField {
	return []formField{
		{key: "serviceId", label: "服务 ID"},
		{key: "name", label: "服务名称"},
		{key: "repositoryId", label: "仓库", value: ""},
		{key: "masterBranch", label: "主分支", value: "origin/master"},
		{key: "enabled", label: "服务状态", value: "true", options: []string{"true", "false"}},
		{key: "genbuServiceName", label: "Genbu 服务名"},
		{key: "genbuProbeEnabled", label: "Genbu 探测", value: "false", options: []string{"false", "true"}},
		{key: "developmentTool", label: "默认开发工具", value: "INTELLIJ_IDEA", options: developmentToolOptions()},
		{key: "testTagBaselineRef", label: "测试 Tag 基线", value: "origin/release/test"},
		{key: "strategy", label: "默认模块工作区策略", value: "STANDARD_WORKTREE", options: []string{"STANDARD_WORKTREE", "INDEPENDENT_CLONE"}},
		{key: "commitMessageTemplate", label: "提交说明模板", multiline: true},
		{key: "bootstrapCopyRules", label: "初始化复制规则（JSON 数组）", multiline: true, value: "[]"},
		{key: "bootstrapCommands", label: "初始化命令（JSON 数组）", multiline: true, value: "[]"},
	}
}

func developmentToolOptions() []string {
	return []string{"INTELLIJ_IDEA", "WEBSTORM", "PYCHARM", "VISUAL_STUDIO_CODE", "ANDROID_STUDIO", "DEVECO_STUDIO"}
}

func (s *app) serviceEditorFields(serviceID string, service application.Service) []formField {
	fields := []formField{
		{key: "name", label: "服务名称", value: service.Name},
		{key: "repositoryId", label: "仓库", value: service.RepositoryID},
		{key: "enabled", label: "服务状态", value: "true", options: []string{"true", "false"}},
		{key: "genbuServiceName", label: "Genbu 服务名"},
		{key: "genbuProbeEnabled", label: "Genbu 探测", value: "false", options: []string{"false", "true"}},
		{key: "masterBranch", label: "主分支", value: service.MasterBranch},
		{key: "testTagBaselineRef", label: "测试 Tag 基线"},
		{key: "developmentTool", label: "默认开发工具", value: "INTELLIJ_IDEA", options: developmentToolOptions()},
		{key: "commitMessageTemplate", label: "提交说明模板", multiline: true},
		{key: "bootstrapCopyRules", label: "初始化复制规则（JSON 数组）", multiline: true, value: "[]"},
		{key: "bootstrapCommands", label: "初始化命令（JSON 数组）", multiline: true, value: "[]"},
	}
	item := s.readServiceConfig(serviceID)
	if item == nil {
		return fields
	}
	setFormValue(fields, "enabled", jsonBoolString(item["enabled"], "true"))
	setFormValue(fields, "genbuServiceName", mapString(item, "genbuServiceName"))
	setFormValue(fields, "genbuProbeEnabled", jsonBoolString(item["genbuProbeEnabled"], "false"))
	setFormValue(fields, "testTagBaselineRef", mapString(item, "testTagBaselineRef"))
	setFormValue(fields, "developmentTool", firstNonEmpty(mapString(item, "developmentTool"), "INTELLIJ_IDEA"))
	setFormValue(fields, "commitMessageTemplate", mapString(item, "commitMessageTemplate"))
	bootstrap := mapData(item["bootstrap"])
	setFormValue(fields, "bootstrapCopyRules", jsonStringOrDefault(bootstrap["copyRules"], "[]"))
	setFormValue(fields, "bootstrapCommands", jsonStringOrDefault(bootstrap["commands"], "[]"))
	return fields
}

func setFormValue(fields []formField, key, value string) {
	for index := range fields {
		if fields[index].key == key {
			fields[index].value = value
			return
		}
	}
}

func jsonBoolString(value any, fallback string) string {
	if boolean, ok := value.(bool); ok {
		return fmt.Sprint(boolean)
	}
	return fallback
}

func jsonStringOrDefault(value any, fallback string) string {
	if value == nil {
		return fallback
	}
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fallback
	}
	return string(encoded)
}

func (s *app) moduleConfigurationFields(serviceID string, module application.Module) []formField {
	name := module.Name
	masterBranch := module.MasterBranch
	strategy := module.Strategy
	tagEnabled := fmt.Sprint(module.TagEnabled)
	tagMode, tagTargetRef, tagMessagePrefix := "MERGE_TO_TARGET_BRANCH", module.TagTargetRef, "Tag"
	customCommands := "[]"
	if service := s.readServiceConfig(serviceID); service != nil {
		if modules, ok := service["modules"].([]any); ok {
			for _, raw := range modules {
				candidate, _ := raw.(map[string]any)
				if mapString(candidate, "id") != module.ID {
					continue
				}
				name = firstNonEmpty(mapString(candidate, "name"), name)
				masterBranch = mapString(candidate, "masterBranch")
				strategy = firstNonEmpty(mapString(candidate, "strategy"), strategy)
				tagMode = firstNonEmpty(mapString(candidate, "tagMode"), tagMode)
				tagTargetRef = mapString(candidate, "tagTargetRef")
				tagMessagePrefix = firstNonEmpty(mapString(candidate, "tagMessagePrefix"), tagMessagePrefix)
				if value, ok := candidate["tagEnabled"].(bool); ok {
					tagEnabled = fmt.Sprint(value)
				}
				customCommands = jsonStringOrDefault(candidate["customCommands"], "[]")
				break
			}
		}
	}
	return []formField{
		{key: "moduleId", label: "模块 ID", value: module.ID},
		{key: "name", label: "模块名称", value: name},
		{key: "masterBranch", label: "主分支（留空则继承）", value: masterBranch},
		{key: "strategy", label: "工作区策略", value: strategy, options: []string{"STANDARD_WORKTREE", "INDEPENDENT_CLONE"}},
		{key: "tagEnabled", label: "Tag", value: tagEnabled, options: []string{"true", "false"}},
		{key: "tagMode", label: "Tag 模式", value: tagMode, options: []string{"MERGE_TO_TARGET_BRANCH", "CURRENT_BRANCH"}},
		{key: "tagTargetRef", label: "Tag 目标分支（留空则继承）", value: tagTargetRef},
		{key: "tagMessagePrefix", label: "Tag 消息前缀", value: tagMessagePrefix},
		{key: "customCommands", label: "快捷命令配置（JSON 数组）", value: customCommands, multiline: true},
	}
}

func (s *app) moduleConfigurationFieldsWithoutID(serviceID string, module application.Module) []formField {
	fields := s.moduleConfigurationFields(serviceID, module)
	return fields[1:]
}

func (s *app) replicaSettings(p palette) {
	s.settingsScreen(p)
}

func (s *app) replicaSkills(p palette) {
	s.renderSkillsBrowser(p)
}

func emptyPanel(p palette, title, detail string) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(20), style.Gap(8), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12)).Children(func() {
		label(title, 14, p.text).Style(style.FontWeight(600))
		label(detail, 12, p.muted).Style(style.LineHeight(1.5))
	})
}
