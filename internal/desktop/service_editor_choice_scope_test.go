package desktop

import (
	"fmt"
	"image"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func TestServiceEditorBlankCloneBranchWithScrollableChoices(t *testing.T) {
	s, state, backend, tester, ctx := newServiceEditorModulePopupTesterWithContext(t)
	state.remotes = []string{"origin"}
	branches := make([]string, 110)
	for i := range branches {
		branches[i] = fmt.Sprintf("origin/feature/team/branch-%03d", i)
	}
	key := serviceEditorBranchChoiceKey(s.serviceRepositoryChoiceScope(), "origin")
	state.branchChoices[key] = branches
	tester.Resize(1684, 908)
	const scale = 1.5
	tester.SetScale(scale)
	clickServiceModulePopupControl(t, tester, "Client")
	clickServiceModulePopupSwitch(t, tester, "继承服务主分支")
	const field = "默认克隆分支"
	combo, found := tester.AccessByRole(ui.RoleComboBox, field)
	if !found || combo.Value != "" {
		t.Fatalf("expected a blank clone branch after disabling inheritance: %+v", combo)
	}
	trigger := ui.Point{X: combo.Bounds.X + combo.Bounds.W - 17, Y: combo.Bounds.Y + combo.Bounds.H/2}
	tester.ClickAt(trigger)
	first := serviceModulePopupBounds(t, tester, "feature/team/branch-000")
	lastVisible := serviceModulePopupBounds(t, tester, "feature/team/branch-003")
	tester.Scroll(ui.Point{X: lastVisible.X + 3, Y: lastVisible.Y + lastVisible.H/2}, 0, 800)
	const choice = "feature/team/branch-024"
	row, ok := tester.Find(choice)
	if !ok || row.Y == first.Y {
		t.Fatalf("scrolling to %q: found=%t bounds=%+v", choice, ok, row)
	}
	point := ui.Point{X: trigger.X - 50, Y: row.Y + row.H/2}
	tester.PressButton(point, 0, 1)
	// Deliver the desktop refresh and the option selection in the same UI turn.
	ctx.Post(func() {
		s.refreshDesktop()
		tester.ReleaseButton(point, 0)
	})
	tester.Frame()
	combo, found = tester.AccessByRole(ui.RoleComboBox, field)
	if !found || combo.Value != choice {
		t.Fatalf("branch after clicking %q = %q (found=%t)", choice, combo.Value, found)
	}
	frame := tester.Image()
	// Inspect the middle of the branch text, away from the caret and arrow.
	textArea := image.Rect(int((combo.Bounds.X+40)*scale), int((combo.Bounds.Y+8)*scale),
		int((combo.Bounds.X+110)*scale), int((combo.Bounds.Y+combo.Bounds.H-8)*scale))
	ink := 0
	for y := textArea.Min.Y; y < textArea.Max.Y; y++ {
		for x := textArea.Min.X; x < textArea.Max.X; x++ {
			r, g, b, _ := frame.At(x, y).RGBA()
			if r < 0x8000 && g < 0x8000 && b < 0x8000 {
				ink++
			}
		}
	}
	if ink < 12 {
		t.Fatalf("branch %q is missing from the rendered input", choice)
	}
	captureDesktopTestFrame(t, tester, "service-editor-selected-clone-branch")
	clickServiceModulePopupControl(t, tester, "保存配置")
	select {
	case action := <-backend.actions:
		service := mapData(action.Payload["service"])
		modules := mapsFromData(service["modules"])
		if action.Kind != "service.save" || len(modules) != 2 || mapString(modules[1], "masterBranch") != "origin/"+choice {
			t.Fatalf("selected branch missing from %s: %#v", action.Kind, modules)
		}
	case <-time.After(time.Second):
		t.Fatal("save did not dispatch a service configuration")
	}
}

func TestServiceEditorModuleBranchChoices(t *testing.T) {
	for _, tc := range []struct {
		name, initial, pointerChoice, keyboardChoice string
		remotes                                      []string
	}{
		{"sole remote", "main", "release/core", "release/staging", []string{"origin"}},
		{"multiple remotes", "origin/main", "origin/release/core", "origin/release/staging", []string{"origin", "mirror"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, state, _, tester := newServiceEditorModulePopupTester(t)
			state.remotes = tc.remotes
			clickServiceModulePopupControl(t, tester, "Client")
			clickServiceModulePopupSwitch(t, tester, "继承服务主分支")
			const field = "默认克隆分支"
			assertValue := func(want string) {
				t.Helper()
				combo, found := tester.AccessByRole(ui.RoleComboBox, field)
				if !found || combo.Value != want {
					t.Fatalf("%s value = %q (found=%t), want %q", field, combo.Value, found, want)
				}
			}
			typeServiceModulePopupField(t, tester, field, tc.initial)
			tester.Key(0, ui.KeyEscape)
			assertValue(tc.initial)
			focusServiceModulePopupField(t, tester, field)
			pointerChoice := serviceModulePopupBounds(t, tester, tc.pointerChoice)
			tester.ClickAt(ui.Point{X: pointerChoice.X + pointerChoice.W/2, Y: pointerChoice.Y + pointerChoice.H/2})
			assertValue(tc.pointerChoice)
			if got := mapString(mapsFromData(serviceModulePopupDraft(t, s)["modules"])[1], "masterBranch"); got != "origin/release/core" {
				t.Fatalf("mouse choice draft branch = %q, want origin/release/core", got)
			}
			tester.Key(0, ui.KeyDown)
			tester.Key(0, ui.KeyDown)
			tester.Key(0, ui.KeyEnter)
			assertValue(tc.keyboardChoice)
			if got := mapString(mapsFromData(serviceModulePopupDraft(t, s)["modules"])[1], "masterBranch"); got != "origin/release/staging" {
				t.Fatalf("keyboard choice draft branch = %q, want origin/release/staging", got)
			}
		})
	}
}

func TestServiceEditorSoleRemoteBranchInputs(t *testing.T) {
	s, state, _, tester := newServiceEditorModulePopupTester(t)
	const remote = "codehost"
	state.remotes = []string{remote}
	key := serviceEditorBranchChoiceKey(s.serviceRepositoryChoiceScope(), remote)
	state.branchChoices[key] = []string{"codehost/main", "codehost/release/staging"}
	state.branchChoicesLoaded[key] = true
	s.setServiceEditorTextBaseline("masterBranch", "retired/main")
	s.setServiceEditorTextBaseline("testTagBaselineRef", "codehost/release/test")
	state.modules[0].tagTargetRef = "codehost/release/core"

	assertBranchInput := func(label, wantValue, wantPlaceholder string) {
		t.Helper()
		combo, found := tester.AccessByRole(ui.RoleComboBox, label)
		if !found || combo.Value != wantValue || combo.Placeholder != wantPlaceholder {
			t.Fatalf("branch input %q: found=%t value=%q placeholder=%q", label, found, combo.Value, combo.Placeholder)
		}
	}

	clickServiceModulePopupControl(t, tester, "Git")
	assertBranchInput("主分支", "main", "分支名")
	assertBranchInput("测试 Tag 默认目标", "release/test", "分支名")
	if s.serviceEditorDirty() {
		t.Fatal("showing short names marked unchanged settings dirty")
	}
	typeServiceModulePopupField(t, tester, "主分支", "feature/team")
	tester.Type("/new")
	assertBranchInput("主分支", "feature/team/new", "分支名")
	typeServiceModulePopupField(t, tester, "测试 Tag 默认目标", "release/st")
	if tester.HasText("codehost/release/staging") {
		t.Fatal("the candidate list displayed the raw remote ref")
	}
	clickServiceModulePopupControl(t, tester, "release/staging")
	assertBranchInput("测试 Tag 默认目标", "release/staging", "分支名")

	clickServiceModulePopupControl(t, tester, "工作区模块")
	serviceModulePopupBounds(t, tester, "当前继承：feature/team/new")
	clickServiceModulePopupSwitch(t, tester, "继承服务主分支")
	typeServiceModulePopupField(t, tester, "模块主分支", "clone/default/core")
	clickServiceModulePopupControl(t, tester, "测试 Tag · 已启用")
	assertBranchInput("Tag 目标分支", "release/core", "分支名")
	typeServiceModulePopupField(t, tester, "Tag 目标分支", "release/module")
	clickServiceModulePopupControl(t, tester, "完成")

	cfg := serviceModulePopupDraft(t, s)
	module := mapsFromData(cfg["modules"])[0]
	if mapString(cfg, "masterBranch") != "codehost/feature/team/new" || mapString(cfg, "testTagBaselineRef") != "codehost/release/staging" ||
		mapString(module, "masterBranch") != "codehost/clone/default/core" || mapString(module, "tagTargetRef") != "codehost/release/module" {
		t.Fatal("short branch inputs were not saved with the actual remote")
	}
	state.remotes = []string{remote, "mirror"}
	clickServiceModulePopupControl(t, tester, "Git")
	assertBranchInput("主分支", "codehost/feature/team/new", "remote/branch")
}

func TestServiceBranchChoicesIsolateRepositoryRemoteAndDraft(t *testing.T) {
	s := newApp(nil, Options{CapturePath: "isolated-test"})
	s.snapshot.Home = `C:\synthetic\home`
	s.snapshot.Repositories = []application.Repository{{ID: "repo", RootPath: `C:\synthetic\repo`}}
	s.dialogOpen = true
	s.workspaceUnit.state.serviceEditor = &serviceEditorState{session: "session", initialText: make(map[string]string), initialBools: make(map[string]bool), service: map[string]any{"repositoryId": "repo"}}
	state := s.workspaceUnit.state.serviceEditor
	scope := s.serviceRepositoryChoiceScope()
	s.serviceEditorBranchChoices("origin") // Initialize transient maps.
	state.branchChoices[serviceEditorBranchChoiceKey(scope, "origin")] = []string{"origin/main"}
	state.branchChoicesLoaded[serviceEditorBranchChoiceKey(scope, "origin")] = true
	state.branchChoices[serviceEditorBranchChoiceKey(scope, "github")] = []string{"github/develop"}
	state.branchChoicesLoaded[serviceEditorBranchChoiceKey(scope, "github")] = true
	draft := s.serviceEditorText("masterBranch", "origin/main")
	*draft = "manual/custom-mainline"
	for remote, want := range map[string][]string{"origin": {"origin/main"}, "github": {"github/develop"}} {
		got, loaded, failed := s.serviceEditorBranchChoices(remote)
		if !loaded || failed || !reflect.DeepEqual(got, want) {
			t.Fatalf("remote %s choices = %v, %v, %v", remote, got, loaded, failed)
		}
	}
	state.repositoryScope, state.repositoryScopeSet = scope, true
	s.snapshot.Repositories[0].RootPath = `C:\synthetic\other-repo`
	s.observeServiceRepositoryChoiceScope()
	if got, loaded, _ := s.serviceEditorBranchChoices("origin"); loaded || len(got) != 0 {
		t.Fatal("choices leaked across repository paths")
	}
	if *draft != "manual/custom-mainline" {
		t.Fatal("refreshing choices replaced the hand-entered branch")
	}
}

func TestServiceRepositoryChoiceKeysStayScoped(t *testing.T) {
	base := serviceRepositoryChoiceScope{repositoryID: "repo", rootPath: `C:\synthetic\repo`}
	key := serviceEditorBranchChoiceKey(base, "origin")
	for _, changed := range []string{
		serviceEditorBranchChoiceKey(base, "github"),
		serviceEditorBranchChoiceKey(serviceRepositoryChoiceScope{repositoryID: "other", rootPath: base.rootPath}, "origin"),
		serviceEditorBranchChoiceKey(serviceRepositoryChoiceScope{repositoryID: base.repositoryID, rootPath: `C:\synthetic\other`}, "origin"),
	} {
		if changed == key {
			t.Fatal("different repository or remote shared a candidate key")
		}
	}
}
