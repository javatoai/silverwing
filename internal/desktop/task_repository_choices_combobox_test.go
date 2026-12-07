package desktop

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/workspace"
)

func TestTaskRepositoryPickerSingleRemoteShortInput(t *testing.T) {
	s, tester := taskCreationCompactFixture(t, 1100, false, 1)
	draft := s.taskUnit.state.taskCreation.moduleData["service"]["api"]
	picker := &draft.repositoryPicker
	picker.remotes = []string{"primary"}
	picker.branches["primary"] = []string{"primary/main", "primary/feature/option"}
	picker.branchesLoaded["primary"], picker.branchesLoadedAt["primary"] = true, time.Now()
	tester.Publish()
	tester.Frame()

	const input = "基础分支引用选择器"
	if combo, found := tester.AccessByRole(ui.RoleComboBox, input); !found || combo.Value != "main" {
		t.Fatalf("single-remote input did not show a short branch: %+v", combo)
	}
	if _, found := tester.Find("基础远程选择器"); found || draft.BaseRemote != "primary" || draft.BaseRef != "primary/main" {
		t.Fatalf("sole remote was not selected automatically: remote=%q ref=%q", draft.BaseRemote, draft.BaseRef)
	}

	compactCreationEdit(t, tester, input, "feature/op")
	if !tester.HasText("feature/option") || tester.HasText("primary/feature/option") || tester.HasText("primary/main") {
		t.Fatal("filter did not show the matching short branch choice")
	}
	tester.Key(0, ui.KeyEnter)
	if draft.BaseRef != "primary/feature/option" || draft.BaseRemote != "primary" {
		t.Fatalf("qualified choice was not kept in the draft: remote=%q ref=%q", draft.BaseRemote, draft.BaseRef)
	}

	compactCreationEdit(t, tester, input, "feature/manual")
	payload, err := s.taskCreationPayload()
	if err != nil {
		t.Fatal(err)
	}
	module := payload["serviceSelections"].([]workspace.TaskServiceSelection)[0].Modules[0]
	if module.BaseRef != "primary/feature/manual" || module.BaseRemote != "primary" {
		t.Fatalf("manual branch path was not qualified with the repository's remote: %+v", module)
	}
	if combo, found := tester.AccessByRole(ui.RoleComboBox, input); !found || combo.Value != "feature/manual" {
		t.Fatalf("manual input exposed the remote: %+v", combo)
	}

	picker.remotes = []string{"primary", "secondary"}
	tester.Publish()
	tester.Frame()
	if _, found := tester.Find("基础远程选择器"); !found {
		t.Fatal("the remote selector did not return for a multi-remote repository")
	}
	if combo, found := tester.AccessByRole(ui.RoleComboBox, input); !found || combo.Value != "primary/feature/manual" {
		t.Fatalf("multi-remote input did not show the selected source: %+v", combo)
	}
}
