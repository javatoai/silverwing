package desktop

import (
	"fmt"
	"math"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/tools"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type diffToolPresentation struct {
	hasData, pending, compare, wrap, auto, collapse bool
	options                                         tools.DiffOptions
	err                                             string
	activeHunk, hunks, added, removed, changed      int
}

func (s *app) renderDiffTool(p palette, state *toolPageState) {
	for side, input := range []*string{&state.diffLeft, &state.diffRight} {
		s.pullDiffInput(state, input, &state.diffInputHistory[side])
		state.diffInputHistory[side].sync(*input)
	}
	percent := ui.NewSignal(state.diffSplitRatio * 100)
	ui.Watch(percent.Get, func(v, _ float32) { state.diffSplitRatio = v / 100 })
	mode := projectDeveloperTool(state, func() bool { return state.diffJSONMode })
	presentation := projectDeveloperTool(state, func() diffToolPresentation {
		hunks := len(state.diffResult.Hunks)
		if state.diffActiveHunk >= hunks {
			state.diffActiveHunk = 0
		}
		return diffToolPresentation{
			hasData: state.diffHasData, pending: state.diffPending || s.developerToolJobBusy("tool.diff"),
			compare: s.toolPrimaryActionEnabled(state, "文本对比"),
			wrap:    state.diffWrap, auto: state.diffAuto, collapse: state.diffCollapseEqual, options: state.diffOptions,
			err: state.diffError, hunks: hunks, activeHunk: state.diffActiveHunk,
			added: state.diffResult.AddedLines, removed: state.diffResult.RemovedLines, changed: state.diffResult.ChangedLines,
		}
	})
	state.mountToolProjection(func() { state.refreshDiffEditableViews(p) })
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Gap(9)).Children(func() {
		s.renderDiffModes(p, state, mode)
		ui.Show(mode, func() {
			s.renderJSONDiffTool(p, state, presentation, percent)
		}, func() {
			s.renderDiffToolToolbar(p, state, presentation)
			s.renderDiffToolSplit(p, state, percent, false)
		})
	})
}

func (state *toolPageState) refreshDiffEditableViews(p palette) {
	state.diffInputHistory[0].sync(state.diffLeft)
	state.diffInputHistory[1].sync(state.diffRight)
	state.syncDiffEditableDecorations(p)
	for side := range state.diffInputHistory {
		h := &state.diffInputHistory[side]
		h.view.NoFolding = h.decorations == nil
		h.view.SoftWrap = state.diffJSONMode || state.diffWrap
		if state.diffJSONMode {
			h.view.MinHorizontalExtent = 0
		}
		h.view.Refresh()
	}
}

func (s *app) renderDiffToolSplit(p palette, state *toolPageState, percent *ui.Signal[float32], jsonMode bool) {
	left, right, grow := "左侧文本", "右侧文本", float32(1)
	if jsonMode {
		left, right, grow = "左侧 JSON", "右侧 JSON", 3
	}
	state.refreshDiffEditableViews(p)
	split := ui.SplitPercent(percent,
		func() { s.diffEditor(p, state, left, "tool-diff-left", &state.diffLeft, jsonMode) },
		func() { s.diffEditor(p, state, right, "tool-diff-right", &state.diffRight, jsonMode) },
	).Reset(50)
	split.Key("tool-diff-editable-split").Style(style.Grow(grow), style.MinHeight(0), style.Width(style.Fill))
	if !jsonMode {
		ui.Watch(func() [2]editor.Viewport {
			return [2]editor.Viewport{state.diffInputHistory[0].view.Viewport(), state.diffInputHistory[1].view.Viewport()}
		}, func(_, _ [2]editor.Viewport) {
			s.syncDiffEditableScroll(state)
			s.recordDiffEditableScroll(state)
		})
	}
}

type diffCompareRule struct {
	key, text string
	enabled   func(diffToolPresentation) bool
}

