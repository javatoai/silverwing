package desktop

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type serviceEditorState struct {
	session, section, serviceID       string
	service                           map[string]any
	modules                           []serviceModuleDraft
	copies                            []copyRuleDraft
	commands                          []bootstrapCommandDraft
	initialText                       map[string]string
	initialBools                      map[string]bool
	initialModules, initialCopies     []string
	initialCommands                   []string
	selectedModuleID                  string
	revealSelectedModule              bool
	modulePopup                       *serviceModulePopup
	error                             string
	saving                            bool
	remotes, branches                 []string
	activeRemote                      string
	choicesRequest                    string
	choicesLoading                    bool
	choicesError                      string
	remotesLoaded                     bool
	branchChoices                     map[string][]string
	branchChoicesLoaded               map[string]bool
	branchChoicesFailed               map[string]bool
	pendingChoiceRemotes              []string
	repositoryScope                   serviceRepositoryChoiceScope
	repositoryScopeSet                bool
	remoteAddresses                   []map[string]any
	addressesRequest                  string
	addressesLoading, addressesLoaded bool
	addressesError                    string
	copiesMode, commandsMode          string
	exampleOpen                       bool
	exampleTitle, exampleJSON         string
	draftChanges                      *ui.Signal[uint64]
}

func (state *serviceEditorState) draftRevision() *ui.Signal[uint64] {
	if state.draftChanges == nil {
		state.draftChanges = ui.NewSignal(uint64(0))
	}
	return state.draftChanges
}

type serviceModuleDraft struct {
	raw                                     map[string]any
	id, name, strategy, masterBranch        string
	tagMode, tagTargetRef, tagMessagePrefix string
	commands                                []workspaceCommandDraft
}

type workspaceCommandDraft struct {
	raw                                                          map[string]any
	id, name, iconKey, executable, arguments, directory, timeout string
}

type copyRuleDraft struct {
	raw                map[string]any
	id, source, target string
}

type bootstrapCommandDraft struct {
	raw                                        map[string]any
	id, name, executable, arguments, directory string
	timeout                                    string
}

var serviceEditorSections = []struct{ id, title string }{
	{"basic", "基本信息"}, {"tools", "开发工具"}, {"git", "Git"}, {"genbu", "Genbu"},
	{"modules", "工作区模块"}, {"copies", "复制规则"}, {"commands", "初始化命令"},
}

func (s *app) openServiceEditor(serviceID, section string) {
	s.cancelServiceRepositoryChoiceReads()
	s.clearServiceEditorInputs()
	state := &serviceEditorState{session: fmt.Sprintf("%x", time.Now().UTC().UnixNano()), section: section, serviceID: serviceID,
		initialText: make(map[string]string), initialBools: make(map[string]bool),
		copiesMode: "form", commandsMode: "form"}
	state.branchChoices = make(map[string][]string)
	state.branchChoicesLoaded = make(map[string]bool)
	state.branchChoicesFailed = make(map[string]bool)
	if state.section == "" || state.section == "genbu" && !s.integrationReady("genbu") {
		state.section = "basic"
	}
	state.service = map[string]any{
		"id": serviceID, "repositoryId": "", "displayName": "", "enabled": true,
		"genbuProbeEnabled": false, "genbuServiceName": "", "masterBranch": "origin/master",
		"testTagBaselineRef": "origin/release/test", "developmentTool": "INTELLIJ_IDEA",
		"modules": []any{map[string]any{"id": "default", "name": "default", "strategy": "STANDARD_WORKTREE", "tagEnabled": true,
			"tagMode": "MERGE_TO_TARGET_BRANCH", "tagMessagePrefix": "Tag", "customCommands": []any{}}},
		"bootstrap": map[string]any{"copyRules": []any{}, "commands": []any{}}, "commitMessageTemplate": "",
	}
	if serviceID != "" {
		config, err := s.settingsConfigMap()
		if err != nil {
			s.lastError = err.Error()
			return
		}
		stored := findServiceConfig(config, serviceID)
		if stored == nil {
			s.lastError = fmt.Sprintf("服务 %q 不在当前配置中", serviceID)
			return
		}
		state.service = cloneConfigMap(stored)
		if state.service == nil {
			s.lastError = "无法读取服务配置。"
			return
		}
	}
	state.modules = serviceModuleDrafts(state.service["modules"])
	if serviceID == "" && len(state.modules) == 0 {
		state.modules = []serviceModuleDraft{newServiceModuleDraft("default", "default", "STANDARD_WORKTREE")}
	}
	if len(state.modules) > 0 {
		state.selectedModuleID = state.modules[0].id
	}
	bootstrap := mapData(state.service["bootstrap"])
	state.copies = copyRuleDrafts(bootstrap["copyRules"])
	state.commands = bootstrapCommandDrafts(bootstrap["commands"])
	state.initialModules, state.initialCopies, state.initialCommands = moduleIDs(state.modules), copyIDs(state.copies), bootstrapCommandIDs(state.commands)
	branch := mapString(state.service, "masterBranch")
	state.activeRemote = branchRemote(branch)
	if previous := s.workspaceUnit.state.serviceEditor; previous != nil {
		previous.modulePopup = nil
	}
	s.workspaceUnit.state.serviceEditor = state
	s.form = actionForm{kind: "service.save", mode: "service-editor", serviceID: serviceID}
	s.dialogTitle = "服务配置"
	s.dialogOpen = true
	s.lastError = ""
	if state.section == "git" || state.section == "modules" {
		s.requestServiceRepositoryChoices("", false)
	}
	if state.section == "git" {
		s.requestServiceRepositoryAddresses(false)
	}
}

func (s *app) clearServiceEditorInputs() {
	for key := range s.inputs {
		if strings.HasPrefix(key, "service-editor:") {
			delete(s.inputs, key)
		}
	}
	for key := range s.settingsUnit.state.settingsBoolInputs {
		if strings.HasPrefix(key, "service-editor:") {
			delete(s.settingsUnit.state.settingsBoolInputs, key)
		}
	}
}

func (s *app) serviceEditorKey(key string) string {
	if s.workspaceUnit.state.serviceEditor == nil {
		return "service-editor:missing:" + key
	}
	return "service-editor:" + s.workspaceUnit.state.serviceEditor.session + ":" + key
}

func (s *app) serviceEditorText(key, initial string) *string {
	storageKey := s.serviceEditorKey(key)
	if s.workspaceUnit.state.serviceEditor != nil {
		if _, exists := s.workspaceUnit.state.serviceEditor.initialText[storageKey]; !exists {
			s.workspaceUnit.state.serviceEditor.initialText[storageKey] = initial
		}
	}
	return s.input(storageKey, initial)
}

func (s *app) serviceEditorBool(key string, initial bool) *bool {
	storageKey := s.serviceEditorKey(key)
	if s.workspaceUnit.state.serviceEditor != nil {
		if _, exists := s.workspaceUnit.state.serviceEditor.initialBools[storageKey]; !exists {
			s.workspaceUnit.state.serviceEditor.initialBools[storageKey] = initial
		}
	}
	return s.settingsBoolInput(storageKey, initial)
}

func serviceModuleDrafts(value any) []serviceModuleDraft {
	drafts := make([]serviceModuleDraft, 0)
	for _, raw := range mapsFromData(value) {
		id := mapString(raw, "id")
		if id == "" {
			continue
		}
		config := cloneConfigMap(raw)
		if _, exists := config["tagEnabled"]; !exists {
			config["tagEnabled"] = true
		}
		commands := make([]workspaceCommandDraft, 0)
		for _, command := range mapsFromData(raw["customCommands"]) {
			commands = append(commands, workspaceCommandFromMap(command))
		}
		drafts = append(drafts, serviceModuleDraft{
			raw: config, id: id, name: firstNonEmpty(mapString(raw, "name"), "default"),
			strategy:     firstNonEmpty(mapString(raw, "strategy"), "STANDARD_WORKTREE"),
			masterBranch: mapString(raw, "masterBranch"), tagMode: firstNonEmpty(mapString(raw, "tagMode"), "MERGE_TO_TARGET_BRANCH"),
			tagTargetRef: mapString(raw, "tagTargetRef"), tagMessagePrefix: firstNonEmpty(mapString(raw, "tagMessagePrefix"), "Tag"), commands: commands,
		})
	}
	return drafts
}

func newServiceModuleDraft(id, name, strategy string) serviceModuleDraft {
	return serviceModuleDraft{raw: map[string]any{"tagEnabled": strategy == "STANDARD_WORKTREE"}, id: id, name: name, strategy: strategy,
		tagMode: "MERGE_TO_TARGET_BRANCH", tagMessagePrefix: "Tag", commands: []workspaceCommandDraft{}}
}

func workspaceCommandFromMap(raw map[string]any) workspaceCommandDraft {
	args := make([]string, 0)
	for _, item := range anySlice(raw["arguments"]) {
		if text := fmt.Sprint(item); strings.TrimSpace(text) != "" {
			args = append(args, text)
		}
	}
	return workspaceCommandDraft{raw: cloneConfigMap(raw), id: mapString(raw, "id"), name: mapString(raw, "name"),
		iconKey: firstNonEmpty(mapString(raw, "iconKey"), "build"), executable: mapString(raw, "executable"),
		arguments: strings.Join(args, "\n"), directory: firstNonEmpty(mapString(raw, "workingDirectory"), "."),
		timeout: configNumberString(raw["timeoutSeconds"], "1800")}
}

func copyRuleDrafts(value any) []copyRuleDraft {
	drafts := make([]copyRuleDraft, 0)
	for _, raw := range mapsFromData(value) {
		source := mapString(raw, "source")
		drafts = append(drafts, copyRuleDraft{raw: cloneConfigMap(raw), id: newDesktopEditorID("copy"), source: source, target: firstNonEmpty(mapString(raw, "target"), source)})
	}
	return drafts
}

func bootstrapCommandDrafts(value any) []bootstrapCommandDraft {
	drafts := make([]bootstrapCommandDraft, 0)
	for _, raw := range mapsFromData(value) {
		args := make([]string, 0)
		for _, item := range anySlice(raw["arguments"]) {
			args = append(args, fmt.Sprint(item))
		}
		drafts = append(drafts, bootstrapCommandDraft{raw: cloneConfigMap(raw), id: newDesktopEditorID("bootstrap-command"),
			name: mapString(raw, "name"), executable: mapString(raw, "executable"), arguments: strings.Join(args, "\n"),
			directory: firstNonEmpty(mapString(raw, "workingDirectory"), "."), timeout: configNumberString(raw["timeoutSeconds"], "600")})
	}
	return drafts
}

