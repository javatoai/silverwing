package desktop

import (
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type toolViewProjection struct {
	publish func()
}

// A mounted tool can observe the values it presents without tying its input
// controls or scroll state to the lifecycle of each conversion request.
func projectDeveloperTool[T comparable](state *toolPageState, snapshot func() T) *ui.Signal[T] {
	value := ui.NewSignal(snapshot())
	state.mountToolProjection(func() { value.Set(snapshot()) })
	return value
}

func (state *toolPageState) mountToolProjection(publish func()) {
	if state.toolViewProjections == nil {
		state.toolViewProjections = make(map[*toolViewProjection]struct{})
	}
	view := &toolViewProjection{publish: publish}
	state.toolViewProjections[view] = struct{}{}
	ui.OnCleanup(func() { delete(state.toolViewProjections, view) })
}

func (s *app) publishDeveloperToolsView() {
	state := s.toolsUnit.state.tools
	if state == nil {
		return
	}
	for view := range state.toolViewProjections {
		view.publish()
	}
}

func (s *app) publishDeveloperToolChange() {
	s.publishDeveloperToolsView()
	s.refreshDesktop()
}

func (s *app) renderDeveloperTools() {
	p := desktopPaletteFor(s.desktopState().usesClassicWhite())
	state := s.ensureToolState()
	tabs := s.visibleDeveloperToolTabs()
	state.activeTab = reconcileDeveloperToolTab(state.activeTab, tabs)
	visible := ui.NewSignalFunc(tabs, slices.Equal)
	active := ui.NewSignal(state.activeTab)
	status := ui.NewSignal(s.developerToolStatus(state.activeTab))
	state.mountToolProjection(func() {
		tabs := s.visibleDeveloperToolTabs()
		state.activeTab = reconcileDeveloperToolTab(state.activeTab, tabs)
		visible.Set(tabs)
		active.Set(state.activeTab)
		status.Set(s.developerToolStatus(state.activeTab))
	})
	ui.Shortcut(ui.Cmd, ui.KeyEnter, func() {
		s.runDeveloperToolPrimaryAction(state, active.Peek())
		s.publishDeveloperToolChange()
	})
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(16, 0, 0, 0)).Children(func() {
		ui.Show(func() bool { return len(visible.Get()) != 0 }, func() {
			s.renderDeveloperToolTabs(p, state, visible, active, status)
			ui.Divider()
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(12, 20)).Children(func() {
				ui.DynamicOn(active.Get, func(tab string) {
					switch tab {
					case "日期时间":
						s.renderTimeTool(p, state)
					case "文本对比":
						s.renderDiffTool(p, state)
					case "端口":
						s.renderPortsTool(p, state)
					case "Base64":
						s.renderBase64Tool(p, state)
					case "二维码":
						s.renderQRTool(p, state)
					case "文字计数":
						s.renderTextCountTool(p, state)
					default:
						s.renderJSONTool(p, state)
					}
				})
			})
		}, func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(24)).Children(func() {
				label("所有研发工具均已关闭。可在「设置 → 外观与导航 → 导航与快捷工具」中重新开启。", 13, p.muted).Style(style.Wrap(true))
			})
		})
	})
}

func (s *app) renderDeveloperToolTabs(p palette, state *toolPageState, tabs *ui.Signal[[]developerToolTab], active, status *ui.Signal[string]) {
	ui.Row().Style(style.Width(style.Fill), style.Height(46), style.NoShrink(true), style.Padding(0, 16), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.ScrollView().Key("native-tool-tabs").Label("研发工具标签").Style(
			style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinWidth(0), style.Height(46), style.Padding(0, 0, 6),
		).Children(func() {
			ui.For(tabs, func(tab developerToolTab) string { return tab.key }, func(tab developerToolTab) {
				selected := func() bool { return active.Get() == tab.key }
				titleStyle := style.Of(style.FontSize(14), style.FontWeight(500), style.NoWrap(true))
				width := max(24, ui.ShapeText(tab.title, titleStyle, 0).Width)
				ui.Column().Style(style.Height(40), style.MinWidth(90), style.NoShrink(true), style.Align(style.Center)).Children(func() {
					button := ui.ButtonBase().Key("native-tool-tab-"+tab.key).Label(tab.title).Checked(selected).Style(
						style.Width(style.Fill), style.Height(37), style.Padding(0, 16), style.Radius(0),
						style.Hover(style.Background(p.soft)),
					)
					button.Children(func() {
						ui.Text(tab.title).Style(titleStyle, style.TextColor(func() style.Color {
							if selected() {
								return p.blue
							}
							return p.muted
						}))
					})
					button.OnClick(func() {
						state.activeTab = tab.key
						s.publishDeveloperToolChange()
						button.ScrollIntoView(ui.ScrollIntoViewOptions{})
					})
					ui.Watch(selected, func(now, before bool) {
						if now && !before {
							button.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
					})
					ui.Box().Style(style.Height(3), style.Width(width), style.Radius(1.5), style.When(selected, style.Background(p.blue)))
				})
			})
		})
		ui.Show(func() bool { return status.Get() != "" }, func() {
			ui.Text(status).Style(style.FontSize(12), style.TextColor(p.muted), style.NoShrink(true), style.NoWrap(true), style.Padding(0, 0, 6))
		})
	})
}