var diffCompareRules = []diffCompareRule{
	{"ignore-case", "忽略大小写", func(v diffToolPresentation) bool { return v.options.IgnoreCase }},
	{"ignore-whitespace", "忽略行首尾空白", func(v diffToolPresentation) bool { return v.options.IgnoreLineWhitespace }},
	{"ignore-empty", "忽略空行", func(v diffToolPresentation) bool { return v.options.IgnoreEmptyLines }},
	{"collapse-equal", "折叠相同行", func(v diffToolPresentation) bool { return v.collapse }},
}

func (v diffToolPresentation) statistics() string {
	return fmt.Sprintf("新增 %d 行，删除 %d 行，修改 %d 行", v.added, v.removed, v.changed)
}

func (s *app) renderDiffToolToolbar(p palette, state *toolPageState, view *ui.Signal[diffToolPresentation]) {
	c := ui.Current()
	toolbar := ui.Row().Key("tool-diff-toolbar").Style(
		style.Width(style.Fill), style.MinWidth(0), style.Height(34), style.NoShrink(true), style.Gap(6), style.Align(style.Center),
	).Label("文本对比操作栏")
	width := toolbar.Size()
	statistics := func() string { return view.Get().statistics() }
	position := func() string {
		current := view.Get()
		if !current.hasData {
			return "—"
		}
		return fmt.Sprintf("%d / %d", min(current.activeHunk+1, current.hunks), current.hunks)
	}
	toggleWrap := func() {
		state.diffWrap = !state.diffWrap
		s.publishDeveloperToolChange()
	}
	toggleAuto := func() {
		state.diffAuto = !state.diffAuto
		s.queueDiff()
		s.publishDeveloperToolChange()
	}
	toolbar.Children(func() {
		reactiveToolButton("diff-compare", "比较", p, true, func() bool { return view.Get().compare }).OnClick(func() {
			s.runDeveloperToolPrimaryAction(state, "文本对比")
			s.publishDeveloperToolChange()
		})
		ui.Row().Style(style.NoShrink(true), style.Gap(2), style.Align(style.Center)).Children(func() {
			canNavigate := func() bool {
				current := view.Get()
				return current.hasData && current.hunks > 0
			}
			reactiveJSONEditorIconButton("diff-prev-hunk", "上一处", "chevron-left", p, canNavigate, func() bool { return false }).
				Style(style.Width(30), style.Height(30)).OnClick(func() {
				state.moveDiffHunk(nil, -1, len(state.diffResult.Hunks))
				s.publishDeveloperToolChange()
			})
			ui.Box().Style(style.NoShrink(true)).Label("差异位置").Tooltip(func() string {
				return "差异位置：" + position() + "\n" + statistics()
			}).Children(func() { ui.Text(position).Style(style.FontSize(11), style.TextColor(p.muted), style.NoWrap(true)) })
			reactiveJSONEditorIconButton("diff-next-hunk", "下一处", "chevron-right", p, canNavigate, func() bool { return false }).
				Style(style.Width(30), style.Height(30)).OnClick(func() {
				state.moveDiffHunk(nil, 1, len(state.diffResult.Hunks))
				s.publishDeveloperToolChange()
			})
		})
		reactiveJSONEditorIconButton("diff-copy-differences", "复制差异", "copy", p, func() bool { return view.Get().hasData }, func() bool { return false }).
			Style(style.Width(30), style.Height(30)).OnClick(func() {
			s.copyTextToClipboard(c, state.diffResult.DifferencesText(), "")
			s.publishDeveloperToolChange()
		})
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(5), style.Align(style.Center)).Children(func() {
			ui.Show(func() bool { current := view.Get(); return current.err != "" || current.pending }, func() {
				ui.Text(func() string { return firstNonEmpty(view.Get().err, "正在比较…") }).Style(
					style.FontSize(11), style.MinWidth(0), style.SingleLine(true), style.TextColor(func() style.Color {
						if view.Get().err != "" {
							return p.amber
						}
						return p.muted
					}),
				).Tooltip(func() string { return view.Get().err })
			}, func() {
				ui.Show(func() bool { return view.Get().hasData && width.Get().Width >= 480 }, func() {
					ui.Row().Style(style.NoShrink(true), style.Gap(7)).Label("差异统计").Tooltip(statistics).Children(func() {
						ui.Text(func() string { return fmt.Sprintf("+%d", view.Get().added) }).Style(style.FontSize(11), style.TextColor(p.green), style.NoWrap(true))
						ui.Text(func() string { return fmt.Sprintf("−%d", view.Get().removed) }).Style(style.FontSize(11), style.TextColor(p.danger), style.NoWrap(true))
						ui.Text(func() string { return fmt.Sprintf("~%d", view.Get().changed) }).Style(style.FontSize(11), style.TextColor(p.blue), style.NoWrap(true))
					})
				})
			})
		})
		ui.Show(func() bool { return width.Get().Width >= 760 }, func() {
			reactiveToolToggle("diff-wrap", "自动换行", func() bool { return view.Get().wrap }, p).OnClick(toggleWrap)
			reactiveToolToggle("diff-auto", "自动比较", func() bool { return view.Get().auto }, p).OnClick(toggleAuto)
		})
		ui.Show(func() bool { return width.Get().Width >= 1280 }, func() {
			for _, rule := range diffCompareRules {
				reactiveToolToggle("diff-"+rule.key, rule.text, func() bool { return rule.enabled(view.Get()) }, p).OnClick(func() {
					s.toggleDiffCompareOption(state, rule.key)
					s.publishDeveloperToolChange()
				})
			}
		})
		optionsLabel := func() string {
			var enabled []string
			for _, rule := range diffCompareRules[:3] {
				if rule.enabled(view.Get()) {
					enabled = append(enabled, rule.text)
				}
			}
			if len(enabled) == 0 {
				return "比较选项"
			}
			return "比较选项 · 已启用：" + strings.Join(enabled, "、")
		}
		ui.DynamicOn(optionsLabel, func(title string) {
			s.overflowMenu(p, "diff-options-more", title, false, func(m *overflowMenuBuilder) {
				now, w := view.Peek(), width.Peek().Width
				m.Item("swap", "交换左右").Icon("arrow").OnChoose(func() {
					s.pullDiffInput(state, &state.diffLeft, &state.diffInputHistory[0])
					s.pullDiffInput(state, &state.diffRight, &state.diffInputHistory[1])
					state.diffLeft, state.diffRight = state.diffRight, state.diffLeft
					s.queueDiff()
					s.publishDeveloperToolChange()
				})
				if w < 760 {
					m.Item("wrap", "自动换行").Checked(now.wrap).OnChoose(toggleWrap)
					m.Item("automatic", "自动比较").Checked(now.auto).OnChoose(toggleAuto)
				}
				if w < 1280 {
					m.Separator()
					for _, rule := range diffCompareRules {
						m.Item(rule.key, rule.text).Checked(rule.enabled(now)).OnChoose(func() {
							s.toggleDiffCompareOption(state, rule.key)
							s.publishDeveloperToolChange()
						})
					}
				}
				if now.hasData && w < 480 {
					m.Separator()
					m.Item("statistics", now.statistics()).Disabled(true).OnChoose(nil)
				}
			})
		})
	})
}

