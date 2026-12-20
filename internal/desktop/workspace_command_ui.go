package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/process"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const workspaceCommandMaxLogLines = 20_000

type workspaceCommandStatus string

const (
	workspaceCommandRunning   workspaceCommandStatus = "RUNNING"
	workspaceCommandSucceeded workspaceCommandStatus = "SUCCEEDED"
	workspaceCommandFailed    workspaceCommandStatus = "FAILED"
	workspaceCommandCancelled workspaceCommandStatus = "CANCELLED"
)

type workspaceCommandOutputLine struct {
	Stream string
	Text   string
}

// workspaceCommandUIState binds command output to the exact task, workspace,
// command and invocation that produced it. The callback token is sent through
// Action.Payload so stale output cannot leak into a later selection.
type workspaceCommandUIState struct {
	Token                string
	Home                 string
	TaskID               string
	TaskPath             string
	TaskCreatedAt        string
	TaskGroupID          string
	Workspace            application.Workspace
	WorkspaceFingerprint string
	Command              domain.WorkspaceCommandConfig
	Status               workspaceCommandStatus
	StartedAt            time.Time
	Duration             time.Duration
	ExitCode             int
	HasExitCode          bool
	Error                string
	Lines                []workspaceCommandOutputLine
	LineStart            int
	Truncated            bool
	StreamObserved       bool
	StopRequested        bool
	Open                 bool
	Scroll               *ui.ScrollState
	nextLogRow           uint64
	dialogView           *workspaceCommandDialogView
}

func (s *app) renderWorkspaceCommandActions(p palette, t task, w application.Workspace) {
	commands := s.workspaceCommandsFor(t, w)
	if len(commands) == 0 {
		return
	}
	changes := s.desktopState().changes
	disabled := func() bool {
		_ = changes.Get()
		return s.workspaceCommandBusy() || !workspaceCommandHealthy(w)
	}
	iconGroup(p, func() {
		for _, command := range commands {
			name := firstNonEmpty(strings.TrimSpace(command.Name), command.ID)
			tooltip := name + " · " + workspaceCommandDisplay(command)
			iconName := workspaceCommandIcon(command.IconKey)
			button := ui.ButtonBase().Key("workspace-command-"+w.ServiceID+"-"+w.ModuleID+"-"+command.ID).
				Label(tooltip).Tooltip(tooltip).Disabled(disabled).Style(
				style.Width(34), style.Height(34), style.Radius(20), style.Align(style.Center), style.Justify(style.Center),
				style.Hover(style.Background(p.soft)), style.Disabled(style.Background(style.Transparent)),
				style.FocusVisible(style.BorderWidth(1), style.BorderColor(p.blue)),
			)
			button.Children(func() {
				ui.Icon(icons[iconName]).Style(style.Width(18), style.Height(18), style.NoShrink(true), style.TextColor(func() style.Color {
					if disabled() {
						return p.muted
					}
					return p.text
				}))
			})
			button.OnClick(func() { s.beginWorkspaceCommand(t, w, command) })
		}
	})
}

func (s *app) workspaceCommandsFor(t task, w application.Workspace) []domain.WorkspaceCommandConfig {
	if !workspaceCommandHealthy(w) {
		return nil
	}
	config, err := s.readCurrentAppConfig()
	if err != nil {
		return nil
	}
	service, err := config.Service(w.ServiceID)
	if err != nil {
		return nil
	}
	for _, module := range service.Modules {
		if module.ID != w.ModuleID {
			continue
		}
		commands := make([]domain.WorkspaceCommandConfig, 0, len(module.CustomCommands))
		for _, command := range module.CustomCommands {
			if command.Enabled {
				command.Arguments = slices.Clone(command.Arguments)
				commands = append(commands, command)
			}
		}
		return commands
	}
	return nil
}

func workspaceCommandHealthy(w application.Workspace) bool {
	return strings.EqualFold(w.State, string(domain.WorkspaceReady)) ||
		strings.EqualFold(w.State, string(domain.WorkspaceReadyWithWarnings))
}

