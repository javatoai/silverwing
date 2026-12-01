package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/domain"
)

func (s *app) renderTaskCreationWorkspacePreview(c *ui.Context, p palette, state *taskCreationState) {
	selections := taskCreationWorkspaceSelections(state)
	if len(selections) == 0 {
		return
	}
	total := 0
	for _, selection := range selections {
		total += len(selection.Modules)
	}
	ui.Column(c.Key("task-create-workspace-preview")).FillWidth().MinWidth(0).Shrink(0).
		Padding(8, 10).Gap(5).Background(p.soft).Border(1, p.line).Radius(9).Label("待创建工作区").Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			label(c, "待创建工作区", 12, p.text).FontWeight(600).Grow(1).MinWidth(0).SingleLine()
			label(c, fmt.Sprintf("%d 个工作区", total), 10, p.muted).Shrink(0).SingleLine()
		})
		for _, selection := range selections {
			service, _ := state.config.Service(selection.ServiceID)
			name := taskServiceDisplayName(s, service)
			ui.Column(c.Key("task-create-workspace-preview-"+selection.ServiceID)).FillWidth().MinWidth(0).
				Padding(5, 7).Gap(2).Background(p.surface).Border(1, p.line).Radius(7).Children(func() {
				label(c, name, 11, p.text).FontWeight(600).FillWidth().SingleLine().Tooltip(name)
				for _, module := range selection.Modules {
					strategy, branch := "Worktree", module.TargetBranch
					if module.Strategy == domain.WorkspaceIndependentClone {
						strategy, branch = "独立克隆", module.BaseRef
					}
					moduleLabel := firstNonEmpty(module.Name, module.ID) + " · " + strategy
					branch = firstNonEmpty(branch, "待填写分支")
					locate := ui.ButtonBase(c.Key(module.ID)).Row().FillWidth().MinWidth(0).MinHeight(24).
						Padding(2, 4).Gap(8).AlignItems(ui.Center).Radius(5).FocusRing(true).
						Label("定位模块：" + name + " · " + firstNonEmpty(module.Name, module.ID)).
						Disabled(state.pendingPreflight)
					if locate.Hovered() {
						locate.Background(p.soft)
					}
					locate.Children(func() {
						label(c, moduleLabel, 11, p.text).Grow(1).MinWidth(0).SingleLine().Tooltip(moduleLabel)
						label(c, branch, 10, p.muted).Grow(1).MinWidth(0).SingleLine().Tooltip(branch)
						icon(c, "chevron-right", 12, p.muted)
					})
					if locate.Clicked() {
						s.focusTaskCreationWorkspaceModule(state, selection.ServiceID, module.ID)
						c.Invalidate()
					}
				}
			})
		}
	})
}