func (s *app) syncDiffEditableScroll(state *toolPageState) {
	extent := max(state.diffInputHistory[0].view.HorizontalExtent(), state.diffInputHistory[1].view.HorizontalExtent())
	for side := range state.diffInputHistory {
		view := &state.diffInputHistory[side].view
		if view.MinHorizontalExtent != extent {
			view.MinHorizontalExtent = extent
			view.Refresh()
		}
	}
	positions := [2]editor.ScrollPosition{
		state.diffInputHistory[0].view.ScrollPosition(),
		state.diffInputHistory[1].view.ScrollPosition(),
	}
	active := state.diffSharedScrollSide
	if !state.diffObservedScrollReady {
		if positions[0].Y == 0 && positions[0].X == 0 && (positions[1].Y != 0 || positions[1].X != 0) {
			active = 1
		}
	} else {
		leftMoved := math.Abs(positions[0].Y-state.diffObservedScrollY[0]) > 0.5 || math.Abs(float64(positions[0].X-state.diffObservedScrollX[0])) > .5
		rightMoved := math.Abs(positions[1].Y-state.diffObservedScrollY[1]) > 0.5 || math.Abs(float64(positions[1].X-state.diffObservedScrollX[1])) > .5
		switch {
		case leftMoved && !rightMoved:
			active = 0
		case rightMoved && !leftMoved:
			active = 1
		case leftMoved && rightMoved && state.diffInputHistory[0].view.Focused() && !state.diffInputHistory[1].view.Focused():
			active = 0
		case leftMoved && rightMoved && state.diffInputHistory[1].view.Focused() && !state.diffInputHistory[0].view.Focused():
			active = 1
		}
	}

	target := 1 - active
	if math.Abs(positions[target].Y-positions[active].Y) > 0.5 || math.Abs(float64(positions[target].X-positions[active].X)) > .5 {
		positions[target].Y = positions[active].Y
		positions[target].X = positions[active].X
		state.diffInputHistory[target].view.SetScrollPosition(positions[target])
	}
	state.diffSharedScrollSide = active
}

