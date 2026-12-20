package delivery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"silverwing-go/internal/domain"
)

// GroupTagHistory preserves complete batches while ordering their children like
// Source TagHistoryQueryService. It never changes the input operation slice.
func GroupTagHistory(operations []domain.TagOperation) []domain.TagHistoryItem {
	groups := make(map[string][]domain.TagOperation)
	for _, operation := range operations {
		key := operation.OperationID
		if batch := strings.TrimSpace(value(operation.BatchID)); batch != "" {
			key = value(operation.BatchID)
		}
		groups[key] = append(groups[key], operation)
	}
	items := make([]domain.TagHistoryItem, 0, len(groups))
	for key, children := range groups {
		sort.SliceStable(children, func(i, j int) bool {
			if children[i].UpdatedAt != children[j].UpdatedAt {
				return children[i].UpdatedAt > children[j].UpdatedAt
			}
			return children[i].OperationID > children[j].OperationID
		})
		first := children[0]
		created, updated := first.CreatedAt, first.UpdatedAt
		for _, child := range children[1:] {
			if child.CreatedAt < created || child.CreatedAt == created && child.OperationID < first.OperationID {
				first = child
				created = child.CreatedAt
			}
			if child.UpdatedAt > updated {
				updated = child.UpdatedAt
			}
		}
		batch := children[0].BatchID
		if strings.TrimSpace(value(batch)) == "" {
			batch = nil
		}
		items = append(items, domain.TagHistoryItem{GroupID: key, BatchID: batch, FolderName: first.FolderName, CreatedAt: created, UpdatedAt: updated, Operations: children})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].UpdatedAt != items[j].UpdatedAt {
			return items[i].UpdatedAt > items[j].UpdatedAt
		}
		return items[i].GroupID < items[j].GroupID
	})
	return items
}

// HistoryRetentionOperationIDs is a read-only plan: retaining a group keeps all
// of its child operations, rather than cutting a batch at the record limit.
func HistoryRetentionOperationIDs(items []domain.TagHistoryItem, maxGroups int) ([]string, error) {
	if maxGroups < 1 || maxGroups > domain.MaxTagHistoryGroups {
		return nil, fmt.Errorf("Tag组保留数量必须在 1 到 %d 之间", domain.MaxTagHistoryGroups)
	}
	selected := []string{}
	seen := map[string]bool{}
	for _, item := range items[min(maxGroups, len(items)):] {
		if hasUnfinishedTagConflict(item) || slices.ContainsFunc(item.Operations, func(operation domain.TagOperation) bool {
			return operation.PreflightID != "" && operation.State != domain.TagOperationSuccess
		}) {
			continue
		}
		for _, operation := range item.Operations {
			if operation.OperationID != "" && !seen[operation.OperationID] {
				selected = append(selected, operation.OperationID)
				seen[operation.OperationID] = true
			}
		}
	}
	return selected, nil
}

func hasUnfinishedTagConflict(item domain.TagHistoryItem) bool {
	for _, operation := range item.Operations {
		if operation.Conflict != nil && operation.State != domain.TagOperationSuccess {
			return true
		}
	}
	return false
}

// The Started bit publishes a batch's journals together, including across a
// crash. Keep historical records visible if the old plan is unavailable.
func (s *Service) visibleTagOperations(directory string) ([]domain.TagOperation, error) {
	return s.readPublishedTagOperations(func() ([]domain.TagOperation, error) { return s.store.list(directory) })
}

func (s *Service) readPublishedTagOperations(list func() ([]domain.TagOperation, error)) ([]domain.TagOperation, error) {
	// A directory scan can cross the commit marker even if the first
	// operation has already advanced beyond CREATED by the time we read it.
	for pass := 0; ; pass++ {
		items, err := list()
		if err != nil {
			return nil, err
		}
		counts := map[string]int{}
		for _, op := range items {
			if op.PreflightID != "" {
				counts[op.PreflightID]++
			}
		}
		unstarted := map[string]bool{}
		reload := false
		for id, n := range counts {
			plan, err := s.readTagPlan(id)
			if err != nil {
				continue
			}
			unstarted[id] = !plan.Started
			reload = reload || plan.Started && n < len(plan.Items)
		}
		if reload && pass == 0 {
			continue
		}
		return slices.DeleteFunc(items, func(op domain.TagOperation) bool {
			return unstarted[op.PreflightID]
		}), nil
	}
}