func (s *app) beginWorkspaceCommand(t task, w application.Workspace, command domain.WorkspaceCommandConfig) {
	defer s.refreshDesktop()
	if s.backend == nil {
		s.lastError = "桌面后端不可用，无法执行快捷命令"
		return
	}
	if s.workspaceCommandBusy() || !workspaceCommandHealthy(w) || !command.Enabled || strings.TrimSpace(command.ID) == "" {
		return
	}
	configured := false
	for _, candidate := range s.workspaceCommandsFor(t, w) {
		if candidate.ID == command.ID && candidate.Enabled {
			command = candidate
			configured = true
			break
		}
	}
	if !configured {
		return
	}

	token := newDesktopEditorID("workspace-command")
	fingerprint := workspaceCommandFingerprint(t, w)
	state := &workspaceCommandUIState{
		Token:                token,
		Home:                 s.snapshot.Home,
		TaskID:               t.id,
		TaskPath:             filepath.Clean(t.path),
		TaskCreatedAt:        t.createdAt,
		TaskGroupID:          t.groupID,
		Workspace:            w,
		WorkspaceFingerprint: fingerprint,
		Command:              command,
		Status:               workspaceCommandRunning,
		StartedAt:            time.Now(),
		Lines:                []workspaceCommandOutputLine{},
		Open:                 true,
	}
	if !s.workspaceCommandIdentityCurrent(state) {
		return
	}
	s.workspaceUnit.state.workspaceCommand = state
	s.act("workspace.command", t.id, w.ServiceID, w.ModuleID, w.Path, "", map[string]any{
		"commandId":            command.ID,
		"commandToken":         token,
		"taskPath":             filepath.Clean(t.path),
		"taskCreatedAt":        t.createdAt,
		"taskGroupId":          t.groupID,
		"workspaceId":          w.ID,
		"workspacePath":        filepath.Clean(w.Path),
		"workspaceBranch":      w.Branch,
		"workspaceFingerprint": fingerprint,
	})
}