func anySlice(value any) []any {
	items, _ := value.([]any)
	return items
}

func configNumberString(value any, fallback string) string {
	if value == nil {
		return fallback
	}
	return fmt.Sprint(value)
}

func mapBool(value map[string]any, key string, fallback bool) bool {
	if result, ok := value[key].(bool); ok {
		return result
	}
	return fallback
}

var desktopEditorIDSequence atomic.Uint64

func newDesktopEditorID(prefix string) string {
	return fmt.Sprintf("%s-%x-%x", prefix, time.Now().UTC().UnixNano(), desktopEditorIDSequence.Add(1))
}

func moduleIDs(items []serviceModuleDraft) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.id)
	}
	return ids
}

func copyIDs(items []copyRuleDraft) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.id)
	}
	return ids
}

func bootstrapCommandIDs(items []bootstrapCommandDraft) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.id)
	}
	return ids
}

func branchRemote(value string) string {
	value = strings.TrimSpace(value)
	if !strings.Contains(value, "/") {
		return "origin"
	}
	return value[:strings.IndexByte(value, '/')]
}

func serviceEditorBranchChoiceKey(scope serviceRepositoryChoiceScope, remote string) string {
	return strings.Join([]string{scope.repositoryID, filepath.Clean(scope.rootPath), remote}, "\x00")
}

func (s *app) serviceEditorBranchChoices(remote string) ([]string, bool, bool) {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil {
		return nil, false, false
	}
	if state.branchChoices == nil {
		state.branchChoices = make(map[string][]string)
	}
	if state.branchChoicesLoaded == nil {
		state.branchChoicesLoaded = make(map[string]bool)
	}
	if state.branchChoicesFailed == nil {
		state.branchChoicesFailed = make(map[string]bool)
	}
	key := serviceEditorBranchChoiceKey(s.serviceRepositoryChoiceScope(), remote)
	return state.branchChoices[key], state.branchChoicesLoaded[key], state.branchChoicesFailed[key]
}

func (s *app) requestServiceRepositoryChoices(remote string, force bool) {
	s.observeServiceRepositoryChoiceScope()
	state := s.workspaceUnit.state.serviceEditor
	if state == nil || state.saving || !s.dialogOpen {
		return
	}
	repositoryID := strings.TrimSpace(*s.serviceEditorText("repositoryId", mapString(state.service, "repositoryId")))
	if repositoryID == "" {
		state.choicesError = "请先选择仓库。"
		return
	}
	if remote == "" {
		if !force && state.remotesLoaded {
			return
		}
		if !force && s.serviceRepositoryChoiceReadCurrent("repository.choices", "") {
			return
		}
		state.remotesLoaded = false
		if force {
			state.branchChoices = make(map[string][]string)
			state.branchChoicesLoaded = make(map[string]bool)
			state.branchChoicesFailed = make(map[string]bool)
		}
	} else {
		_, loaded, failed := s.serviceEditorBranchChoices(remote)
		if !force && (loaded || failed) {
			return
		}
		if s.serviceRepositoryChoiceReadCurrent("repository.choices", remote) {
			return
		}
		if jobs := s.workspaceUnit.state.serviceRepositoryChoices; jobs != nil && !force {
			jobs.mu.Lock()
			current := jobs.current["repository.choices"]
			jobs.mu.Unlock()
			if current != nil && current.ctx.Err() == nil {
				if current.remote != "" {
					queueServiceRepositoryChoiceRemote(state, remote)
				}
				return
			}
		}
	}
	if remote == "" || force {
		s.cancelServiceRepositoryChoiceSlot("repository.choices")
		state.pendingChoiceRemotes = nil
	} else if s.serviceRepositoryChoiceReadCurrent("repository.choices", remote) {
		return
	}
	if remote != "" && state.activeRemote != remote {
		state.branches = nil
	}
	request := newDesktopEditorID("choices")
	state.choicesRequest, state.choicesLoading, state.choicesError = request, true, ""
	if remote != "" {
		state.activeRemote = remote
	}
	payload := map[string]any{"repositoryId": repositoryID, "force": force, "requestKey": request}
	if remote != "" {
		payload["remote"] = remote
	}
	s.startServiceRepositoryChoiceRead(application.Action{Kind: "repository.choices", Payload: payload})
}

func (s *app) applyServiceRepositoryChoices(action application.Action, result application.ActionResult) {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil || payloadString(action.Payload, "requestKey") == "" || payloadString(action.Payload, "requestKey") != state.choicesRequest {
		return
	}
	requestedRepo := payloadString(action.Payload, "repositoryId")
	if requestedRepo != *s.serviceEditorText("repositoryId", mapString(state.service, "repositoryId")) {
		state.choicesLoading = false
		return
	}
	data := mapData(result.Data)
	_, currentRoot := s.currentRepositoryDetails(requestedRepo)
	if mapString(data, "repositoryId") != requestedRepo || currentRoot == "" || dataString(data, "rootPath") != currentRoot {
		state.choicesLoading = false
		state.choicesError = "仓库选择结果已过期，请重新读取远程分支。"
		return
	}
	state.choicesLoading = false
	state.choicesError = ""
	if payloadString(action.Payload, "remote") == "" {
		state.remotes = mapsString(data["remotes"])
		state.remotesLoaded = true
		state.branches = nil
		if len(state.remotes) > 0 {
			if !containsString(state.remotes, state.activeRemote) {
				state.activeRemote = state.remotes[0]
			}
		}
	} else {
		remote := payloadString(action.Payload, "remote")
		branches := mapsString(data["branches"])
		key := serviceEditorBranchChoiceKey(s.serviceRepositoryChoiceScope(), remote)
		if state.branchChoices == nil {
			state.branchChoices = make(map[string][]string)
		}
		if state.branchChoicesLoaded == nil {
			state.branchChoicesLoaded = make(map[string]bool)
		}
		if state.branchChoicesFailed == nil {
			state.branchChoicesFailed = make(map[string]bool)
		}
		state.branchChoices[key] = branches
		state.branchChoicesLoaded[key] = true
		state.branchChoicesFailed[key] = false
		if state.activeRemote == remote {
			state.branches = branches
		}
	}
}

func queueServiceRepositoryChoiceRemote(state *serviceEditorState, remote string) {
	if state == nil || remote == "" || remote == state.activeRemote || containsString(state.pendingChoiceRemotes, remote) {
		return
	}
	state.pendingChoiceRemotes = append(state.pendingChoiceRemotes, remote)
}

func (s *app) startNextServiceRepositoryChoice() {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil || !s.dialogOpen || state.saving || len(state.pendingChoiceRemotes) == 0 || (state.section != "git" && state.section != "modules") {
		return
	}
	remote := state.pendingChoiceRemotes[0]
	state.pendingChoiceRemotes = state.pendingChoiceRemotes[1:]
	if _, loaded, failed := s.serviceEditorBranchChoices(remote); !loaded && !failed {
		s.requestServiceRepositoryChoices(remote, false)
	}
}

func (s *app) renderServiceEditorDialog(p palette) {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil || !s.dialogOpen {
		return
	}
	c := ui.Current()
	shell := s.desktopState()
	window := c.Size()
	open := ui.NewSignal(true)
	saving := func() bool { _ = shell.changes.Get(); return state.saving }
	section := func() string {
		_ = shell.changes.Get()
		if state.section == "genbu" && !s.integrationReady("genbu") {
			return "basic"
		}
		return state.section
	}
	closeEditor := s.serviceAction(func() {
		if state.modulePopup == nil {
			s.dismissServiceEditor()
		}
	})
	ui.Watch(shell.changes.Get, func(_, _ uint64) {
		s.observeServiceRepositoryChoiceScope()
		if state.section == "genbu" && !s.integrationReady("genbu") {
			s.selectServiceEditorSection("basic")
		}
	})
	width := func() float32 { return min(980, max(1, window.Get().Width-32)) }
	height := func() float32 { return min(820, max(1, window.Get().Height-32)) }
	ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.36)))
		panel.Key("service-editor-dialog").Style(
			style.Width(width), style.Height(height), style.Padding(18), style.Gap(12),
			style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(18),
		).Disabled(saving).OnKey(func(event ui.KeyEvent) bool {
			if event.Key == ui.KeyEscape && event.Mods == 0 {
				closeEditor()
				return true
			}
			return false
		}).Children(func() {
			ui.Row().Style(style.Gap(10)).Children(func() {
				ui.Column().Style(style.Grow(1), style.Gap(3)).Children(func() {
					label("服务配置", 19, p.text).Style(style.FontWeight(600))
					label(firstNonEmpty(mapString(state.service, "displayName"), "新服务"), 11, p.muted).Style(style.SingleLine(true))
				})
				ui.Show(saving, func() { pill("保存中", p) })
			})
			ui.Divider()
			ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Gap(12), style.Align(style.Stretch)).Children(func() {
				s.renderServiceEditorSectionSidebar(p, state, section, func() float32 {
					if width() < 680 {
						return 112
					}
					return 150
				})
				ui.DynamicOn(section, func(key string) {
					var viewport ui.Element
					if key == "modules" {
						viewport = ui.Column()
					} else {
						viewport = ui.ScrollView()
					}
					viewport.Key("service-editor-content-"+state.session+"-"+key).
						Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(4, 4, 8, 2)).Children(func() {
						content := ui.Column().Style(style.Width(style.Fill), style.MaxWidth(720), style.Gap(12))
						if key == "modules" {
							content.Style(style.Grow(1), style.MinHeight(0))
						}
						content.Children(func() { s.renderServiceEditorSectionContent(p, state, key) })
					})
				})
			})
			ui.Divider()
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				label("修改仅影响后续任务", 11, p.muted).Style(style.Grow(1))
				action("service-editor-cancel", "close", "取消", p, false).Disabled(saving).OnClick(closeEditor)
				action("service-editor-save", "save", "保存配置", p, true).Disabled(saving).OnClick(s.serviceAction(s.submitServiceEditor))
			})
		})
	}, closeEditor)
	s.renderServiceEditorExample(p, state)
	s.renderServiceModulePopup(p, state)
}

