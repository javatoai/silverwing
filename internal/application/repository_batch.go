package application

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/workspace"
)

// RepositoryBatchRequest is the payload accepted by service.add-repositories.
type RepositoryBatchRequest struct {
	URL     string   `json:"url"`
	Direct  bool     `json:"direct"`
	SkipLFS bool     `json:"skipLFS"`
	GroupID string   `json:"groupId"`
	Paths   []string `json:"paths"`
}

type RepositoryBatchSkip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// RepositoryBatchResult matches the desktop contract for an atomic batch add.
type RepositoryBatchResult struct {
	ExistingService string                `json:"existingService,omitempty"`
	Config          domain.AppConfig      `json:"config"`
	Added           []string              `json:"added"`
	Skipped         []RepositoryBatchSkip `json:"skipped"`
}

type inspectedRepository struct {
	path       string
	repository domain.RepositoryConfig
	err        error
}

// A transform returning this error lets a batch that became a no-op between
// preflight and acquiring ConfigStore's interprocess lock exit without saving.
var errRepositoryBatchNoChanges = errors.New("repository batch produced no changes")

func (a *App) addRepositories(ctx context.Context, action Action) (ActionResult, error) {
	if err := ctx.Err(); err != nil {
		return ActionResult{}, err
	}
	var request RepositoryBatchRequest
	if err := decodePayload(action.Payload, &request); err != nil {
		return ActionResult{}, err
	}
	if len(request.Paths) == 0 && request.URL == "" {
		return ActionResult{}, errors.New("请选择本地目录或输入 Git URL")
	}

	config, err := a.Config.Load()
	if err != nil {
		return ActionResult{}, err
	}
	git := a.git(config)
	root := config.ManagedRepositoryRoot
	if root == "" {
		root = filepath.Join(a.Paths.Home, "repositories")
	}
	var inspected []inspectedRepository
	var created []domain.RepositoryConfig
	// Roll back only unpublished registrations. The transaction can lose a race
	// to a second profile window while Git is running.
	defer func() {
		if len(created) == 0 {
			return
		}
		current, e := a.Config.Load()
		if e != nil {
			return
		}
		for _, repo := range created {
			registered := false
			for _, r := range current.Repositories {
				if r.ID == repo.ID {
					registered = true
					break
				}
			}
			if registered {
				continue
			}
			cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if git.CheckManaged(cleanup, repo) == nil {
				_ = os.RemoveAll(repo.RootPath)
			}
			cancel()
		}
	}()
	paths := request.Paths
	if request.URL != "" {
		paths = []string{""}
	}
	known := append([]domain.RepositoryConfig{}, config.Repositories...)
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return ActionResult{}, err
		}
		opt := workspace.CloneOptions{Root: root, SkipLFS: request.SkipLFS, Progress: repositoryProgress(ctx)}
		var repo domain.RepositoryConfig
		if request.URL != "" {
			opt.Source, err = workspace.ParseRepositorySource(request.URL)
			if err != nil {
				return ActionResult{}, err
			}
			path = opt.Source.URL
			repo.OriginURL = &opt.Source.URL
		} else {
			info, e := git.InspectLocal(ctx, path)
			if e != nil {
				inspected = append(inspected, inspectedRepository{path: path, err: e})
				continue
			}
			opt.Local = &info
			repo = info.Repository
		}
		duplicate := false
		for _, existing := range known {
			if sameRepository(existing, repo) {
				repo = existing
				duplicate = true
				break
			}
		}
		if !duplicate && (opt.Local == nil || !request.Direct && repo.OriginURL != nil) {
			repo, err = git.CloneManaged(ctx, opt)
			if err != nil {
				return ActionResult{}, err
			}
			created = append(created, repo)
		}
		known = append(known, repo)
		inspected = append(inspected, inspectedRepository{path: path, repository: repo})
	}
	// A cancellation during the final Git inspection must not fall through to
	// planning and persistence.
	if err := ctx.Err(); err != nil {
		return ActionResult{}, err
	}

	// Preflight avoids even acquiring the mutation lock when every selected
	// directory is invalid, already registered, or already bound to the group.
	_, planned, err := resolveRepositoryBatch(config, inspected)
	if err != nil {
		return ActionResult{}, err
	}
	if len(planned.Added) == 0 {
		return ActionResult{Message: "仓库批量添加完成", Data: planned}, nil
	}
	if err := ctx.Err(); err != nil {
		return ActionResult{}, err
	}

	var resolved RepositoryBatchResult
	updated, err := a.Config.Update(func(current domain.AppConfig) (domain.AppConfig, error) {
		if err := ctx.Err(); err != nil {
			return current, err
		}
		next, result, resolveErr := resolveRepositoryBatch(current, inspected)
		if resolveErr != nil {
			return current, resolveErr
		}
		resolved = result
		if len(result.Added) == 0 {
			return current, errRepositoryBatchNoChanges
		}
		return next, nil
	})
	if errors.Is(err, errRepositoryBatchNoChanges) {
		// Another process may have added the same repositories after preflight.
		// The transform did not persist; reload so the response reflects current state.
		updated, err = a.Config.Load()
		if err != nil {
			return ActionResult{}, err
		}
	} else if err != nil {
		return ActionResult{}, err
	}
	// A published registration no longer needs rollback, even if an
	// immediate unregister in another window elects to keep the files.
	created = slices.DeleteFunc(created, func(repo domain.RepositoryConfig) bool {
		for _, r := range updated.Repositories {
			if r.ID == repo.ID {
				return true
			}
		}
		return false
	})
	resolved.Config = updated
	return ActionResult{Message: "仓库批量添加完成", Data: resolved}, nil
}

