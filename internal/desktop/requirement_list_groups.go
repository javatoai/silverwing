package desktop

import (
	"fmt"
	"slices"
	"strings"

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
	const (
		story = iota
		technical
		bug
		task
		other
		end
	)
	groups := [...]requirementListGroup{
		story:     {key: "story", title: "Story"},
		technical: {key: "technical", title: "Technical"},
		bug:       {key: "bug", title: "Bug"},
		task:      {key: "task", title: "Task"},
		other:     {key: "other", title: "Other"},
		end:       {key: "end", title: "End"},
	}
	for _, item := range items {
		if taskIndexStatusGroup(item.Status) == taskIndexGroupComplete {
			groups[end].items = append(groups[end].items, item)
			continue
		}
		index := other
		switch strings.ToLower(strings.TrimSpace(item.Type)) {
		case "userstory":
			index = story
		case "technical":
			index = technical
		case "bug":
			index = bug
		case "othertask":
			index = task
		}
		groups[index].items = append(groups[index].items, item)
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
	ui.Row().Key("requirement-group-"+group.Peek().key).Style(s.Width(s.Fill), s.Height(22), s.Padding(0, 2), s.Gap(8), s.Align(s.Center)).Children(func() {
		requirementText(func() string { g := group.Get(); return fmt.Sprintf("%s · %d", g.title, len(g.items)) }, 11, p.muted).Style(s.FontWeight(600), s.SingleLine(true))
		ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(1), s.Background(p.line))
	})
}