func (s *app) renderServiceEditorExample(p palette, state *serviceEditorState) {
	c := ui.Current()
	window := c.Size()
	shell := s.desktopState()
	type example struct{ title, source string }
	ui.DynamicOn(func() example {
		_ = shell.changes.Get()
		if !state.exampleOpen {
			return example{}
		}
		return example{state.exampleTitle, state.exampleJSON}
	}, func(value example) {
		if value.title == "" {
			return
		}
		open := ui.NewSignal(true)
		dismiss := s.serviceAction(func() { state.exampleOpen = false })
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.4)))
			panel.Key("service-editor-example-dialog").Style(
				style.Width(func() float32 { return min(760, max(1, window.Get().Width-32)) }),
				style.Height(func() float32 { return min(650, max(1, window.Get().Height-32)) }),
				style.Padding(18), style.Gap(12), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16),
			).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					label(value.title+" JSON 示例", 16, p.text).Style(style.Grow(1))
					action("service-editor-example-copy", "copy", "复制示例", p, false).OnClick(func() {
						if s.copyTextToClipboard(c, value.source, "JSON 示例已复制") {
							dismiss()
						}
					})
					action("service-editor-example-close", "close", "关闭", p, false).OnClick(dismiss)
				})
				label("示例仅供参考，查看或复制不会修改当前配置。", 11, p.muted)
				ui.TextArea(ui.NewSignal(value.source)).Key("service-editor-example-json").
					Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Padding(12),
						style.Font("Consolas"), style.FontSize(12), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).
					ReadOnly(true)
			})
		})
		ui.Watch(open.Get, func(visible, _ bool) {
			if !visible {
				dismiss()
			}
		})
	})
}

func (s *app) selectServiceEditorSection(section string) {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil || section == "genbu" && !s.integrationReady("genbu") {
		return
	}
	if state.section != section {
		state.modulePopup = nil
		s.cancelServiceRepositoryChoiceReads()
	}
	state.section = section
	if (section == "git" || section == "modules") && !state.remotesLoaded && state.choicesError == "" {
		s.requestServiceRepositoryChoices("", false)
	}
	if section == "git" {
		s.requestServiceRepositoryAddresses(false)
	}
}

func (s *app) renderServiceEditorSectionSidebar(p palette, state *serviceEditorState, selected func() string, width func() float32) {
	ui.ScrollView().Key("service-editor-sidebar-"+state.session).
		Style(style.Width(width), style.NoShrink(true), style.MinHeight(0), style.Padding(6), style.Gap(4), style.Background(p.soft), style.Radius(12)).
		Children(func() {
			for _, section := range serviceEditorSections {
				makeSection := func() {
					active := func() bool { return selected() == section.id }
					ui.ButtonBase().Key("service-editor-section-"+section.id).Style(
						style.Width(style.Fill), style.Height(38), style.Padding(0, 10), style.Radius(9),
						style.Hover(style.Background(p.soft)), style.When(active, style.Background(p.selected)),
					).Label(section.title).OnClick(s.serviceAction(func() { s.selectServiceEditorSection(section.id) })).
						Children(func() {
							label(section.title, 12, p.text).Style(style.NoWrap(true), style.When(active, style.TextColor(p.blue)))
						})
				}
				if section.id == "genbu" {
					ui.Show(func() bool {
						_ = s.desktopState().changes.Get()
						return s.integrationReady("genbu")
					}, makeSection)
				} else {
					makeSection()
				}
			}
		})
}

func (s *app) renderServiceEditorSectionContent(p palette, state *serviceEditorState, section string) {
	switch section {
	case "basic":
		s.renderServiceEditorBasic(p, state)
	case "tools":
		s.renderServiceEditorTools(p, state)
	case "git":
		s.renderServiceEditorGit(p, state)
	case "genbu":
		s.renderServiceEditorGenbu(p, state)
	case "modules":
		s.renderServiceEditorModules(p, state)
	case "copies":
		s.renderServiceEditorCopies(p, state)
	case "commands":
		s.renderServiceEditorCommands(p, state)
	}
	message := func() string { _ = s.desktopState().changes.Get(); return state.error }
	ui.Show(func() bool { return message() != "" }, func() {
		ui.Box().Style(style.Width(style.Fill), style.Padding(9, 11), style.Background(p.amberBg), style.Radius(8)).
			Children(func() { ui.Text(message).Style(style.FontSize(12), style.TextColor(p.amber)) })
	})
}

func (s *app) dismissServiceEditor() {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil {
		s.dialogOpen = false
		return
	}
	if state.saving {
		return
	}
	session := state.session
	dismiss := func() {
		if s.workspaceUnit.state.serviceEditor != state || state.session != session || state.saving {
			return
		}
		state.modulePopup = nil
		s.cancelServiceRepositoryChoiceReads()
		s.workspaceUnit.state.serviceEditor = nil
		s.dialogOpen = false
		s.clearServiceEditorInputs()
	}
	if s.serviceEditorDirty() {
		s.confirmNative("放弃服务配置修改？", "尚未保存的服务配置将丢失。", mapString(state.service, "displayName"), dismiss)
		return
	}
	dismiss()
}

func (s *app) serviceEditorDirty() bool {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil {
		return false
	}
	for key, initial := range state.initialText {
		if current := s.inputs[key]; current != nil && *current != initial {
			return true
		}
	}
	for key, initial := range state.initialBools {
		if current := s.settingsUnit.state.settingsBoolInputs[key]; current != nil && *current != initial {
			return true
		}
	}
	for _, initial := range mapsFromData(state.service["modules"]) {
		module := findServiceModuleDraft(state.modules, mapString(initial, "id"))
		if module == nil {
			continue
		}
		commands := mapsFromData(initial["customCommands"])
		if len(commands) != len(module.commands) {
			return true
		}
		for index, command := range commands {
			if mapString(command, "id") != module.commands[index].id {
				return true
			}
		}
	}
	return !equalStrings(moduleIDs(state.modules), state.initialModules) ||
		!equalStrings(copyIDs(state.copies), state.initialCopies) ||
		!equalStrings(bootstrapCommandIDs(state.commands), state.initialCommands)
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func (s *app) renderServiceEditorBasic(p palette, state *serviceEditorState) {
	sectionHeading(p, "repo", "基本信息", "修改服务名称与启用状态")
	s.serviceEditorField(p, "name", "展示名称", mapString(state.service, "displayName"), false)
	s.serviceEditorSwitch(p, "enabled", "启用服务", mapBool(state.service, "enabled", true))
	label("关闭后，新任务将无法选择此服务。", 11, p.muted)
}

func (s *app) renderServiceEditorTools(p palette, state *serviceEditorState) {
	sectionHeading(p, "launch", "默认开发工具", "用于打开服务工作区")
	current := firstNonEmpty(mapString(state.service, "developmentTool"), "INTELLIJ_IDEA")
	labels := map[string]string{"INTELLIJ_IDEA": "IntelliJ IDEA", "WEBSTORM": "WebStorm", "PYCHARM": "PyCharm", "VISUAL_STUDIO_CODE": "Visual Studio Code", "ANDROID_STUDIO": "Android Studio", "DEVECO_STUDIO": "DevEco Studio"}
	draft := serviceDraftSignal(s, s.serviceEditorText("developmentTool", current))
	for _, value := range developmentToolOptions() {
		s.settingsBoundChoice(p, "service-editor-tool-"+value, labels[value],
			func() bool { return draft.Get() == value }, func() { draft.Set(value) })
	}
}

func (s *app) renderServiceEditorGit(p palette, state *serviceEditorState) {
	changed := s.desktopState().changes
	ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			icon("branch", 17, p.muted)
			label("分支与提交", 15, p.text).Style(style.FontWeight(600), style.Grow(1))
			ui.DynamicOn(func() bool {
				_ = changed.Get()
				return state.saving || state.choicesLoading || state.addressesLoading
			}, func(disabled bool) {
				s.overflowMenu(p, "service-editor-git-more-"+state.session, "Git 配置更多操作", disabled, func(menu *overflowMenuBuilder) {
					menu.Item("refresh-local", "刷新本地 Git 信息").Icon("refresh").OnChoose(s.serviceAction(func() {
						s.requestServiceRepositoryChoices("", true)
						s.requestServiceRepositoryAddresses(true)
					}))
				})
			})
		})
		label("模块可继承服务的默认分支，也可单独覆盖", 11, p.muted).Style(style.Padding(0, 25))
	})
	ui.Show(func() bool { _ = changed.Get(); return state.choicesLoading && !state.remotesLoaded }, func() {
		label("正在读取本地 Git 信息…", 10, p.muted)
	})
	ui.Show(func() bool { _ = changed.Get(); return state.choicesError != "" && !state.remotesLoaded }, func() {
		ui.Text(func() string { _ = changed.Get(); return state.choicesError }).Style(style.FontSize(11), style.TextColor(p.amber))
	})
	label("仓库远程地址", 11, p.muted)
	s.renderServiceRemoteAddresses(p, state)
	s.serviceEditorBranchField(p, state, "masterBranch", "主分支", mapString(state.service, "masterBranch"))
	s.serviceEditorBranchField(p, state, "testTagBaselineRef", "测试 Tag 默认目标", mapString(state.service, "testTagBaselineRef"))
	s.serviceEditorField(p, "commitMessageTemplate", "提交信息模板", mapString(state.service, "commitMessageTemplate"), false)
}

func (s *app) requestServiceRepositoryAddresses(force bool) {
	s.observeServiceRepositoryChoiceScope()
	state := s.workspaceUnit.state.serviceEditor
	if state == nil || state.saving || !s.dialogOpen || (!force && (state.addressesLoaded || s.serviceRepositoryChoiceReadCurrent("repository.addresses", ""))) {
		return
	}
	repositoryID := strings.TrimSpace(*s.serviceEditorText("repositoryId", mapString(state.service, "repositoryId")))
	if repositoryID == "" {
		state.addressesError = "请先选择仓库。"
		return
	}
	s.cancelServiceRepositoryChoiceSlot("repository.addresses")
	request := newDesktopEditorID("addresses")
	state.addressesRequest, state.addressesLoading, state.addressesError = request, true, ""
	s.startServiceRepositoryChoiceRead(application.Action{Kind: "repository.addresses", Payload: map[string]any{"repositoryId": repositoryID, "force": force, "requestKey": request}})
}

