package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	taskListPaneMinWidth   = float32(108)
	taskDetailPaneMinWidth = float32(600)
	taskListResizeWidth    = float32(8)
)

type taskListPaneLayout struct {
	width float32
}

func (s *app) taskListPaneSplit(p palette, first, second func()) {
	shell := s.desktopState()
	preferred := shell.listWidth
	layout := s.taskListPaneLayout()
	pane := ui.Box().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0))
	available := pane.Size()
	shown := ui.NewMemo(func() float32 {
		width := available.Get().Width
		if width <= 0 {
			return preferred.Get()
		}
		return clampTaskListPaneWidth(preferred.Get(), width)
	})
	ui.Watch(shown.Get, func(width, _ float32) {
		layout.width = width
		shell.shownListWidth.Set(width)
	})
	ui.Watch(preferred.Get, func(width, _ float32) {
		if s.listWidth != width {
			s.listWidth = width
			s.observeDesktopPreferences()
		}
	})

	pane.Children(func() {
		// Keep the existing idle divider visible behind the native drag target.
		ui.Box().Style(
			style.Position(style.Absolute),
			style.Left(func() style.Length { return style.Px(shown.Get() + (taskListResizeWidth-2)/2) }),
			style.Top(16), style.Bottom(16), style.Width(2), style.Background(p.line),
		).PassThrough(true)
		ui.Split(preferred, first, second).
			Limits(ui.SplitLimits{FirstMin: taskListPaneMinWidth, SecondMin: taskDetailPaneMinWidth}).
			Gap(taskListResizeWidth).
			Key("task-list-split").
			Style(style.Width(style.Fill), style.Height(style.Fill))
	})
}

func (s *app) taskListPaneLayout() *taskListPaneLayout {
	if s.taskListLayout.width == 0 {
		s.taskListLayout.width = s.listWidth
	}
	return &s.taskListLayout
}

func clampTaskListPaneWidth(preferredWidth, availableWidth float32) float32 {
	maximum := max(taskListPaneMinWidth,
		availableWidth-taskListResizeWidth-taskDetailPaneMinWidth)
	return max(taskListPaneMinWidth, min(preferredWidth, maximum))
}
