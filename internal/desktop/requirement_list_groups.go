package desktop

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

type requirementListGroup struct {
	key, title string
	items      []application.Requirement
}

// Project groups without reordering the source list: selection and refresh
// snapshots keep their original indices and work-item identities.
func groupRequirementList(items []application.Requirement) []requirementListGroup {
	var groups [len(taskIndexGroupTitles)]requirementListGroup
	for _, item := range items {
		status := taskIndexStatusGroup(item.Status)
		group := &groups[status]
		if group.key == "" {
			group.key = fmt.Sprintf("status-%d", status)
			group.title = taskIndexGroupTitles[status]
		}
		group.items = append(group.items, item)
	}
	visible := make([]requirementListGroup, 0, len(groups))
	for _, group := range groups {
		if len(group.items) > 0 {
			slices.SortStableFunc(group.items, func(a, b application.Requirement) int {
				return requirementListPriorityRank(a.Title) - requirementListPriorityRank(b.Title)
			})
			visible = append(visible, group)
		}
	}
	return visible
}

func requirementListPriorityRank(title string) int {
	prefix, _ := splitRequirementCardTitle(title)
	switch requirementCardPriority(prefix) {
	case "P1":
		return 1
	case "P2":
		return 2
	case "P3":
		return 3
	default:
		return 4
	}
}

func requirementGroupHeader(p palette, group *ui.Store[requirementListGroup]) {
	listGroupHeading(p, "requirement-group-"+group.Peek().key, func() string {
		g := group.Get()
		return fmt.Sprintf("%s · %d", g.title, len(g.items))
	})
}

const listGroupHeadingHeight = 22

func listGroupHeading(p palette, key string, title func() string) {
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Height(listGroupHeadingHeight), s.Padding(0, 2), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(title).Style(s.FontSize(11), s.TextColor(p.muted), s.FontWeight(600), s.SingleLine(true))
		ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(1), s.Background(p.line))
	})
}
