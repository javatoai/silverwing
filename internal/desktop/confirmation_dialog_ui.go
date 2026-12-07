package desktop

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type confirmationDialogButton struct {
	label   string
	primary bool
}

type confirmationDialogField struct {
	Label, Value string
}

type confirmationDialogState struct {
	Title        string
	Message      string
	Detail       string
	Summary      []confirmationDialogField
	Notices      []string
	FoldDetail   bool
	DetailOpen   bool
	Current      func() bool
	Buttons      []confirmationDialogButton
	DefaultIndex int
	CancelIndex  int
	OwnerKey     string
	Result       func(int)
	Open         bool
}

func (s *app) showConfirmationDialog(title, message, detail string, buttons []confirmationDialogButton, defaultIndex, cancelIndex int, result func(int)) bool {
	if s == nil || s.settingsUnit.state.settingsPickerBusy || s.win == nil || len(buttons) == 0 ||
		defaultIndex < 0 || defaultIndex >= len(buttons) || cancelIndex < 0 || cancelIndex >= len(buttons) {
		return false
	}
	s.settingsUnit.state.settingsPickerBusy = true
	s.confirmationDialog = &confirmationDialogState{
		Title:        title,
		Message:      message,
		Detail:       detail,
		Buttons:      append([]confirmationDialogButton(nil), buttons...),
		DefaultIndex: defaultIndex,
		CancelIndex:  cancelIndex,
		OwnerKey:     s.confirmationOwnerKey(),
		Result:       result,
		Open:         true,
	}
	s.win.Update(s.publishConfirmationDialog)
	return true
}

func (s *app) confirmationOwnerKey() string {
	if s == nil {
		return ""
	}
	t := s.taskUnit.currentTask()
	return strings.Join([]string{
		s.page,
		strconv.Itoa(s.tab),
		t.id,
		t.path,
		t.createdAt,
		s.materialsUnit.state.documentPath,
		s.settingsUnit.state.settingsPage,
		s.settingsUnit.state.settingsTab,
		fmt.Sprintf("%p", s.workspaceUnit.state.serviceEditor),
	}, "\x00")
}

func (s *app) publishConfirmationDialog() {
	if s.confirmationDialogView != nil {
		s.confirmationDialogView.Set(s.confirmationDialog)
	}
}

func (s *app) syncConfirmationDialogOwner() {
	state := s.confirmationDialog
	if state != nil && (state.OwnerKey != s.confirmationOwnerKey() || state.Current != nil && !state.Current()) {
		s.finishConfirmationDialog(state, state.CancelIndex)
	}
}

func (s *app) renderConfirmationDialog(p palette) {
	windowSize := ui.Current().Size()
	if s.confirmationDialogView == nil {
		s.confirmationDialogView = ui.NewSignal(s.confirmationDialog)
	}
	ui.DynamicOn(s.confirmationDialogView.Get, func(state *confirmationDialogState) {
		if state == nil {
			return
		}
		open := ui.NewSignal(true)
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(style.RGBA(0, 0, 0, .38)))
			panelHeight := func() float32 { return max(1, min(560, windowSize.Get().Height-32)) }
			panel.Key("confirmation-dialog").Style(
				style.Width(func() style.Length { return style.Px(max(1, min(500, windowSize.Get().Width-32))) }),
				style.MaxHeight(func() style.Length { return style.Px(panelHeight()) }),
				style.Padding(20), style.Gap(14), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16),
			)
			label(state.Title, 18, p.text).Style(style.FontWeight(600), style.Wrap(true), style.NoShrink(true))
			ui.ScrollView().Style(style.Width(style.Fill), style.MinHeight(0),
				style.MaxHeight(func() style.Length { return style.Px(max(1, panelHeight()-180)) }),
			).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(10)).Children(func() {
					renderConfirmationDetails(state, p)
				})
			})
			ui.Row().Style(style.Gap(8), style.Justify(style.End), style.NoShrink(true),
				style.When(func() bool { return windowSize.Get().Width < 460 }, style.Direction(style.Vertical), style.Align(style.Stretch)),
			).Children(func() {
				for index, button := range state.Buttons {
					confirmationDialogButtonUI(fmt.Sprintf("confirmation-button-%d", index), button, index == state.DefaultIndex, p).
						OnClick(func() { s.finishConfirmationDialog(state, index) })
				}
			})
		})
		ui.Watch(open.Get, func(value, _ bool) {
			if !value {
				s.finishConfirmationDialog(state, state.CancelIndex)
			}
		})
	})
}

