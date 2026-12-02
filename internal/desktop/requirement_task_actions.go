package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func (s *app) renderRequirementTaskActions(c *ui.Context, p palette, item application.Requirement) {
	var linked []int
	if strings.TrimSpace(item.URL) != "" {
		for index, candidate := range s.taskUnit.state.tasks {
			if candidate.id != "" && sameRequirementReaderLink(candidate.requirementURL, item.URL) {
				linked = append(linked, index)
			}
		}
	}
	createLabel, createIcon := "创建任务", "plus"
	needsRoot := s.profileNeedsTaskRoot()
	createDisabled := needsRoot && (s.busy || s.backend == nil || s.settingsUnit.state.settingsPickerBusy)
	if needsRoot {
		createLabel, createIcon = "选择任务目录", "folder"
	}
	createTask := func() { s.openTaskCreateForm("基于需求创建任务", item.Title, item.URL) }
	appendCreateAction := func(menu *ui.Menu) {
		if menu.Item(createLabel).ID("create-task").IconSVG(icons[createIcon]).Disabled(createDisabled).Chosen() {
			createTask()
		}
	}
	switch len(linked) {
	case 0:
		if primaryActionButton(c, "create-task-from-requirement", createIcon, createLabel, p, createDisabled).Clicked() {
			createTask()
		}
	case 1:
		ui.Row(c).Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
			if primaryActionButton(c, "open-associated-task", "folder", "打开任务", p, false).Clicked() {
				s.openRequirementTask(linked[0])
			}
			iconButton(c, "requirement-task-menu", "more", "更多任务操作", p).Menu(appendCreateAction)
		})
	default:
		text := fmt.Sprintf("关联任务 · %d", len(linked))
		primaryActionButton(c, "open-associated-tasks-menu", "chevron", text, p, false).Menu(func(menu *ui.Menu) {
			for _, index := range linked {
				candidate := s.taskUnit.state.tasks[index]
				name := firstNonEmpty(candidate.title, candidate.id)
				image := "tasks"
				if candidate.archived {
					name += " · 已归档"
					image = "archive"
				}
				if menu.Item(name).ID(taskNavigationKey(candidate)).IconSVG(icons[image]).Chosen() {
					s.openRequirementTask(index)
					return
				}
			}
			menu.Separator()
			appendCreateAction(menu)
		})
	}
}

func (s *app) openRequirementTask(index int) {
	if !s.selectTaskIndex(index) {
		return
	}
	target := s.taskUnit.currentTask()
	s.page = "tasks"
	if target.archived {
		s.page = "archive"
	}
	s.initialGenbuRoute = false
	s.revealTaskInIndex(target)
}
