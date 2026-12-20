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
	state.gitlabHosts = []string{"gitlab.com", "lab.test"}
	state.gitlabPage = application.GitLabPage{Host: "gitlab.com", Page: 1, Projects: []application.GitLabProject{{Name: "group/sub/project", SSH: "git@gitlab.com:group/sub/project.git"}}}
	tester := ui.NewTester(func() { s.repositoryBatchDialog(setTheme(false)) }, 980, 760)
	tester.Frame()
	if !tester.HasText("选择目录…") {
		t.Fatal(tester.Texts())
	}
	for _, item := range []struct{ tab, visible string }{
		{"Git URL", "添加所选仓库"},
		{"GitHub 我的项目", "org/project"},
		{"GitLab 我的项目", "group/sub/project"},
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

func TestGitLabPageSelection(t *testing.T) {
	s := serviceListPerformanceFixture(t.TempDir(), 0)
	state := &s.workspaceUnit.state
	apply := func(host, search string, page, count int) {
		s.applyServiceActionResult(application.Action{Kind: "repository.gitlab"}, application.ActionResult{Data: application.GitLabPage{Host: host, Search: search, Page: page, Projects: make([]application.GitLabProject, count)}})
	}
	apply("gitlab.com", "", 1, 50)
	if !state.gitlabMore {
		t.Fatal("missing next page")
	}
	apply("lab.test", "", 2, 1)
	apply("gitlab.com", "query", 2, 1)
	apply("gitlab.com", "", 2, 2)
	if state.gitlabMore || len(state.gitlabPage.Projects) != 52 {
		t.Fatal("mixed pages")
	}
	apply("lab.test", "query", 1, 1)
	if len(state.gitlabPage.Projects) != 1 || state.gitlabPage.Host != "lab.test" {
		t.Fatal("old results retained")
	}
}
