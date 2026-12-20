package desktop

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type skillsBrowserState struct {
	app                        *app
	root                       string
	skills                     []map[string]any
	searchText                 string
	files                      []map[string]any
	selectedDirectory          string
	selectedSkillName          string
	selectedDescription        string
	selectedPath               string
	preview                    string
	previewLoaded              bool
	previewMarkdown            bool
	markdownSourceMode         bool
	truncated                  bool
	catalogLoaded              bool
	catalogStale               bool
	catalogRefreshAfterPending bool
	loadingCatalog             bool
	loadingFiles               bool
	loadingPreview             bool
	error                      string
	fileError                  string
	requestSequence            uint64
	pendingCatalog             string
	pendingFiles               string
	pendingPreview             string
	pendingRemove              string
	expanded                   map[string]bool
	expandedBySkill            map[string]map[string]bool
	treeSelected               map[string]bool
	treeAnchor                 string
	trees                      map[string]*FileTreeState
	markdown                   *markdownEditorState
	layout                     skillsBrowserLayoutState
	readingPositions           map[string]*skillsBrowserReadingPosition
	codePreviews               map[string]*nativeCodePreviewState
	codePreviewOrder           []string
	jobs                       *skillsBrowserJobs
	pageActive                 bool
}

type skillTreeNode struct {
	name      string
	path      string
	directory bool
	file      map[string]any
	children  []*skillTreeNode
	childMap  map[string]*skillTreeNode
}

func (s *app) ensureSkillsBrowser() *skillsBrowserState {
	if s.settingsUnit.state.skillsBrowser == nil {
		s.settingsUnit.state.skillsBrowser = &skillsBrowserState{app: s, expanded: make(map[string]bool)}
	}
	s.settingsUnit.state.skillsBrowser.app = s
	if s.settingsUnit.state.skillsBrowser.expanded == nil {
		s.settingsUnit.state.skillsBrowser.expanded = make(map[string]bool)
	}
	return s.settingsUnit.state.skillsBrowser
}

func (s *app) nextSkillsBrowserRequest(state *skillsBrowserState) string {
	state.requestSequence++
	return fmt.Sprintf("skills-browser-%d", state.requestSequence)
}

func (s *app) requestSkillsCatalog() {
	state := s.ensureSkillsBrowser()
	state.catalogStale = true
	state.catalogRefreshAfterPending = false
	s.cancelSkillsBrowserRead("skills.files/list")
	s.cancelSkillsBrowserRead("skills.files/preview")
	state.pendingFiles = ""
	state.pendingPreview = ""
	state.loadingFiles = false
	state.loadingPreview = false
	id := s.nextSkillsBrowserRequest(state)
	state.pendingCatalog = id
	state.loadingCatalog = true
	state.error = ""
	s.act("skills.catalog", "", "", "", "", "", map[string]any{"browserRequestID": id})
}

func (s *app) requestSkillsFiles(directory string) {
	state := s.ensureSkillsBrowser()
	s.cancelSkillsBrowserRead("skills.files/preview")
	state.pendingPreview = ""
	state.loadingPreview = false
	if directory == "" {
		state.files = nil
		state.selectedPath = ""
		return
	}
	id := s.nextSkillsBrowserRequest(state)
	state.pendingFiles = id
	state.loadingFiles = true
	state.fileError = ""
	s.act("skills.files/list", "", "", "", "", "", map[string]any{"directoryName": directory, "browserRequestID": id})
}

func (s *app) requestSkillFilePreview(directory, path string) {
	s.startSkillFilePreview(directory, path, false)
}

func (s *app) refreshSkillFilePreview(directory, path string) {
	s.startSkillFilePreview(directory, path, true)
}

