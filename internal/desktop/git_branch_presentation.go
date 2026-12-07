package desktop

import (
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func soleGitRemote(remotes []string) string {
	if len(remotes) == 1 {
		return remotes[0]
	}
	return ""
}

func displayGitBranch(branch, soleRemote string) string {
	if soleRemote == "" {
		return branch
	}
	if short, ok := strings.CutPrefix(branch, "refs/remotes/"+soleRemote+"/"); ok {
		return short
	}
	return strings.TrimPrefix(branch, soleRemote+"/")
}

// Remote-ref fields contain a qualified value even if its saved remote is no
// longer configured. Editing the short branch uses the currently known remote.
func displayGitRemoteRef(ref, soleRemote string) string {
	short := displayGitBranch(ref, soleRemote)
	if soleRemote == "" || short != ref {
		return short
	}
	if parsed, err := domain.ParseRemoteBranchRef(strings.TrimPrefix(ref, "refs/remotes/")); err == nil {
		return parsed.Branch
	}
	return ref
}

// A short input is a branch path. Its first segment may itself match the
// remote name, so qualification must not strip a prefix from the input.
func qualifyGitBranchInput(branch, soleRemote string) string {
	if soleRemote == "" {
		return branch
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return ""
	}
	return soleRemote + "/" + branch
}

func (s *app) workspaceSoleRemote(item application.Workspace) string {
	health, _ := s.workspaceDisplayHealth(item)
	return health.SoleRemote
}

func (s *app) workspaceDisplayBranch(item application.Workspace, branch string) string {
	return displayGitBranch(branch, s.workspaceSoleRemote(item))
}

func (s *app) taskModuleSoleRemote(repositoryID string, order []string, drafts map[string]*taskCreationModuleDraft) string {
	root := s.repositoryRootPath(repositoryID)
	for _, id := range order {
		if draft := drafts[id]; draft != nil {
			picker := &draft.repositoryPicker
			if picker.repositoryID == repositoryID && sameTaskRepositoryPathOrEmpty(picker.repositoryRoot, root) && picker.remotesLoaded {
				return picker.implicitRemote()
			}
		}
	}
	return ""
}
