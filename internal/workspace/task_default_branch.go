package workspace

import (
	"context"
	"fmt"
	"strings"
	"time"

	"silverwing-go/internal/domain"
)

// SetTaskDefaultBranch supplies the missing default for future Worktrees.
// Branches owned by existing modules keep their own names.
func (s *TaskApplicationService) SetTaskDefaultBranch(ctx context.Context, config domain.AppConfig, taskPath, branch string) (domain.TaskManifest, error) {
	var result domain.TaskManifest
	branch = strings.TrimSpace(branch)
	err := s.withTaskManifestMutation(ctx, config, taskPath, func(ctx context.Context, current domain.TaskManifest) error {
		if current.LifecycleStatus != domain.TaskActive || strings.TrimSpace(current.FeatureBranch) != "" {
			return fmt.Errorf("只有未设置默认分支的活动任务可以设置默认分支")
		}
		if err := s.validateFeatureBranch(branch); err != nil {
			return err
		}
		if err := domain.NewGitWritePolicy(config.BlockedGitWriteBranches).RequireAllowed(branch, "设置任务默认分支"); err != nil {
			return err
		}
		updated := current
		updated.FeatureBranch = branch
		updated.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.Manifests.Save(taskPath, updated); err != nil {
			return err
		}
		result = updated
		_, err := s.Documents.WriteTaskDocument(taskPath, updated, config)
		return err
	})
	return result, err
}
