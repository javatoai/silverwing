package desktop

import (
	"fmt"
	"time"

	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Below this window width the release detail needs the space of the second list.
const productionDualListMinWidth = 1240

func (s *app) renderProductionServiceNavigation(p palette, state *productionUIState) {
	c := ui.Current()
	presentation := s.productionPresentationState()
	wide := func() bool { return c.Size().Get().Width >= productionDualListMinWidth }
	active := ui.NewMemoFunc(func() []productionActiveService {
		presentation.changed.Get()
		entries, _ := state.activeProductionServices(c.Now())
		return entries
	}, nil)
	activeTitle := func() string { return fmt.Sprintf("发布中 · %d", len(active.Get())) }
	ui.Watch(func() time.Time {
		presentation.changed.Get()
		_, expires := state.activeProductionServices(c.Now())
		return expires
	}, func(expires, _ time.Time) {
		if !expires.IsZero() {
			cancel := c.After(expires.Sub(c.Now()), s.publishProductionPresentation)
			ui.OnCleanup(cancel)
		}
	})
	ui.Watch(presentation.query.Get, func(query, _ string) {
		*s.input("production-service-query", "") = query
	})
	ui.Watch(presentation.tab.Get, func(tab, _ int) {
		state.serviceListTab = tab
	})

	ui.Column().Key("production-service-sidebar").Style(style.Width(220), style.NoShrink(true), style.MinHeight(0), style.Gap(8)).Children(func() {
		ui.Show(wide, func() {
			productionListHeading(p, "全部服务")
		}, func() {
			renderProductionServiceTabs(p, presentation.tab, activeTitle)
		})
		ui.Show(func() bool { return wide() || presentation.tab.Get() == 0 }, func() {
			ui.TextInput(presentation.query).Placeholder("搜索服务").Key("production-service-query").
				Style(style.Width(style.Fill), style.Height(36)).Label("搜索生产发布服务")
			ui.ScrollView().Key("production-all-services").Style(style.Grow(1), style.MinHeight(0), style.Gap(4)).Children(func() {
				ui.For(func() []productionServiceRow {
					presentation.changed.Get()
					query := presentation.query.Get()
					counts := productionServiceNameCounts(state.choices)
					rows := make([]productionServiceRow, 0, len(state.choices))
					for _, choice := range state.choices {
						if choice.matches(query) {
							rows = append(rows, productionServiceRow{Choice: choice, NameCount: counts[choice.Name]})
						}
					}
					return rows
				}, productionServiceRow.key, func(row productionServiceRow) {
					s.renderProductionServiceRow(p, state, row.Choice, row.NameCount, row.Phase)
				})
			})
			ui.Box().Style(style.Width(style.Fill), style.Height(1), style.NoShrink(true), style.Background(p.line))
			ui.Row().Style(style.Width(style.Fill), style.NoShrink(true)).Children(func() {
				ui.Dynamic(func() {
					presentation.changed.Get()
					s.renderProductionHistoryClear(p, state)
				})
			})
		}, func() {
			s.renderActiveProductionList(p, state, active.Get)
		})
	})
	ui.Show(wide, func() {
		ui.Box().Style(style.Width(1), style.Background(p.line))
		ui.Column().Key("production-active-sidebar").Style(style.Width(180), style.NoShrink(true), style.MinHeight(0), style.Gap(8)).Children(func() {
			ui.Text(activeTitle).Style(style.FontSize(13), style.TextColor(p.muted), style.FontWeight(600), style.Padding(4, 8), style.NoWrap(true))
			s.renderActiveProductionList(p, state, active.Get)
		})
	})
}

type productionServiceRow struct {
	Choice    productionServiceChoice
	NameCount int
	Phase     string
}

func (row productionServiceRow) key() string { return row.Choice.ID }

func productionServiceNameCounts(choices []productionServiceChoice) map[string]int {
	counts := make(map[string]int, len(choices))
	for _, choice := range choices {
		counts[choice.Name]++
	}
	return counts
}

func productionListHeading(p palette, title string) {
	label(title, 13, p.muted).Style(style.FontWeight(600), style.Padding(4, 8), style.NoWrap(true))
}

func renderProductionServiceTabs(p palette, selected *ui.Signal[int], activeTitle func() string) {
	tabs := ui.TabsBase(selected)
	tabs.List.Key("production-service-tabs").Style(style.Width(style.Fill), style.Height(32), style.Gap(4)).
		Label("生产发布服务列表").Children(func() {
		for _, name := range []func() string{func() string { return "全部服务" }, activeTitle} {
			tabs.Tab().Label(name).Style(style.Height(32), style.Padding(0, 10), style.Radius(8),
				style.Hover(style.Background(p.soft)), style.Checked(style.Background(p.selected))).
				Children(func() {
					ui.Text(name).Style(style.FontSize(12), style.TextColor(p.text), style.FontWeight(600), style.NoWrap(true))
				})
		}
	})
}

func (s *app) renderActiveProductionList(p palette, state *productionUIState, entries func() []productionActiveService) {
	presentation := s.productionPresentationState()
	ui.Show(func() bool { return len(entries()) == 0 }, func() {
		ui.Text(func() string {
			presentation.changed.Get()
			switch {
			case len(state.batches) == 0 && state.entryRead != nil:
				return "正在读取发布批次…"
			case state.entryError != "":
				return "读取发布批次失败"
			default:
				return "暂无发布中的服务"
			}
		}).Style(style.FontSize(12), style.TextColor(p.muted), style.Padding(6, 8), style.Wrap(true))
	}, func() {
		ui.ScrollView().Key("production-active-services").Style(style.Grow(1), style.MinHeight(0), style.Gap(4)).Children(func() {
			ui.For(func() []productionServiceRow {
				presentation.changed.Get()
				records := entries()
				counts := productionServiceNameCounts(state.choices)
				rows := make([]productionServiceRow, 0, len(records))
				for _, entry := range records {
					rows = append(rows, productionServiceRow{Choice: entry.Choice, NameCount: counts[entry.Choice.Name], Phase: entry.Phase})
				}
				return rows
			}, productionServiceRow.key, func(row productionServiceRow) {
				s.renderProductionServiceRow(p, state, row.Choice, row.NameCount, row.Phase)
			})
		})
	})
}

func (s *app) renderProductionServiceRow(p palette, state *productionUIState, service productionServiceChoice, nameCount int, phase string) {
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
	row := ui.ButtonBase().Key(rowID).Style(style.Direction(style.Vertical), style.Align(style.Start), style.Justify(style.Center), style.Gap(2), style.Width(style.Fill), style.Height(height), style.NoShrink(true), style.Padding(0, 10), style.Radius(10)).FocusRing(true).Label(rowLabel).Description(phase).Tooltip(identity)
	presentation := s.productionPresentationState()
	row.Style(style.Background(func() style.Color {
		presentation.changed.Get()
		if state.selected == key {
			return p.selected
		}
		return style.Transparent
	}), style.Hover(style.Background(p.soft)))
	row.Children(func() {
		label(name, 13, p.text).Style(style.FontWeight(550), style.Width(style.Fill), style.MinWidth(0), style.SingleLine(true))
		if phase != "" {
			label(phase, 11, p.muted).Style(style.NoWrap(true))
		}
	})
	row.OnClick(s.productionAction(func() {
		state.selected = key
		s.observeProductionBuildNavigation()
		s.inspectProductionOnSelection(state.views[key])
	}))
}