func (s *app) applyServiceRepositoryAddresses(action application.Action, result application.ActionResult) {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil || payloadString(action.Payload, "requestKey") == "" || payloadString(action.Payload, "requestKey") != state.addressesRequest {
		return
	}
	repositoryID := payloadString(action.Payload, "repositoryId")
	if repositoryID != *s.serviceEditorText("repositoryId", mapString(state.service, "repositoryId")) {
		state.addressesLoading = false
		return
	}
	_, rootPath := s.currentRepositoryDetails(repositoryID)
	data := mapData(result.Data)
	if mapString(data, "repositoryId") != repositoryID || rootPath == "" || dataString(data, "rootPath") != rootPath {
		state.addressesLoading = false
		state.addressesError = "仓库远程地址结果已过期，请重新刷新。"
		return
	}
	state.addressesLoading, state.addressesLoaded, state.addressesError = false, true, ""
	state.remoteAddresses = mapsFromData(dataValue(data, "remotes"))
}

func (s *app) renderServiceRemoteAddresses(p palette, state *serviceEditorState) {
	c := ui.Current()
	changed := s.desktopState().changes
	message := func() string {
		_ = changed.Get()
		switch {
		case state.addressesLoading:
			return "正在读取远程地址…"
		case state.addressesError != "":
			return state.addressesError
		case !state.addressesLoaded:
			return "尚未读取远程地址。"
		case len(state.remoteAddresses) == 0:
			return "未配置远程地址。"
		}
		return ""
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(7)).Children(func() {
		ui.Show(func() bool { return message() != "" }, func() {
			ui.Text(message).Style(style.FontSize(11), style.TextColor(p.muted),
				style.When(func() bool { _ = changed.Get(); return state.addressesError != "" }, style.TextColor(p.amber)))
		}, func() {
			type addressRow struct {
				remote, url, purpose string
				position             int
			}
			rows := func() []addressRow {
				_ = changed.Get()
				rows := make([]addressRow, 0, len(state.remoteAddresses))
				for i, address := range state.remoteAddresses {
					purpose := " · 推送"
					if dataBool(address, "fetch") && dataBool(address, "push") {
						purpose = ""
					} else if dataBool(address, "fetch") {
						purpose = " · 拉取"
					}
					rows = append(rows, addressRow{mapString(address, "remote"), mapString(address, "gitUrl"), purpose, i})
				}
				return rows
			}
			ui.For(rows, func(row addressRow) int { return row.position }, func(row addressRow) {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					label(row.remote+row.purpose, 10, p.muted).Style(style.Width(118), style.SingleLine(true))
					label(row.url, 11, p.text).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(row.url).Selectable()
					browserURL := gitRemoteBrowserURL(row.url)
					key := fmt.Sprintf("service-editor-remote-more-%s-%s-%d", state.session, row.remote, row.position)
					s.overflowMenu(p, key, "远程 "+row.remote+" 操作", false, func(menu *overflowMenuBuilder) {
						menu.Item("open", "打开远程仓库").Icon("launch").Disabled(browserURL == "").
							OnChoose(func() { mygo.Shell.OpenExternal(browserURL) })
						menu.Item("copy", "复制远程地址").Icon("copy").Disabled(strings.TrimSpace(row.url) == "").
							OnChoose(func() { s.copyTextToClipboard(c, row.url, "远程地址已复制") })
					})
				})
			})
		})
	})
}

func gitRemoteBrowserURL(raw string) string {
	value := strings.TrimSpace(raw)
	if parsed, err := url.Parse(value); err == nil && parsed.Host != "" {
		switch strings.ToLower(parsed.Scheme) {
		case "http", "https", "ssh":
			parsed.User, parsed.RawQuery, parsed.Fragment = nil, "", ""
			parsed.Scheme = "https"
			parsed.Path = strings.TrimSuffix(parsed.Path, ".git")
			parsed.RawPath = ""
			return parsed.String()
		}
	}
	if at := strings.LastIndex(value, "@"); at >= 0 {
		remote := value[at+1:]
		if colon := strings.IndexByte(remote, ':'); colon > 0 {
			host, path := remote[:colon], strings.TrimPrefix(remote[colon+1:], "/")
			if host != "" && path != "" && !strings.ContainsAny(host+path, " \t\r\n") {
				return (&url.URL{Scheme: "https", Host: host, Path: strings.TrimSuffix(path, ".git")}).String()
			}
		}
	}
	return ""
}

func (s *app) renderServiceEditorGenbu(p palette, state *serviceEditorState) {
	sectionHeading(p, "tag", "Genbu", "查看服务运行、配置和 Tag 状态，提交配置审批")
	enabled := s.serviceEditorSwitch(p, "genbuProbeEnabled", "启用 Genbu 探测", mapBool(state.service, "genbuProbeEnabled", false))
	ui.Show(enabled, func() {
		s.serviceEditorField(p, "genbuServiceName", "Genbu 服务名", firstNonEmpty(mapString(state.service, "genbuServiceName"), mapString(state.service, "displayName")), false)
	})
}

func (s *app) renderServiceEditorModules(p palette, state *serviceEditorState) {
	changed := s.desktopState().changes
	sectionHeading(p, "code", "工作区模块", "")
	ui.DynamicOn(func() string {
		_ = changed.Get()
		return strings.Join(moduleIDs(state.modules), "\x00")
	}, func(_ string) {
		if len(state.modules) > 0 {
			s.renderServiceModuleTabs(p, state, state.selectedModuleIndex())
		}
	})
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
		add := func(strategy string) func() {
			return s.serviceAction(func() {
				module := newServiceModuleDraft(newDesktopEditorID("module"), "default", strategy)
				state.modules = append(state.modules, module)
				state.selectModule(module.id)
			})
		}
		action("service-editor-module-worktree", "plus", "添加 Worktree 模块", p, false).
			OnClick(add("STANDARD_WORKTREE"))
		action("service-editor-module-clone", "plus", "添加克隆模块", p, false).
			OnClick(add("INDEPENDENT_CLONE"))
	})
	ui.DynamicOn(func() string {
		_ = changed.Get()
		if index := state.selectedModuleIndex(); index >= 0 {
			return state.modules[index].id
		}
		return ""
	}, func(moduleID string) {
		module := findServiceModuleDraft(state.modules, moduleID)
		if module == nil {
			label("还没有工作区模块", 12, p.muted)
			return
		}
		ui.ScrollView().Key("service-editor-module-content-"+state.session+"-"+moduleID).
			Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Padding(0, 2, 8, 0)).
			Children(func() { s.renderServiceModuleForm(p, state, module) })
	})
}

func (s *app) renderServiceModuleForm(p palette, state *serviceEditorState, module *serviceModuleDraft) {
	changed := s.desktopState().changes
	ui.Column().Key("service-editor-module-form-"+module.id).Style(
		style.Width(style.Fill), style.Padding(12), style.Gap(9), style.Background(p.soft),
		style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10),
	).Children(func() {
		ui.Row().Style(style.Gap(8)).Children(func() {
			label("模块 ID · "+module.id, 9, p.muted).Style(style.Grow(1), style.SingleLine(true))
			ui.Show(func() bool { _ = changed.Get(); return len(state.modules) > 1 }, func() {
				action("service-editor-module-remove-"+module.id, "delete", "删除模块", p, false).OnClick(s.serviceAction(func() {
					index := state.selectedModuleIndex()
					if len(state.modules) <= 1 || index < 0 || state.modules[index].id != module.id {
						return
					}
					state.modules = removeServiceModule(state.modules, module.id)
					state.selectModule(state.modules[min(index, len(state.modules)-1)].id)
				}))
			})
		})
		s.serviceEditorModuleField(p, module, "name", "模块名", module.name, false)
		strategy := serviceDraftSignal(s, s.serviceEditorModuleText(module, "strategy", module.strategy))
		ui.Column().Style(style.Gap(5)).Children(func() {
			label("工作区策略", 11, p.muted)
			choices := []struct{ id, title, description string }{
				{string(domain.WorkspaceStandardWorktree), "Worktree", "复用本地仓库，创建任务工作目录"},
				{string(domain.WorkspaceIndependentClone), "独立克隆", "从远程克隆，在任务目录建立独立仓库"},
			}
			ui.RadioGroup(func() {
				for _, choice := range choices {
					ui.RadioBase(strategy, choice.id).Key("choice-service-editor-strategy-"+module.id+"-"+choice.id).
						Label(choice.title).Description(choice.description).Style(
						style.Direction(style.Vertical), style.Width(228), style.MaxWidth(style.Fill), style.MinHeight(50),
						style.Align(style.Start), style.Justify(style.Center), style.Padding(7, 10), style.Gap(3),
						style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8),
						style.Cursor(style.CursorPointer), style.Checked(style.Background(p.selected), style.BorderColor(p.blue)),
					).Children(func() {
						label(choice.title, 12, p.text).Style(style.FontWeight(600))
						label(choice.description, 11, p.muted).Style(style.Width(style.Fill), style.MinWidth(0))
					})
				}
			}).Label("工作区策略").Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.Wrap(true), style.Gap(8))
		})
		inherit := serviceDraftSignal(s, s.serviceEditorBool("module:"+module.id+":inherit-master", module.masterBranch == ""))
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			label("继承服务主分支", 11, p.text).Style(style.Grow(1))
			ui.Switch(inherit, "").Key("service-editor-inherit-master-" + module.id).Label("继承服务主分支")
		})
		ui.Show(inherit, func() {
			master := s.serviceEditorText("masterBranch", mapString(state.service, "masterBranch"))
			ui.Text(func() string {
				_ = changed.Get()
				return "当前继承：" + displayGitRemoteRef(*master, soleGitRemote(state.remotes))
			}).Style(style.FontSize(10), style.TextColor(p.muted))
		}, func() {
			ui.DynamicOn(func() bool { return strategy.Get() == string(domain.WorkspaceIndependentClone) }, func(clone bool) {
				branchLabel := "模块主分支"
				if clone {
					branchLabel = "默认克隆分支"
				}
				s.serviceEditorBranchField(p, state, "module:"+module.id+":masterBranch", branchLabel, module.masterBranch)
			})
		})
		ui.Divider()
		s.renderServiceModulePopupButtons(p, state, module)
	})
}

