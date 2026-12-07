package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type serviceModuleCommandsDraft struct {
	commands []serviceCommandValues
	selected int // -1 shows the list.
}

func (s *app) readServiceModuleCommandsDraft(module *serviceModuleDraft) serviceModuleCommandsDraft {
	draft := serviceModuleCommandsDraft{commands: make([]serviceCommandValues, len(module.commands)), selected: -1}
	for index, command := range module.commands {
		draft.commands[index] = s.readServiceModuleCommandValues(module.id, command)
	}
	return draft
}

func serviceModuleCommandValues(command workspaceCommandDraft) serviceCommandValues {
	return serviceCommandValues{
		raw: command.raw, ID: command.id, Name: command.name, Program: command.executable,
		ArgsText: command.arguments, Directory: firstNonEmpty(command.directory, "."),
		TimeoutText: firstNonEmpty(command.timeout, "600"), IconKey: command.iconKey,
		Enabled: mapBool(command.raw, "enabled", true),
	}
}

func serviceModuleCommandTextFields(values *serviceCommandValues) [6]struct {
	key   string
	value *string
} {
	return [6]struct {
		key   string
		value *string
	}{
		{"name", &values.Name}, {"executable", &values.Program}, {"iconKey", &values.IconKey},
		{"arguments", &values.ArgsText}, {"directory", &values.Directory}, {"timeout", &values.TimeoutText},
	}
}

func (s *app) readServiceModuleCommandValues(moduleID string, command workspaceCommandDraft) serviceCommandValues {
	values := serviceModuleCommandValues(command)
	values.raw = cloneConfigMap(values.raw)
	prefix := "module:" + moduleID + ":" + command.id + ":"
	// Read active edits without creating entries in the outer editor's input cache.
	for _, field := range serviceModuleCommandTextFields(&values) {
		if cached := s.inputs[s.serviceEditorKey(prefix+field.key)]; cached != nil {
			*field.value = *cached
		}
	}
	if cached := s.settingsUnit.state.settingsBoolInputs[s.serviceEditorKey(prefix+"enabled")]; cached != nil {
		values.Enabled = *cached
	}
	return values
}

func (s *app) applyServiceModuleCommandsDraft(module *serviceModuleDraft, draft *serviceModuleCommandsDraft) error {
	commands := make([]workspaceCommandDraft, len(draft.commands))
	seen := make(map[string]bool, len(draft.commands))
	for index, values := range draft.commands {
		timeout, err := validateServiceCommandValues(values, serviceCommandForModule)
		if err != nil {
			draft.selected = index
			return err
		}
		idKey := strings.ToLower(values.ID)
		if seen[idKey] {
			draft.selected = index
			return fmt.Errorf("同一模块内快捷命令 ID 不能重复（忽略大小写）")
		}
		seen[idKey] = true
		commands[index] = workspaceCommandDraft{
			raw: serviceCommandConfig(values, serviceCommandForModule, timeout), id: values.ID,
			name: values.Name, executable: values.Program, iconKey: values.IconKey, arguments: values.ArgsText,
			directory: values.Directory, timeout: values.TimeoutText,
		}
	}

	previous := make(map[string]workspaceCommandDraft, len(module.commands))
	for _, command := range module.commands {
		previous[command.id] = command
	}
	owner := "module:" + module.id + ":"
	for index, values := range draft.commands {
		original, exists := previous[values.ID]
		if !exists {
			original = commands[index]
		}
		initial := serviceModuleCommandValues(original)
		prefix := owner + values.ID + ":"
		initialFields := serviceModuleCommandTextFields(&initial)
		for fieldIndex, field := range serviceModuleCommandTextFields(&values) {
			*s.serviceEditorText(prefix+field.key, *initialFields[fieldIndex].value) = *field.value
		}
		*s.serviceEditorBool(prefix+"enabled", initial.Enabled) = values.Enabled
		delete(previous, values.ID)
	}
	for id, command := range previous {
		values := serviceModuleCommandValues(command)
		for _, field := range serviceModuleCommandTextFields(&values) {
			key := s.serviceEditorKey(owner + id + ":" + field.key)
			delete(s.inputs, key)
			delete(s.workspaceUnit.state.serviceEditor.initialText, key)
		}
		key := s.serviceEditorKey(owner + id + ":enabled")
		delete(s.settingsUnit.state.settingsBoolInputs, key)
		delete(s.workspaceUnit.state.serviceEditor.initialBools, key)
	}
	module.commands = commands
	return nil
}