func (s *Service) HistoryItems(ctx context.Context, config domain.AppConfig, tasks []domain.TaskManifest) ([]domain.TagHistoryItem, error) {
	ctx = historyContext(ctx)
	operations := []domain.TagOperation{}
	for _, task := range tasks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		directory, err := historyTaskDirectory(config, task)
		if err != nil {
			return nil, err
		}
		if directory == "" {
			continue
		}
		items, err := s.visibleTagOperations(directory)
		if err == nil {
			operations = append(operations, items...)
		}
		// Source lists other known tasks even if one task's history cannot be read.
	}
	return GroupTagHistory(operations), ctx.Err()
}

func (s *Service) EnforceHistoryRetention(ctx context.Context, config domain.AppConfig, tasks []domain.TaskManifest) (int, error) {
	if _, err := HistoryRetentionOperationIDs(nil, config.TagHistoryMaxGroups); err != nil {
		return 0, err
	}
	return s.mutateHistory(ctx, config, tasks, func(directory string) (int, error) {
		// Each task owns its allowance. Plan and remove under the same task
		// lease, so a batch cannot gain a child between selection and deletion.
		operations, err := s.store.list(directory)
		if err != nil {
			return 0, err
		}
		selected, err := HistoryRetentionOperationIDs(GroupTagHistory(operations), config.TagHistoryMaxGroups)
		if err != nil {
			return 0, err
		}
		return s.store.deleteSelected(historyContext(ctx), directory, selected)
	})
}

func (s *Service) DeleteHistory(ctx context.Context, config domain.AppConfig, tasks []domain.TaskManifest, operationIDs []string) (int, error) {
	selected := make(map[string]bool, len(operationIDs))
	for _, id := range operationIDs {
		selected[id] = true
	}
	return s.mutateHistory(ctx, config, tasks, func(directory string) (int, error) {
		// Recheck under the same task lock as deletion so a stale selection or
		// a caller bypassing the desktop cannot remove only part of a batch.
		operations, err := s.store.list(directory)
		if err != nil {
			return 0, err
		}
		for _, group := range GroupTagHistory(operations) {
			count := 0
			for _, operation := range group.Operations {
				if selected[operation.OperationID] {
					count++
				}
			}
			if count > 0 && count != len(group.Operations) {
				return 0, errors.New("Tag历史只能按完整批次删除，所选批次已变化，请刷新后重新确认")
			}
			if count > 0 && hasUnfinishedTagConflict(group) {
				return 0, errors.New("该批次仍保留冲突工作区，请完成冲突操作后再删除")
			}
		}
		return s.store.deleteSelected(historyContext(ctx), directory, operationIDs)
	})
}

func (s *Service) ClearHistory(ctx context.Context, config domain.AppConfig, tasks []domain.TaskManifest) (int, error) {
	return s.mutateHistory(ctx, config, tasks, func(directory string) (int, error) {
		operations, err := s.store.list(directory)
		if err != nil {
			return 0, err
		}
		var ids []string
		retained := false
		for _, item := range GroupTagHistory(operations) {
			if hasUnfinishedTagConflict(item) {
				retained = true
				continue
			}
			for _, operation := range item.Operations {
				ids = append(ids, operation.OperationID)
			}
		}
		if !retained {
			return s.store.clear(historyContext(ctx), directory)
		}
		return s.store.deleteSelected(historyContext(ctx), directory, ids)
	})
}

