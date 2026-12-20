package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
)

type RequirementTaskBatchRow struct {
	RequirementLink string
	FolderName      string
	FeatureBranch   string
}

type PreparedRequirementTaskCreate struct {
	Request CreateTaskRequest
	Err     error
}

var (
	ErrRequirementTaskBatchRootChanged  = errors.New("任务根目录已变化或不可用，请重新打开批量创建")
	ErrRequirementTaskAlreadyAssociated = errors.New("该需求已关联任务")
)

type requirementTaskBatchScope struct {
	root string
	// A legacy root may be absent during preflight. The first creation records
	// its identity under the root lock, and subsequent rows verify it there.
	rootInfo       os.FileInfo
	configuredRoot func() (string, error)
}

type requirementTaskIdentity struct{ space, kind, id string }

func parseRequirementTaskIdentity(link string) requirementTaskIdentity {
	if parsed := domain.ParseFeishuWorkItemLink(link); parsed != nil {
		return requirementTaskIdentity{parsed.Space, parsed.Kind, parsed.WorkItemID}
	}
	return requirementTaskIdentity{}
}

// PrepareRequirementTaskBatch checks all submitted rows against one root
// snapshot before any creation. Each prepared request rechecks its association
// during normal task creation while the task-root lock is held.
func (s *TaskApplicationService) PrepareRequirementTaskBatch(ctx context.Context, config domain.AppConfig, expectedRoot string, rows []RequirementTaskBatchRow, configuredRoot func() (string, error)) ([]PreparedRequirementTaskCreate, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := taskRoot(s.Locks.TaskRoot(config))
	if err != nil {
		return nil, err
	}
	if expectedRoot != "" && !samePath(expectedRoot, root) {
		return nil, ErrRequirementTaskBatchRootChanged
	}
	if s.Paths.ProfileID != "" {
		if _, err := storage.ValidateTaskRootPath(s.Paths.Home, root); err != nil {
			return nil, err
		}
	}
	rootInfo, err := os.Stat(root)
	legacyRootMissing := s.Paths.ProfileID == "" && os.IsNotExist(err)
	if !legacyRootMissing && (err != nil || !rootInfo.IsDir() || !os.SameFile(rootInfo, rootInfo)) {
		return nil, fmt.Errorf("%w：%s", ErrRequirementTaskBatchRootChanged, root)
	}
	scope := &requirementTaskBatchScope{root: root, rootInfo: rootInfo, configuredRoot: configuredRoot}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	associations, err := s.requirementTaskAssociations(root)
	if err != nil {
		return nil, err
	}

	prepared := make([]PreparedRequirementTaskCreate, len(rows))
	identities := make([]requirementTaskIdentity, len(rows))
	linkCounts := make(map[requirementTaskIdentity]int, len(rows))
	folderCounts := make(map[string]int, len(rows))
	for index, row := range rows {
		folder, err := RequireValidTaskDirectoryName(row.FolderName)
		if err == nil {
			folderCounts[strings.ToLower(folder)]++
		} else {
			folder = strings.TrimSpace(row.FolderName)
		}
		link := strings.TrimRight(strings.TrimSpace(row.RequirementLink), ",，。;；")
		identity := parseRequirementTaskIdentity(link)
		if identity.id != "" {
			linkCounts[identity]++
		} else if err == nil {
			err = errors.New("请输入有效的飞书需求链接")
		}
		identities[index] = identity
		prepared[index] = PreparedRequirementTaskCreate{Request: CreateTaskRequest{
			FolderName: folder, RequirementLink: link, FeatureBranch: strings.TrimSpace(row.FeatureBranch),
			GroupID: domain.DefaultGroupID, batchScope: scope,
		}, Err: err}
	}
	for index, row := range prepared {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if row.Err != nil {
			continue
		}
		identity := identities[index]
		folder := row.Request.FolderName
		switch {
		case linkCounts[identity] > 1:
			prepared[index].Err = errors.New("选中的需求链接重复")
		case folderCounts[strings.ToLower(folder)] > 1:
			prepared[index].Err = fmt.Errorf("选中的任务文件夹名称重复：%s", folder)
		case associations[identity] != "":
			prepared[index].Err = requirementTaskAlreadyAssociated(associations[identity])
		default:
			prepared[index].Err = requireAvailableTaskDirectory(filepath.Join(root, folder))
		}
	}
	return prepared, nil
}

func (s *TaskApplicationService) requirementTaskAssociations(root string) (map[requirementTaskIdentity]string, error) {
	entries, err := s.ListTasks(root)
	if err != nil {
		return nil, fmt.Errorf("读取已有任务关联失败：%w", err)
	}
	associations := make(map[requirementTaskIdentity]string, len(entries))
	for _, entry := range entries {
		if identity := parseRequirementTaskIdentity(entry.Manifest.RequirementLink); identity.id != "" {
			associations[identity] = entry.Path
		}
	}
	return associations, nil
}

func requirementTaskAlreadyAssociated(path string) error {
	return fmt.Errorf("%w：%s", ErrRequirementTaskAlreadyAssociated, filepath.Base(path))
}

func (s *TaskApplicationService) validateBatchCreateRequest(ctx context.Context, root string, request CreateTaskRequest) error {
	scope := request.batchScope
	if err := ctx.Err(); err != nil {
		return err
	}
	if scope.configuredRoot != nil {
		current, err := scope.configuredRoot()
		if err != nil {
			return fmt.Errorf("%w：%v", ErrRequirementTaskBatchRootChanged, err)
		}
		if current == "" || !samePath(current, scope.root) {
			return ErrRequirementTaskBatchRootChanged
		}
	}
	if !samePath(scope.root, root) {
		return fmt.Errorf("%w：%s", ErrRequirementTaskBatchRootChanged, root)
	}
	identity := parseRequirementTaskIdentity(request.RequirementLink)
	if identity.id == "" {
		return errors.New("请输入有效的飞书需求链接")
	}
	info, err := os.Stat(root)
	if scope.rootInfo == nil && os.IsNotExist(err) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.MkdirAll(root, 0o755); err != nil {
			return fmt.Errorf("%w：%v", ErrRequirementTaskBatchRootChanged, err)
		}
		info, err = os.Stat(root)
	}
	if err != nil || !info.IsDir() || !os.SameFile(info, info) || (scope.rootInfo != nil && !os.SameFile(scope.rootInfo, info)) {
		return fmt.Errorf("%w：%s", ErrRequirementTaskBatchRootChanged, root)
	}
	scope.rootInfo = info
	associations, err := s.requirementTaskAssociations(root)
	if err != nil {
		return err
	}
	if path := associations[identity]; path != "" {
		return requirementTaskAlreadyAssociated(path)
	}
	return ctx.Err()
}