func (s *app) renderServiceEditorCopies(p palette, state *serviceEditorState) {
	changed := s.desktopState().changes
	sectionHeading(p, "copy", "初始化复制规则", "创建工作区时从原始仓库复制相对路径，可选择是否覆盖目标")
	s.renderBootstrapEditorModes(p, "copies")
	ui.Show(func() bool { _ = changed.Get(); return state.copiesMode == "json" }, func() {
		s.renderBootstrapJSON(p, state, "copies", "JSON 仅包含复制规则数组；保存时会校验相对路径和字段。")
	}, func() {
		ui.For(func() []string { _ = changed.Get(); return copyIDs(state.copies) }, func(id string) string { return id }, func(id string) {
			for _, rule := range state.copies {
				if rule.id == id {
					s.renderServiceCopyCard(p, state, rule)
					break
				}
			}
		})
		action("service-editor-copy-add", "plus", "添加复制规则", p, false).OnClick(s.serviceAction(func() {
			state.copies = append(state.copies, copyRuleDraft{raw: map[string]any{}, id: newDesktopEditorID("copy")})
		}))
	})
}

func (s *app) renderServiceCopyCard(p palette, state *serviceEditorState, rule copyRuleDraft) {
	changed := s.desktopState().changes
	ui.Column().Key("service-editor-copy-card-"+rule.id).Style(style.Width(style.Fill), style.Padding(11), style.Gap(7),
		style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9)).Children(func() {
		ui.Row().Style(style.Gap(8)).Children(func() {
			ui.Text(func() string {
				_ = changed.Get()
				return fmt.Sprintf("规则 %d", slices.Index(copyIDs(state.copies), rule.id)+1)
			}).Style(style.FontSize(11), style.TextColor(p.text), style.Grow(1))
			action("service-editor-copy-delete-"+rule.id, "delete", "删除复制规则", p, false).OnClick(s.serviceAction(func() {
				state.copies = removeCopyRule(state.copies, rule.id)
			}))
		})
		s.serviceCopyField(p, &rule, "source", "仓库内源路径", rule.source)
		s.serviceCopyField(p, &rule, "target", "工作区目标路径", rule.target)
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(7)).Children(func() {
			action("service-editor-copy-file-"+rule.id, "file", "选择文件", p, false).OnClick(func() { s.pickServiceCopyPath(&rule, false) })
			action("service-editor-copy-directory-"+rule.id, "folder", "选择目录", p, false).OnClick(func() { s.pickServiceCopyPath(&rule, true) })
			overwrite := serviceDraftSignal(s, s.serviceEditorBool("copy:"+rule.id+":overwrite", mapBool(rule.raw, "overwrite", true)))
			ui.Switch(overwrite, "").Key("service-editor-copy-overwrite-" + rule.id).Label("允许覆盖")
		})
	})
}

func (s *app) renderServiceEditorCommands(p palette, state *serviceEditorState) {
	changed := s.desktopState().changes
	sectionHeading(p, "terminal", "初始化命令", "复制规则完成后按列表顺序执行；参数逐项传递，不经过 Shell")
	s.renderBootstrapEditorModes(p, "commands")
	ui.Show(func() bool { _ = changed.Get(); return state.commandsMode == "json" }, func() {
		s.renderBootstrapJSON(p, state, "commands", "JSON 仅包含初始化命令数组；参数逐项传递，不经过 Shell。")
	}, func() {
		ui.For(func() []string { _ = changed.Get(); return bootstrapCommandIDs(state.commands) },
			func(id string) string { return id }, func(id string) {
				for _, command := range state.commands {
					if command.id == id {
						s.renderBootstrapCommandCard(p, state, command)
						break
					}
				}
			})
		action("service-editor-bootstrap-command-add", "plus", "添加初始化命令", p, false).OnClick(s.serviceAction(func() {
			state.commands = append(state.commands, bootstrapCommandDraft{
				raw: map[string]any{}, id: newDesktopEditorID("bootstrap-command"), directory: ".", timeout: "600",
			})
		}))
	})
}

func (s *app) renderBootstrapCommandCard(p palette, state *serviceEditorState, command bootstrapCommandDraft) {
	changed := s.desktopState().changes
	fields := &workspaceCommandDraft{raw: command.raw, id: command.id, name: command.name,
		executable: command.executable, arguments: command.arguments, directory: command.directory, timeout: command.timeout}
	ui.Column().Key("service-editor-bootstrap-command-card-"+command.id).Style(style.Width(style.Fill), style.Padding(11), style.Gap(7),
		style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9)).Children(func() {
		ui.Row().Style(style.Gap(8)).Children(func() {
			ui.Text(func() string {
				_ = changed.Get()
				return fmt.Sprintf("命令 %d", slices.Index(bootstrapCommandIDs(state.commands), command.id)+1)
			}).Style(style.FontSize(11), style.TextColor(p.text), style.Grow(1))
			action("service-editor-bootstrap-command-delete-"+command.id, "delete", "删除初始化命令", p, false).
				OnClick(s.serviceAction(func() { state.commands = removeBootstrapCommand(state.commands, command.id) }))
		})
		s.serviceCommandField(p, "bootstrap", fields, "name", "命令名称", command.name, false)
		s.serviceCommandField(p, "bootstrap", fields, "executable", "可执行程序", command.executable, false)
		s.serviceCommandField(p, "bootstrap", fields, "arguments", "参数（每行一个）", command.arguments, true)
		s.serviceCommandField(p, "bootstrap", fields, "directory", "工作目录", firstNonEmpty(command.directory, "."), false)
		s.serviceCommandField(p, "bootstrap", fields, "timeout", "超时（秒）", firstNonEmpty(command.timeout, "600"), false)
		s.serviceCommandSwitch(p, "bootstrap", fields, "enabled", "启用", mapBool(command.raw, "enabled", true))
		executable := s.serviceCommandText("bootstrap", fields, "executable", command.executable)
		arguments := s.serviceCommandText("bootstrap", fields, "arguments", command.arguments)
		preview := func() string {
			_ = state.draftRevision().Get()
			return strings.Join(append([]string{*executable}, nonBlankLines(*arguments)...), " ")
		}
		ui.Text(func() string { return "预览：" + preview() }).
			Style(style.FontSize(10), style.TextColor(p.muted), style.SingleLine(true)).Tooltip(preview)
	})
}

func (s *app) renderBootstrapJSON(p palette, state *serviceEditorState, page, hint string) {
	draft := s.serviceEditorText(page+"-json", s.bootstrapJSONExample(page, state))
	label(hint, 11, p.muted)
	ui.TextArea(serviceDraftSignal(s, draft)).Key("service-editor-"+page+"-json").
		Style(style.Width(style.Fill), style.Height(360), style.Padding(12), style.Font("Consolas"), style.FontSize(12),
			style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8))
}

func (s *app) renderBootstrapEditorModes(p palette, page string) {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil {
		return
	}
	mode := &state.copiesMode
	inputKey, title := "copies-json", "复制规则"
	if page == "commands" {
		mode, inputKey, title = &state.commandsMode, "commands-json", "初始化命令"
	}
	changed := s.desktopState().changes
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(7), style.Align(style.Center)).Children(func() {
		ui.DynamicOn(func() string { _ = changed.Get(); return *mode }, func(current string) {
			action("service-editor-"+page+"-form-mode", "", "表单配置", p, current == "form").
				OnClick(s.serviceAction(func() {
					if *mode != "form" {
						s.serviceBootstrapToForm(page, state, mode, *s.serviceEditorText(inputKey, "[]"))
					}
				}))
			action("service-editor-"+page+"-json-mode", "code", "高级 JSON", p, current == "json").
				OnClick(s.serviceAction(func() {
					if *mode != "json" {
						s.serviceBootstrapToJSON(page, state, mode, inputKey)
					}
				}))
		})
		action("service-editor-"+page+"-example", "info", "查看示例", p, false).OnClick(s.serviceAction(func() {
			state.exampleTitle = title
			state.exampleJSON = bootstrapEditorExample(page)
			state.exampleOpen = true
		}))
	})
}

func (s *app) serviceBootstrapToForm(page string, state *serviceEditorState, mode *string, source string) {
	if page == "copies" {
		drafts, err := parseBootstrapCopies(source, state.copies)
		if err != nil {
			state.error = err.Error()
			return
		}
		state.copies = drafts
	} else {
		drafts, err := parseBootstrapCommands(source, state.commands)
		if err != nil {
			state.error = err.Error()
			return
		}
		state.commands = drafts
	}
	*mode = "form"
	state.error = ""
}

func (s *app) serviceBootstrapToJSON(page string, state *serviceEditorState, mode *string, inputKey string) {
	var value any
	var err error
	if page == "copies" {
		value, err = s.bootstrapCopyConfig(state)
	} else {
		value, err = s.bootstrapCommandConfig(state)
	}
	if err != nil {
		state.error = err.Error()
		return
	}
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		state.error = "无法生成 JSON 示例：" + err.Error()
		return
	}
	s.setServiceEditorTextBaseline(inputKey, string(encoded))
	*mode = "json"
	state.error = ""
}

func bootstrapEditorExample(page string) string {
	var value any
	if page == "copies" {
		value = []map[string]any{{"source": ".env.example", "target": ".env.local", "overwrite": false}}
	} else {
		value = []map[string]any{{"name": "安装前端依赖", "executable": "pnpm", "arguments": []string{"install", "--frozen-lockfile"}, "workingDirectory": ".", "timeoutSeconds": 900, "enabled": true}}
	}
	encoded, _ := json.MarshalIndent(value, "", "  ")
	return string(encoded)
}

