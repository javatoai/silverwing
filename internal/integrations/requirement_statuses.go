package integrations

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/process"
)

const requirementStatusBatchSize = 50

type RequirementStatusesReadResult struct {
	Items []RequirementStatusReadItem `json:"items"`
}

type RequirementStatusReadItem struct {
	URL        string `json:"url"`
	Status     string `json:"status,omitempty"`
	Error      string `json:"error,omitempty"`
	CacheError string `json:"cacheError,omitempty"`
	FetchedAt  int64  `json:"fetchedAt,omitempty"`
}

func (s *Service) requirementStatuses(ctx context.Context, config domain.AppConfig, payload map[string]any) (RequirementStatusesReadResult, error) {
	urls := stringSlice(payload, "urls")
	result := RequirementStatusesReadResult{Items: make([]RequirementStatusReadItem, 0, len(urls))}
	seen := make(map[string]bool, len(urls))
	targets := make([]domain.ParticipatedWorkItem, 0, len(urls))
	projects := make(map[string]map[string][]int)
	for _, url := range urls {
		if seen[url] {
			continue
		}
		seen[url] = true
		index := len(result.Items)
		item, err := requirementMetadataTarget(config, url, "")
		row := RequirementStatusReadItem{URL: url}
		if err != nil {
			row.Error = err.Error()
		} else {
			ids := projects[item.ProjectKey]
			if ids == nil {
				ids = make(map[string][]int)
				projects[item.ProjectKey] = ids
			}
			id := strings.TrimLeft(item.ID, "0")
			if id == "" {
				id = "0"
			}
			ids[id] = append(ids[id], index)
		}
		result.Items = append(result.Items, row)
		targets = append(targets, item)
	}
	if len(projects) == 0 {
		return result, nil
	}

	expected, _, err := expectedRequirementIdentity(payload)
	if err != nil {
		return RequirementStatusesReadResult{}, err
	}
	cacheOnly := boolValue(payload, "cacheOnly")
	probe := s.requirementCacheIdentity
	if cacheOnly {
		// Only the normal startup identity check may authorize a cache hit.
		// Never start another CLI process during the local read.
		confirmed, err := s.confirmedRequirementIdentityForConfig(ctx, config, expected)
		if err != nil || !confirmed {
			return result, err
		}
		probe = nil
	}
	session, loggedOut, err := s.requirementIdentityFor(ctx, config, expected, !cacheOnly, probe)
	if err != nil {
		return RequirementStatusesReadResult{}, err
	}
	if loggedOut {
		return RequirementStatusesReadResult{}, &RequirementIdentityChangedError{State: requirementIdentityLoggedOut}
	}
	if cacheOnly {
		for index, target := range targets {
			if err := ctx.Err(); err != nil {
				return RequirementStatusesReadResult{}, err
			}
			row := &result.Items[index]
			if row.Error != "" {
				continue
			}
			saved, _, err := s.readRequirementMetadataCache(requirementCacheKey("metadata", session.raw, target))
			if err == nil && saved != nil && saved.Data.Status != nil {
				row.Status, row.FetchedAt = *saved.Data.Status, saved.Data.statusTime()
			}
		}
		if err := s.verifyRequirementIdentitySession(ctx, config, session.raw, session.generation); err != nil {
			return RequirementStatusesReadResult{}, err
		}
		return result, nil
	}

	for _, project := range sortedKeys(projects) {
		indexes := projects[project]
		for ids := range slices.Chunk(sortedKeys(indexes), requirementStatusBatchSize) {
			fetchedAt := requirementUnixMillis()
			rows, err := s.readRequirementStatusBatch(ctx, config, project, ids)
			if process.IsCleanupFailure(err) {
				return RequirementStatusesReadResult{}, err
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return RequirementStatusesReadResult{}, ctxErr
			}
			for _, id := range ids {
				row, found := rows[id]
				switch {
				case err != nil:
					row.Error = err.Error()
				case !found:
					row.Error = "Meegle 未返回此工作项的状态"
				case row.Status != "":
					row.FetchedAt = fetchedAt
				}
				for _, index := range indexes[id] {
					row.URL = result.Items[index].URL
					result.Items[index] = row
				}
			}
		}
	}
	if err := s.verifyRequirementRefresh(ctx, config, session.raw); err != nil {
		return RequirementStatusesReadResult{}, err
	}
	if err := s.verifyRequirementIdentitySession(ctx, config, session.raw, session.generation); err != nil {
		return RequirementStatusesReadResult{}, err
	}
	for index, target := range targets {
		row := &result.Items[index]
		if row.Error != "" || row.Status == "" || row.FetchedAt <= 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return RequirementStatusesReadResult{}, err
		}
		if err := s.saveRequirementStatus(session.raw, target, row); err != nil {
			row.CacheError = "需求状态缓存失败：" + err.Error()
		}
	}
	return result, nil
}

