package desktop

import (
	"fmt"
	"strings"
	"time"

	"silverwing-go/internal/tools"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type timeToolPresentation struct {
	result tools.TimeConversion
	err    string
	ready  bool
	busy   bool
}

func (s *app) renderTimeTool(p palette, state *toolPageState) {
	c := ui.Current()
	zone := firstNonEmpty(state.timeZone, "Asia/Shanghai")
	location, err := time.LoadLocation(zone)
	if err != nil {
		location = time.Local
	}
	now := ui.NewSignal(c.Now())
	var cancelTick func()
	var tick func()
	tick = func() {
		current := c.Now()
		now.Set(current)
		cancelTick = c.After(time.Second-time.Duration(current.Nanosecond()), tick)
	}
	cancelTick = c.After(time.Second-time.Duration(now.Peek().Nanosecond()), tick)
	ui.OnCleanup(func() { cancelTick() })

	input := ui.NewSignal(state.timeInput)
	state.mountToolProjection(func() { input.Set(state.timeInput) })
	presentation := projectDeveloperTool(state, func() timeToolPresentation {
		return timeToolPresentation{state.timeResult, state.timeError, state.timeHasData, state.timePending || s.developerToolJobBusy("tool.time")}
	})
	ui.Watch(input.Get, func(text, _ string) {
		if text == state.timeInput {
			return
		}
		if s.acceptTimeToolInput(state, text) {
			s.queueTimeConversion()
		} else {
			input.Set(state.timeInput)
		}
		s.publishDeveloperToolChange()
	})
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Gap(12)).Children(func() {
		ui.Column().Key("time-current-panel").Style(
			style.Grow(0), style.Padding(16), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12),
		).Children(func() {
			ui.Row().Style(style.Height(24), style.Gap(8)).Children(func() {
				label("当前时间", 14, p.text).Style(style.FontWeight(600))
				ui.Spacer()
				label("点击数值即可复制", 11, p.muted)
			})
			ui.Row().Style(style.Gap(8)).Children(func() {
				s.renderTimeCopyValue(p, "time-current-date", "日期", func() string {
					return now.Get().In(location).Format("2006-01-02 15:04:05.000")
				}, "当前日期已复制", 1.4)
				s.renderTimeCopyValue(p, "time-current-seconds", "秒时间戳", func() string {
					return fmt.Sprint(now.Get().Unix())
				}, "秒时间戳已复制", 1)
				s.renderTimeCopyValue(p, "time-current-milliseconds", "毫秒时间戳", func() string {
					return fmt.Sprint(now.Get().UnixMilli())
				}, "毫秒时间戳已复制", 1)
			})
		})
		ui.Column().Style(
			style.Grow(1), style.MinHeight(0), style.Padding(16), style.Gap(10), style.Background(p.surface),
			style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12),
		).Children(func() {
			ui.Row().Style(style.Height(28), style.Gap(8)).Children(func() {
				label("智能转换", 14, p.text).Style(style.FontWeight(600))
				ui.Spacer()
				reactiveToolButton("time-clear", "清空", p, false, func() bool { return input.Get() != "" }).OnClick(func() {
					s.cancelDeveloperToolJob("tool.time")
					clearTimeConversionInput(state)
					input.Set(state.timeInput)
					s.publishDeveloperToolChange()
				})
			})
			editor := ui.TextInput(input).
				Placeholder("1791417600 或 2026-10-09 12:30:00").
				OnPaste(func(pasted string) bool {
					if !developerToolInputTooLarge(pasted) {
						return false
					}
					s.rejectTimeToolInput(state)
					s.publishDeveloperToolChange()
					return true
				}).
				OnSubmit(func() {
					s.runDeveloperToolPrimaryAction(state, "日期时间")
					s.publishDeveloperToolChange()
				})
			editor.Key("tool-time-input").Style(style.Width(style.Fill), style.Height(38)).Label("日期或时间戳")
			ui.DynamicOn(presentation.Get, func(view timeToolPresentation) {
				switch {
				case view.err != "":
					ui.Row().Style(style.Padding(9, 11), style.Background(p.amberBg), style.Radius(8)).Children(func() {
						label(view.err, 12, p.amber).Style(style.Wrap(true))
					})
				case view.ready:
					s.renderTimeResult(p, view.result)
				case view.busy:
					label("正在识别…", 12, p.muted).Style(style.Padding(4, 0))
				default:
					label("支持日期、10 位秒时间戳和 13 位毫秒时间戳", 12, p.muted).Style(style.Padding(4, 0))
				}
			})
		})
	})
}

func (s *app) renderTimeCopyValue(p palette, key, title string, value func() string, feedback string, grow float32) {
	c := ui.Current()
	button := ui.ButtonBase().Key(key).Style(
		style.Direction(style.Vertical), style.Grow(grow), style.MinWidth(0), style.MinHeight(64), style.Padding(9, 10), style.Gap(5), style.Radius(8),
		style.BorderWidth(1), style.BorderColor(p.line), style.Background(p.soft), style.Hover(style.Background(p.selected)),
	).Label("复制" + title).Tooltip("点击数值即可复制")
	button.Children(func() {
		label(title, 10, p.muted).Style(style.Wrap(true))
		ui.Text(value).Style(style.FontSize(13), style.TextColor(p.blue), style.Font("Consolas"), style.FontWeight(600), style.Wrap(true))
	})
	button.OnClick(func() {
		s.copyTextToClipboard(c, value(), feedback)
		s.publishDeveloperToolChange()
	})
}

func (s *app) renderTimeResult(p palette, result tools.TimeConversion) {
	kind := result.InputKind
	kindLabel := kind
	switch kind {
	case "DATE_TIME":
		kindLabel = "日期时间"
	case "SECONDS_TIMESTAMP":
		kindLabel = "秒时间戳"
	case "MILLISECONDS_TIMESTAMP":
		kindLabel = "毫秒时间戳"
	}
	label("已识别："+kindLabel, 11, p.muted)

	if kind == "DATE_TIME" {
		ui.Row().Style(style.Gap(8)).Children(func() {
			s.renderTimeCopyValue(p, "time-result-seconds", "秒时间戳", func() string { return fmt.Sprint(result.EpochSeconds) }, "转换秒时间戳已复制", 1)
			s.renderTimeCopyValue(p, "time-result-milliseconds", "毫秒时间戳", func() string { return fmt.Sprint(result.EpochMilliseconds) }, "转换毫秒时间戳已复制", 1)
		})
		return
	}

	ui.Row().Children(func() {
		s.renderTimeCopyValue(p, "time-result-date", "日期时间", func() string { return formatChineseTime(result.Formatted) }, "转换日期已复制", 1)
	})
}

func formatChineseTime(value string) string {
	// Use the same numeric local-date format as tools.TimeConversion.Formatted.
	return strings.TrimSpace(value)
}
