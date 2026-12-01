package desktop

import (
	"fmt"

	"silverwing-go/internal/production"

	"github.com/egoist/mygo/ui"
)

// Below this window width the release detail needs the space of the second list.
const productionDualListMinWidth = 1240

func (s *app) renderProductionServiceNavigation(c *ui.Context, p palette, state *productionUIState) {
	now := c.Now()
	active, nextExpiry := state.activeProductionServices(now)
	if !nextExpiry.IsZero() {
		c.After(nextExpiry.Sub(now))
	}
	activeTitle := fmt.Sprintf("发布中 · %d", len(active))
	nameCounts := make(map[string]int, len(state.choices))
	for _, service := range state.choices {
		nameCounts[service.Name]++
	}
	width, _ := c.Size()
	wide := width >= productionDualListMinWidth
	ui.Column(c.Key("production-service-sidebar")).Width(220).Shrink(0).MinHeight(0).Gap(8).Children(func() {
		if wide {
			productionListHeading(c, p, "全部服务")
		} else {
			renderProductionServiceTabs(c, p, &state.serviceListTab, activeTitle)
			if state.serviceListTab == 1 {
				s.renderActiveProductionList(c, p, state, active, nameCounts)
				return
			}
		}
		query := s.input("production-service-query", "")
		ui.TextInput(c.Key("production-service-query"), query).FillWidth().Height(36).Placeholder("搜索服务").Label("搜索生产发布服务")
		ui.Scroll(c.Key("production-all-services")).Grow(1).MinHeight(0).Gap(4).Children(func() {
			for _, service := range state.choices {
				if service.matches(*query) {
					s.renderProductionServiceRow(c, p, state, service, nameCounts[service.Name], "")
				}
			}
		})
	})
	if wide {
		ui.Box(c).Width(1).Background(p.line)
		ui.Column(c.Key("production-active-sidebar")).Width(180).Shrink(0).MinHeight(0).Gap(8).Children(func() {
			productionListHeading(c, p, activeTitle)
			s.renderActiveProductionList(c, p, state, active, nameCounts)
		})
	}
}

func productionListHeading(c *ui.Context, p palette, title string) {
	label(c, title, 13, p.muted).FontWeight(600).Padding(4, 8).NoWrap()
}

func renderProductionServiceTabs(c *ui.Context, p palette, selected *int, activeTitle string) {
	tabs := ui.TabsBase(c.Key("production-service-tabs"), selected, 2)
	tabs.List.FillWidth().Height(32).Gap(4).Label("生产发布服务列表").Children(func() {
		for i, name := range []string{"全部服务", activeTitle} {
			tab := tabs.Tab(i).Height(32).Padding(0, 10).Radius(8).Label(name)
			if i == *selected {
				tab.Background(p.selected)
			} else if tab.Hovered() {
				tab.Background(p.soft)
			}
			tab.Children(func() { label(c, name, 12, p.text).FontWeight(600).NoWrap() })
		}
	})
}

func (s *app) renderActiveProductionList(c *ui.Context, p palette, state *productionUIState, entries []productionActiveService, nameCounts map[string]int) {
	if len(entries) == 0 {
		message := "暂无发布中的服务"
		if len(state.batches) == 0 && state.entryRead != nil {
			message = "正在读取发布批次…"
		} else if state.entryError != "" {
			message = "读取发布批次失败"
		}
		label(c, message, 12, p.muted).Padding(6, 8).Wrap()
		return
	}
	ui.Scroll(c.Key("production-active-services")).Grow(1).MinHeight(0).Gap(4).Children(func() {
		for _, entry := range entries {
			s.renderProductionServiceRow(c, p, state, entry.Choice, nameCounts[entry.Choice.Name], entry.Phase)
		}
	})
}

func (s *app) renderProductionServiceRow(c *ui.Context, p palette, state *productionUIState, service productionServiceChoice, nameCount int, phase string) {
	key := productionKey(production.Selection{ServiceID: service.ID})
	name := service.Name
	if nameCount > 1 {
		name += " · " + firstNonEmpty(service.RepositoryName, service.ID)
	}
	rowID, rowLabel := "production-service-"+key, name
	height := float32(44)
	if phase != "" {
		rowID, rowLabel = "production-active-"+key, "查看发布中服务 "+name
		if phase == productionPhaseInProgress {
			phase = ""
		} else {
			height = 50
		}
	}
	identity := service.Name + "\n" + service.RepositoryName + "\n" + service.MasterBranch + "\n" + service.RepositoryPath
	row := ui.ButtonBase(c.Key(rowID)).Column().AlignItems(ui.Start).Justify(ui.Center).Gap(2).
		FillWidth().Height(height).Shrink(0).Padding(0, 10).Radius(10).FocusRing(true).Label(rowLabel).Description(phase).Tooltip(identity)
	if state.selected == key {
		row.Background(p.selected)
	} else if row.Hovered() {
		row.Background(p.soft)
	}
	row.Children(func() {
		label(c, name, 13, p.text).FontWeight(550).FillWidth().MinWidth(0).SingleLine()
		if phase != "" {
			label(c, phase, 11, p.muted).NoWrap()
		}
	})
	if row.Clicked() {
		state.selected = key
		s.observeProductionBuildNavigation()
		s.inspectProductionOnSelection(state.views[key])
	}
}