func (s *app) startSkillFilePreview(directory, path string, preserve bool) {
	state := s.ensureSkillsBrowser()
	if directory == "" || path == "" {
		return
	}
	id := s.nextSkillsBrowserRequest(state)
	state.pendingPreview = id
	state.loadingPreview = true
	state.fileError = ""
	if !preserve {
		state.previewLoaded = false
		state.preview = ""
		state.retireSkillsPreview()
	}
	s.act("skills.files/preview", "", "", "", "", "", map[string]any{
		"directoryName":    directory,
		"relativePath":     path,
		"browserRequestID": id,
	})
}

func (s *app) selectBrowserSkill(skill map[string]any) {
	state := s.ensureSkillsBrowser()
	directory := mapString(skill, "directoryName")
	if directory == state.selectedDirectory {
		return
	}
	state.rememberSkillsExpansion()
	state.retireSkillsPreview()
	state.selectedDirectory = directory
	state.selectedSkillName = mapString(skill, "name")
	state.selectedDescription = mapString(skill, "description")
	state.selectedPath = ""
	state.treeSelected = nil
	state.treeAnchor = ""
	state.files = nil
	state.preview = ""
	state.previewLoaded = false
	state.loadingPreview = false
	state.markdownSourceMode = false
	state.pendingPreview = ""
	state.expanded = state.skillsExpansion(directory)
	s.requestSkillsFiles(directory)
}

func (s *app) selectBrowserFile(file map[string]any) {
	state := s.ensureSkillsBrowser()
	path := mapString(file, "relativePath")
	if path == "" || path == state.selectedPath {
		return
	}
	state.selectedPath = path
	state.previewMarkdown, _ = file["markdown"].(bool)
	state.markdownSourceMode = false
	s.requestSkillFilePreview(state.selectedDirectory, path)
}

func (state *skillsBrowserState) handleResult(action application.Action, result application.ActionResult) {
	s := state.app
	if s == nil || payloadString(action.Payload, "browserRequestID") == "" {
		return
	}
	switch action.Kind {
	case "skills.catalog":
		requestID := payloadString(action.Payload, "browserRequestID")
		if requestID != "" && requestID != state.pendingCatalog {
			return
		}
		refreshAgain := state.catalogRefreshAfterPending
		state.catalogRefreshAfterPending = false
		state.pendingCatalog = ""
		state.loadingCatalog = false
		if refreshAgain && s.localSkillsViewActive() && state.pageActive {
			s.requestSkillsCatalog()
			return
		}
		state.catalogLoaded = true
		state.error = ""
		state.root = mapString(mapData(result.Data), "root")
		state.skills = mapsFromData(dataValue(result.Data, "skills"))
		previous := state.selectedDirectory
		var selected map[string]any
		for _, skill := range state.skills {
			if mapString(skill, "directoryName") == previous {
				selected = skill
				break
			}
		}
		if selected == nil && len(state.skills) > 0 {
			selected = state.skills[0]
		}
		if selected == nil {
			state.retireSkillsPreview()
			state.selectedDirectory, state.selectedSkillName, state.selectedDescription = "", "", ""
			state.files, state.selectedPath, state.preview = nil, "", ""
			state.previewLoaded = false
			state.catalogStale = false
			return
		}
		state.selectedSkillName = mapString(selected, "name")
		state.selectedDescription = mapString(selected, "description")
		state.catalogStale = false
		if mapString(selected, "directoryName") != previous || len(state.files) == 0 {
			state.selectedDirectory = ""
			s.selectBrowserSkill(selected)
		} else {
			// Keep the cached tree and preview visible while the directory is
			// revalidated in the background.
			s.requestSkillsFiles(previous)
		}
	case "skills.files/list":
		requestID := payloadString(action.Payload, "browserRequestID")
		directory := payloadString(action.Payload, "directoryName")
		if (requestID != "" && requestID != state.pendingFiles) || directory != state.selectedDirectory {
			return
		}
		if requestID == "" && !s.localSkillsViewActive() {
			return
		}
		state.pendingFiles = ""
		state.loadingFiles = false
		state.files = mapsFromData(dataValue(result.Data, "files"))
		state.truncated = dataBool(result.Data, "truncated")
		state.fileError = ""
		if state.selectedPath != "" && !browserHasFile(state.files, state.selectedPath) {
			state.selectedPath = ""
			state.previewLoaded = false
		}
		if state.selectedPath == "" {
			for _, file := range state.files {
				if mapString(file, "relativePath") == "SKILL.md" {
					s.selectBrowserFile(file)
					break
				}
			}
		} else {
			for _, file := range state.files {
				if mapString(file, "relativePath") == state.selectedPath {
					state.previewMarkdown, _ = file["markdown"].(bool)
					s.refreshSkillFilePreview(state.selectedDirectory, state.selectedPath)
					break
				}
			}
		}
	case "skills.files/preview":
		requestID := payloadString(action.Payload, "browserRequestID")
		directory := payloadString(action.Payload, "directoryName")
		path := payloadString(action.Payload, "relativePath")
		if (requestID != "" && requestID != state.pendingPreview) || directory != state.selectedDirectory || path != state.selectedPath {
			return
		}
		if requestID == "" && !s.localSkillsViewActive() {
			return
		}
		state.pendingPreview = ""
		state.loadingPreview = false
		state.preview = resultText(result)
		state.previewLoaded = true
		state.fileError = ""
		if state.previewMarkdown {
			key := "local-skill:" + state.root + "/" + state.selectedDirectory + "/" + state.selectedPath
			if state.markdown == nil || state.markdown.taskID != key {
				state.retireSkillsPreview()
				state.markdown = newReadonlyMarkdownState(key, state.preview, nil)
				state.bindSkillsReadingPosition()
			} else {
				updateReadonlyMarkdownState(state.markdown, state.preview, nil)
			}
			s.bindSkillsMarkdownLinkNavigation(state)
			bindSkillMarkdownPreviewImages(state.markdown, state.markdown.path, state.markdown.linkRoot, s.settingsUnit.previewResourceResolver())
		} else {
			state.retireSkillsPreview()
		}
	case "skills.remove":
		requestID := payloadString(action.Payload, "browserRequestID")
		if requestID != "" && requestID != state.pendingRemove {
			return
		}
		state.pendingRemove = ""
		state.error = ""
		state.catalogStale = true
	}
}