func renderConfirmationDetails(state *confirmationDialogState, p palette) {
	if state.Message != "" {
		label(state.Message, 13, p.text).Style(style.Wrap(true))
	}
	for _, field := range state.Summary {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(10), style.Align(style.Start)).Children(func() {
			label(field.Label, 12, p.muted).Style(style.Width(48), style.NoShrink(true))
			label(field.Value, 12, p.text).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true)).Selectable()
		})
	}
	for _, notice := range state.Notices {
		label(notice, 12, p.text).Style(style.Wrap(true))
	}
	if state.Detail == "" {
		return
	}
	detailStyle := style.Of(style.Width(style.Fill), style.MinWidth(0), style.Padding(10), style.Radius(8), style.Background(p.soft))
	displayDetail := func() {
		label(state.Detail, 11, p.muted).Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true)).Selectable()
	}
	if !state.FoldDetail {
		ui.Box().Style(detailStyle).Children(displayDetail)
		return
	}
	open := ui.NewSignal(state.DetailOpen)
	details := ui.CollapsibleBase(open)
	details.Trigger.Key("confirmation-details").Label("详细信息").Style(
		style.AlignSelf(style.Start), style.Height(28), style.Padding(0, 4), style.Gap(6), style.Align(style.Center),
	).Children(func() {
		ui.Show(open, func() { icon("chevron", 13, p.muted) }, func() { icon("chevron-right", 13, p.muted) })
		label("详细信息", 12, p.text).Style(style.NoWrap(true))
	})
	details.Panel(func(panel ui.Element) {
		panel.Style(detailStyle)
		displayDetail()
	})
}

func confirmationDialogButtonUI(key string, button confirmationDialogButton, autoFocus bool, p palette) ui.Element {
	element := ui.ButtonBase().Key(key).Label(button.label).Style(
		style.Direction(style.Horizontal), style.Height(34), style.Padding(0, 16), style.Radius(18), style.Align(style.Center),
	)
	if autoFocus {
		element.AutoFocus()
	}
	foreground := p.text
	if button.primary {
		foreground = style.Hex("#FFFFFF")
		element.Style(style.Background(p.blue), style.Hover(style.Background(style.Hex("#285CD3"))))
	} else {
		element.Style(style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Hover(style.Background(p.soft)))
	}
	element.Style(style.FocusVisible(style.BorderWidth(2), style.BorderColor(p.blue))).Children(func() {
		label(button.label, 13, foreground).Style(style.NoWrap(true))
	})
	return element
}

func (s *app) finishConfirmationDialog(state *confirmationDialogState, index int) {
	if s == nil || state == nil || s.confirmationDialog != state {
		return
	}
	if index != state.CancelIndex && state.Current != nil && !state.Current() {
		index = state.CancelIndex
	}
	state.Open = false
	result := state.Result
	s.confirmationDialog = nil
	s.settingsUnit.state.settingsPickerBusy = false
	s.publishConfirmationDialog()
	if result != nil && index >= 0 && index < len(state.Buttons) {
		result(index)
	}
}

// cancelConfirmationDialog drops a pending confirmation during window close
// without running a destructive or external-write continuation.
func (s *app) cancelConfirmationDialog() {
	if s == nil || s.confirmationDialog == nil {
		return
	}
	state := s.confirmationDialog
	state.Open = false
	s.confirmationDialog = nil
	s.settingsUnit.state.settingsPickerBusy = false
	s.publishConfirmationDialog()
}