func resolveRepositoryBatch(config domain.AppConfig, inspected []inspectedRepository) (domain.AppConfig, RepositoryBatchResult, error) {
	result := RepositoryBatchResult{Added: []string{}, Skipped: []RepositoryBatchSkip{}}

	byURL := make(map[string]domain.RepositoryConfig)
	knownRepositories := make(map[string]domain.RepositoryConfig, len(config.Repositories))
	for _, repository := range config.Repositories {
		knownRepositories[strings.ToLower(repository.GitCommonDirectory)] = repository
		if key := workspace.RepositoryKey(repository); key != "" {
			byURL[key] = repository
		}
	}
	services := append([]domain.GroupServiceConfig{}, config.ServiceCatalog()...)
	repositories := append([]domain.RepositoryConfig{}, config.Repositories...)
	seenCommonDirectories := make(map[string]struct{}, len(inspected))

	for _, item := range inspected {
		if item.err != nil {
			reason := item.err.Error()
			if strings.TrimSpace(reason) == "" {
				reason = "不是可用的 Git 主仓库"
			}
			result.Skipped = append(result.Skipped, RepositoryBatchSkip{Path: item.path, Reason: reason})
			continue
		}

		commonKey := strings.ToLower(item.repository.GitCommonDirectory)
		if _, duplicate := seenCommonDirectories[commonKey]; duplicate {
			result.Skipped = append(result.Skipped, RepositoryBatchSkip{Path: item.path, Reason: "所选目录指向重复的 Git 仓库"})
			continue
		}
		seenCommonDirectories[commonKey] = struct{}{}

		repository, exists := knownRepositories[commonKey]
		key := workspace.RepositoryKey(item.repository)
		if !exists && key != "" {
			repository, exists = byURL[key]
		}
		if !exists {
			repository = item.repository
			knownRepositories[commonKey] = repository
			if key != "" {
				byURL[key] = repository
			}
			repositories = append(repositories, repository)
		}
		alreadyBound := false
		for _, service := range services {
			if service.RepositoryID == repository.ID {
				alreadyBound = true
				if result.ExistingService == "" {
					result.ExistingService = service.ID
				}
				break
			}
		}
		if alreadyBound {
			result.Skipped = append(result.Skipped, RepositoryBatchSkip{Path: item.path, Reason: "该仓库已配置为服务"})
			continue
		}

		services = append(services, standardRepositoryService(repository, config.DefaultDevelopmentTool))
		result.Added = append(result.Added, item.path)
	}

	result.Config = config
	if len(result.Added) == 0 {
		return config, result, nil
	}

	config.Repositories = repositories
	config.Services = services
	config.Groups = nil
	result.Config = config
	return config, result, nil
}

func standardRepositoryService(repository domain.RepositoryConfig, developmentTool domain.DevelopmentToolType) domain.GroupServiceConfig {
	defaultBranch := "master"
	if repository.CurrentBranch != nil {
		defaultBranch = *repository.CurrentBranch
	}
	if repository.DefaultRemoteBranch != nil && *repository.DefaultRemoteBranch != "" {
		defaultBranch = *repository.DefaultRemoteBranch
	}
	return domain.GroupServiceConfig{
		ID:                 "service-" + strings.TrimPrefix(repository.ID, "repo-"),
		RepositoryID:       repository.ID,
		DisplayName:        repository.Name,
		Enabled:            true,
		MasterBranch:       "origin/" + defaultBranch,
		TestTagBaselineRef: "origin/main",
		DevelopmentTool:    developmentTool,
		Modules: []domain.ServiceModuleConfig{{
			ID:               "default",
			Name:             "default",
			Strategy:         domain.WorkspaceStandardWorktree,
			TagEnabled:       !repository.Direct,
			TagMode:          domain.TagBuildMergeToTargetBranch,
			TagMessagePrefix: "Tag",
			CustomCommands:   []domain.WorkspaceCommandConfig{},
		}},
		Bootstrap: domain.BootstrapConfig{
			CopyRules: []domain.BootstrapCopyRule{},
			Commands:  []domain.BootstrapCommand{},
		},
		CommitMessageTemplate: "",
	}
}

type repositoryProgressKey struct{}

func WithRepositoryProgress(ctx context.Context, notify func(string)) context.Context {
	return context.WithValue(ctx, repositoryProgressKey{}, notify)
}
func repositoryProgress(ctx context.Context) func(string) {
	notify, _ := ctx.Value(repositoryProgressKey{}).(func(string))
	return notify
}
func sameRepository(a, b domain.RepositoryConfig) bool {
	if a.ID != "" && a.ID == b.ID {
		return true
	}
	key := workspace.RepositoryKey(a)
	return key != "" && key == workspace.RepositoryKey(b)
}
