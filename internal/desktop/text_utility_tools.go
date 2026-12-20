package desktop

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	codeeditor "github.com/egoist/mygo/ui/editor"
	"silverwing-go/internal/asyncjob"
	"silverwing-go/internal/tools"
)

const textCountDelay = 150 * time.Millisecond

type base64ToolState struct {
	input, output codeeditor.State
	inputVersion  uint64
	urlSafe       bool
	result        string
	err           string
	work          utilityTextWork
}

type textCountToolState struct {
	input        codeeditor.State
	inputVersion uint64
	result       tools.TextCounts
	dirty        bool
	due          time.Time
	err          string
	work         utilityTextWork
}

type utilityTextWork struct {
	lease      *asyncjob.Lease
	completion chan func()
	revision   uint64
}

func (w *utilityTextWork) invalidate() {
	w.revision++
	if w.lease != nil {
		w.lease.Cancel()
	}
}

func (w *utilityTextWork) poll() {
	select {
	case apply := <-w.completion:
		w.lease, w.completion = nil, nil
		apply()
	default:
	}
}

// Each tool keeps one bounded operation in flight. Background work publishes
// into a single slot and the view consumes it on the UI thread.
func startUtilityTextWork[T any](s *app, c *ui.Context, state *toolPageState, tab string, w *utilityTextWork, compute func() (T, error), apply func(T, error), finished func()) bool {
	if w.lease != nil || !s.utilityToolVisible(state, tab) {
		return false
	}
	lease, err := s.ensureDeveloperToolJobs().lifecycle.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return false
	}
	completion := make(chan func(), 1)
	w.lease, w.completion = lease, completion
	revision := w.revision
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		var value T
		var err error
		if lease.Context().Err() == nil {
			value, err = compute()
		}
		completion <- func() {
			if w.revision == revision && s.utilityToolVisible(state, tab) {
				apply(value, err)
			}
		}
		c.Post(func() {
			w.poll()
			if finished != nil && s.utilityToolVisible(state, tab) {
				finished()
			}
			s.publishDeveloperToolChange()
		})
	}()
	return true
}

func (s *app) utilityToolVisible(state *toolPageState, tab string) bool {
	return s.page == "tools" && s.toolsUnit.state.tools == state && state.activeTab == tab && s.developerToolTabVisible(tab)
}

func newUtilityTextEditor(label, placeholder string, maxBytes int, readOnly bool) codeeditor.State {
	buffer := codeeditor.NewBufferPreservingLineEndings("")
	buffer.SetMaxSourceBytes(maxBytes)
	return codeeditor.State{Buffer: buffer, Label: label, Placeholder: placeholder, LineNumbers: codeeditor.LineNumbersOff,
		ReadOnly: readOnly, SoftWrap: true, NoAutoClose: true, NoFolding: true, NoIndentGuides: true, NoScrollPastEnd: true}
}

func (s *app) utilityClipboardWriter(clipboard textClipboard) func(string) bool {
	return func(text string) bool { return s.copyTextToClipboard(clipboard, text, "") }
}

func renderUtilityEditor(p palette, key, title string, state *codeeditor.State) {
	ui.Column().Key(key+"-panel").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(12), style.Gap(8), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10)).Children(func() {
		label(title, 13, p.text).Style(style.FontWeight(600))
		TextEditor(p, state).Key(key).Style(style.Width(style.Fill), style.Grow(1), style.MinWidth(0), style.MinHeight(0))
	})
}

func (b *base64ToolState) invalidate() {
	b.work.invalidate()
	b.result, b.err = "", ""
	if b.output.Buffer != nil && b.output.Buffer.Len() != 0 {
		// A new output buffer avoids accumulating a history of read-only results.
		b.output.Buffer = codeeditor.NewBufferPreservingLineEndings("")
		b.output.Refresh()
	}
}

func (b *base64ToolState) setInput(value string) {
	b.input.Buffer.Set(value)
	b.inputVersion = b.input.Buffer.Version()
	b.invalidate()
}

func (s *app) runBase64Tool(c *ui.Context, state *toolPageState, encode bool) {
	b := &state.base64Tool
	if b.work.lease != nil {
		return
	}
	b.invalidate()
	source, urlSafe := b.input.Buffer.OriginalText(), b.urlSafe
	inputVersion := b.input.Buffer.Version()
	startUtilityTextWork(s, c, state, "Base64", &b.work, func() (string, error) {
		if encode {
			return tools.EncodeBase64(source, urlSafe, true)
		}
		return tools.DecodeBase64(source)
	}, func(result string, err error) {
		if inputVersion != b.input.Buffer.Version() {
			return
		}
		if err != nil {
			b.err = err.Error()
			return
		}
		b.result = result
		b.output.Buffer = codeeditor.NewBufferPreservingLineEndings(result)
		b.output.Refresh()
	}, nil)
}

