package desktop

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func TestTagTargetBranchPickerQualifiesSingleRemoteInput(t *testing.T) {
	for _, tt := range []struct {
		name              string
		remotes           []string
		current, choice   string
		input, wantTarget string
		clone             bool
	}{
		{"single", []string{"company"}, "release/test", "release/staging", "release/v2/hotfix", "company/release/v2/hotfix", false},
		{"multiple", []string{"company", "mirror"}, "company/release/test", "company/release/staging", "mirror/release/v2/hotfix", "mirror/release/v2/hotfix", false},
		{"clone", []string{"origin"}, "release/test", "release/staging", "release/v2/hotfix", "origin/release/v2/hotfix", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, root, _ := repositoryScopeFreshnessFixture(t)
			s.settingsUnit.state.configJSON = `{"tagEnabled":true,"allowTaskTagTargetEditing":true}`
			original := "company/release/test"
			w := application.Workspace{ServiceID: "service", ModuleID: "module", Path: "/task/workspace", State: "READY",
				Record: domain.ServiceWorkspace{RepositoryID: "repo", Branch: "feature/task", TagEnabled: true,
					TagMode: domain.TagBuildMergeToTargetBranch, TagTargetRef: &original}}
			if tt.clone {
				w.Record.Strategy = domain.WorkspaceIndependentClone
				root = w.Path
			}
			item := task{id: "task", path: "/task", createdAt: "created", groupID: "group", workspaces: []application.Workspace{w}}
			s.taskUnit.replaceTasks([]task{item}, 0)
			s.beginTagTargetEdit(item, w)
			state := s.releaseUnit.state.tagTarget
			if state == nil {
				t.Fatal("could not open Tag target dialog")
			}
			state.Choices = tagTargetBranchPickerState{Loading: true, RequestKey: "remotes", RepositoryRoot: root}
			request := application.Action{Kind: "repository.choices", TaskID: item.id, ServiceID: w.ServiceID, ModuleID: w.ModuleID,
				Payload: map[string]any{"repositoryId": "repo", "requestKey": "remotes"}}
			if tt.clone {
				request.Path = w.Path
				request.Payload["taskCreatedAt"] = item.createdAt
			}
			s.applyTagTargetBranchChoices(request, application.ActionResult{Data: application.RepositoryChoices{
				RepositoryID: "repo", RootPath: root, Remotes: tt.remotes,
			}}, nil)
			remote := tt.remotes[0]
			if tt.clone {
				ref, err := s.tagTargetDraftRef(state)
				if err != nil || ref.String() != remote+"/release/test" || state.Draft != original {
					t.Fatalf("saving the displayed clone target must use its own remote: draft=%q ref=%+v error=%v", state.Draft, ref, err)
				}
			}
			state.Choices.Open = true
			state.Choices.Remote = remote
			state.Choices.Branches = []string{remote + "/release/staging"}
			tester := ui.NewTester(func() { s.renderTagTargetDialog(setTheme(false)) }, 960, 800)
			input, found := tester.AccessNamed("测试目标分支输入")
			if !found || input.Value != tt.current || !slices.Contains(tester.Texts(), "当前目标："+tt.current) {
				t.Fatalf("expected %q in the label and input, got %+v", tt.current, input)
			}
			if _, shown := tester.AccessByRole(ui.RoleButton, remote); shown != (len(tt.remotes) > 1) {
				t.Fatal("remote selector visibility did not match the repository remotes")
			}
			if err := tester.Click(tt.choice); err != nil {
				t.Fatal(err)
			}
			if state.Draft != remote+"/release/staging" {
				t.Fatalf("branch pick lost the qualified ref: %q", state.Draft)
			}
			if err := tester.Click("测试目标分支输入"); err != nil {
				t.Fatal(err)
			}
			tester.Key(ui.Cmd, ui.KeyA)
			tester.Type(tt.input)
			input, _ = tester.AccessNamed("测试目标分支输入")
			if input.Value != tt.input || state.Draft != tt.wantTarget {
				t.Fatalf("typed ref mismatch: input=%q draft=%q", input.Value, state.Draft)
			}

			backend := &tagLayoutCaptureBackend{actions: make(chan application.Action, 1)}
			s.backend = backend
			if err := tester.Click("保存"); err != nil {
				t.Fatal(err)
			}
			select {
			case action := <-backend.actions:
				if action.Kind != "tag.target.update" || action.Payload["targetRef"] != tt.wantTarget ||
					action.Payload["expectedTargetRef"] != original {
					t.Fatalf("save did not send the qualified ref and original target: %+v", action)
				}
			case <-time.After(time.Second):
				t.Fatalf("valid branch did not reach the save action: %q %q", state.Error, s.lastError)
			}
		})
	}
}