func workspaceCommandFingerprint(t task, w application.Workspace) string {
	value := struct {
		TaskID    string
		TaskPath  string
		CreatedAt string
		GroupID   string
		Workspace application.Workspace
	}{
		TaskID: t.id, TaskPath: filepath.Clean(t.path), CreatedAt: t.createdAt,
		GroupID: t.groupID, Workspace: w,
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (s *app) workspaceCommandActionRelevant(action application.Action) bool {
	state := s.workspaceUnit.state.workspaceCommand
	if state == nil || state.Status != workspaceCommandRunning || !workspaceCommandActionMatchesState(action, state) {
		return false
	}
	if !s.workspaceCommandIdentityCurrent(state) {
		s.invalidateWorkspaceCommand(state)
		return false
	}
	return true
}

// Matches only captured command identity. Ordinary actions separately require
// RUNNING; the cleanup completion path may also own a stopped CANCELLED state.
func workspaceCommandActionMatchesState(action application.Action, state *workspaceCommandUIState) bool {
	if state == nil || action.Kind != "workspace.command" || payloadString(action.Payload, "commandToken") != state.Token ||
		payloadString(action.Payload, "commandId") != state.Command.ID ||
		action.TaskID != state.TaskID || action.ServiceID != state.Workspace.ServiceID || action.ModuleID != state.Workspace.ModuleID ||
		!sameWorkspaceCommandPath(action.Path, state.Workspace.Path) ||
		!sameWorkspaceCommandPath(payloadString(action.Payload, "taskPath"), state.TaskPath) ||
		payloadString(action.Payload, "taskCreatedAt") != state.TaskCreatedAt ||
		payloadString(action.Payload, "taskGroupId") != state.TaskGroupID ||
		payloadString(action.Payload, "workspaceId") != state.Workspace.ID ||
		!sameWorkspaceCommandPath(payloadString(action.Payload, "workspacePath"), state.Workspace.Path) ||
		payloadString(action.Payload, "workspaceBranch") != state.Workspace.Branch ||
		payloadString(action.Payload, "workspaceFingerprint") != state.WorkspaceFingerprint {
		return false
	}

	return true
}

func (s *app) workspaceCommandIdentityCurrent(state *workspaceCommandUIState) bool {
	if state == nil {
		return false
	}
	if s.snapshot.Home != state.Home {
		return false
	}
	current := s.taskUnit.currentTask()
	if current.id != state.TaskID || current.createdAt != state.TaskCreatedAt || current.groupID != state.TaskGroupID ||
		!sameWorkspaceCommandPath(current.path, state.TaskPath) {
		return false
	}
	for _, workspace := range current.workspaces {
		if workspace.ID == state.Workspace.ID && workspace.ServiceID == state.Workspace.ServiceID &&
			workspace.ModuleID == state.Workspace.ModuleID && sameWorkspaceCommandPath(workspace.Path, state.Workspace.Path) &&
			workspaceCommandFingerprint(current, workspace) == state.WorkspaceFingerprint {
			return true
		}
	}
	return false
}

func (s *app) invalidateWorkspaceCommand(state *workspaceCommandUIState) {
	if state == nil || s.workspaceUnit.state.workspaceCommand != state {
		return
	}
	if state.Status == workspaceCommandRunning {
		state.StopRequested = true
		state.Status = workspaceCommandCancelled
		state.Duration = time.Since(state.StartedAt)
		s.cancelWorkspaceCommandJob(state.Token)
	}
	s.workspaceUnit.state.workspaceCommand = nil
	s.refreshDesktop()
}

func sameWorkspaceCommandPath(left, right string) bool {
	left, right = filepath.Clean(strings.TrimSpace(left)), filepath.Clean(strings.TrimSpace(right))
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

func (s *app) workspaceCommandStream(action application.Action) func(process.StreamEvent) {
	win := s.win
	action = cloneWorkspaceCommandAction(action)
	return func(event process.StreamEvent) {
		if win == nil || win.IsDestroyed() {
			return
		}
		win.Update(func() {
			if !s.workspaceCommandActionRelevant(action) || s.workspaceUnit.state.workspaceCommand == nil {
				return
			}
			state := s.workspaceUnit.state.workspaceCommand
			if state.Status != workspaceCommandRunning {
				return
			}
			appendWorkspaceCommandEvent(state, event.Stream, event.Text)
			state.queueWorkspaceCommandLog()
		})
	}
}

func cloneWorkspaceCommandAction(action application.Action) application.Action {
	payload := make(map[string]any, len(action.Payload))
	for key, value := range action.Payload {
		payload[key] = value
	}
	action.Payload = payload
	return action
}

func appendWorkspaceCommandLine(state *workspaceCommandUIState, line workspaceCommandOutputLine) {
	state.nextLogRow++
	if len(state.Lines) < workspaceCommandMaxLogLines {
		state.Lines = append(state.Lines, line)
		return
	}
	state.Lines[state.LineStart] = line
	state.LineStart = (state.LineStart + 1) % len(state.Lines)
	state.Truncated = true
}

func appendWorkspaceCommandEvent(state *workspaceCommandUIState, stream, line string) {
	if state == nil {
		return
	}
	stream = workspaceCommandStreamName(stream)
	state.StreamObserved = true
	appendWorkspaceCommandLine(state, workspaceCommandOutputLine{Stream: stream, Text: line})
}

func appendWorkspaceCommandText(state *workspaceCommandUIState, stream, text string) {
	if state == nil || text == "" {
		return
	}
	stream = workspaceCommandStreamName(stream)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for _, line := range lines {
		appendWorkspaceCommandLine(state, workspaceCommandOutputLine{Stream: stream, Text: strings.TrimSuffix(line, "\r")})
	}
}

func workspaceCommandStreamName(stream string) string {
	if strings.EqualFold(strings.TrimSpace(stream), "STDERR") {
		return "STDERR"
	}
	return "STDOUT"
}

func (s *app) applyWorkspaceCommandResult(action application.Action, result application.ActionResult) {
	if !s.workspaceCommandActionRelevant(action) || s.workspaceUnit.state.workspaceCommand == nil {
		return
	}
	state := s.workspaceUnit.state.workspaceCommand
	defer state.publishWorkspaceCommandDialog()
	commandResult, err := workspaceCommandResult(result.Data)
	if err != nil {
		state.Status = workspaceCommandFailed
		state.Error = "读取命令结果失败：" + err.Error()
		state.Duration = time.Since(state.StartedAt)
		state.StopRequested = false
		return
	}
	if !state.StreamObserved {
		appendWorkspaceCommandText(state, "STDOUT", commandResult.Stdout)
		appendWorkspaceCommandText(state, "STDERR", commandResult.Stderr)
	}
	state.StopRequested = false
	state.ExitCode, state.HasExitCode = commandResult.ExitCode, true
	state.Duration = time.Since(state.StartedAt)
	if commandResult.ExitCode == 0 {
		state.Status = workspaceCommandSucceeded
		state.Error = ""
	} else {
		state.Status = workspaceCommandFailed
		state.Error = firstWorkspaceCommandLine(commandResult.Stderr)
		if state.Error == "" {
			state.Error = fmt.Sprintf("命令退出码：%d", commandResult.ExitCode)
		}
	}
}

func workspaceCommandResult(data any) (domain.CommandResult, error) {
	if value, ok := data.(domain.CommandResult); ok {
		return value, nil
	}
	if value, ok := data.(*domain.CommandResult); ok && value != nil {
		return *value, nil
	}
	if data == nil {
		return domain.CommandResult{}, errors.New("后端未返回命令退出码和输出")
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return domain.CommandResult{}, err
	}
	var result domain.CommandResult
	if err := json.Unmarshal(encoded, &result); err != nil {
		return domain.CommandResult{}, err
	}
	return result, nil
}

func firstWorkspaceCommandLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

func (s *app) applyWorkspaceCommandFailure(action application.Action, err error) {
	if !s.workspaceCommandActionRelevant(action) || s.workspaceUnit.state.workspaceCommand == nil {
		return
	}
	state := s.workspaceUnit.state.workspaceCommand
	finishWorkspaceCommandFailure(state, err)
	state.publishWorkspaceCommandDialog()
}

func finishWorkspaceCommandFailure(state *workspaceCommandUIState, err error) {
	if state == nil {
		return
	}
	state.Duration = time.Since(state.StartedAt)
	state.StopRequested = false
	if !process.IsCleanupFailure(err) && errors.Is(err, context.Canceled) {
		state.Status = workspaceCommandCancelled
		state.Error = ""
		return
	}
	state.Status = workspaceCommandFailed
	if err != nil {
		state.Error = err.Error()
	} else {
		state.Error = "快捷命令执行失败"
	}
}

func (s *app) requestWorkspaceCommandStop() {
	state := s.workspaceUnit.state.workspaceCommand
	if state == nil || state.Status != workspaceCommandRunning || state.StopRequested {
		return
	}
	state.StopRequested = true
	state.Status = workspaceCommandCancelled
	state.Duration = time.Since(state.StartedAt)
	s.cancelWorkspaceCommandJob(state.Token)
	state.publishWorkspaceCommandDialog()
	s.refreshDesktop()
}

func (s *app) clearWorkspaceCommandSelection() {
	state := s.workspaceUnit.state.workspaceCommand
	if state != nil && state.Status == workspaceCommandRunning {
		state.StopRequested = true
		state.Status = workspaceCommandCancelled
		state.Duration = time.Since(state.StartedAt)
	}
	if state != nil {
		s.cancelWorkspaceCommandJob(state.Token)
	}
	s.workspaceUnit.state.workspaceCommand = nil
	s.refreshDesktop()
}

type workspaceCommandDialogStatus struct {
	status              workspaceCommandStatus
	label, summary, err string
	stopping, truncated bool
}

type workspaceCommandLogRow struct {
	id   uint64
	line workspaceCommandOutputLine
}

type workspaceCommandDialogView struct {
	context         *ui.Context
	status          *ui.Signal[workspaceCommandDialogStatus]
	rows            *ui.Signal[[]workspaceCommandLogRow]
	publishedRow    uint64
	cancelLogUpdate func()
}

func (state *workspaceCommandUIState) dialogStatus() workspaceCommandDialogStatus {
	summary := "耗时：执行中"
	if state.Status != workspaceCommandRunning {
		summary = "耗时：" + formatWorkspaceCommandDuration(state.Duration)
	}
	if state.HasExitCode {
		summary += fmt.Sprintf(" · 退出码：%d", state.ExitCode)
	}
	return workspaceCommandDialogStatus{
		status: state.Status, label: workspaceCommandStatusLabel(state), summary: summary, err: state.Error,
		stopping: state.StopRequested, truncated: state.Truncated,
	}
}

func (state *workspaceCommandUIState) logRows() []workspaceCommandLogRow {
	count := len(state.Lines)
	rows := make([]workspaceCommandLogRow, count)
	first := state.nextLogRow - uint64(count)
	for index := range rows {
		rows[index] = workspaceCommandLogRow{first + uint64(index), state.Lines[(state.LineStart+index)%count]}
	}
	return rows
}

// Lines arrive independently of the visible dialog. Coalesce their display
// updates while leaving the command's output buffer and copy order intact.
func (state *workspaceCommandUIState) queueWorkspaceCommandLog() {
	view := state.dialogView
	if view == nil || view.cancelLogUpdate != nil {
		return
	}
	view.cancelLogUpdate = view.context.After(25*time.Millisecond, func() {
		view.cancelLogUpdate = nil
		if state.dialogView == view {
			state.publishWorkspaceCommandDialog()
		}
	})
}

func (state *workspaceCommandUIState) publishWorkspaceCommandDialog() {
	view := state.dialogView
	if view == nil {
		return
	}
	if view.cancelLogUpdate != nil {
		view.cancelLogUpdate()
		view.cancelLogUpdate = nil
	}
	view.status.Set(state.dialogStatus())
	if view.publishedRow != state.nextLogRow {
		view.publishedRow = state.nextLogRow
		view.rows.Set(state.logRows())
	}
}

func (s *app) renderWorkspaceCommandDialog(p palette) {
	state := s.workspaceUnit.state.workspaceCommand
	if state == nil || !state.Open {
		return
	}
	c := ui.Current()
	if state.Scroll == nil {
		state.Scroll = ui.NewScrollState()
	}
	view := &workspaceCommandDialogView{
		context: c, status: ui.NewSignal(state.dialogStatus()),
		rows: ui.NewSignalFunc(state.logRows(), nil), publishedRow: state.nextLogRow,
	}
	state.dialogView = view
	ui.OnCleanup(func() {
		if state.dialogView == view {
			state.dialogView = nil
		}
		if view.cancelLogUpdate != nil {
			view.cancelLogUpdate()
		}
	})

	open := ui.NewSignal(true)
	closeDialog := func() {
		if s.workspaceUnit.state.workspaceCommand != state || state.Status == workspaceCommandRunning {
			return
		}
		state.Open = false
		s.workspaceUnit.state.workspaceCommand = nil
		open.Set(false)
		s.refreshDesktop()
	}
	size := c.Size()
	errorColor := style.LightDark(workspaceCommandErrorColor(false), workspaceCommandErrorColor(true))
	ui.DialogBaseDismiss(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, .34)))
		panel.Key("workspace-command-dialog").Style(
			style.Width(func() style.Length {
				width := size.Get().Width
				return style.Px(min(max(360, min(820, width*.78)), max(1, width-24)))
			}),
			style.MaxHeight(func() style.Length {
				height := size.Get().Height
				return style.Px(min(max(320, min(700, height*.82)), max(1, height-24)))
			}),
			style.Padding(18), style.Gap(10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(20),
		)
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			icon(workspaceCommandIcon(state.Command.IconKey), 18, p.blue)
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				label("执行快捷命令", 17, p.text).Style(style.FontWeight(600))
				workspaceName, _ := s.workspaceNames(state.TaskGroupID, state.Workspace)
				label(workspaceName+" · "+state.Command.Name, 11, p.muted).Style(style.SingleLine(true)).Tooltip(state.Workspace.Path)
			})
			ui.Text(func() string { return view.status.Get().label }).Style(style.FontSize(11), style.TextColor(func() style.Color {
				switch view.status.Get().status {
				case workspaceCommandSucceeded:
					return p.green
				case workspaceCommandFailed:
					return errorColor
				case workspaceCommandCancelled:
					return p.muted
				default:
					return p.blue
				}
			}))
		})
		ui.Divider()
		label(workspaceCommandDisplay(state.Command), 11, p.text).Style(style.Font("Consolas, monospace"), style.Wrap(true)).Selectable()
		directory := workspaceCommandDirectory(state)
		label("工作目录："+directory, 10, p.muted).Style(style.Wrap(true)).Selectable()
		renderWorkspaceCommandLog(p, state, view, errorColor)
		ui.Show(func() bool { return view.status.Get().truncated }, func() {
			label(fmt.Sprintf("日志过长，仅保留最近 %s 行。", formatWorkspaceCommandCount(workspaceCommandMaxLogLines)), 10, p.amber).Style(style.Wrap(true))
		})
		s.renderWorkspaceCommandDialogActions(p, state, view, c, closeDialog)
		ui.Show(func() bool { return view.status.Get().err != "" }, func() {
			ui.Text(func() string { return "结果：" + view.status.Get().err }).Style(style.FontSize(10), style.TextColor(errorColor), style.Wrap(true)).Selectable()
		})
	}, closeDialog)
}

