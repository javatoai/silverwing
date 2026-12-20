package desktop

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/domain"
)

type requirementRoleBadge struct {
	role, summary, fullText string
}

func requirementPeopleNames(people []domain.RequirementPerson) []string {
	names := make([]string, 0, len(people))
	for _, person := range people {
		name := strings.TrimSpace(person.Name)
		if name == "" && person.Email != nil {
			name = strings.TrimSpace(*person.Email)
		}
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func requirementRoleBadges(developers, testers, products []domain.RequirementPerson) []requirementRoleBadge {
	var badges []requirementRoleBadge
	for _, role := range []struct {
		name   string
		people []domain.RequirementPerson
	}{{"研发", developers}, {"测试", testers}, {"产品", products}} {
		if summary := requirementPeopleSummary(role.name, role.people); summary != "" {
			badges = append(badges, requirementRoleBadge{role.name, summary, role.name + "：" + strings.Join(requirementPeopleNames(role.people), "、")})
		}
	}
	return badges
}

// Both requirement headers share the existing task-detail badge presentation.
// Roles wrap as units; a single long badge stays within the reading column.
func renderRequirementRoleBadges(p palette, developers, testers, products []domain.RequirementPerson) {
	badges := requirementRoleBadges(developers, testers, products)
	if len(badges) == 0 {
		return
	}
	ui.Row().Key("requirement-role-badges").Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6), s.Wrap(true)).Children(func() {
		for _, badge := range badges {
			ui.Box().Key(badge.role).Style(s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Padding(3, 7), s.Radius(6), s.Background(p.soft)).
				Tooltip(badge.fullText).Children(func() {
				label(badge.summary, 11, p.muted).Description(badge.fullText).Style(s.MinWidth(0), s.SingleLine(true))
			})
		}
	})
}
