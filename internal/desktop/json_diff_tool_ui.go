package desktop

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/tools"
)

func (s *app) renderDiffModes(p palette, state *toolPageState, jsonMode *ui.Signal[bool]) {
	ui.Row().Key("tool-diff-modes").Style(
		style.Height(30), style.NoShrink(true), style.AlignSelf(style.Start), style.Padding(2), style.Gap(2), style.Background(p.soft), style.Radius(8),
	).Label("对比模式").Children(func() {
		for _, mode := range []struct {
			name, label string
			json        bool
		}{{"文本", "文本模式", false}, {"JSON", "JSON 模式", true}} {
			selected := func() bool { return jsonMode.Get() == mode.json }
			button := ui.ButtonBase().Key("diff-mode-"+mode.name).Label(mode.label).Checked(selected).Style(
				style.Height(26), style.Width(54), style.Radius(6), style.Align(style.Center), style.Justify(style.Center),
				style.Hover(style.Background(p.surface)), style.When(selected, style.Background(p.selected)),
				style.FocusVisible(style.BorderWidth(1), style.BorderColor(p.blue)),
			)
			button.Children(func() {
				ui.Text(mode.name).Style(style.FontSize(12), style.FontWeight(600), style.NoWrap(true),
					style.TextColor(func() style.Color {
						if selected() {
							return p.blue
						}
						return p.muted
					}),
				)
			})
			button.OnClick(func() {
				if state.diffJSONMode == mode.json {
					return
				}
				s.pullDiffInput(state, &state.diffLeft, &state.diffInputHistory[0])
				s.pullDiffInput(state, &state.diffRight, &state.diffInputHistory[1])
				state.diffJSONMode = mode.json
				state.diffObservedScrollReady = false
				s.queueDiff()
				s.publishDeveloperToolChange()
			})
		}
	})
}

func (s *app) renderJSONDiffTool(p palette, state *toolPageState, view *ui.Signal[diffToolPresentation], percent *ui.Signal[float32]) {
	c := ui.Current()
	entries := ui.NewSignalFunc(state.diffJSONResult.Entries, slices.Equal)
	state.mountToolProjection(func() { entries.Set(state.diffJSONResult.Entries) })
	ui.Row().Key("tool-json-diff-toolbar").Style(
		style.Width(style.Fill), style.Height(34), style.NoShrink(true), style.Gap(6), style.Align(style.Center),
	).Label("JSON 对比操作栏").Children(func() {
		reactiveToolButton("diff-json-compare", "比较", p, true, func() bool { return view.Get().compare }).OnClick(func() {
			s.runDeveloperToolPrimaryAction(state, "文本对比")
			s.publishDeveloperToolChange()
		})
		reactiveToolButton("diff-json-copy", "复制差异", p, false, func() bool {
			return view.Get().hasData && len(entries.Get()) > 0
		}).OnClick(func() {
			s.copyTextToClipboard(c, state.diffJSONResult.DifferencesText(), "")
			s.publishDeveloperToolChange()
		})
		ui.Spacer()
		reactiveToolToggle("diff-json-auto", "自动比较", func() bool { return view.Get().auto }, p).OnClick(func() {
			state.diffAuto = !state.diffAuto
			s.queueDiff()
			s.publishDeveloperToolChange()
		})
	})
	ignore := ui.NewSignal(state.diffJSONIgnore)
	ui.Watch(ignore.Get, func(text, _ string) {
		if state.diffJSONIgnore != text {
			state.diffJSONIgnore = text
			s.queueDiff()
			s.publishDeveloperToolChange()
		}
	})
	const ignoreExample = "例如 traceId, $.data.timestamp（逗号分隔）"
	ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Height(34), style.NoShrink(true), style.Gap(8), style.Align(style.Center)).Children(func() {
		label("忽略字段", 12, p.muted).Style(style.FontWeight(600), style.NoWrap(true))
		ui.TextInput(ignore).Placeholder(ignoreExample).Key("diff-json-ignore").Style(style.Grow(1), style.MinWidth(0), style.Height(32)).
			Label("忽略字段输入").Tooltip("字段名匹配各层同名字段，$ 路径精确匹配指定位置。" + ignoreExample)
	})
	s.renderDiffToolSplit(p, state, percent, true)
	s.renderJSONDiffResults(p, state, view, entries)
}

