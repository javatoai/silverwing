package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"silverwing-go/internal/tools"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type portToolSelection struct {
	index   int
	filter  uint64
	request uint64
}

type portToolPresentation struct {
	result                                                *tools.PortProcess
	resultCount                                           int
	selected                                              portToolSelection
	confirm, hasQuery, tcp, udp, query, refresh, stopping bool
	lastStatus, lastMessage, inputError                   string
}

func (s *app) renderPortsTool(p palette, state *toolPageState) {
	filter := ui.NewSignal(state.portFilter)
	presentation := projectDeveloperTool(state, func() portToolPresentation {
		var first *tools.PortProcess
		if len(state.portItems) != 0 {
			first = &state.portItems[0]
		}
		return portToolPresentation{
			result: first, resultCount: len(state.portItems),
			selected: portToolSelection{state.portSelected, state.portFilterRevision, state.portRequest},
			confirm:  state.portConfirm, hasQuery: state.portHasQuery, tcp: state.portShowTCP, udp: state.portShowUDP,
			query: s.toolPrimaryActionEnabled(state, "端口"), refresh: s.toolOperationEnabled(state, "tool.ports"),
			stopping:   state.portStoppingPID != 0,
			lastStatus: state.portLastStatus, lastMessage: state.portLastMessage, inputError: state.portInputError,
		}
	})
	query := func() {
		s.runDeveloperToolPrimaryAction(state, "端口")
		s.publishDeveloperToolChange()
	}
	ui.Watch(filter.Get, func(text, _ string) {
		// Match the source's five UTF-16 Char.isDigit candidate rule.
		count := 0
		for _, value := range text {
			count++
			if count > 5 || value > 0xffff || !unicode.IsDigit(value) {
				filter.Set(state.portFilter)
				return
			}
		}
		if state.portFilter == text {
			return
		}
		state.portFilter = text
		s.cancelDeveloperToolJob("tool.ports")
		state.portFilterRevision++
		state.portItems = []tools.PortProcess{}
		state.portSelected = -1
		state.portConfirm = false
		state.portHasQuery = false
		state.portLastStatus, state.portLastMessage, state.portInputError = "", "", ""
		s.publishDeveloperToolChange()
	})
	visible := ui.NewMemoFunc(func() []visiblePortProcess {
		_ = presentation.Get()
		return state.visiblePortProcesses()
	}, equalVisiblePortProcesses)
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Gap(11)).Children(func() {
		ui.Column().Style(
			style.NoShrink(true), style.Padding(15), style.Gap(10), style.Background(p.surface),
			style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12),
		).Children(func() {
			ui.Row().Style(style.Height(34), style.Gap(8)).Children(func() {
				label("本机端口进程", 14, p.text).Style(style.FontWeight(600))
				ui.Spacer()
				reactiveToolButton("ports-refresh", "重新查询", p, false, func() bool { return presentation.Get().refresh }).OnClick(func() {
					s.queryPorts()
					s.publishDeveloperToolChange()
				})
			})
			ui.Row().Style(style.Height(40), style.Gap(8)).Children(func() {
				ui.TextInput(filter).Placeholder("请输入端口号（1–65535）").OnSubmit(query).
					Key("tool-port-filter").Style(style.Width(260), style.Height(38)).Label("端口号")
				reactiveToolButton("ports-query", "查询", p, true, func() bool { return presentation.Get().query }).OnClick(query)
				reactiveToolToggle("ports-show-tcp", "TCP", func() bool { return presentation.Get().tcp }, p).OnClick(func() {
					state.setPortProtocolVisible("TCP", !state.portShowTCP)
					s.publishDeveloperToolChange()
				})
				reactiveToolToggle("ports-show-udp", "UDP", func() bool { return presentation.Get().udp }, p).OnClick(func() {
					state.setPortProtocolVisible("UDP", !state.portShowUDP)
					s.publishDeveloperToolChange()
				})
			})
			label("结束操作会重新核对查询返回的完整进程身份。", 11, p.muted)
			ui.Show(func() bool { return presentation.Get().inputError != "" }, func() {
				ui.Text(func() string { return presentation.Get().inputError }).Style(style.FontSize(11), style.TextColor(p.amber))
			})
		})
		s.renderPortChangeNotice(p, presentation)
		ui.Row().Style(style.Height(30), style.NoShrink(true), style.Padding(0, 9), style.Gap(12)).Children(func() {
			ui.Text(func() string {
				rows := visible.Get()
				return fmt.Sprintf("显示 %d / %d 个进程 · %d 个端点", len(rows), presentation.Get().resultCount, countVisiblePortEndpoints(rows))
			}).Style(style.FontSize(11), style.TextColor(p.muted))
			ui.Text(func() string {
				view := presentation.Get()
				if view.selected.index < 0 || view.selected.index >= len(state.portItems) {
					return ""
				}
				selected := state.portItems[view.selected.index]
				return fmt.Sprintf("已选择 %s · PID %d", firstNonEmpty(selected.Name, "未知进程"), selected.PID)
			}).Style(style.FontSize(11), style.TextColor(p.blue))
		})
		s.renderPortRows(p, state, presentation, visible)
		ui.DynamicOn(func() portToolPresentation {
			v := presentation.Get()
			return portToolPresentation{selected: v.selected, result: v.result, tcp: v.tcp, udp: v.udp}
		}, func(_ portToolPresentation) {
			if item, ok := state.visibleSelectedPort(); ok {
				s.renderPortDetails(p, state, item)
			}
		})
		ui.DynamicOn(func() portToolSelection {
			v := presentation.Get()
			if !v.confirm {
				return portToolSelection{index: -1}
			}
			return v.selected
		}, func(selection portToolSelection) {
			if selection.index >= 0 && selection.index < len(state.portItems) {
				s.renderPortConfirmation(p, state, presentation, selection)
			}
		})
	})
}