func renderWorkspaceCommandLog(p palette, state *workspaceCommandUIState, view *workspaceCommandDialogView, errorColor style.Color) {
	logStyle := style.Of(style.Grow(1), style.Width(style.Fill), style.MinHeight(150), style.Padding(9),
		style.Gap(3), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9))
	ui.Show(func() bool { return len(view.rows.Get()) == 0 }, func() {
		ui.Column().Key("workspace-command-empty-output").Style(logStyle).Children(func() {
			ui.Text(func() string {
				return workspaceCommandEmptyLogMessage(view.status.Get().status == workspaceCommandRunning)
			}).
				Style(style.FontSize(11), style.TextColor(p.muted), style.Padding(4))
		})
	}, func() {
		list := ui.List(view.rows, func(row workspaceCommandLogRow) uint64 { return row.id }, func(row workspaceCommandLogRow, _ ui.ListRow) {
			color := p.muted
			if row.line.Stream == "STDERR" {
				color = errorColor
			}
			line := row.line.Text
			if line == "" {
				line = " "
			}
			label(line, 11, color).
				Style(style.Width(style.Fill), style.Font("Consolas, monospace"), style.LineHeight(1.4), style.Wrap(true)).Selectable()
		}).EstimatedRowHeight(16).FollowEnd()
		if ui.Untrack(func() bool { return state.Scroll.Y()+.5 < state.Scroll.MaxY() }) {
			list.HoldPlace()
		}
		list.Key("workspace-command-output").Label("命令输出").TrackScroll(state.Scroll).Style(logStyle)
	})
}