func (s *app) renderJSONDiffResults(p palette, state *toolPageState, view *ui.Signal[diffToolPresentation], entries *ui.Signal[[]tools.JSONDiffEntry]) {
	ui.Column().Key("tool-json-diff-results").Style(
		style.Width(style.Fill), style.Grow(2), style.MinHeight(0), style.MinWidth(0), style.Background(p.surface),
		style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10), style.Overflow(style.Clip),
	).Label("JSON 差异").Children(func() {
		ui.Row().Style(style.Height(32), style.NoShrink(true), style.Padding(0, 10), style.Gap(7), style.Align(style.Center)).Children(func() {
			label("JSON 差异", 12, p.text).Style(style.FontWeight(600), style.NoWrap(true))
			ui.Text(func() string {
				presentation := view.Get()
				switch {
				case presentation.err != "":
					return presentation.err
				case presentation.pending:
					return "正在比较…"
				case presentation.hasData && len(entries.Get()) > 0:
					result := state.diffJSONResult
					return fmt.Sprintf("新增 %d · 删除 %d · 修改 %d", result.Added, result.Removed, result.Changed)
				default:
					return ""
				}
			}).Style(style.FontSize(11), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.TextColor(func() style.Color {
				if view.Get().err != "" {
					return p.amber
				}
				return p.muted
			})).Tooltip(func() string { return view.Get().err })
		})
		ui.Divider()
		ui.Show(func() bool { return view.Get().hasData && len(entries.Get()) != 0 }, func() {
			ui.Row().Style(style.Height(28), style.NoShrink(true), style.Padding(0, 10), style.Gap(8), style.Align(style.Center), style.Background(p.soft)).Children(func() {
				label("变更", 11, p.muted).Style(style.Width(42), style.NoShrink(true), style.NoWrap(true))
				label("路径", 11, p.muted).Style(style.Basis(0), style.Grow(1.3), style.MinWidth(0), style.SingleLine(true))
				label("旧值", 11, p.muted).Style(style.Basis(0), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				label("新值", 11, p.muted).Style(style.Basis(0), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			})
			ui.List(entries, func(entry tools.JSONDiffEntry) string { return entry.Path }, func(entry tools.JSONDiffEntry, row ui.ListRow) {
				renderJSONDiffEntry(row, p, entry)
			}).RowHeight(31).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
		}, func() {
			ui.Show(func() bool { return view.Get().hasData }, func() {
				label("没有结构差异", 12, p.muted).Style(style.Padding(10), style.NoWrap(true))
			}, func() {
				ui.Show(func() bool { return view.Get().err == "" && !view.Get().pending }, func() {
					label("在左右两侧输入 JSON 后比较。", 12, p.muted).Style(style.Padding(10), style.Wrap(true))
				})
			})
		})
	})
}

func renderJSONDiffEntry(row ui.ListRow, p palette, entry tools.JSONDiffEntry) {
	name, color := "修改", p.blue
	switch entry.Kind {
	case tools.JSONDiffAdded:
		name, color = "新增", p.green
	case tools.JSONDiffRemoved:
		name, color = "删除", p.danger
	}
	ui.Row().Style(
		style.Width(style.Fill), style.Height(31), style.Padding(0, 10), style.Gap(8), style.Align(style.Center),
		style.When(func() bool { return row.Index()%2 != 0 }, style.Background(p.soft.Mix(p.surface, .5))),
	).Children(func() {
		label(name, 11, color).Style(style.Width(42), style.NoShrink(true), style.NoWrap(true))
		label(entry.Path, 12, p.text).Style(style.Font("monospace"), style.Basis(0), style.Grow(1.3), style.MinWidth(0), style.SingleLine(true)).TruncateStart().Tooltip(entry.Path)
		label(firstNonEmpty(entry.Left, "—"), 12, p.text).Style(style.Font("monospace"), style.Basis(0), style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(entry.Left)
		label(firstNonEmpty(entry.Right, "—"), 12, p.text).Style(style.Font("monospace"), style.Basis(0), style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(entry.Right)
	})
}