func (state *skillsBrowserState) handleFailure(action application.Action, err error) {
	s := state.app
	if s == nil || payloadString(action.Payload, "browserRequestID") == "" {
		return
	}
	message := "操作失败"
	if err != nil {
		message = err.Error()
	}
	requestID := payloadString(action.Payload, "browserRequestID")
	switch action.Kind {
	case "skills.catalog":
		if requestID != "" && requestID != state.pendingCatalog {
			return
		}
		refreshAgain := state.catalogRefreshAfterPending
		state.catalogRefreshAfterPending = false
		state.pendingCatalog = ""
		state.loadingCatalog = false
		if refreshAgain && s.localSkillsViewActive() && state.pageActive {
			s.requestSkillsCatalog()
			return
		}
		state.error = message
		state.catalogStale = true
	case "skills.files/list":
		if (requestID != "" && requestID != state.pendingFiles) || payloadString(action.Payload, "directoryName") != state.selectedDirectory {
			return
		}
		if requestID == "" && !s.localSkillsViewActive() {
			return
		}
		state.pendingFiles = ""
		state.loadingFiles = false
		state.fileError = message
	case "skills.files/preview":
		if (requestID != "" && requestID != state.pendingPreview) || payloadString(action.Payload, "directoryName") != state.selectedDirectory || payloadString(action.Payload, "relativePath") != state.selectedPath {
			return
		}
		if requestID == "" && !s.localSkillsViewActive() {
			return
		}
		state.pendingPreview = ""
		state.loadingPreview = false
		state.fileError = message
	case "skills.remove":
		if requestID != "" && requestID != state.pendingRemove {
			return
		}
		state.pendingRemove = ""
		state.error = message
	}
}