func (s *app) renderWorkspaceCommandDialogActions(p palette, state *workspaceCommandUIState, view *workspaceCommandDialogView, c *ui.Context, closeDialog func()) {
	buttonStyle := style.Of(style.Height(32), style.Padding(0, 11), style.Radius(8), style.BorderWidth(1), style.BorderColor(p.line),
		style.Background(p.surface), style.Hover(style.Background(p.side)), style.FocusVisible(style.BorderColor(p.blue)))
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Text(func() string { return view.status.Get().summary }).Style(style.FontSize(10), style.TextColor(p.muted), style.Grow(1))
		ui.Show(func() bool { return view.status.Get().status == workspaceCommandFailed }, func() {
			ui.ButtonBase().Key("workspace-command-copy-failure").Label("复制失败上下文").Style(buttonStyle).
				OnClick(func() {
					if s.workspaceUnit.state.workspaceCommand == state && state.Status == workspaceCommandFailed {
						s.copyTextToClipboard(c, workspaceFailureContextText(state), "已复制失败上下文，分享前请核对内容")
					}
				}).Children(func() { label("复制失败上下文", 11, p.text) })
		})
		copyButton := ui.ButtonBase().Key("workspace-command-copy").Label("复制输出").Style(buttonStyle).
			Disabled(func() bool { return len(view.rows.Get()) == 0 })
		copyButton.Children(func() { label("复制输出", 11, p.text) })
		copyButton.OnClick(func() {
			if s.workspaceUnit.state.workspaceCommand == state && len(state.Lines) != 0 {
				s.copyTextToClipboard(c, workspaceCommandOutputCopyText(state.Lines, state.LineStart), "命令输出已复制")
			}
		})
		ui.Show(func() bool { return view.status.Get().status == workspaceCommandRunning }, func() {
			stop := ui.ButtonBase().Key("workspace-command-stop").Label("停止执行").Style(buttonStyle).
				Disabled(func() bool { return view.status.Get().stopping })
			stop.Children(func() {
				ui.Text(func() string {
					if view.status.Get().stopping {
						return "正在停止…"
					}
					return "停止执行"
				}).Style(style.FontSize(11), style.TextColor(func() style.Color {
					if view.status.Get().stopping {
						return p.muted
					}
					return p.text
				}))
			})
			stop.OnClick(func() {
				if s.workspaceUnit.state.workspaceCommand == state {
					s.requestWorkspaceCommandStop()
				}
			})
		}, func() {
			action("workspace-command-close", "close", "关闭", p, true).OnClick(closeDialog)
		})
	})
}

