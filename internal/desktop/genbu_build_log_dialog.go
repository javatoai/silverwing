package desktop

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	code "github.com/egoist/mygo/ui/editor"
)

const (
	genbuBuildLogDefaultTail  = 1000
	genbuBuildLogPollInterval = 2 * time.Second
)

type genbuBuildLogDialogState struct {
	open, loaded, followTail               bool
	current                                func() bool
	action                                 application.Action
	serviceName, genbuService, environment string
	tag, tail, text, logError, tailError   string
	tailLines                              int
	nextPoll                               time.Time
	logRequest                             *genbuReadRequest
	cancelPoll                             func()
	tailInput                              *ui.Signal[string]
	followInput                            *ui.Signal[bool]
	preview                                nativeCodePreviewState
}

func (s *app) openGenbuBuildLog(serviceName, genbuService, environment, tag string, current func() bool, action application.Action) {
	defer s.publishGenbuReadDialogs()
	if !s.integrationReady("genbu") {
		return
	}
	s.closeGenbuReadDialogs()
	d := &genbuBuildLogDialogState{open: true, followTail: true, current: current, action: action,
		serviceName: serviceName, genbuService: genbuService, environment: environment, tag: tag, tail: strconv.Itoa(genbuBuildLogDefaultTail)}
	s.genbuBuildLog = d
	s.readGenbuBuildLog(d)
}

func (s *app) genbuBuildLogCurrent(d *genbuBuildLogDialogState) bool {
	return d != nil && d.open && s.genbuBuildLog == d && s.integrationReady("genbu") && d.current() && !s.taskServicesUnit.stopped
}

func genbuLogTail(value string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < 1 || n > 1000 {
		return 0, fmt.Errorf("日志行数应为 1 到 1000")
	}
	return n, nil
}

func (s *app) readGenbuBuildLog(d *genbuBuildLogDialogState) {
	defer s.publishGenbuReadDialogs()
	if !s.genbuBuildLogCurrent(d) {
		return
	}
	tail, err := genbuLogTail(d.tail)
	if err != nil {
		d.tailError = err.Error()
		return
	}
	d.tail, d.tailLines, d.tailError = strconv.Itoa(tail), tail, ""
	if d.tailInput != nil {
		d.tailInput.Set(d.tail)
	}
	s.requestGenbuBuildLog(d)
}

func (s *app) pollGenbuBuildLog(c *ui.Context, d *genbuBuildLogDialogState) {
	if !s.genbuBuildLogCurrent(d) {
		return
	}
	d.nextPoll = c.Now().Add(genbuBuildLogPollInterval)
	d.cancelPoll = c.After(genbuBuildLogPollInterval, func() {
		if !s.genbuBuildLogCurrent(d) {
			return
		}
		s.requestGenbuBuildLog(d)
		s.pollGenbuBuildLog(c, d)
	})
}

func (s *app) requestGenbuBuildLog(d *genbuBuildLogDialogState) {
	if !s.genbuBuildLogCurrent(d) || d.logRequest != nil {
		return
	}
	tail := d.tailLines
	request := d.action
	request.Payload = maps.Clone(request.Payload)
	request.Payload["tailLines"] = tail
	s.runGenbuRead(&d.logRequest, func() bool { return s.genbuBuildLogCurrent(d) }, request, func(result application.ActionResult, err error) {
		if tail != d.tailLines {
			s.requestGenbuBuildLog(d)
			return
		}
		data, err := genbuReadData[application.GenbuBuildLogResult](result, err)
		if err != nil {
			d.logError = err.Error()
			return
		}
		if data.Tag != d.tag || (d.genbuService != "" && data.Service != d.genbuService) {
			d.logError = "Genbu 返回的构建日志与当前服务或 Tag 不匹配"
			return
		}
		d.loaded, d.text, d.logError = true, data.Text, ""
	})
}

