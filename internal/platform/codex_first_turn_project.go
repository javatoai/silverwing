package platform

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"silverwing-go/internal/codexdesktop"
	"silverwing-go/internal/domain"
)

func (s *codexRPCSession) findCodexFirstTurnProject(ctx context.Context, cfg domain.AppConfig, cwd string) (string, error) {
	project, err := s.findCodexProject(ctx, cfg, cwd)
	if err == nil && project == "" {
		return "", errors.New("Codex 会话项目列表中没有与任务目录匹配的项目")
	}
	return project, err
}

// An unregistered directory is a valid lookup result, but never a valid
// target for creating a persistent first turn.
func (s *codexRPCSession) findCodexProject(ctx context.Context, cfg domain.AppConfig, cwd string) (string, error) {
	var match string
	err := s.walkCodexList(ctx, cfg, "project/list", map[string]any{"limit": 100}, func(project map[string]any) error {
		projectID := firstString(project, "id")
		roots, ok := project["roots"].([]any)
		if !ok || projectID == "" {
			return errors.New("无法读取 Codex 会话项目记录")
		}
		for _, item := range roots {
			root, _ := item.(map[string]any)
			path := firstString(root, "path")
			if path == "" {
				return errors.New("无法读取 Codex 会话项目目录")
			}
			if codexdesktop.SameProjectDirectory(path, cwd) {
				if match != "" && match != projectID {
					return errors.New("任务目录匹配到多个 Codex 会话项目")
				}
				match = projectID
			}
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("查询 Codex 会话项目失败：%w", err)
	}
	return match, nil
}

func (s *codexRPCSession) walkCodexList(ctx context.Context, cfg domain.AppConfig, method string, params map[string]any, visit func(map[string]any) error) error {
	ctx, cancel := context.WithTimeout(ctx, codexFirstTurnRequestTimeout)
	defer cancel()
	seenCursors := make(map[string]struct{})
	for {
		response, err := s.request(ctx, cfg, method, params, codexFirstTurnRequestTimeout)
		if err != nil {
			return err
		}
		items, ok := response["data"].([]any)
		if !ok {
			return errors.New("无法读取 Codex 列表")
		}
		for _, item := range items {
			entry, ok := item.(map[string]any)
			if !ok {
				return errors.New("无法读取 Codex 列表记录")
			}
			if err := visit(entry); err != nil {
				return err
			}
		}
		if response["nextCursor"] == nil {
			return nil
		}
		cursor, ok := response["nextCursor"].(string)
		if _, seen := seenCursors[cursor]; !ok || strings.TrimSpace(cursor) == "" || seen {
			return errors.New("Codex 列表的分页游标无效")
		}
		seenCursors[cursor] = struct{}{}
		params["cursor"] = cursor
	}
}