func workspaceCommandStatusLabel(state *workspaceCommandUIState) string {
	if state == nil {
		return ""
	}
	switch state.Status {
	case workspaceCommandRunning:
		if state.StopRequested {
			return "正在停止"
		}
		return "执行中"
	case workspaceCommandSucceeded:
		return "执行成功"
	case workspaceCommandCancelled:
		return "已取消"
	default:
		return "执行失败"
	}
}

func workspaceCommandErrorColor(dark bool) style.Color {
	if dark {
		return style.Hex("#F2B8B5")
	}
	return style.Hex("#B3261E")
}

func workspaceCommandIcon(key string) string {
	switch key {
	case "play", "maven-deploy":
		return "launch"
	case "terminal":
		return "terminal"
	case "package", "maven-install":
		return "file"
	case "upload":
		return "cloud"
	case "refresh", "maven-clean":
		return "refresh"
	case "code":
		return "code"
	case "database":
		return "repo"
	case "settings":
		return "settings"
	case "build", "maven":
		return "tools"
	default:
		return "launch"
	}
}

func workspaceCommandDisplay(command domain.WorkspaceCommandConfig) string {
	parts := append([]string{command.Executable}, command.Arguments...)
	for i, part := range parts {
		if part == "" || strings.ContainsAny(part, " \t\r\n\"'") {
			parts[i] = `"` + strings.ReplaceAll(strings.ReplaceAll(part, `\`, `\\`), `"`, `\"`) + `"`
		}
	}
	return strings.Join(parts, " ")
}

func workspaceCommandOutputCopyText(lines []workspaceCommandOutputLine, start int) string {
	values := make([]string, len(lines))
	for index := range lines {
		line := lines[(start+index)%len(lines)]
		values[index] = line.Text
	}
	return strings.Join(values, "\n")
}

func workspaceCommandEmptyLogMessage(running bool) string {
	if running {
		return "正在等待命令输出…"
	}
	return "命令没有输出。"
}

func formatWorkspaceCommandDuration(duration time.Duration) string {
	if duration < time.Second {
		return fmt.Sprintf("%dms", duration.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", duration.Seconds())
}

func formatWorkspaceCommandCount(count int) string {
	if count >= 1000 {
		return fmt.Sprintf("%d,%03d", count/1000, count%1000)
	}
	return fmt.Sprint(count)
}