func (s *Service) mutateHistory(ctx context.Context, config domain.AppConfig, tasks []domain.TaskManifest, mutate func(string) (int, error)) (int, error) {
	ctx = historyContext(ctx)
	deleted := 0
	for _, task := range tasks {
		if err := ctx.Err(); err != nil {
			return deleted, err
		}
		directory, err := historyTaskDirectory(config, task)
		if err != nil {
			return deleted, err
		}
		if directory == "" {
			continue
		}
		err = s.locks.WithTask(directory, func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if task.CreatedAt != "" {
				current, err := s.manifests.Load(directory)
				if err != nil {
					return err
				}
				if current.TaskDirectoryName != task.TaskDirectoryName || current.CreatedAt != task.CreatedAt {
					return errors.New("Tag历史所属任务已重新创建，请刷新后重试")
				}
			}
			count, inner := mutate(directory)
			deleted += count
			return inner
		})
		if err != nil {
			return deleted, err
		}
	}
	return deleted, nil
}

func historyTaskDirectory(config domain.AppConfig, task domain.TaskManifest) (string, error) {
	root := strings.TrimSpace(value(config.TaskRoot))
	if root == "" {
		return "", nil
	}
	name := task.TaskDirectoryName
	if !filepath.IsLocal(name) || name == "." || filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		return "", errors.New("Tag历史任务目录必须是任务根目录的直接子目录")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	directory := filepath.Join(root, name)
	info, err := os.Lstat(directory)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("Tag历史任务目录不是独立的本地任务目录")
	}
	return directory, nil
}

func historyContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// FormatTagAnnouncement produces copyable text from the supplied Git and Genbu evidence.
func FormatTagAnnouncement(requirementTitle string, operations []domain.TagOperation, probeService func(serviceID string) string) string {
	title := ""
	if name := strings.TrimSpace(requirementTitle); name != "" {
		title = "需求：" + name + "\n"
	}
	if len(operations) == 0 {
		return title + "暂无可复制的测试Tag记录"
	}

	tags := make([]string, 0, len(operations))
	statuses := make([]string, 0, len(operations))
	allPushed, allBuilt, anyProbe := true, true, false
	for _, operation := range operations {
		service := strings.TrimSpace(operation.ServiceName)
		if service == "" {
			service = operation.GroupServiceID
		}
		tag := value(operation.Tag)
		line := service
		if strings.TrimSpace(tag) != "" {
			line += " · " + tag
		}

		pushed := domain.TagGenbuProbeEligible(operation.State, tag)
		alias := probeService(operation.GroupServiceID)
		probed := alias != ""
		operation.GenbuStatus = operation.GenbuStatus.ForProbeService(alias)
		build := operation.GenbuStatus.BuildEvidence()
		allPushed = allPushed && pushed
		allBuilt = allBuilt && pushed && probed && build == domain.GenbuSuccess
		anyProbe = anyProbe || probed
		tags = append(tags, line)
		statuses = append(statuses, line+" · "+tagAnnouncementStatus(operation, pushed, probed, build))
	}
	switch {
	case allBuilt:
		return title + "测试Tag已构建完毕，辛苦发版：\n\n" + strings.Join(tags, "\n")
	case allPushed && !anyProbe:
		return title + "测试Tag已推送：\n\n" + strings.Join(tags, "\n")
	default:
		return title + "测试Tag状态：\n\n" + strings.Join(statuses, "\n")
	}
}

func tagAnnouncementStatus(operation domain.TagOperation, pushed, probeEnabled bool, build domain.GenbuStageStatus) string {
	if !pushed {
		status := "Tag 推送状态待核实"
		if label := stateLabel(operation.State); label != "" &&
			operation.State != domain.TagOperationSuccess && operation.State != domain.TagOperationTagPushed {
			status = "Git " + label
		}
		if message := strings.TrimSpace(value(operation.Message)); message != "" {
			status += " · " + message
		}
		return status
	}
	if !probeEnabled {
		return "Tag 已推送"
	}
	switch build {
	case domain.GenbuSuccess:
		return "构建成功"
	case domain.GenbuFailed:
		return "构建失败"
	case domain.GenbuBuilding:
		return "构建中"
	case domain.GenbuInitial:
		return "Tag 已推送，构建未开始"
	default:
		if operation.GenbuStatus.NotFound {
			return "Tag 已推送，构建状态待核实（Genbu 未找到该 Tag）"
		}
		return "Tag 已推送，构建状态待核实"
	}
}
