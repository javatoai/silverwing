package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

func TestRepositoryAddDialogSources(t *testing.T) {
	s := serviceListPerformanceFixture(t.TempDir(), 0)
	s.openRepositoryBatchDialog()
	state := &s.workspaceUnit.state
	state.githubRepos = []application.GitHubRepository{{Name: "org/project", URL: "https://github.com/org/project.git"}}
	state.githubPage = 1
	tester := ui.NewTester(func() { s.repositoryBatchDialog(setTheme(false)) }, 980, 760)
	tester.Frame()
	if !tester.HasText("选择目录…") {
		t.Fatal(tester.Texts())
	}
	for _, item := range []struct{ tab, visible string }{
		{"Git URL", "添加所选仓库"},
		{"GitHub 我的项目", "org/project"},
		{"本地项目", "选择目录…"},
	} {
		if err := tester.Click(item.tab); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
		if !tester.HasText(item.visible) {
			t.Fatalf("%s: %q", item.tab, tester.Texts())
		}
	}
}