func (s *app) renderServiceModuleCommandsPopup(p palette, popup *serviceModulePopup) {
	draft := &popup.commands
	if draft.selected >= 0 && draft.selected < len(draft.commands) {
		s.renderServiceModuleCommandForm(p, popup)
		return
	}
	ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
		action(popup.key+"-add-command", "plus", "添加命令", p, false).OnClick(s.serviceAction(func() {
			draft.commands = append(draft.commands, serviceCommandValues{
				ID: newDesktopEditorID("command"), Name: "Maven 命令", Program: "mvn", IconKey: "maven",
				Directory: ".", TimeoutText: "1800", Enabled: true,
			})
			draft.selected, popup.err = len(draft.commands)-1, ""
		}))
	})
	if len(draft.commands) == 0 {
		label("暂无快捷命令", 12, p.muted)
	}
	for index, command := range draft.commands {
		name := firstNonEmpty(command.Name, "未命名命令")
		key := fmt.Sprintf("%s-command-row-%d-%s", popup.key, index, command.ID)
		status, color := "已停用", p.muted
		if command.Enabled {
			status, color = "已启用", p.green
		}
		ui.ButtonBase().Key(key).Style(
			style.Direction(style.Horizontal), style.Width(style.Fill), style.MinWidth(0), style.Height(40),
			style.Padding(0, 10), style.Gap(8), style.Align(style.Center), style.Radius(8),
			style.BorderWidth(1), style.BorderColor(p.line), style.Hover(style.Background(p.soft)),
		).Label(name).Tooltip(name).OnClick(s.serviceAction(func() {
			draft.selected, popup.err = index, ""
		})).Children(func() {
			label(name, 13, p.text).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			label(status, 11, color).Style(style.NoShrink(true), style.NoWrap(true))
			icon("chevron-right", 15, p.muted)
		})
	}
}

func (s *app) renderServiceModuleCommandForm(p palette, popup *serviceModulePopup) {
	draft := &popup.commands
	index := draft.selected
	command := &draft.commands[index]
	key := fmt.Sprintf("%s-command-form-%d-%s", popup.key, index, command.ID)
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
		action(key+"-back", "chevron-left", "返回列表", p, false).OnClick(s.serviceAction(func() {
			draft.selected, popup.err = -1, ""
		}))
		action(key+"-remove", "delete", "删除快捷命令", p, false).OnClick(s.serviceAction(func() {
			draft.commands = slices.Delete(draft.commands, index, index+1)
			draft.selected, popup.err = -1, ""
		}))
	})
	s.serviceModuleCommandField(p, key+"-name", "命令名称", &command.Name)
	program := s.serviceModuleCommandField(p, key+"-executable", "可执行程序", &command.Program)
	ui.Column().Style(style.Gap(4)).Children(func() {
		label("图标", 10, p.muted)
		icons := []string{"build", "maven", "maven-clean", "maven-install", "maven-deploy", "play", "terminal", "package", "upload", "refresh", "code", "database", "settings"}
		initial := firstNonEmpty(command.IconKey, "build")
		selected := ui.NewSignal(initial)
		ui.Watch(selected.Get, func(value, previous string) {
			if value != initial || previous != "" {
				command.IconKey = value
			}
		})
		ui.Select(selected, icons).Key(key+"-icon").Style(style.Width(style.Fill), style.MinWidth(0), style.Height(36)).Label("图标")
	})
	const argsLabel = "参数（每行一个；不经过 Shell）"
	label(argsLabel, 10, p.muted)
	arguments := serviceDraftSignal(s, &command.ArgsText)
	ui.TextArea(arguments).Key(key+"-arguments").Label(argsLabel).Style(style.Width(style.Fill), style.Height(76),
		style.Padding(9), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7))
	s.serviceModuleCommandField(p, key+"-directory", "工作目录", &command.Directory)
	s.serviceModuleCommandField(p, key+"-timeout", "超时（秒）", &command.TimeoutText)
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		label("启用", 11, p.text).Style(style.Grow(1))
		ui.Switch(serviceDraftSignal(s, &command.Enabled), "").Key(key + "-enabled").Label("启用")
	})
	preview := func() string {
		return strings.Join(append([]string{program.Get()}, nonBlankLines(arguments.Get())...), " ")
	}
	ui.Text(func() string { return "预览：" + preview() }).
		Style(style.FontSize(10), style.TextColor(p.muted), style.SingleLine(true)).Tooltip(preview)
}

func (s *app) serviceModuleCommandField(p palette, key, title string, value *string) *ui.Signal[string] {
	field := serviceDraftSignal(s, value)
	ui.Column().Style(style.Gap(4)).Children(func() {
		label(title, 10, p.muted)
		ui.TextInput(field).Placeholder(title).Key(key).Style(style.Width(style.Fill), style.Height(36)).Label(title)
	})
	return field
}
