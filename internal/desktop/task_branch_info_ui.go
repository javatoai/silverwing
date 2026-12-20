package desktop

import (
	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type taskBranchInfoState struct {
	TaskID, TaskPath, TaskCreatedAt string
	Open                            bool
}

type taskBranchInfoCopyOption struct {
	Key, Label, Text, Message string
}

func (s *app) taskBranchInfoCopyOptions(t task) []taskBranchInfoCopyOption {
	manifest := domain.TaskManifest{RequirementLink: t.requirementURL}
	for _, item := range t.workspaces {
		manifest.Services = append(manifest.Services, domain.ServiceWorkspace{ServiceName: item.Name, Branch: s.workspaceDisplayBranch(item, item.Branch)})
	}
	return []taskBranchInfoCopyOption{
		{Key: "services", Label: "服务名称", Text: workspace.FormatTaskServices(manifest, false), Message: "已复制"},
		{Key: "branches", Label: "服务与分支", Text: workspace.FormatTaskBranchInfo(manifest, false), Message: "已复制"},
	}
}

func taskBranchInfoMatches(state *taskBranchInfoState, t task, page string, tab int) bool {
	return state != nil && state.Open && (page == "tasks" || page == "archive") && tab == 0 &&
		t.id == state.TaskID && t.path == state.TaskPath && t.createdAt == state.TaskCreatedAt
}

func (s *app) openTaskBranchInfo(t task) {
	if t.id == "" {
		return
	}
	s.taskUnit.state.taskBranchInfo = &taskBranchInfoState{TaskID: t.id, TaskPath: t.path, TaskCreatedAt: t.createdAt, Open: true}
	s.refreshDesktop()
}

func (s *app) renderTaskBranchInfoDialog(p palette) {
	c := ui.Current()
	state := s.taskUnit.state.taskBranchInfo
	t := s.taskUnit.currentTask()
	if !taskBranchInfoMatches(state, t, s.page, s.tab) {
		s.taskUnit.state.taskBranchInfo = nil
		return
	}

	size := c.Size()
	changed := s.desktopState().changes
	open := ui.NewSignal(true)
	current := func() bool {
		return s.taskUnit.state.taskBranchInfo == state && taskBranchInfoMatches(state, s.taskUnit.currentTask(), s.page, s.tab)
	}
	options := ui.NewMemoFunc(func() []taskBranchInfoCopyOption {
		changed.Get()
		return s.taskBranchInfoCopyOptions(s.taskUnit.currentTask())
	}, slices.Equal)

	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
		panel.Key("task-branch-info-dialog").Style(
			style.Width(func() style.Length { return style.Px(min(1040, max(1, size.Get().Width-32))) }),
			style.Height(func() style.Length { return style.Px(min(440, max(1, size.Get().Height-32))) }),
			style.Padding(20), style.Gap(12), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16),
		)
		label("分支信息", 17, p.text).Style(style.FontWeight(600), style.NoShrink(true))
		ui.Row().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Gap(12), style.Align(style.Stretch)).Children(func() {
			for index, option := range options.Peek() {
				ui.Column().Key("task-branch-info-cell-"+option.Key).Style(
					style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Padding(10), style.Gap(6),
					style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(10),
				).Label("分支信息区域 · " + option.Key).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
						label(option.Label, 11, p.text).Style(style.FontWeight(600), style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(option.Label)
						iconButton("copy", "copy", "复制"+option.Label, p).OnClick(func() {
							if current() {
								latest := options.Peek()[index]
								s.copyTextToClipboard(c, latest.Text, latest.Message)
							}
						})
					})
					ui.ScrollView().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Label("分支信息预览 · " + option.Key).Children(func() {
						ui.Text(func() string { return options.Get()[index].Text }).
							Style(style.FontSize(12), style.TextColor(p.text), style.Width(style.Fill), style.MinWidth(0), style.Wrap(true)).Selectable()
					})
				})
			}
		})
		ui.Row().Style(style.NoShrink(true), style.Justify(style.End)).Children(func() {
			action("task-branch-info-close", "close", "关闭", p, false).OnClick(func() { open.Set(false) })
		})
	})
	ui.Watch(func() bool { changed.Get(); return current() }, func(valid, _ bool) {
		if !valid {
			open.Set(false)
		}
	})
	ui.Watch(open.Get, func(value, _ bool) {
		if value || s.taskUnit.state.taskBranchInfo != state {
			return
		}
		state.Open = false
		s.taskUnit.state.taskBranchInfo = nil
		s.refreshDesktop()
	})
}