func browserHasFile(files []map[string]any, path string) bool {
	for _, file := range files {
		if mapString(file, "relativePath") == path {
			return true
		}
	}
	return false
}

func (s *app) renderSkillsBrowser(p palette) {
	state := s.ensureSkillsBrowser()
	changes := s.desktopState().changes
	ui.Watch(changes.Get, func(_, _ uint64) {
		if !s.loading && !state.catalogLoaded && !state.loadingCatalog && state.error == "" {
			s.requestSkillsCatalog()
		}
	})
	ui.Column().Key("skills-browser-content").Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0), style.Gap(8)).Children(func() {
		message := func() string { changes.Get(); return state.error }
		ui.Show(func() bool { return message() != "" }, func() {
			ui.Row().Style(style.Padding(8, 10), style.Background(p.amberBg), style.Radius(7)).Children(func() {
				ui.Text(message).Style(style.FontSize(11), style.TextColor(p.amber), style.Wrap(true))
			})
		})
		s.renderSkillsBrowserPanes(p, state)
	})
}

func (s *app) renderSkillsBrowserList(p palette, state *skillsBrowserState) {
	changes := s.desktopState().changes
	inSettings := s.page == "settings"
	search := ui.NewSignal(state.searchText)
	listScroll := ui.NewScrollState()
	items := ui.NewMemoFunc(func() []map[string]any {
		changes.Get()
		query := strings.ToLower(strings.TrimSpace(search.Get()))
		if !inSettings || query == "" {
			return state.skills
		}
		var matches []map[string]any
		for _, skill := range state.skills {
			if strings.Contains(strings.ToLower(mapString(skill, "name")), query) {
				matches = append(matches, skill)
			}
		}
		return matches
	}, nil)
	visibleSkill := func(directory string) map[string]any {
		for _, skill := range items.Peek() {
			if mapString(skill, "directoryName") == directory {
				return skill
			}
		}
		return nil
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(p.surface), style.Padding(10, 8), style.Gap(7)).Children(func() {
		ui.Row().Style(style.Height(34), style.Gap(6), style.Align(style.Center)).Children(func() {
			label("已安装", 12, p.text).Style(style.FontWeight(600), style.Grow(1))
			ui.Text(func() string { return fmt.Sprint(len(items.Get())) }).Style(style.FontSize(10), style.TextColor(p.muted))
			ui.DynamicOn(func() bool {
				changes.Get()
				return state.pendingRemove != ""
			}, func(removing bool) {
				s.overflowMenu(p, "skills-browser-more", "更多本机 Skill 操作", removing, func(menu *overflowMenuBuilder) {
					menu.Item("refresh", "刷新本机 Skills").Icon("refresh").Disabled(state.loadingCatalog || state.pendingRemove != "").OnChoose(s.completeMaterialsAction(s.requestSkillsCatalog))
					name, directory := state.selectedSkillName, state.selectedDirectory
					if directory == "" || visibleSkill(directory) == nil {
						return
					}
					targetIsVisible := func() bool { return state.selectedDirectory == directory && visibleSkill(directory) != nil }
					menu.Separator()
					menu.Item("uninstall", "备份并卸载当前 Skill").Icon("delete").Disabled(state.pendingRemove != "").Dangerous().OnChoose(s.completeMaterialsAction(func() {
						if !targetIsVisible() {
							return
						}
						s.confirmNative("卸载 Skill？", "将从本机 Skill 目录删除此 Skill。SilverWing 会先创建可恢复备份；不会删除任何 Skill 来源配置。", name, func() {
							if !targetIsVisible() {
								return
							}
							id := s.nextSkillsBrowserRequest(state)
							state.pendingRemove = id
							s.act("skills.remove", "", "", "", "", "", map[string]any{"directoryName": directory, "confirmed": true, "browserRequestID": id})
						})
					}))
				})
			})
		})
		if inSettings {
			ui.SearchField(search).Placeholder("搜索 Skill 名称").OnChange(func() {
				state.searchText = search.Peek()
				listScroll.ScrollTo(0, 0)
			}).Key("skills-browser-search").Label("搜索 Skill 名称").
				Style(style.Width(style.Fill), style.MinWidth(0), style.Height(34))
		}
		message := func() string {
			changes.Get()
			switch {
			case state.loadingCatalog && !state.catalogLoaded:
				return "正在读取本机 Skills…"
			case state.error != "" && !state.catalogLoaded:
				return "读取失败，请从标题栏更多菜单重试。"
			case len(state.skills) == 0:
				return "没有检测到带 SKILL.md 的 Skill 目录。"
			case len(items.Get()) == 0:
				return "没有匹配的 Skill。"
			default:
				return ""
			}
		}
		ui.Show(func() bool { return message() != "" }, func() {
			ui.Text(message).Style(style.FontSize(11), style.TextColor(p.muted), style.Wrap(true))
		}, func() {
			ui.ScrollView().TrackScroll(listScroll).Key("skills-browser-list").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Gap(3)).Children(func() {
				ui.ForStore(items, func(skill map[string]any) string { return mapString(skill, "directoryName") }, func(item *ui.Store[map[string]any]) {
					s.renderLocalSkillRow(p, state, item, visibleSkill)
				})
			})
		})
	})
}