func (s *app) recordDiffEditableScroll(state *toolPageState) {
	state.diffObservedScrollX = [2]float32{
		state.diffInputHistory[0].view.ScrollPosition().X,
		state.diffInputHistory[1].view.ScrollPosition().X,
	}
	state.diffObservedScrollY = [2]float64{
		state.diffInputHistory[0].view.ScrollPosition().Y,
		state.diffInputHistory[1].view.ScrollPosition().Y,
	}
	state.diffObservedScrollReady = true
}

func (s *app) toggleDiffCompareOption(state *toolPageState, option string) {
	switch option {
	case "ignore-case":
		state.diffOptions.IgnoreCase = !state.diffOptions.IgnoreCase
	case "ignore-whitespace":
		state.diffOptions.IgnoreLineWhitespace = !state.diffOptions.IgnoreLineWhitespace
	case "ignore-empty":
		state.diffOptions.IgnoreEmptyLines = !state.diffOptions.IgnoreEmptyLines
	case "collapse-equal":
		state.diffCollapseEqual = !state.diffCollapseEqual
		if state.diffCollapseEqual {
			clear(state.diffExpandedEqual)
		}
		return
	default:
		return
	}
	s.queueDiff()
}

func (state *toolPageState) moveDiffHunk(native *diffNativeViewState, step, count int) {
	if count == 0 || count != len(state.diffResult.Hunks) {
		return
	}
	state.diffActiveHunk = ((state.diffActiveHunk+step)%count + count) % count
	if native != nil {
		native.goToComparisonHunk(state.diffResult.Hunks[state.diffActiveHunk])
		return
	}
	state.revealDiffEditableHunk(state.diffResult.Hunks[state.diffActiveHunk])
}

