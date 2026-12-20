package application

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"silverwing-go/internal/domain"
)

// History belongs to a particular creation of the task, independent of the
// display name or linked requirement.
type TagHistoryScope struct {
	TaskID, Home, TaskRoot, TaskPath, TaskCreatedAt string
}

func tagHistoryScopeFromAction(action Action) TagHistoryScope {
	return TagHistoryScope{
		TaskID: action.TaskID, Home: textPayload(action, "tagHistoryHome"),
		TaskRoot: textPayload(action, "tagHistoryTaskRoot"), TaskPath: textPayload(action, "tagHistoryTaskPath"),
		TaskCreatedAt: textPayload(action, "tagHistoryTaskCreatedAt"),
	}
}

func (a *App) tagHistoryActionScope(config domain.AppConfig, action Action) ([]domain.TaskManifest, []domain.TaskManifest, error) {
	_, scoped := action.Payload["tagHistoryTaskPath"]
	required := scoped || action.Kind == "tag.history.delete" || action.Kind == "tag.history.clear" || action.Kind == "tag.history.build-log" || strings.HasPrefix(action.Kind, "tag.history.uat-")
	owner := tagHistoryScopeFromAction(action)
	if !required {
		// Legacy reads may omit the scope. Validate any supplied values.
		if _, ok := action.Payload["tagHistoryHome"].(string); !ok {
			owner.Home = a.Paths.Home
		}
		if _, ok := action.Payload["tagHistoryTaskRoot"].(string); !ok {
			owner.TaskRoot = value(config.TaskRoot)
		}
	}
	task, err := a.loadTagHistoryTask(config, owner, required)
	if err != nil {
		return nil, nil, err
	}
	if !required {
		if created, ok := action.Payload["tagHistoryTaskCreatedAt"].(string); ok && created != task.CreatedAt {
			return nil, nil, errors.New("Tag历史所属任务已重新创建，请重新确认")
		}
	}
	scope := []domain.TaskManifest{task}
	return scope, scope, nil
}

func (a *App) loadTagHistoryTask(config domain.AppConfig, owner TagHistoryScope, required bool) (domain.TaskManifest, error) {
	var empty domain.TaskManifest
	if strings.TrimSpace(owner.TaskID) == "" {
		return empty, errors.New("查看或清理Tag历史必须指定当前研发任务")
	}
	if required {
		for _, field := range []string{owner.Home, owner.TaskRoot, owner.TaskPath, owner.TaskCreatedAt} {
			if strings.TrimSpace(field) == "" {
				return empty, errors.New("缺少Tag历史所属任务身份，请刷新后重新确认")
			}
		}
	}
	if owner.Home != a.Paths.Home {
		return empty, errors.New("Tag历史所属应用目录已变化，请刷新后重试")
	}
	if owner.TaskRoot != value(config.TaskRoot) {
		return empty, errors.New("Tag历史任务根目录已变化，请刷新后重试")
	}
	if config.TaskRoot == nil || strings.TrimSpace(*config.TaskRoot) == "" {
		return empty, fmt.Errorf("找不到唯一研发任务：%s", owner.TaskID)
	}
	entry, err := a.Manifests.LoadTask(*config.TaskRoot, owner.TaskID)
	if err != nil {
		return empty, err
	}
	if required && !sameTagHistoryTaskPath(owner.TaskPath, entry.Path) {
		return empty, errors.New("Tag历史所属任务目录已变化，请重新确认")
	}
	if required && owner.TaskCreatedAt != entry.Manifest.CreatedAt {
		return empty, errors.New("Tag历史所属任务已重新创建，请重新确认")
	}
	return entry.Manifest, nil
}

func sameTagHistoryTaskPath(left, right string) bool {
	a, leftErr := filepath.Abs(left)
	b, rightErr := filepath.Abs(right)
	return leftErr == nil && rightErr == nil && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