func (s *app) renderLocalSkillRow(p palette, state *skillsBrowserState, item *ui.Store[map[string]any], visibleSkill func(string) map[string]any) {
	changes := s.desktopState().changes
	directory := mapString(item.Peek(), "directoryName")
	name := func() string { return mapString(item.Get(), "name") }
	selected := func() bool {
		changes.Get()
		return directory == state.selectedDirectory
	}
	inSettings := s.page == "settings"
	button := ui.ButtonBase().Key("skills-browser-skill-"+directory).Label(name).
		Style(style.Direction(style.Horizontal), style.Width(style.Fill), style.MinHeight(54), style.Padding(8, 9), style.Gap(8), style.Radius(7),
			style.Hover(style.Background(p.soft)), style.When(selected, style.Background(p.selected)))
	if inSettings {
		button.Style(style.MinWidth(0))
	}
	button.OnClick(s.completeMaterialsAction(func() {
		if skill := visibleSkill(directory); skill != nil {
			s.selectBrowserSkill(skill)
			state.layout.compactPane = skillsBrowserDirectoryPane
		}
	})).Children(func() {
		if !inSettings {
			icon("skills", 17, p.muted)
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(name).Style(style.FontSize(11), style.TextColor(p.text), style.FontWeight(500), style.SingleLine(true))
			if !inSettings {
				ui.Text(func() string { return mapString(item.Get(), "description") }).Style(style.FontSize(9), style.TextColor(p.muted), style.SingleLine(true))
			}
			ui.Text(func() string { return extensionOwnershipLabel(mapString(item.Get(), "ownership")) }).Style(style.FontSize(8), style.TextColor(p.muted), style.SingleLine(true))
			origin := func() string { return skillInstalledOriginText(item.Get()) }
			ui.Text(origin).Style(style.FontSize(8), style.TextColor(p.muted), style.SingleLine(true)).Tooltip(origin)
		})
	})
}