func (s *app) diffEditor(p palette, state *toolPageState, title, key string, value *string, jsonMode bool) {
	c := ui.Current()
	side := 0
	if value == &state.diffRight {
		side = 1
	}
	history := &state.diffInputHistory[side]
	history.sync(*value)
	history.view.Label = title + "输入"
	history.view.LineNumbers = editor.LineNumbersOn
	history.view.NoAutoClose, history.view.NoScrollPastEnd = true, true
	history.view.OnLimitExceeded = func() {
		s.rejectDiffToolInput(state)
		s.publishDeveloperToolChange()
	}
	history.view.OnCompositionChanged = func(active bool) {
		if !active {
			c.Post(func() {
				s.pullDiffInput(state, value, history)
				s.publishDeveloperToolChange()
			})
		}
	}
	history.view.ClipboardWrite = func(text string) bool {
		return s.copyTextToClipboard(c, text, "")
	}
	moveHistory := func(step int) {
		s.moveDiffInputHistory(value, history, step)
		s.publishDeveloperToolChange()
	}
	history.view.ContextMenu = func(menu *ui.Menu) {
		menu.Separator()
		menu.Item("撤销").Disabled(!history.canMove(-1)).OnClick(func() { moveHistory(-1) })
		menu.Item("重做").Disabled(!history.canMove(1)).OnClick(func() { moveHistory(1) })
	}
	undoRedo := projectDeveloperTool(state, func() [2]bool { return [2]bool{history.canMove(-1), history.canMove(1)} })
	searchOpen := ui.NewSignal(history.search.open)
	var input ui.Element
	toggleSearch := func() {
		history.search.toggle()
		searchOpen.Set(history.search.open)
	}
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10)).Children(func() {
		ui.Row().Style(style.Height(32), style.NoShrink(true), style.Padding(0, 8), style.Gap(4), style.Align(style.Center)).Children(func() {
			label(title, 11, p.muted).Style(style.FontWeight(600), style.NoWrap(true))
			if !jsonMode && side == 0 {
				label("− 删除", 10, p.danger)
			} else if !jsonMode {
				label("+ 新增", 10, p.green)
			}
			ui.Spacer()
			for i, command := range []struct {
				id, text string
				step     int
			}{{"undo", "撤销", -1}, {"redo", "重做", 1}} {
				enabled := func() bool { return undoRedo.Get()[i] }
				if jsonMode {
					reactiveJSONEditorIconButton(key+"-"+command.id, command.text, command.id, p, enabled, func() bool { return false }).
						OnClick(func() { moveHistory(command.step) })
				} else {
					reactiveToolButton(key+"-"+command.id, command.text, p, false, enabled).OnClick(func() { moveHistory(command.step) })
				}
			}
			if jsonMode {
				reactiveJSONEditorIconButton(key+"-find", "查找", "search", p, func() bool { return true }, searchOpen.Get).OnClick(toggleSearch)
			} else {
				reactiveToolToggle(key+"-find", "查找", searchOpen.Get, p).OnClick(toggleSearch)
			}
		})
		ui.Divider()
		ui.Show(searchOpen, func() {
			s.renderDiffInputSearch(p, state, history, value, key, func() ui.Element { return input }, toggleSearch)
		})
		theme := textEditorTheme(p)
		markColor := p.danger
		if side == 1 {
			markColor = p.green
		}
		theme.Tokens[editor.TokenStrong] = editor.TokenStyle{Color: markColor, Bold: true}
		input = TextEditor(p, &history.view, theme).Key(key).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
		input.OnShortcut(ui.Cmd, ui.KeyF, toggleSearch)
		ui.Watch(searchOpen.Get, func(open, wasOpen bool) {
			if !open && wasOpen {
				input.Focus()
				history.search.returnFocus = false
			}
		})
		ui.Watch(history.view.Version, func(version, _ uint64) {
			if history.version != version && !history.view.Composing() {
				s.pullDiffInput(state, value, history)
				s.publishDeveloperToolChange()
			}
		})
	})
}

func (s *app) dispatchDiff() {
	state := s.ensureToolState()
	s.cancelDeveloperToolJob("tool.diff")
	if state.diffCancel != nil {
		state.diffCancel()
		state.diffCancel = nil
	}
	state.diffPending = false
	state.diffRevision++
	state.diffError = ""
	state.diffHasData = false
	state.diffJSONResult = tools.JSONDiffResult{}
	payload := map[string]any{"left": state.diffLeft, "right": state.diffRight, "revision": state.diffRevision}
	if state.diffJSONMode {
		payload["mode"], payload["ignore"] = application.JSONDiffMode, state.diffJSONIgnore
	} else {
		payload["options"] = state.diffOptions
	}
	s.act("tool.diff", "", "", "", "", "", payload)
}