func equalVisiblePortProcesses(a, b []visiblePortProcess) bool {
	return slices.EqualFunc(a, b, func(x, y visiblePortProcess) bool {
		xx, yy := x.process, y.process
		return x.index == y.index && samePortProcess(xx, yy) && xx.Name == yy.Name && xx.User == yy.User &&
			xx.State == yy.State && xx.CanTerminate == yy.CanTerminate && xx.CommandLine == yy.CommandLine &&
			xx.StartTimeDisplay == yy.StartTimeDisplay && slices.Equal(xx.Endpoints, yy.Endpoints)
	})
}

func (s *app) renderPortChangeNotice(p palette, presentation *ui.Signal[portToolPresentation]) {
	ui.DynamicOn(func() [2]string { v := presentation.Get(); return [2]string{v.lastStatus, v.lastMessage} }, func(notice [2]string) {
		if notice[1] == "" {
			return
		}
		status := portStatusLabel(notice[0])
		bg, fg := portStatusColors(notice[0], p)
		ui.Row().Style(style.Padding(9, 12), style.Gap(8), style.Background(bg), style.Radius(8)).Children(func() {
			if status != "" {
				label(status, 11, fg).Style(style.FontWeight(600))
			}
			label(notice[1], 12, fg)
		})
	})
}

func (s *app) renderPortRows(p palette, state *toolPageState, presentation *ui.Signal[portToolPresentation], visible *ui.Memo[[]visiblePortProcess]) {
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12)).Children(func() {
		ui.Row().Style(style.Height(34), style.NoShrink(true), style.Padding(0, 10), style.Gap(12), style.Background(p.soft)).Children(func() {
			label("协议 / 状态", 10, p.muted).Style(style.Width(105))
			label("主要端点", 10, p.muted).Style(style.Width(185))
			label("进程 · 端点数", 10, p.muted).Style(style.Grow(1))
			label("PID", 10, p.muted).Style(style.Width(76))
			label("启动时间", 10, p.muted).Style(style.Width(170))
			label("操作", 10, p.muted).Style(style.Width(190))
		})
		ui.Divider()
		ui.Show(func() bool { return len(visible.Get()) == 0 }, func() {
			ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Text(func() string {
					v := presentation.Get()
					switch {
					case v.resultCount > 0:
						return "当前协议筛选下没有进程。"
					case v.hasQuery:
						return "该端口当前没有监听进程。"
					default:
						return "输入一个 1–65535 的端口号并查询。"
					}
				}).Style(style.FontSize(12), style.TextColor(p.muted))
			})
		}, func() {
			ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Padding(6), style.Gap(3)).Children(func() {
				ui.For(visible, func(row visiblePortProcess) int { return row.index }, func(row visiblePortProcess) {
					s.renderPortRow(p, state, row.index, row.process, presentation)
				})
			})
		})
	})
}

// Filter copies keep row selection bound to the complete query result. Protocol
// controls change presentation without changing the process identity or jobs.
type visiblePortProcess struct {
	index   int
	process tools.PortProcess
}

