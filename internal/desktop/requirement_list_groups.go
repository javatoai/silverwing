package desktop

import (
	"fmt"
	"strings"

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
			visible = append(visible, group)
		}
	}
	return visible
}

func requirementGroupHeader(c *ui.Context, p palette, group requirementListGroup) {
	ui.Row(c.Key("requirement-group-"+group.key)).FillWidth().Height(22).Padding(0, 2).Gap(8).AlignItems(ui.Center).Children(func() {
		label(c, fmt.Sprintf("%s · %d", group.title, len(group.items)), 11, p.muted).FontWeight(600).SingleLine()
		ui.Box(c).Grow(1).MinWidth(0).Height(1).Background(p.line)
	})
}