type base64ToolPresentation struct {
	hasInput, hasResult, pending, urlSafe bool
	err                                   string
}

func (s *app) renderBase64Tool(p palette, state *toolPageState) {
	c := ui.Current()
	b := &state.base64Tool
	if b.input.Buffer == nil {
		b.input = newUtilityTextEditor("Base64 输入", "输入原文或粘贴 Base64", tools.MaxBase64InputBytes, false)
		b.output = newUtilityTextEditor("Base64 结果", "转换结果将在这里显示", tools.MaxBase64InputBytes, true)
	}
	b.input.ClipboardWrite = s.utilityClipboardWriter(c)
	b.output.ClipboardWrite = s.utilityClipboardWriter(c)
	b.input.OnLimitExceeded = func() {
		b.invalidate()
		b.err = "输入不能超过 3 MiB，编码原文不能超过 2 MiB。"
		s.publishDeveloperToolChange()
	}
	snapshot := projectDeveloperTool(state, func() base64ToolPresentation {
		return base64ToolPresentation{
			hasInput: b.input.Buffer.Len() > 0, hasResult: b.result != "", pending: b.work.lease != nil, urlSafe: b.urlSafe, err: b.err,
		}
	})
	ui.Watch(b.input.Version, func(version, _ uint64) {
		if b.inputVersion != version {
			b.inputVersion = version
			b.invalidate()
			s.publishDeveloperToolChange()
		}
	})
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Gap(10)).Children(func() {
		ui.Row().Key("base64-actions").Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
			canConvert := func() bool {
				view := snapshot.Get()
				return view.hasInput && !view.pending
			}
			reactiveToolButton("base64-encode", "编码", p, true, canConvert).OnClick(func() {
				s.runBase64Tool(c, state, true)
				s.publishDeveloperToolChange()
			})
			reactiveToolButton("base64-decode", "解码", p, false, canConvert).OnClick(func() {
				s.runBase64Tool(c, state, false)
				s.publishDeveloperToolChange()
			})
			label("编码格式", 12, p.muted)
			for _, format := range []struct {
				key, label string
				urlSafe    bool
			}{{"standard", "标准", false}, {"url", "URL-safe", true}} {
				reactiveToolToggle("base64-"+format.key, format.label, func() bool { return snapshot.Get().urlSafe == format.urlSafe }, p).OnClick(func() {
					if b.urlSafe != format.urlSafe {
						b.urlSafe = format.urlSafe
						b.invalidate()
						s.publishDeveloperToolChange()
					}
				})
			}
			hasResult := func() bool { return snapshot.Get().hasResult }
			reactiveToolButton("base64-copy", "复制结果", p, false, hasResult).OnClick(func() {
				s.copyTextToClipboard(c, b.result, "结果已复制")
				s.publishDeveloperToolChange()
			})
			reactiveToolButton("base64-reuse", "结果用作输入", p, false, hasResult).OnClick(func() {
				b.setInput(b.result)
				s.publishDeveloperToolChange()
			})
			reactiveToolButton("base64-clear", "清空", p, false, func() bool {
				view := snapshot.Get()
				return view.hasInput || view.err != ""
			}).OnClick(func() {
				b.setInput("")
				s.publishDeveloperToolChange()
			})
		})
		ui.DynamicOn(func() struct {
			err     string
			pending bool
		} {
			view := snapshot.Get()
			return struct {
				err     string
				pending bool
			}{view.err, view.pending}
		}, func(view struct {
			err     string
			pending bool
		}) {
			if view.err != "" {
				label(view.err, 12, p.danger).Style(style.Wrap(true))
			} else if view.pending {
				label("正在转换…", 12, p.muted)
			}
		})
		size := c.Size()
		ui.Box().Key("base64-panes").Style(
			style.Width(style.Fill), style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Gap(10), style.Align(style.Stretch),
			style.Direction(func() style.Axis {
				if size.Get().Width >= 720 {
					return style.Horizontal
				}
				return style.Vertical
			}),
		).Children(func() {
			renderUtilityEditor(p, "base64-input", "输入", &b.input)
			renderUtilityEditor(p, "base64-output", "结果", &b.output)
		})
	})
}