func (s *app) bootstrapJSONExample(page string, state *serviceEditorState) string {
	var value any
	var err error
	if page == "copies" {
		value, err = s.bootstrapCopyConfig(state)
	} else {
		value, err = s.bootstrapCommandConfig(state)
	}
	if err != nil {
		return "[]"
	}
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

func (s *app) setServiceEditorTextBaseline(key, value string) {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil {
		return
	}
	storageKey := s.serviceEditorKey(key)
	text := value
	s.inputs[storageKey] = &text
	state.initialText[storageKey] = value
}

func serviceDraftSignal[T comparable](s *app, value *T) *ui.Signal[T] {
	signal := ui.NewSignal(*value)
	state := s.workspaceUnit.state.serviceEditor
	ui.Watch(signal.Get, func(current, _ T) {
		if *value != current {
			*value = current
			if state != nil {
				state.draftRevision().Update(func(n uint64) uint64 { return n + 1 })
			}
		}
	})
	ui.Watch(s.desktopState().changes.Get, func(_, _ uint64) { signal.Set(*value) })
	return signal
}

func (s *app) serviceEditorField(p palette, key, title, initial string, multiline bool) {
	value := s.serviceEditorText(key, initial)
	ui.Column().Style(style.Gap(5)).Children(func() {
		label(title, 11, p.muted)
		if multiline {
			ui.TextArea(serviceDraftSignal(s, value)).Key("service-editor-"+s.workspaceUnit.state.serviceEditor.session+"-"+key).Style(style.Width(style.Fill), style.Height(92), style.Padding(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7))
		} else {
			ui.TextInput(serviceDraftSignal(s, value)).Placeholder(title).Key("service-editor-"+s.workspaceUnit.state.serviceEditor.session+"-"+key).Style(style.Width(style.Fill), style.Height(38))
		}
	})
}

func (s *app) serviceEditorSwitch(p palette, key, title string, initial bool) *ui.Signal[bool] {
	value := serviceDraftSignal(s, s.serviceEditorBool(key, initial))
	ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(3, 0)).Children(func() {
		label(title, 12, p.text).Style(style.Grow(1))
		ui.Switch(value, "").Key("service-editor-switch-" + key).Label(title)
	})
	return value
}

func (s *app) serviceEditorBranchField(p palette, state *serviceEditorState, key, title, initial string) {
	value := s.serviceEditorText(key, initial)
	s.renderServiceEditorBranchInput(p, state, value, title, "service-editor-branch-"+state.session+"-"+key)
}

func (s *app) renderServiceEditorBranchInput(p palette, state *serviceEditorState, value *string, title, key string) {
	changed := s.desktopState().changes
	soleRemote := func() string {
		_ = changed.Get()
		return soleGitRemote(state.remotes)
	}
	input := ui.NewSignal(displayGitRemoteRef(*value, soleRemote()))
	ui.Watch(changed.Get, func(_, _ uint64) {
		input.Set(displayGitRemoteRef(*value, soleRemote()))
	})
	remote := func() string {
		return firstNonEmpty(soleRemote(), branchRemote(input.Get()))
	}
	ui.Watch(func() string {
		r := remote()
		_, loaded, failed := s.serviceEditorBranchChoices(r)
		if r == "" || loaded || failed || state.choicesError != "" || (state.section != "git" && state.section != "modules") {
			return ""
		}
		return r
	}, func(r, _ string) {
		if r != "" {
			s.requestServiceRepositoryChoices(r, false)
			s.refreshDesktop()
		}
	})
	ui.Column().Style(style.Gap(5)).Children(func() {
		label(title, 11, p.muted)
		combo := ui.ComboboxBase(input).HighlightFirstOnType()
		combo.Input.Placeholder(func() string {
			if soleRemote() != "" {
				return "分支名"
			}
			return "remote/branch"
		}).ReadOnly(func() bool { _ = changed.Get(); return state.choicesLoading && !state.remotesLoaded }).
			Key(key).Label(title).OnChange(func() {
			// Commit the edit or menu choice before a desktop refresh reads the draft.
			qualified := qualifyGitBranchInput(input.Peek(), soleRemote())
			if *value != qualified {
				*value = qualified
				state.draftRevision().Update(func(n uint64) uint64 { return n + 1 })
			}
		}).Style(style.Width(style.Fill), style.Height(38), style.Padding(0, 30, 0, 10),
			style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7))
		drawTaskComboboxChevron(combo.Input.Element, p)
		combo.Popup(func(panel ui.Element) {
			panel.Style(style.Padding(4), style.MaxHeight(240), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9),
				style.Shadow(style.BoxShadow{Y: 5, Blur: 16, Color: style.RGBA(0, 0, 0, 0.14)}))
			ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(228), style.Gap(2)).Children(func() {
				choices := func() []string {
					filter := strings.ToLower(strings.TrimSpace(combo.Filter()))
					branches, _, _ := s.serviceEditorBranchChoices(remote())
					names := make([]string, 0, len(branches))
					for _, branch := range branches {
						name := displayGitBranch(branch, soleRemote())
						if strings.Contains(strings.ToLower(name), filter) {
							names = append(names, name)
						}
					}
					return names
				}
				ui.For(choices, func(name string) string { return name }, func(name string) {
					combo.Item(name).Style(style.Width(style.Fill), style.Height(32), style.Padding(0, 9), style.Radius(6),
						style.Checked(style.Background(p.selected))).
						Children(func() { label(name, 11, p.text).Style(style.SingleLine(true)) })
				})
			})
		})
		type status struct {
			message string
			failed  bool
		}
		ui.DynamicOn(func() status {
			r := remote()
			branches, loaded, failed := s.serviceEditorBranchChoices(r)
			switch {
			case failed:
				return status{"本地分支读取失败，可在“更多”中刷新。", true}
			case loaded && len(branches) == 0:
				return status{message: "未发现本地分支，可手动输入。"}
			case state.choicesLoading && state.activeRemote == r:
				return status{message: "读取本地分支…"}
			case containsString(state.pendingChoiceRemotes, r):
				return status{message: "等待读取本地分支…"}
			}
			return status{}
		}, func(view status) {
			if view.message == "" {
				return
			}
			color := p.muted
			if view.failed {
				color = p.amber
			}
			label(view.message, 10, color)
		})
	})
}

func (s *app) serviceEditorModuleText(module *serviceModuleDraft, field, initial string) *string {
	return s.serviceEditorText("module:"+module.id+":"+field, initial)
}

func (s *app) serviceEditorModuleField(p palette, module *serviceModuleDraft, key, title, initial string, multiline bool) {
	value := s.serviceEditorModuleText(module, key, initial)
	ui.Column().Style(style.Gap(4)).Children(func() {
		label(title, 10, p.muted)
		if multiline {
			ui.TextArea(serviceDraftSignal(s, value)).Key("service-editor-module-"+module.id+"-"+key).Style(style.Width(style.Fill), style.Height(72), style.Padding(9), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7))
		} else {
			ui.TextInput(serviceDraftSignal(s, value)).Placeholder(title).Key("service-editor-module-"+module.id+"-"+key).Style(style.Width(style.Fill), style.Height(36))
		}
	})
}

func (s *app) serviceCommandText(owner string, command *workspaceCommandDraft, field, initial string) *string {
	return s.serviceEditorText(owner+":"+command.id+":"+field, initial)
}

func (s *app) serviceCommandField(p palette, owner string, command *workspaceCommandDraft, field, title, initial string, multiline bool) {
	value := s.serviceCommandText(owner, command, field, initial)
	ui.Column().Style(style.Gap(4)).Children(func() {
		label(title, 10, p.muted)
		if multiline {
			ui.TextArea(serviceDraftSignal(s, value)).Key("service-editor-"+owner+"-"+command.id+"-"+field).Style(style.Width(style.Fill), style.Height(74), style.Padding(9), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7))
		} else {
			ui.TextInput(serviceDraftSignal(s, value)).Placeholder(title).Key("service-editor-"+owner+"-"+command.id+"-"+field).Style(style.Width(style.Fill), style.Height(36))
		}
	})
}

func (s *app) serviceCommandSwitch(p palette, owner string, command *workspaceCommandDraft, field, title string, initial bool) {
	value := s.serviceEditorBool(owner+":"+command.id+":"+field, initial)
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		label(title, 11, p.text).Style(style.Grow(1))
		ui.Switch(serviceDraftSignal(s, value), "").Key("service-editor-" + owner + "-" + command.id + "-" + field)
	})
}

func (s *app) serviceCopyField(p palette, rule *copyRuleDraft, field, title, initial string) {
	value := s.serviceEditorText("copy:"+rule.id+":"+field, initial)
	ui.Column().Style(style.Gap(4)).Children(func() {
		label(title, 10, p.muted)
		ui.TextInput(serviceDraftSignal(s, value)).Placeholder(title).Key("service-editor-copy-"+rule.id+"-"+field).Style(style.Width(style.Fill), style.Height(36))
	})
}

func (s *app) pickServiceCopyPath(rule *copyRuleDraft, directory bool) {
	if s.workspaceUnit.state.serviceEditor == nil {
		return
	}
	repositoryID := *s.serviceEditorText("repositoryId", mapString(s.workspaceUnit.state.serviceEditor.service, "repositoryId"))
	_, repositoryRoot := s.currentRepositoryDetails(repositoryID)
	if repositoryRoot == "" {
		s.workspaceUnit.state.serviceEditor.error = "请先选择有效仓库。"
		return
	}
	s.pickNativePath("选择仓库内文件或目录", repositoryRoot, directory, nil, func(selected string) {
		relative, err := serviceRepositoryRelativePath(repositoryRoot, selected)
		if err != nil {
			s.workspaceUnit.state.serviceEditor.error = err.Error()
			return
		}
		s.workspaceUnit.state.serviceEditor.error = ""
		previous := *s.serviceEditorText("copy:"+rule.id+":source", rule.source)
		*s.serviceEditorText("copy:"+rule.id+":source", rule.source) = relative
		target := s.serviceEditorText("copy:"+rule.id+":target", rule.target)
		if strings.TrimSpace(*target) == "" || *target == previous {
			*target = relative
		}
	})
}

func serviceRepositoryRelativePath(root, selected string) (string, error) {
	rootPath, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return "", fmt.Errorf("无法解析仓库目录：%w", err)
	}
	selectedPath, err := filepath.Abs(filepath.Clean(selected))
	if err != nil {
		return "", fmt.Errorf("无法解析选择路径：%w", err)
	}
	relative, err := filepath.Rel(rootPath, selectedPath)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("只能选择原始仓库内的文件或目录")
	}
	for _, part := range strings.Split(filepath.ToSlash(relative), "/") {
		if strings.EqualFold(part, ".git") || part == ".." {
			return "", fmt.Errorf("不能选择 .git 内容或仓库外路径")
		}
	}
	if info, statErr := os.Lstat(selectedPath); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("不能选择符号链接")
	}
	return filepath.ToSlash(relative), nil
}