func (s *toolPageState) visiblePortProcesses() []visiblePortProcess {
	rows := make([]visiblePortProcess, 0, len(s.portItems))
	for index, item := range s.portItems {
		endpoints := make([]tools.PortEndpoint, 0, len(portEndpoints(item)))
		for _, endpoint := range portEndpoints(item) {
			if endpoint.Protocol == "TCP" && s.portShowTCP || endpoint.Protocol == "UDP" && s.portShowUDP {
				endpoints = append(endpoints, endpoint)
			}
		}
		if len(endpoints) == 0 {
			continue
		}
		item.Endpoints = endpoints
		item.Protocol, item.Address, item.Port, item.State = endpoints[0].Protocol, endpoints[0].Address, endpoints[0].Port, endpoints[0].State
		rows = append(rows, visiblePortProcess{index: index, process: item})
	}
	return rows
}

func (s *toolPageState) visibleSelectedPort() (tools.PortProcess, bool) {
	for _, row := range s.visiblePortProcesses() {
		if row.index == s.portSelected {
			return row.process, true
		}
	}
	return tools.PortProcess{}, false
}

func (s *toolPageState) setPortProtocolVisible(protocol string, visible bool) {
	switch protocol {
	case "TCP":
		s.portShowTCP = visible
	case "UDP":
		s.portShowUDP = visible
	default:
		return
	}
	if _, ok := s.visibleSelectedPort(); !ok {
		s.portSelected = -1
		s.portConfirm = false
	}
}

func countVisiblePortEndpoints(rows []visiblePortProcess) int {
	count := 0
	for _, row := range rows {
		count += effectiveEndpointCount(row.process)
	}
	return count
}

func (s *app) renderPortRow(p palette, state *toolPageState, index int, item tools.PortProcess, view *ui.Signal[portToolPresentation]) {
	c := ui.Current()
	selected := func() bool { return index == view.Get().selected.index }
	row := ui.Row().Key(fmt.Sprintf("port-row-%d-%s", item.PID, item.StartedAt)).Style(
		style.Width(style.Fill), style.Height(48), style.Padding(0, 10), style.Gap(12), style.Background(p.surface),
		style.When(selected, style.Background(p.selected)), style.Radius(6),
	)
	row.Children(func() {
		label(portProtocolAndState(item), 10, p.blue).Style(style.Width(105), style.FontWeight(600), style.NoWrap(true))
		label(portPrimaryEndpoint(item), 10, p.text).Style(style.Width(185), style.Font("Consolas"), style.SingleLine(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			label(firstNonEmpty(item.Name, "未知进程"), 11, p.text).Style(style.SingleLine(true))
			label(fmt.Sprintf("%d 个监听端点", effectiveEndpointCount(item)), 9, p.muted).Style(style.SingleLine(true))
		})
		label(strconv.Itoa(item.PID), 10, p.text).Style(style.Width(76), style.Font("Consolas"))
		label(firstNonEmpty(item.StartTimeDisplay, "无法确认"), 10, p.muted).Style(style.Width(170), style.SingleLine(true))
		iconButton(fmt.Sprintf("port-copy-info-%d-%s", item.PID, item.StartedAt), "copy", "复制进程信息", p).OnClick(func() {
			s.copyTextToClipboard(c, portProcessSummary(item), "")
			s.publishDeveloperToolChange()
		})
		ui.Show(selected, func() {
			if item.CanTerminate {
				toolButton(fmt.Sprintf("port-select-end-%d-%s", item.PID, item.StartedAt), "结束…", p, false).OnClick(func() {
					if index == state.portSelected && index < len(state.portItems) &&
						sameProcessOwner(state.portItems[index], item) && state.portItems[index].CanTerminate {
						state.portConfirm = true
						s.publishDeveloperToolChange()
					}
				})
			} else {
				label("已选择 · 不可结束", 10, p.muted).Style(style.Width(104))
			}
		}, func() {
			toolButton(fmt.Sprintf("port-select-process-%d-%s", item.PID, item.StartedAt), "选择", p, false).OnClick(func() {
				if index < len(state.portItems) && sameProcessOwner(state.portItems[index], item) {
					state.portSelected = index
					state.portConfirm = false
					s.publishDeveloperToolChange()
				}
			})
		})
	})
}

