package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestLocalSkillBrowserNameSearch(t *testing.T) {
	const field = "搜索 Skill 名称"
	const noMatches = "没有匹配的 Skill。"
	const remove = "备份并卸载当前 Skill"
	for _, layout := range []struct {
		width float32
		dark  bool
	}{{1200, false}, {480, true}} {
		t.Run(fmt.Sprintf("%.0f-dark-%t", layout.width, layout.dark), func(t *testing.T) {
			s := newApp(nil, Options{Page: "settings"})
			s.settingsUnit.state.settingsPage = "skill-local"
			state := s.ensureSkillsBrowser()
			state.catalogLoaded = true
			state.skills = []map[string]any{
				{"directoryName": "card-config-mapping", "name": "Card-Config-Mapping", "description": "仅在说明中的关键词"},
				{"directoryName": "code-review", "name": "Code.Review"},
				{"directoryName": "skill-directory-only", "name": "CodeXReview"},
				{"directoryName": "code-notes", "name": "Code*Notes"},
			}
			state.selectedDirectory, state.selectedSkillName = "card-config-mapping", "Card-Config-Mapping"
			state.selectedPath = "SKILL.md"
			state.files = []map[string]any{{"relativePath": "SKILL.md", "markdown": true}}
			tester := ui.NewTester(func() {
				p := setTheme(layout.dark)
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					s.renderSkillsBrowserPanes(p, state)
				})
			}, layout.width, 490)

			checkMatches := func(want ...string) {
				t.Helper()
				var got []string
				for _, skill := range state.skills {
					name := mapString(skill, "name")
					if row, ok := tester.AccessByRole(ui.RoleButton, name); ok && !row.Offscreen {
						got = append(got, name)
					}
				}
				if !slices.Equal(got, want) || !tester.HasExactText(strconv.Itoa(len(want))) {
					t.Fatalf("visible matches = %q, want %q; rendered texts %q", got, want, tester.Texts())
				}
			}
			typeQuery := func(query string) {
				t.Helper()
				navigationClick(t, tester, field)
				tester.Key(ui.Cmd, ui.KeyA)
				tester.Type(query)
			}

			checkMatches("Card-Config-Mapping", "Code.Review", "CodeXReview", "Code*Notes")
			if search, found := tester.AccessByRole(ui.RoleTextField, field); !found || !search.Search || search.Offscreen {
				t.Fatalf("installed list search is missing or inaccessible: %+v", search)
			}
			typeQuery("  cOdE  ")
			checkMatches("Code.Review", "CodeXReview", "Code*Notes")
			captureDesktopTestFrame(t, tester, fmt.Sprintf("local-skill-search-%.0f", layout.width))
			if state.selectedDirectory != "card-config-mapping" || state.selectedPath != "SKILL.md" {
				t.Fatal("filtering changed the open Skill document")
			}
			navigationClick(t, tester, "更多本机 Skill 操作")
			if tester.HasText(remove) {
				t.Fatal("the list offers to uninstall a Skill hidden by search")
			}
			tester.Key(0, ui.KeyEscape)

			typeQuery(".")
			checkMatches("Code.Review")
			typeQuery("*")
			checkMatches("Code*Notes")
			for _, query := range []string{"skill-directory-only", "仅在说明中的关键词"} {
				typeQuery(query)
				checkMatches()
				if !tester.HasExactText(noMatches) {
					t.Fatal("the empty result state is missing")
				}
			}
			navigationClick(t, tester, "Clear")
			checkMatches("Card-Config-Mapping", "Code.Review", "CodeXReview", "Code*Notes")
			if !tester.Focused(field) || state.searchText != "" || tester.HasText(noMatches) {
				t.Fatal("clearing search did not restore the list and input focus")
			}
			typeQuery("  cOdE.re  ")
			checkMatches("Code.Review")
			navigationClick(t, tester, "Code.Review")
			if state.selectedDirectory != "code-review" {
				t.Fatal("clicking a filtered row did not select the matching Skill")
			}
			if layout.width < skillsBrowserCompactWidth {
				navigationClick(t, tester, "Skills")
				checkMatches("Code.Review")
			}
		})
	}
}