func (s *app) renderGenbuBuildLogDialog(p palette, d *genbuBuildLogDialogState) {
	c := ui.Current()
	changed := s.genbuReadChanges()
	scope := d.serviceName
	if d.environment != "" {
		scope += " · " + d.environment
	}
	scope += " · " + d.tag
	closeDialog := func() {
		if s.genbuBuildLog == d {
			s.closeGenbuReadDialogs()
		}
	}
	d.tailInput, d.followInput = ui.NewSignal(d.tail), ui.NewSignal(d.followTail)
	ui.Watch(d.tailInput.Get, func(value, _ string) { d.tail = value })
	ui.Watch(d.followInput.Get, func(value, previous bool) {
		d.followTail = value
		if value && !previous {
			d.scrollToTail()
		}
	})
	s.pollGenbuBuildLog(c, d)
	ui.OnCleanup(func() {
		if d.cancelPoll != nil {
			d.cancelPoll()
			d.cancelPoll = nil
		}
	})

	rendered := ui.NewSignal[*code.State](nil)
	find := func() {
		if view := rendered.Peek(); view != nil {
			d.followInput.Set(false)
			view.Run(code.Find)
		}
	}
	type logFrame struct {
		text  string
		theme *ui.Theme
	}
	ui.Watch(func() logFrame {
		changed.Get()
		return logFrame{d.text, c.Theme()}
	}, func(frame, _ logFrame) {
		if frame.text == "" {
			rendered.Set(nil)
			return
		}
		updated := d.updateLogPreview()
		d.preview.view.Theme = genbuBuildLogTheme(p, frame.theme)
		d.preview.view.Refresh()
		if updated && d.followTail {
			d.scrollToTail()
		}
		rendered.Set(d.preview.view)
	})

	genbuReadDialog(p, "genbu-build-log", func() string { return "构建日志" }, scope, closeDialog, func(panel ui.Element) {
		panel.OnShortcut(ui.Cmd, ui.KeyF, find)
		ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			label("末尾行数", 12, p.muted).Style(style.NoWrap(true))
			refresh := func() { s.readGenbuBuildLog(d) }
			ui.TextInput(d.tailInput).OnSubmit(refresh).Key("genbu-log-tail").Style(style.Width(74), style.Height(30)).Label("末尾行数")
			ui.Button(func() string {
				changed.Get()
				if d.loaded {
					return "刷新日志"
				}
				return "读取日志"
			}).Key("genbu-log-refresh").Disabled(func() bool {
				changed.Get()
				return d.logRequest != nil
			}).OnClick(refresh)
			ui.Button("查找").Key("genbu-log-find").Disabled(func() bool { return rendered.Get() == nil }).OnClick(find)
			ui.Button("复制").Key("genbu-log-copy").Disabled(func() bool {
				changed.Get()
				return d.text == ""
			}).OnClick(func() {
				s.copyTextToClipboard(c, d.text, "已复制构建日志")
			})
			ui.Checkbox(d.followInput, "跟随最后一行").Key("genbu-log-follow")
			ui.Show(func() bool { return !d.followInput.Get() && rendered.Get() != nil }, func() {
				ui.Button("回到最新").Key("genbu-log-latest").OnClick(func() { d.followInput.Set(true) })
			})
		})
		ui.Show(func() bool {
			changed.Get()
			return !d.loaded && d.logRequest != nil
		}, func() {
			label("正在读取构建日志…", 12, p.muted).Style(style.Wrap(true))
		})
		ui.DynamicOn(func() string {
			changed.Get()
			return firstNonEmpty(d.tailError, d.logError)
		}, func(message string) {
			if message != "" {
				label(message, 12, p.danger).Style(style.Wrap(true)).Selectable()
			}
		})
		ui.Show(func() bool {
			changed.Get()
			return d.loaded && d.text == ""
		}, func() {
			label("该 Tag 暂无构建日志。", 12, p.muted).Style(style.Wrap(true))
		})
		ui.DynamicOn(rendered.Get, func(view *code.State) {
			if view != nil {
				renderNativeCodePreviewView(p, view, "genbu-log-content", view.Theme).Style(style.Grow(1)).
					OnShortcut(ui.Cmd, ui.KeyF, find)
			}
		})
	})
}

func (d *genbuBuildLogDialogState) scrollToTail() {
	if view := d.preview.view; view != nil {
		position := view.ScrollPosition()
		position.Y = view.LineTop(view.Buffer.LineCount() - 1)
		view.SetScrollPosition(position)
	}
}

func (d *genbuBuildLogDialogState) updateLogPreview() bool {
	if d.preview.view == nil {
		view := d.preview.bind(d.action.Kind+"\x00"+d.tag, "构建日志内容", d.text)
		view.Buffer.SetLanguage(genbuBuildLogLanguage)
		view.NoScrollPastEnd = true
		// The native Find bar handles Escape first. In the log body, let the
		// surrounding dialog handle it rather than consuming it to clear a match.
		view.Bindings = []code.Binding{{Key: ui.KeyEscape, Command: code.NoCommand}}
		view.OnUserScroll = func(from, to code.ScrollPosition) {
			if to.Y < from.Y {
				d.followInput.Set(false)
			}
		}
		view.OnInput = func(input code.InputEvent) bool {
			if input.Kind == code.InputKeyDown && (input.Key == ui.KeyPageUp || input.Key == ui.KeyUp ||
				input.Key == ui.KeyHome && input.Mods&ui.Cmd != 0 || input.Key == ui.KeyF && input.Mods&ui.Cmd != 0) {
				d.followInput.Set(false)
			}
			return false
		}

		return true
	}
	if d.preview.source == d.text {
		return false
	}
	retained := d.preview.source
	d.preview.source = d.text
	view := d.preview.view
	buffer := view.Buffer

	// Polls can trim the first lines once the response reaches the requested
	// tail size. Edit around the retained lines so the editor can keep its
	// scroll anchor, selection and find matches with the text.
	skippedLines := 0
	for retained != "" && !strings.HasPrefix(d.text, retained) {
		end := strings.IndexAny(retained, "\r\n")
		if end == -1 {
			retained = ""
			break
		}
		if strings.HasPrefix(retained[end:], "\r\n") {
			end++
		}
		retained = retained[end+1:]
		skippedLines++
	}
	if retained != "" {
		end := buffer.Len()
		buffer.EditRemote(
			code.Edit{End: buffer.Offset(code.Pos{Line: skippedLines})},
			code.Edit{Start: end, End: end, Text: d.text[len(retained):]},
		)
	} else {
		position := view.ScrollPosition()
		buffer.Reset(d.text)
		view.SetScrollPosition(position)
	}
	return true
}