// Share the metadata commit lock without superseding a concurrent full read.
// Only the status has been observed by +batch-get.
func (s *Service) saveRequirementStatus(identity string, item domain.ParticipatedWorkItem, row *RequirementStatusReadItem) error {
	key := requirementCacheKey("metadata", identity, item)
	s.requirementReads.mu.Lock()
	defer s.requirementReads.mu.Unlock()
	saved, _, err := s.readRequirementMetadataCache(key)
	if err != nil {
		return err
	}
	data := RequirementMetadataReadResult{ID: item.ID, ProjectKey: item.ProjectKey, Type: item.Type}
	if saved != nil {
		data = saved.Data
		if data.Status != nil && data.statusTime() > row.FetchedAt {
			row.Status, row.FetchedAt = *data.Status, data.statusTime()
			return nil
		}
	}
	data.setStatus(&row.Status, row.FetchedAt)
	_, err = s.writeRequirementMetadataCache(key, data, data.FetchedAt)
	return err
}

func (s *Service) readRequirementStatusBatch(ctx context.Context, config domain.AppConfig, project string, ids []string) (map[string]RequirementStatusReadItem, error) {
	command, err := s.runMeegle(ctx, config, []string{
		"workitem", "+batch-get", "--project-key", project, "--work-item-ids", strings.Join(ids, ","),
		"--fields", "work_item_status", "--format", "json",
	}, 90*time.Second, "读取需求状态")
	if err != nil {
		return nil, err
	}
	data, err := decodeJSON(command.Stdout)
	root := object(data)
	if err != nil || root == nil || meegleResponseFailed(root) {
		return nil, errors.New("Meegle 批量读取需求状态返回了无效结果")
	}
	return s.decodeRequirementStatusBatch(config, root, ids), nil
}

func (s *Service) decodeRequirementStatusBatch(config domain.AppConfig, data map[string]any, ids []string) map[string]RequirementStatusReadItem {
	requested := make(map[string]bool, len(ids))
	for _, id := range ids {
		requested[id] = true
	}
	rows := make(map[string]RequirementStatusReadItem, len(ids))
	for _, value := range array(data["results"]) {
		id := text(at(value, "work_item_id"))
		if !requested[id] {
			continue
		}
		name, _ := at(value, "data", "work_item_attribute", "work_item_status", "name").(string)
		status := strings.TrimSpace(name)
		_, duplicate := rows[id]
		switch {
		case duplicate:
			rows[id] = RequirementStatusReadItem{Error: "Meegle 返回了重复的工作项状态"}
		case status == "":
			rows[id] = RequirementStatusReadItem{Error: "Meegle 未返回此工作项的状态"}
		default:
			rows[id] = RequirementStatusReadItem{Status: status}
		}
	}
	for _, value := range array(data["errors"]) {
		id := text(at(value, "work_item_id"))
		if !requested[id] {
			continue
		}
		message := text(at(value, "message"))
		if message == "" {
			message = "Meegle 未能读取此工作项的状态"
		}
		rows[id] = RequirementStatusReadItem{Error: truncateRunes(s.safeDiagnostic(config, message), 200)}
	}
	return rows
}