func (s *app) serviceEditorModuleTextValue(module *serviceModuleDraft, key, fallback string) string {
	return *s.serviceEditorModuleText(module, key, fallback)
}

func (s *app) bootstrapCopyConfig(state *serviceEditorState) ([]any, error) {
	drafts := state.copies
	if state.copiesMode == "json" {
		parsed, err := parseBootstrapCopies(*s.serviceEditorText("copies-json", "[]"), state.copies)
		if err != nil {
			return nil, err
		}
		rules := make([]any, 0, len(parsed))
		for _, draft := range parsed {
			rules = append(rules, draft.raw)
		}
		return rules, nil
	}
	copyRules := make([]any, 0, len(drafts))
	for _, draft := range drafts {
		source := *s.serviceEditorText("copy:"+draft.id+":source", draft.source)
		target := *s.serviceEditorText("copy:"+draft.id+":target", draft.target)
		if strings.TrimSpace(source) == "" || strings.TrimSpace(target) == "" {
			return nil, fmt.Errorf("复制规则的源路径和目标路径都需要填写")
		}
		if err := validateRelativeConfigPath(source, "复制源"); err != nil {
			return nil, err
		}
		if err := validateRelativeConfigPath(target, "复制目标"); err != nil {
			return nil, err
		}
		rule := cloneConfigMap(draft.raw)
		if rule == nil {
			rule = map[string]any{}
		}
		rule["source"], rule["target"] = source, target
		rule["overwrite"] = *s.serviceEditorBool("copy:"+draft.id+":overwrite", mapBool(draft.raw, "overwrite", true))
		copyRules = append(copyRules, rule)
	}
	return copyRules, nil
}

func (s *app) bootstrapCommandConfig(state *serviceEditorState) ([]any, error) {
	drafts := state.commands
	if state.commandsMode == "json" {
		parsed, err := parseBootstrapCommands(*s.serviceEditorText("commands-json", "[]"), state.commands)
		if err != nil {
			return nil, err
		}
		commands := make([]any, 0, len(parsed))
		for _, draft := range parsed {
			commands = append(commands, draft.raw)
		}
		return commands, nil
	}
	commands := make([]any, 0, len(drafts))
	for _, draft := range drafts {
		command := workspaceCommandDraft{raw: draft.raw, id: draft.id, name: draft.name,
			executable: draft.executable, arguments: draft.arguments, directory: draft.directory, timeout: draft.timeout}
		commandMap, err := s.buildWorkspaceCommand("bootstrap", command, false)
		if err != nil {
			return nil, err
		}
		commands = append(commands, commandMap)
	}
	return commands, nil
}