type developerToolTab struct {
	key, title, visibilityKey, description string
	visibleByDefault                       bool
}

var developerToolTabs = []developerToolTab{
	{key: "JSON", title: "JSON", visibilityKey: "json", description: "格式化、压缩与转义 JSON。", visibleByDefault: true},
	{key: "日期时间", title: "日期时间", visibilityKey: "dateTime", description: "时间戳与日期转换。", visibleByDefault: true},
	{key: "文本对比", title: "文本对比", visibilityKey: "textDiff", description: "查看两段文本的差异。", visibleByDefault: true},
	{key: "端口", title: "杀端口", visibilityKey: "killPort", description: "查找并结束占用端口的进程。"},
	{key: "Base64", title: "Base64", visibilityKey: "base64", description: "编码和解码 UTF-8 文本。", visibleByDefault: true},
	{key: "二维码", title: "二维码", visibilityKey: "qrCode", description: "生成二维码，从图片识别二维码内容。", visibleByDefault: true},
	{key: "文字计数", title: "文字计数", visibilityKey: "textCount", description: "统计字符数、汉字数、行数与 UTF-8 字节数。", visibleByDefault: true},
}

func (s *app) visibleDeveloperToolTabs() []developerToolTab {
	visible := make([]developerToolTab, 0, len(developerToolTabs))
	for _, tab := range developerToolTabs {
		if s.configNestedBool("toolVisibility", tab.visibilityKey, tab.visibleByDefault) {
			visible = append(visible, tab)
		}
	}
	return visible
}

func reconcileDeveloperToolTab(current string, visible []developerToolTab) string {
	if len(visible) == 0 {
		return ""
	}
	for _, tab := range visible {
		if tab.key == current {
			return current
		}
	}
	currentIndex := -1
	for i, tab := range developerToolTabs {
		if tab.key == current {
			currentIndex = i
			break
		}
	}
	for offset := 1; offset <= len(developerToolTabs); offset++ {
		index := (currentIndex + offset) % len(developerToolTabs)
		candidate := developerToolTabs[index].key
		for _, tab := range visible {
			if tab.key == candidate {
				return candidate
			}
		}
	}
	return visible[0].key
}

func toolButton(key, text string, p palette, primary bool) ui.Element {
	return toolButtonWithEnabled(key, text, p, primary, true)
}

func toolButtonWithEnabled(key, text string, p palette, primary, enabled bool) ui.Element {
	return reactiveToolButton(key, text, p, primary, func() bool { return enabled })
}

func reactiveToolButton(key, text string, p palette, primary bool, enabled func() bool) ui.Element {
	disabled := func() bool { return !enabled() }
	button := ui.ButtonBase().Key(key).Label(text).Disabled(disabled).Style(
		style.Direction(style.Horizontal), style.Height(32), style.Padding(0, 10), style.Gap(6), style.Radius(7),
		style.Hover(style.Background(p.soft)),
	)
	textColor := p.blue
	if primary {
		textColor = style.Hex("#FFFFFF")
		button.Style(style.Padding(0, 12), style.Background(p.blue), style.Hover(style.Background(desktopPrimaryHover)), style.Disabled(style.Background(p.soft)))
	}
	button.Children(func() {
		ui.Text(text).Style(style.FontSize(14), style.FontWeight(500), style.NoWrap(true),
			style.TextColor(func() style.Color {
				if disabled() {
					return p.muted
				}
				return textColor
			}),
		)
	})
	return button
}

func toolToggle(key, text string, checked bool, p palette) ui.Element {
	return reactiveToolToggle(key, text, func() bool { return checked }, p)
}

func reactiveToolToggle(key, text string, checked func() bool, p palette) ui.Element {
	button := ui.ButtonBase().Key(key).Label(text).Checked(checked).Style(
		style.Direction(style.Horizontal), style.Height(29), style.Padding(0, 9), style.Gap(6), style.Radius(7),
		style.Background(p.surface), style.Hover(style.Background(p.soft)), style.When(checked, style.Background(p.selected)),
	)
	color := func() style.Color {
		if checked() {
			return p.blue
		}
		return p.muted
	}
	button.Children(func() {
		ui.Text(func() string {
			if checked() {
				return "✓"
			}
			return "□"
		}).Style(style.FontSize(11), style.TextColor(color))
		ui.Text(text).Style(style.FontSize(10), style.TextColor(color), style.NoWrap(true))
	})
	return button
}

func bounded(value, lower, upper int) int {
	if value < lower {
		return lower
	}
	if value > upper {
		return upper
	}
	return value
}
