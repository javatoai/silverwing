package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	skillsBrowserListPane = iota
	skillsBrowserDirectoryPane
	skillsBrowserDocumentPane
	skillsBrowserCompactWidth = 960
)

type skillsBrowserLayoutState struct {
	compactPane               int
	listWidth, directoryWidth float32
}

func resolveSkillsBrowserPaneWidths(width, list, directory float32) (float32, float32) {
	content := max(width-2, 800) // MyGO Split has a one DIP line for each divider.
	if list <= 0 {
		list = fileTreeWidth
	}
	if directory <= 0 {
		directory = fileTreeWidth
	}
	list = max(200, min(list, content-240-360))
	directory = max(240, min(directory, content-list-360))
	return list, directory
}

func (s *app) renderSkillsBrowserPanes(p palette, state *skillsBrowserState) {
	ctx := ui.Current()
	changes := s.desktopState().changes
	canvas := ui.Column().Key("skills-browser-panes").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.MinWidth(0), style.Gap(6))
	width := func() float32 {
		if value := canvas.Size().Get().Width; value > 0 {
			return value
		}
		return ctx.Size().Get().Width
	}
	canvas.Children(func() {
		ui.DynamicOn(func() bool { return width() < skillsBrowserCompactWidth }, func(compact bool) {
			if compact {
				activePane := func() int {
					changes.Get()
					return state.layout.compactPane
				}
				ui.Row().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					for pane, title := range []string{"Skills", "目录", "文档"} {
						s.settingsBoundChoice(p, "skills-browser-pane-"+title, title, func() bool { return activePane() == pane }, func() {
							state.layout.compactPane = pane
						})
					}
				})
				ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.MinWidth(0)).Children(func() {
					ui.DynamicOn(activePane, func(pane int) {
						switch pane {
						case skillsBrowserDirectoryPane:
							s.renderSkillsBrowserDirectory(p, state)
						case skillsBrowserDocumentPane:
							s.renderSkillsBrowserPreview(p, state)
						default:
							s.renderSkillsBrowserList(p, state)
						}
					})
				})
				return
			}
			list, directory := resolveSkillsBrowserPaneWidths(ui.Untrack(width), state.layout.listWidth, state.layout.directoryWidth)
			listWidth, directoryWidth := ui.NewSignal(list), ui.NewSignal(directory)
			ui.Watch(listWidth.Get, func(value, _ float32) { state.layout.listWidth = value })
			ui.Watch(directoryWidth.Get, func(value, _ float32) { state.layout.directoryWidth = value })
			ui.Split(listWidth, func() {
				s.renderSkillsBrowserList(p, state)
			}, func() {
				ui.Split(directoryWidth, func() {
					s.renderSkillsBrowserDirectory(p, state)
				}, func() {
					s.renderSkillsBrowserPreview(p, state)
				}).Limits(ui.SplitLimits{FirstMin: 240, SecondMin: 360}).Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).Key("skills-browser-document-split")
			}).Limits(ui.SplitLimits{FirstMin: 200, SecondMin: 601}).Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).Key("skills-browser-list-split")
		})
	})
}

func (s *app) renderSkillsBrowserDirectory(p palette, state *skillsBrowserState) {
	changes := s.desktopState().changes
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(p.side)).Children(func() {
		ui.Row().Style(style.Height(34), style.Padding(0, 10), style.Gap(6), style.Align(style.Center)).Children(func() {
			label("文件", 13, p.text).Style(style.FontWeight(600), style.Grow(1))
			ui.Show(func() bool {
				changes.Get()
				return state.loadingFiles && len(state.files) > 0
			}, func() { label("刷新中…", 9, p.muted) })
			ui.Show(func() bool {
				changes.Get()
				return state.truncated
			}, func() { label("已截断", 9, p.amber).Tooltip("文件数量超过后端安全上限") })
		})
		errorText := func() string { changes.Get(); return state.fileError }
		ui.Show(func() bool { return errorText() != "" }, func() {
			ui.Text(errorText).Style(style.FontSize(12), style.TextColor(p.amber), style.Padding(6, 10), style.Wrap(true))
		})
		type treeOwner struct {
			directory string
			empty     bool
		}
		ui.DynamicOn(func() treeOwner {
			changes.Get()
			return treeOwner{state.selectedDirectory, len(state.files) == 0}
		}, func(owner treeOwner) {
			if owner.empty {
				ui.Text(func() string {
					changes.Get()
					if state.loadingFiles {
						return "正在读取文件…"
					}
					return "选择一个 Skill 查看文件。"
				}).Style(style.FontSize(12), style.TextColor(p.muted), style.Padding(10), style.Wrap(true))
				return
			}
			s.renderSkillsFileTree(p, state)
		})
	})
}

func (state *skillsBrowserState) rememberSkillsExpansion() {
	if state.selectedDirectory == "" {
		return
	}
	if state.expandedBySkill == nil {
		state.expandedBySkill = make(map[string]map[string]bool)
	}
	state.expandedBySkill[state.selectedDirectory] = state.expanded
}

func (state *skillsBrowserState) skillsExpansion(directory string) map[string]bool {
	if expansion := state.expandedBySkill[directory]; expansion != nil {
		return expansion
	}
	return make(map[string]bool)
}