func (t *textCountToolState) updateInput(now time.Time) {
	if version := t.input.Buffer.Version(); version != t.inputVersion {
		t.work.invalidate()
		t.inputVersion = version
		t.result, t.err = tools.TextCounts{}, ""
		t.dirty = t.input.Buffer.Len() != 0
		t.due = now.Add(textCountDelay)
	}
}

type textCountPresentation struct {
	result          tools.TextCounts
	dirty, hasInput bool
	err             string
}

func (s *app) renderTextCountTool(p palette, state *toolPageState) {
	c := ui.Current()
	t := &state.textCountTool
	if t.input.Buffer == nil {
		t.input = newUtilityTextEditor("待统计文本", "输入或粘贴要统计的文字", tools.MaxTextBytes, false)
	}
	t.input.ClipboardWrite = s.utilityClipboardWriter(c)
	t.input.OnLimitExceeded = func() {
		t.err = developerToolInputSizeError
		s.publishDeveloperToolChange()
	}
	snapshot := projectDeveloperTool(state, func() textCountPresentation {
		return textCountPresentation{t.result, t.dirty, t.input.Buffer.Len() > 0, t.err}
	})
	var cancelTimer func()
	var schedule func()
	schedule = func() {
		if cancelTimer != nil {
			cancelTimer()
			cancelTimer = nil
		}
		if !t.dirty || t.work.lease != nil {
			return
		}
		cancelTimer = c.After(max(0, t.due.Sub(c.Now())), func() {
			cancelTimer = nil
			source, version := t.input.Buffer.OriginalText(), t.inputVersion
			startUtilityTextWork(s, c, state, "文字计数", &t.work, func() (tools.TextCounts, error) {
				return tools.CountText(source)
			}, func(result tools.TextCounts, err error) {
				if version != t.input.Buffer.Version() {
					return
				}
				t.dirty = false
				if err != nil {
					t.err = err.Error()
					return
				}
				t.result = result
			}, schedule)
		})
	}
	ui.Watch(t.input.Version, func(_, _ uint64) {
		t.updateInput(c.Now())
		schedule()
		s.publishDeveloperToolChange()
	})
	ui.OnCleanup(func() {
		if cancelTimer != nil {
			cancelTimer()
		}
	})
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Gap(10)).Children(func() {
		ui.Row().Key("text-count-metrics").Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
			for _, metric := range []struct {
				key, title string
				value      func(tools.TextCounts) int
			}{
				{"characters", "字符数", func(c tools.TextCounts) int { return c.Characters }},
				{"non-whitespace", "非空白字符数", func(c tools.TextCounts) int { return c.NonWhitespace }},
				{"han", "汉字数", func(c tools.TextCounts) int { return c.Han }},
				{"lines", "行数", func(c tools.TextCounts) int { return c.Lines }},
				{"bytes", "UTF-8 字节数", func(c tools.TextCounts) int { return c.Bytes }},
			} {
				value := func() string {
					view := snapshot.Get()
					if view.dirty {
						return "—"
					}
					return fmt.Sprint(metric.value(view.result))
				}
				ui.Column().Key("text-count-"+metric.key).Style(
					style.Grow(1), style.MinWidth(112), style.Padding(10, 12), style.Gap(3), style.Background(p.surface),
					style.BorderWidth(1), style.BorderColor(p.line), style.Radius(8),
				).Label(func() string { return metric.title + "：" + value() }).Children(func() {
					label(metric.title, 12, p.muted)
					ui.Text(value).Style(style.FontSize(20), style.TextColor(p.text), style.FontWeight(600))
				})
			}
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Show(func() bool { return snapshot.Get().err != "" }, func() {
				ui.Text(func() string { return snapshot.Get().err }).Style(style.FontSize(12), style.TextColor(p.danger), style.Wrap(true))
			}, func() {
				ui.Show(func() bool { return snapshot.Get().dirty }, func() { label("正在统计…", 12, p.muted) })
			})
			ui.Spacer()
			reactiveToolButton("text-count-clear", "清空", p, false, func() bool {
				view := snapshot.Get()
				return view.hasInput || view.err != ""
			}).OnClick(func() {
				t.input.Buffer.Set("")
				t.err = ""
				t.updateInput(c.Now())
				schedule()
				s.publishDeveloperToolChange()
			})
		})
		renderUtilityEditor(p, "text-count-input", "文本", &t.input)
	})
}