func (s *app) renderSkillsBrowserPreview(p palette, state *skillsBrowserState) {
	ctx := ui.Current()
	changes := s.desktopState().changes
	clipboard := materialsTextClipboard{ctx.Clipboard()}
	type previewOwner struct {
		directory, path string
		loaded          bool
		markdown        *markdownEditorState
	}
	current := func() previewOwner {
		changes.Get()
		var markdown *markdownEditorState
		if state.previewMarkdown {
			markdown = state.markdown
		}
		return previewOwner{state.selectedDirectory, state.selectedPath, state.previewLoaded, markdown}
	}
	ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(p.surface), style.Padding(8), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Height(36), style.Gap(8), style.Align(style.Center)).Children(func() {
			title := func() string { return firstNonEmpty(current().path, "预览") }
			ui.Text(title).Style(style.FontSize(12), style.TextColor(p.text), style.FontWeight(600), style.Grow(1), style.SingleLine(true)).
				Tooltip(func() string { return current().path })
			ui.DynamicOn(current, func(owner previewOwner) {
				if !owner.loaded {
					return
				}
				copy := func(path bool) func() {
					return s.completeMaterialsAction(func() {
						if state.selectedDirectory != owner.directory || state.selectedPath != owner.path || !state.previewLoaded {
							return
						}
						value := state.preview
						if path {
							value = filepath.Join(state.root, owner.directory, filepath.FromSlash(owner.path))
						}
						s.copyTextToClipboard(clipboard, value, "")
					})
				}
				if owner.markdown != nil {
					s.renderReadonlyMarkdownReaderActions(p, owner.markdown, func(menu *overflowMenuBuilder) {
						menu.Item("copy-markdown", "复制 Markdown 源码").Icon("copy").OnChoose(copy(false))
						menu.Item("copy-path", "复制文件路径").Icon("file").OnChoose(copy(true))
					})
					return
				}
				iconButton("skills-browser-copy", "copy", "复制文件内容", p).OnClick(copy(false))
				iconButton("skills-browser-copy-path", "file", "复制文件路径", p).OnClick(copy(true))
			})
			ui.Show(func() bool {
				changes.Get()
				return state.loadingPreview
			}, func() { label("读取中…", 10, p.muted) })
		})
		message := func() string { changes.Get(); return state.fileError }
		ui.Show(func() bool { return message() != "" }, func() {
			ui.Text(message).Style(style.FontSize(11), style.TextColor(p.amber), style.Wrap(true))
		})
		ui.DynamicOn(current, func(owner previewOwner) {
			switch {
			case owner.directory == "":
				emptyPanel(p, "选择本机 Skill", "左侧显示当前用户目录中可识别的 Skills。")
			case owner.path == "":
				label("请选择文件查看内容。", 11, p.muted)
			case !owner.loaded:
				ui.Show(func() bool { return message() == "" }, func() {
					label("选择文件后在此预览；不会执行 Skill 内容。", 11, p.muted)
				})
			case owner.markdown != nil:
				ui.Box().Key("skills-browser-markdown-preview").Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8)).Children(func() {
					s.renderReadonlyMarkdownReaderContent(p, owner.markdown)
				})
			default:
				ui.DynamicOn(func() string {
					changes.Get()
					return state.preview
				}, func(_ string) { s.renderSkillsCodeReader(p, state) })
			}
		})
	})
}

func makeSkillTree(files []map[string]any) []*skillTreeNode {
	root := &skillTreeNode{directory: true, childMap: make(map[string]*skillTreeNode)}
	for _, file := range files {
		path := filepath.ToSlash(mapString(file, "relativePath"))
		segments := strings.Split(path, "/")
		parent := root
		for index, segment := range segments {
			if segment == "" {
				continue
			}
			currentPath := strings.Join(segments[:index+1], "/")
			child := parent.childMap[segment]
			if child == nil {
				child = &skillTreeNode{name: segment, path: currentPath, directory: index < len(segments)-1, childMap: make(map[string]*skillTreeNode)}
				parent.childMap[segment] = child
				parent.children = append(parent.children, child)
			}
			if index < len(segments)-1 {
				child.directory = true
			}
			if index == len(segments)-1 {
				child.file = file
			}
			parent = child
		}
	}
	var sortTree func(*skillTreeNode)
	sortTree = func(parent *skillTreeNode) {
		sort.Slice(parent.children, func(i, j int) bool {
			if parent.children[i].directory != parent.children[j].directory {
				return parent.children[i].directory
			}
			return strings.ToLower(parent.children[i].name) < strings.ToLower(parent.children[j].name)
		})
		for _, child := range parent.children {
			sortTree(child)
		}
	}
	sortTree(root)
	return root.children
}