func parseBootstrapObjects(text string) ([]map[string]any, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var raw json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return nil, fmt.Errorf("JSON 格式错误：%w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, fmt.Errorf("JSON 后存在多余内容")
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed[0] != '[' {
		return nil, fmt.Errorf("JSON 必须是对象数组")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("JSON 格式错误：%w", err)
	}
	objects := make([]map[string]any, 0, len(items))
	for index, item := range items {
		itemDecoder := json.NewDecoder(strings.NewReader(string(item)))
		itemDecoder.UseNumber()
		var object map[string]any
		if err := itemDecoder.Decode(&object); err != nil || object == nil {
			return nil, fmt.Errorf("第 %d 项必须是 JSON 对象", index+1)
		}
		objects = append(objects, object)
	}
	return objects, nil
}

func parseBootstrapCopies(text string, existing []copyRuleDraft) ([]copyRuleDraft, error) {
	objects, err := parseBootstrapObjects(text)
	if err != nil {
		return nil, err
	}
	drafts := make([]copyRuleDraft, 0, len(objects))
	for index, object := range objects {
		source, ok := object["source"].(string)
		if !ok || strings.TrimSpace(source) == "" {
			return nil, fmt.Errorf("第 %d 项的 source 必须是非空字符串", index+1)
		}
		target := source
		if rawTarget, exists := object["target"]; exists {
			var valid bool
			target, valid = rawTarget.(string)
			if !valid {
				return nil, fmt.Errorf("第 %d 项的 target 必须是字符串", index+1)
			}
		}
		if strings.TrimSpace(target) == "" {
			return nil, fmt.Errorf("第 %d 项的 target 不能为空", index+1)
		}
		overwrite := true
		if rawOverwrite, exists := object["overwrite"]; exists {
			var valid bool
			overwrite, valid = rawOverwrite.(bool)
			if !valid {
				return nil, fmt.Errorf("第 %d 项的 overwrite 必须是布尔值", index+1)
			}
		}
		if err := validateRelativeConfigPath(source, "复制源"); err != nil {
			return nil, fmt.Errorf("第 %d 项：%w", index+1, err)
		}
		if err := validateRelativeConfigPath(target, "复制目标"); err != nil {
			return nil, fmt.Errorf("第 %d 项：%w", index+1, err)
		}
		object["target"], object["overwrite"] = target, overwrite
		drafts = append(drafts, copyRuleDraft{raw: object, id: newDesktopEditorID("copy"), source: source, target: target})
	}
	return reconcileCopyDraftIDs(existing, drafts), nil
}

func parseBootstrapCommands(text string, existing []bootstrapCommandDraft) ([]bootstrapCommandDraft, error) {
	objects, err := parseBootstrapObjects(text)
	if err != nil {
		return nil, err
	}
	drafts := make([]bootstrapCommandDraft, 0, len(objects))
	for index, object := range objects {
		stringField := func(key string, fallback string) (string, error) {
			value, exists := object[key]
			if !exists {
				if fallback != "" {
					return fallback, nil
				}
				return "", fmt.Errorf("第 %d 项的 %s 必须是字符串", index+1, key)
			}
			text, ok := value.(string)
			if !ok {
				return "", fmt.Errorf("第 %d 项的 %s 必须是字符串", index+1, key)
			}
			return text, nil
		}
		name, err := stringField("name", "")
		if err != nil {
			return nil, err
		}
		executable, err := stringField("executable", "")
		if err != nil {
			return nil, err
		}
		directory, err := stringField("workingDirectory", ".")
		if err != nil {
			return nil, err
		}
		args := []string{}
		if rawArgs, exists := object["arguments"]; exists {
			values, ok := rawArgs.([]any)
			if !ok {
				return nil, fmt.Errorf("第 %d 项的 arguments 必须是字符串数组", index+1)
			}
			for _, value := range values {
				argument, ok := value.(string)
				if !ok {
					return nil, fmt.Errorf("第 %d 项的 arguments 必须是字符串数组", index+1)
				}
				args = append(args, argument)
			}
		}
		timeout := int64(600)
		if rawTimeout, exists := object["timeoutSeconds"]; exists {
			number, ok := rawTimeout.(json.Number)
			if !ok {
				return nil, fmt.Errorf("第 %d 项的 timeoutSeconds 必须是 JSON 整数", index+1)
			}
			parsed, parseErr := parsePositiveInt(string(number))
			if parseErr != nil {
				return nil, fmt.Errorf("第 %d 项的 timeoutSeconds 必须是大于 0 的整数", index+1)
			}
			timeout = parsed
		}
		enabled := true
		if rawEnabled, exists := object["enabled"]; exists {
			var ok bool
			enabled, ok = rawEnabled.(bool)
			if !ok {
				return nil, fmt.Errorf("第 %d 项的 enabled 必须是布尔值", index+1)
			}
		}
		if strings.TrimSpace(name) == "" || strings.TrimSpace(executable) == "" || strings.TrimSpace(directory) == "" {
			return nil, fmt.Errorf("第 %d 项的名称、可执行程序和工作目录不能为空", index+1)
		}
		object["arguments"], object["workingDirectory"], object["timeoutSeconds"], object["enabled"] = args, directory, timeout, enabled
		drafts = append(drafts, bootstrapCommandDraft{raw: object, id: newDesktopEditorID("bootstrap-command"),
			name: name, executable: executable, arguments: strings.Join(args, "\n"), directory: directory, timeout: fmt.Sprint(timeout)})
	}
	return reconcileBootstrapCommandDraftIDs(existing, drafts), nil
}

func reconcileBootstrapCommandDraftIDs(existing, parsed []bootstrapCommandDraft) []bootstrapCommandDraft {
	used := make(map[string]bool)
	for index := range parsed {
		for _, candidate := range existing {
			if used[candidate.id] || candidate.name != parsed[index].name || candidate.executable != parsed[index].executable ||
				candidate.arguments != parsed[index].arguments || candidate.directory != parsed[index].directory || candidate.timeout != parsed[index].timeout ||
				mapBool(candidate.raw, "enabled", true) != mapBool(parsed[index].raw, "enabled", true) {
				continue
			}
			if configJSONWithoutFields(candidate.raw, "name", "executable", "arguments", "workingDirectory", "timeoutSeconds", "enabled") ==
				configJSONWithoutFields(parsed[index].raw, "name", "executable", "arguments", "workingDirectory", "timeoutSeconds", "enabled") {
				parsed[index].id = candidate.id
				used[candidate.id] = true
				break
			}
		}
	}
	return parsed
}

func reconcileCopyDraftIDs(existing, parsed []copyRuleDraft) []copyRuleDraft {
	used := make(map[string]bool)
	for index := range parsed {
		for _, candidate := range existing {
			if used[candidate.id] || candidate.source != parsed[index].source || candidate.target != parsed[index].target || mapBool(candidate.raw, "overwrite", true) != mapBool(parsed[index].raw, "overwrite", true) {
				continue
			}
			if configJSONWithoutFields(candidate.raw, "source", "target", "overwrite") == configJSONWithoutFields(parsed[index].raw, "source", "target", "overwrite") {
				parsed[index].id = candidate.id
				used[candidate.id] = true
				break
			}
		}
	}
	return parsed
}

func configJSONWithoutFields(value map[string]any, omitted ...string) string {
	copy := cloneConfigMap(value)
	for _, key := range omitted {
		delete(copy, key)
	}
	encoded, _ := json.Marshal(copy)
	return string(encoded)
}

func (s *app) buildServiceEditorConfig() (map[string]any, error) {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil {
		return nil, fmt.Errorf("服务编辑状态已关闭")
	}
	service := cloneConfigMap(state.service)
	if service == nil {
		service = map[string]any{}
	}
	serviceID := strings.TrimSpace(*s.serviceEditorText("serviceId", state.serviceID))
	repositoryID := strings.TrimSpace(*s.serviceEditorText("repositoryId", mapString(state.service, "repositoryId")))
	name := strings.TrimSpace(*s.serviceEditorText("name", mapString(state.service, "displayName")))
	masterBranch := strings.TrimSpace(*s.serviceEditorText("masterBranch", mapString(state.service, "masterBranch")))
	testTagBaselineRef := strings.TrimSpace(*s.serviceEditorText("testTagBaselineRef", mapString(state.service, "testTagBaselineRef")))
	soleRemote := soleGitRemote(state.remotes)
	if serviceID == "" || repositoryID == "" || name == "" {
		return nil, fmt.Errorf("服务 ID、名称和仓库均不能为空")
	}
	if masterBranch == "" || !validRemoteBranch(masterBranch) {
		return nil, invalidServiceEditorBranch("主分支", soleRemote)
	}
	if testTagBaselineRef == "" || !validRemoteBranch(testTagBaselineRef) {
		return nil, invalidServiceEditorBranch("测试 Tag 默认目标", soleRemote)
	}
	service["id"], service["repositoryId"], service["displayName"] = serviceID, repositoryID, name
	service["masterBranch"], service["testTagBaselineRef"] = masterBranch, testTagBaselineRef
	service["enabled"] = *s.serviceEditorBool("enabled", mapBool(state.service, "enabled", true))
	service["developmentTool"] = firstNonEmpty(*s.serviceEditorText("developmentTool", mapString(state.service, "developmentTool")), "INTELLIJ_IDEA")
	if s.integrationReady("genbu") {
		probeEnabled := *s.serviceEditorBool("genbuProbeEnabled", mapBool(state.service, "genbuProbeEnabled", false))
		genbuName := strings.TrimSpace(*s.serviceEditorText("genbuServiceName", firstNonEmpty(mapString(state.service, "genbuServiceName"), name)))
		if probeEnabled && genbuName == "" {
			return nil, fmt.Errorf("启用 Genbu 探测时必须填写 Genbu 服务名")
		}
		service["genbuProbeEnabled"], service["genbuServiceName"] = probeEnabled, genbuName
	}
	service["commitMessageTemplate"] = *s.serviceEditorText("commitMessageTemplate", mapString(state.service, "commitMessageTemplate"))
	modules := make([]any, 0, len(state.modules))
	if len(state.modules) == 0 {
		return nil, fmt.Errorf("至少需要一个模块")
	}
	seenModuleIDs := map[string]bool{}
	seenModuleNames, seenModuleDirectories := map[string]bool{}, map[string]bool{}
	for _, draft := range state.modules {
		id := strings.TrimSpace(draft.id)
		name := strings.TrimSpace(*s.serviceEditorModuleText(&draft, "name", draft.name))
		if name == "" {
			name = "default"
		}
		strategy := *s.serviceEditorModuleText(&draft, "strategy", draft.strategy)
		if id == "" {
			return nil, fmt.Errorf("每个模块都必须填写 ID")
		}
		if err := domain.ValidateModuleName(name); err != nil {
			return nil, fmt.Errorf("模块名 %q 不合法：%w", name, err)
		}
		if seenModuleIDs[strings.ToLower(id)] {
			return nil, fmt.Errorf("模块 ID 重复：%s", id)
		}
		seenModuleIDs[strings.ToLower(id)] = true
		if len(state.modules) > 1 {
			nameKey := strings.ToLower(name)
			directoryKey := strings.ToLower(strings.ReplaceAll(name, "/", "-"))
			if seenModuleNames[nameKey] {
				return nil, fmt.Errorf("多模块名称不能重复（忽略大小写）：%s", name)
			}
			if seenModuleDirectories[directoryKey] {
				return nil, fmt.Errorf("模块名称转换为目录后不能重复：%s", name)
			}
			seenModuleNames[nameKey], seenModuleDirectories[directoryKey] = true, true
		}
		if strategy != "STANDARD_WORKTREE" && strategy != "INDEPENDENT_CLONE" {
			return nil, fmt.Errorf("模块 %s 的工作区策略无效", name)
		}
		module := cloneConfigMap(draft.raw)
		if module == nil {
			module = map[string]any{}
		}
		module["id"], module["name"], module["strategy"] = id, name, strategy
		inheritMaster := *s.serviceEditorBool("module:"+id+":inherit-master", draft.masterBranch == "")
		if inheritMaster {
			module["masterBranch"] = nil
		} else {
			branch := strings.TrimSpace(*s.serviceEditorText("module:"+id+":masterBranch", draft.masterBranch))
			if !validRemoteBranch(branch) {
				return nil, invalidServiceEditorBranch(fmt.Sprintf("模块 %s 主分支", name), soleRemote)
			}
			module["masterBranch"] = branch
		}
		draft.strategy = strategy
		tag := s.readServiceModuleTagDraft(&draft)
		target, err := tag.targetForSave(soleRemote)
		if err != nil {
			return nil, fmt.Errorf("模块 %s：%w", name, err)
		}
		module["tagEnabled"], module["tagMode"] = tag.Enabled, tag.Mode
		module["tagMessagePrefix"], module["tagTargetRef"] = strings.TrimSpace(tag.MessagePrefix), nil
		if target != nil {
			module["tagTargetRef"] = *target
		}
		commands := make([]any, 0, len(draft.commands))
		for _, command := range draft.commands {
			commandMap, err := s.buildWorkspaceCommand("module:"+id, command, true)
			if err != nil {
				return nil, fmt.Errorf("模块 %s：%w", name, err)
			}
			commands = append(commands, commandMap)
		}
		module["customCommands"] = commands
		modules = append(modules, module)
	}
	service["modules"] = modules
	bootstrap := cloneConfigMap(mapData(service["bootstrap"]))
	if bootstrap == nil {
		bootstrap = map[string]any{}
	}
	copyRules, err := s.bootstrapCopyConfig(state)
	if err != nil {
		return nil, err
	}
	bootstrapCommands, err := s.bootstrapCommandConfig(state)
	if err != nil {
		return nil, err
	}
	bootstrap["copyRules"], bootstrap["commands"] = copyRules, bootstrapCommands
	service["bootstrap"] = bootstrap
	return service, nil
}

func findServiceModuleDraft(modules []serviceModuleDraft, id string) *serviceModuleDraft {
	for index := range modules {
		if modules[index].id == id {
			return &modules[index]
		}
	}
	return nil
}

func validRemoteBranch(value string) bool {
	parts := strings.SplitN(strings.TrimSpace(value), "/", 2)
	return len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" && !strings.ContainsAny(value, " \t\r\n")
}

func invalidServiceEditorBranch(field, soleRemote string) error {
	if soleRemote != "" {
		return fmt.Errorf("请填写有效的%s", field)
	}
	return fmt.Errorf("%s必须是 remote/branch 格式", field)
}

func (s *app) buildWorkspaceCommand(owner string, draft workspaceCommandDraft, module bool) (map[string]any, error) {
	purpose := serviceCommandForBootstrap
	if module {
		purpose = serviceCommandForModule
	}
	values := serviceCommandValues{
		raw: draft.raw, ID: draft.id,
		Name:        *s.serviceCommandText(owner, &draft, "name", draft.name),
		Program:     *s.serviceCommandText(owner, &draft, "executable", draft.executable),
		Directory:   *s.serviceCommandText(owner, &draft, "directory", firstNonEmpty(draft.directory, ".")),
		TimeoutText: *s.serviceCommandText(owner, &draft, "timeout", firstNonEmpty(draft.timeout, "600")),
	}
	// Preserve lazy input/baseline initialization: failed required fields must
	// not initialize argument, enabled or icon inputs that were not read before.
	timeout, err := validateServiceCommandValues(values, purpose)
	if err != nil {
		return nil, err
	}
	values.ArgsText = *s.serviceCommandText(owner, &draft, "arguments", draft.arguments)
	if module || owner == "bootstrap" {
		values.Enabled = *s.serviceEditorBool(owner+":"+draft.id+":enabled", mapBool(draft.raw, "enabled", true))
	}
	if module {
		// ID allocation belongs to the editor, including its existing fallback
		// evaluation. The value unit only validates and preserves the chosen ID.
		values.ID = firstNonEmpty(draft.id, newDesktopEditorID("command"))
		values.IconKey = *s.serviceCommandText(owner, &draft, "iconKey", draft.iconKey)
	}
	return serviceCommandConfig(values, purpose, timeout), nil
}

func (s *app) submitServiceEditor() {
	state := s.workspaceUnit.state.serviceEditor
	if state == nil || state.modulePopup != nil || s.busy {
		return
	}
	service, err := s.buildServiceEditorConfig()
	if err != nil {
		state.error = err.Error()
		return
	}
	serviceID := mapString(service, "id")
	s.cancelServiceRepositoryChoiceReads()
	state.saving, state.error = true, ""
	s.act("service.save", "", serviceID, "", "", "", map[string]any{"serviceId": serviceID, "service": service})
}

func removeServiceModule(items []serviceModuleDraft, id string) []serviceModuleDraft {
	result := make([]serviceModuleDraft, 0, len(items))
	for _, item := range items {
		if item.id != id {
			result = append(result, item)
		}
	}
	return result
}

func removeCopyRule(items []copyRuleDraft, id string) []copyRuleDraft {
	result := make([]copyRuleDraft, 0, len(items))
	for _, item := range items {
		if item.id != id {
			result = append(result, item)
		}
	}
	return result
}

func removeBootstrapCommand(items []bootstrapCommandDraft, id string) []bootstrapCommandDraft {
	result := make([]bootstrapCommandDraft, 0, len(items))
	for _, item := range items {
		if item.id != id {
			result = append(result, item)
		}
	}
	return result
}
