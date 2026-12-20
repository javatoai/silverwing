package desktop

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestTaskRequirementCandidateChecksAccountBeforeComboboxCommitsURL(t *testing.T) {
	for _, keyboard := range []bool{false, true} {
		name := "pointer"
		if keyboard {
			name = "keyboard"
		}
		t.Run(name, func(t *testing.T) {
			s := newApp(requirementBatchTestBackend{}, Options{CapturePath: "isolated-link-picker"})
			item := task{id: "unlinked", path: `D:\tasks\unlinked`}
			s.taskUnit.replaceTasks([]task{item}, 1)
			s.page = "tasks"
			identity := s.ensureRequirementIdentityJobs()
			identity.confirmed, identity.identity = true, "first-account"
			s.openTaskRequirementForm(item)
			if !s.dialogOpen || s.form.taskScope == nil {
				t.Fatal("association form did not open")
			}
			candidate := requirementCandidateChoice{
				identity: s.currentRequirementListIdentity(),
				url:      "https://project.feishu.cn/fixture/userstory/detail/101",
			}
			draft, value, rejected := ui.NewSignal(""), "", false
			tester := ui.NewTester(func() {
				ui.Column().Style(style.Padding(20)).Children(func() {
					combo := ui.ComboboxBase(draft).HighlightFirstOnType()
					combo.Input.Label("需求链接").Style(style.Width(280))
					s.bindTaskRequirementCandidateInput(combo, draft, func() { value = draft.Peek() })
					combo.Popup(func(panel ui.Element) {
						s.taskRequirementCandidateOption(combo, draft, &value, candidate, func() bool {
							return s.dialogOpen && s.taskMenuScopeCurrent(*s.form.taskScope)
						}, func() { rejected = true }).Label("查询费用").Children(func() { ui.Text("查询费用") })
					})
				})
			}, 400, 300)
			if err := tester.Focus("需求链接"); err != nil {
				t.Fatal(err)
			}
			tester.Type("费用")
			if !tester.HasText("查询费用") || value != "费用" {
				t.Fatal("search did not open the candidate list")
			}
			choose := func() {
				t.Helper()
				if keyboard {
					tester.Key(0, ui.KeyDown)
					if !tester.Checked("查询费用") || !tester.Focused("需求链接") {
						t.Fatal("Down did not highlight the candidate while keeping the input focused")
					}
					tester.Key(0, ui.KeyEnter)
				} else if err := tester.Click("查询费用"); err != nil {
					t.Fatal(err)
				}
			}
			identity.identity = "other-account"
			choose()
			if !rejected || value != "费用" || draft.Peek() != "费用" || s.form.requirementCandidate != nil {
				t.Fatalf("stale candidate guard: rejected=%t value=%q draft=%q candidate=%v", rejected, value, draft.Peek(), s.form.requirementCandidate)
			}
			s.submitTaskRequirementForm(s.form, map[string]any{"requirementLink": value})
			if !s.dialogOpen || s.form.fields[0].error == "" {
				t.Fatal("invalid link was submitted after rejecting the candidate")
			}

			identity.identity = "first-account"
			tester.Key(ui.Cmd, ui.KeyA)
			tester.Type("查询")
			choose()
			if value != candidate.url || draft.Peek() != candidate.url || s.form.requirementCandidate == nil {
				t.Fatal("current account cannot choose a valid candidate")
			}
			identity.identity = "other-account"
			s.submitTaskRequirementForm(s.form, map[string]any{"requirementLink": value})
			if !s.dialogOpen || s.form.fields[0].error != "Meegle 账号或项目已变化，请重新选择需求。" {
				t.Fatal("submit accepted a candidate chosen before the account changed")
			}
			tester.Key(ui.Cmd, ui.KeyA)
			pasted := "https://project.feishu.cn/fixture/userstory/detail/102"
			tester.Type(pasted)
			if value != pasted || s.form.requirementCandidate != nil {
				t.Fatal("manual link input retained the old candidate binding")
			}
		})
	}
}
