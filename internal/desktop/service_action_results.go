package desktop

import (
	"silverwing-go/internal/application"
	"silverwing-go/internal/workspace"
)

// applyServiceActionResult applies only service feature results on the UI thread.
func (s *app) applyServiceActionResult(action application.Action, result application.ActionResult) bool {
	switch action.Kind {
	case "service.save":
		if s.workspaceUnit.state.serviceEditor != nil && s.workspaceUnit.state.serviceEditor.saving {
			s.cancelServiceRepositoryChoiceReads()
			s.workspaceUnit.state.serviceEditor = nil
			s.dialogOpen = false
			s.clearServiceEditorInputs()
		}
	case "repository.choices":
		s.applyServiceRepositoryChoices(action, result)
		if s.workspaceUnit.state.serviceEditor != nil && s.workspaceUnit.state.serviceEditor.section == "git" && !s.workspaceUnit.state.serviceEditor.addressesLoaded {
			s.requestServiceRepositoryAddresses(false)
		}
	case "repository.addresses":
		s.applyServiceRepositoryAddresses(action, result)
	case "repository.inspect":
		s.workspaceUnit.state.localPreviews, _ = result.Data.(map[string]workspace.LocalRepository)
	case "repository.github":
		state := &s.workspaceUnit.state
		page, _ := result.Data.([]application.GitHubRepository)
		state.githubRepos = append(state.githubRepos, page...)
		state.githubPage++
		state.githubMore = len(page) == 50
	case "repository.gitlab-hosts":
		s.workspaceUnit.state.gitlabHosts, _ = result.Data.([]string)
	case "repository.gitlab":
		state := &s.workspaceUnit.state
		page, ok := result.Data.(application.GitLabPage)
		if !ok {
			return false
		}
		prev := state.gitlabPage
		if page.Page > 1 && (prev.Host != page.Host || prev.Search != page.Search || prev.Page+1 != page.Page) {
			return true
		}
		state.gitlabMore = len(page.Projects) == 50
		if page.Page > 1 {
			page.Projects = append(prev.Projects, page.Projects...)
		}
		state.gitlabPage = page
	case "service.add-repositories":
		s.applyRepositoryBatchResult(result.Data)
	default:
		return false
	}
	return true
}