func (s *app) renderPortDetails(p palette, state *toolPageState, item tools.PortProcess) {
	c := ui.Current()
	ui.Column().Style(style.NoShrink(true), style.Padding(11, 13), style.Gap(7), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10)).Children(func() {
		ui.Row().Style(style.Height(26), style.Gap(8)).Children(func() {
			label("进程详情", 12, p.text).Style(style.FontWeight(600))
			label(fmt.Sprintf("PID %d · %s", item.PID, firstNonEmpty(item.Name, "未知进程")), 11, p.blue).Style(style.Grow(1))
			iconButton(fmt.Sprintf("port-detail-copy-%d", item.PID), "copy", "复制进程详情", p).OnClick(func() {
				s.copyTextToClipboard(c, portProcessSummary(item), "")
				s.publishDeveloperToolChange()
			})
		})
		ui.Row().Style(style.Gap(14)).Children(func() {
			label("用户："+firstNonEmpty(item.User, "未知"), 10, p.muted).Style(style.Grow(1), style.SingleLine(true))
			label("状态："+firstNonEmpty(item.State, "未知"), 10, p.muted).Style(style.Grow(1), style.SingleLine(true))
			label("启动时间："+firstNonEmpty(item.StartTimeDisplay, "无法确认"), 10, p.muted).Style(style.Grow(1), style.SingleLine(true))
		})
		label("路径："+firstNonEmpty(item.Path, "未知"), 10, p.text).Style(style.SingleLine(true))
		if item.CommandLine != "" {
			label("命令行："+item.CommandLine, 10, p.muted).Style(style.SingleLine(true))
		}
		ui.Row().Style(style.Height(21), style.Gap(8)).Children(func() {
			label(fmt.Sprintf("监听端点（%d）", effectiveEndpointCount(item)), 10, p.muted).Style(style.FontWeight(600))
			ui.Spacer()
			if item.CanTerminate {
				label("可在身份复核后结束", 9, p.muted)
			} else {
				label("缺少可信身份，不能结束", 9, p.amber)
			}
		})
		ui.ScrollView().Style(style.Height(76), style.Gap(2)).Children(func() {
			for _, endpoint := range portEndpoints(item) {
				ui.Row().Style(style.Height(21), style.Gap(10)).Children(func() {
					label(fmt.Sprintf("%s  %s:%d", endpoint.Protocol, endpoint.Address, endpoint.Port), 10, p.text).Style(style.Font("Consolas"), style.Grow(1), style.SingleLine(true))
					label(firstNonEmpty(endpoint.State, "未知状态"), 9, p.muted).Style(style.Width(112), style.SingleLine(true))
				})
			}
		})
	})
}

func sameProcessOwner(a, b tools.PortProcess) bool {
	return a.PID == b.PID && a.StartedAt == b.StartedAt && a.Path == b.Path
}

func (s *app) renderPortConfirmation(p palette, state *toolPageState, view *ui.Signal[portToolPresentation], selection portToolSelection) {
	item := state.portItems[selection.index]
	ui.Row().Style(style.Padding(12), style.Gap(12), style.Background(p.amberBg), style.BorderWidth(1), style.BorderColor(p.amber), style.Radius(10)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
			label("确认结束此进程？", 13, p.amber).Style(style.FontWeight(600))
			label(fmt.Sprintf("%s · %s · %s · PID %d · 启动于 %s", item.Name, item.Protocol, item.Address, item.PID, item.StartTimeDisplay), 11, p.text).Style(style.SingleLine(true))
			label("身份会在执行前按进程启动时间再次核对。", 10, p.muted)
		})
		toolButton("port-cancel-end", "取消", p, false).OnClick(func() {
			state.portConfirm = false
			s.publishDeveloperToolChange()
		})
		reactiveToolButton("port-confirm-end", "确认结束", p, true, func() bool { return !view.Get().stopping }).OnClick(func() {
			if state.portConfirm && state.portSelected == selection.index && state.portRequest == selection.request &&
				state.portFilterRevision == selection.filter && selection.index < len(state.portItems) &&
				samePortProcess(item, state.portItems[selection.index]) {
				s.terminateSelectedPort()
				s.publishDeveloperToolChange()
			}
		})
	})
}

func (s *app) queryPorts() {
	state := s.ensureToolState()
	s.cancelDeveloperToolJob("tool.ports")
	filter := strings.TrimSpace(state.portFilter)
	if filter == "" {
		state.portInputError = "请输入要查询的端口号（1–65535）。"
		return
	}
	port, err := strconv.Atoi(filter)
	if err != nil || port < 1 || port > 65535 {
		state.portInputError = "端口必须是 1 到 65535 的数字。"
		return
	}
	state.portInputError = ""
	state.portRequest++
	state.portSelected = -1
	state.portConfirm = false
	state.portHasQuery = false
	state.portItems = []tools.PortProcess{}
	state.portLastStatus = ""
	state.portLastMessage = ""
	s.act("tool.ports", "", "", "", "", "", map[string]any{"port": port, "request": state.portRequest, "filterRevision": state.portFilterRevision})
}

