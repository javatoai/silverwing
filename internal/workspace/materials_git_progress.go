package workspace

import (
	"context"
	"fmt"
	"strings"

	"silverwing-go/internal/documents"
	"silverwing-go/internal/domain"
)

// process.json lives outside the materials checkout. Only the reserved legacy
// file directly in the configured author's annual folder needs an exclusion.
// Discover literal paths so names containing Git glob characters stay exact.
const legacyJournalPattern = ":(glob,icase)" + domain.RequirementsDirectory + "/*/*/*/" + documents.LegacyTaskProgressFile

func (scope MaterialsGitScope) legacyJournal(path string) bool {
	parts := strings.Split(path, "/")
	return len(parts) == 5 && strings.EqualFold(parts[0], domain.RequirementsDirectory) &&
		documents.MaterialsYear(parts[1]) && documents.MaterialsRequirementName(parts[2]) &&
		strings.EqualFold(parts[3], scope.Subdirectory) && strings.EqualFold(parts[4], documents.LegacyTaskProgressFile)
}

func (scope MaterialsGitScope) checkJournalPaths(output string) error {
	for _, path := range splitGitNUL(output) {
		if scope.legacyJournal(path) {
			return fmt.Errorf("待提交或推送的改动包含本机任务进展，已暂停同步，请检查 Git：%s", path)
		}
	}
	return nil
}

func (s *MaterialsGitSyncService) materialsSyncPaths(ctx context.Context, scope MaterialsGitScope, include string) ([]string, error) {
	paths := []string{include}
	if scope.RepositoryRole == domain.ProjectInstructionsRepositoryRole || scope.Subdirectory == "" {
		return paths, nil
	}
	files, err := s.run(ctx, scope, true, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", legacyJournalPattern)
	if err != nil {
		return nil, err
	}
	for _, path := range splitGitNUL(files.Stdout) {
		if scope.legacyJournal(path) {
			paths = append(paths, ":(exclude,literal)"+path)
		}
	}
	return paths, nil
}
