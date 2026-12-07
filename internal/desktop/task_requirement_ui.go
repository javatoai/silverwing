package desktop

import (
	"reflect"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) requirementDetails(p palette) {
	changed := s.desktopState().changes
	type requirementOwner struct {
		taskID, url string
		generation  uint64
	}
	ui.DynamicOn(func() requirementOwner {
		changed.Get()
		task := s.taskUnit.currentTask()
		return requirementOwner{task.id, task.requirementURL, s.requirementUnit.state.requirementReaderGeneration}
	}, func(requirementOwner) {
		s.mountTaskRequirementDetails(p)
	})
}

func (s *app) mountTaskRequirementDetails(p palette) {
	t := s.taskUnit.currentTask()
	reader := s.requirementReader(t.id, t.requirementURL)
	changed := s.desktopState().changes
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Padding(16), style.Gap(10), style.Background(p.surface)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center)).Children(func() {
			title := func() string {
				changed.Get()
				return s.taskRequirementDetailTitle(s.taskUnit.taskByID(t.id))
			}
			ui.Text(title).Style(style.FontSize(14), style.TextColor(p.text), style.FontWeight(400), style.Grow(1), style.MinWidth(0), style.Wrap(true)).Tooltip(title)
			if t.requirementURL != "" {
				s.renderRequirementReaderActions(p, reader, func(menu *overflowMenuBuilder) {
					menu.Item("refresh-requirement", s.requirementRefreshLabel(t.requirementURL)).Icon("refresh").Disabled(s.requirementRefreshing(t.requirementURL)).
						OnChoose(func() { s.startRequirementRefresh(t.requirementURL) })
				})
			} else {
				action("task-requirement-link", "plus", "关联需求", p, false).Disabled(func() bool {
					changed.Get()
					return s.busy || s.backend == nil
				}).OnClick(func() { s.openTaskRequirementForm(t); s.refreshDesktop() })
			}
		})
		participants := ui.NewMemoFunc(func() requirementMetadata {
			changed.Get()
			return s.taskRequirementMetadataFor(t).Metadata
		}, func(a, b requirementMetadata) bool { return reflect.DeepEqual(a, b) })
		ui.Dynamic(func() {
			participants.Get()
			s.renderTaskRequirementParticipants(p, t)
		})
		if t.requirementURL != "" {
			s.renderTaskRequirementLinkRow(p, t, "copy-task-requirement-url", true)
		}
		ui.Divider()
		s.renderRequirementContent(p, t.id, t.requirementURL)
	})
}

func (s *app) taskRequirementDetailTitle(item task) string {
	if strings.TrimSpace(item.requirementURL) == "" {
		return "需求详情"
	}
	state := s.taskRequirementMetadataFor(item)
	if state.Metadata.Title != nil {
		if title := strings.TrimSpace(*state.Metadata.Title); title != "" {
			return title
		}
	}
	if requirement, ok := s.requirementForURL(item.requirementURL); ok {
		if title := strings.TrimSpace(requirement.Title); title != "" {
			return title
		}
		if title := strings.TrimSpace(requirement.WorkItem.Title); title != "" {
			return title
		}
	}
	if title := strings.TrimSpace(item.requirementTitle); title != "" {
		return title
	}
	switch state.Status {
	case requirementMetadataLoading:
		return "获取需求信息中"
	case requirementMetadataFailed, requirementMetadataLoaded:
		return "未获取需求名称"
	}
	return "需求详情"
}