func (s *app) terminateSelectedPort() {
	state := s.ensureToolState()
	if state.portStoppingPID != 0 {
		state.portInputError = "已有端口结束操作正在等待真实结果。"
		state.portConfirm = false
		return
	}
	if state.portSelected < 0 || state.portSelected >= len(state.portItems) {
		state.portInputError = "请先从查询结果中选择进程。"
		state.portConfirm = false
		return
	}
	item := state.portItems[state.portSelected]
	if !item.CanTerminate {
		state.portInputError = "此进程缺少可信的启动时间，不能结束。"
		state.portConfirm = false
		return
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		state.portInputError = "进程身份无法编码：" + err.Error()
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(encoded, &payload); err != nil {
		state.portInputError = "进程身份无法编码：" + err.Error()
		return
	}
	payload["confirmed"] = true
	payload["request"] = state.portRequest
	payload["filterRevision"] = state.portFilterRevision
	state.portStopSequence++
	if state.portStopSequence == 0 {
		state.portStopSequence = 1
	}
	state.portStoppingSequence = state.portStopSequence
	payload["stopRequest"] = state.portStoppingSequence
	state.portStoppingPID = item.PID
	state.portInputError = ""
	state.portConfirm = false
	s.act("tool.port-stop", "", "", "", "", "", payload)
}

func portProcessSummary(item tools.PortProcess) string {
	var details strings.Builder
	fmt.Fprintf(&details, "进程：%s\nPID：%d\n用户：%s\n状态：%s\n启动时间：%s\n路径：%s\n命令行：%s\n监听端点：\n",
		firstNonEmpty(item.Name, "未知进程"), item.PID, firstNonEmpty(item.User, "未知"), firstNonEmpty(item.State, "未知"),
		firstNonEmpty(item.StartTimeDisplay, "无法确认"), firstNonEmpty(item.Path, "未知"), firstNonEmpty(item.CommandLine, "未知"))
	for _, endpoint := range portEndpoints(item) {
		fmt.Fprintf(&details, "%s %s:%d · %s\n", endpoint.Protocol, endpoint.Address, endpoint.Port, firstNonEmpty(endpoint.State, "未知状态"))
	}
	return strings.TrimRight(details.String(), "\n")
}

func portEndpoints(item tools.PortProcess) []tools.PortEndpoint {
	if len(item.Endpoints) != 0 {
		return item.Endpoints
	}
	if item.Protocol == "" && item.Address == "" && item.Port == 0 && item.State == "" {
		return nil
	}
	return []tools.PortEndpoint{{Protocol: item.Protocol, Address: item.Address, Port: item.Port, State: item.State}}
}

func effectiveEndpointCount(item tools.PortProcess) int { return len(portEndpoints(item)) }

func countPortEndpoints(items []tools.PortProcess) int {
	count := 0
	for _, item := range items {
		count += effectiveEndpointCount(item)
	}
	return count
}

func portProtocolAndState(item tools.PortProcess) string {
	protocol := item.Protocol
	state := item.State
	if len(item.Endpoints) > 0 {
		if protocol == "" {
			protocol = item.Endpoints[0].Protocol
		}
		if state == "" {
			state = item.Endpoints[0].State
		}
	}
	return firstNonEmpty(protocol, "未知协议") + " · " + firstNonEmpty(state, "未知状态")
}

func portPrimaryEndpoint(item tools.PortProcess) string {
	endpoints := portEndpoints(item)
	if len(endpoints) == 0 {
		return "无端点"
	}
	endpoint := endpoints[0]
	return fmt.Sprintf("%s:%d", endpoint.Address, endpoint.Port)
}

func portStatusLabel(status string) string {
	switch status {
	case "EXITED":
		return "进程已结束"
	case "PORT_REOCCUPIED":
		return "端口再次被占用"
	case "TIMED_OUT":
		return "等待超时"
	case "STILL_RUNNING":
		return "进程仍在运行"
	case "NOT_OWNED":
		return "进程已不占用端口"
	case "MISSING_IDENTITY":
		return "身份无法确认"
	case "IDENTITY_CHANGED":
		return "进程身份已变化"
	case "SYSTEM_PROCESS":
		return "系统进程"
	case "CURRENT_APPLICATION":
		return "当前应用进程"
	case "CONFIRMATION_REQUIRED":
		return "需要确认"
	case "FAILED":
		return "操作失败"
	case "UNKNOWN":
		return "结果待确认"
	default:
		return status
	}
}

func portStatusColors(status string, p palette) (style.Color, style.Color) {
	if status == "EXITED" {
		return p.greenBg, p.green
	}
	return p.amberBg, p.amber
}
