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
	ctx, cancel := context.WithTimeout(ctx, codexFirstTurnRequestTimeout)
	defer cancel()
	params := map[string]any{"limit": 100}
	seenCursors := make(map[string]struct{})
	var match string
	for {
		response, err := s.request(ctx, cfg, "project/list", params, codexFirstTurnRequestTimeout)
		if err != nil {
			return "", fmt.Errorf("查询 Codex 会话项目失败：%w", err)
		}
		projects, ok := response["data"].([]any)
		if !ok {
			return "", errors.New("无法读取 Codex 会话项目列表")
		}
		for _, item := range projects {
			project, _ := item.(map[string]any)
			projectID := firstString(project, "id")
			roots, ok := project["roots"].([]any)
			if !ok || projectID == "" {
				return "", errors.New("无法读取 Codex 会话项目记录")
			}
			for _, item := range roots {
				root, _ := item.(map[string]any)
				path := firstString(root, "path")
				if path == "" {
					return "", errors.New("无法读取 Codex 会话项目目录")
				}
				if codexdesktop.SameProjectDirectory(path, cwd) {
					if match != "" && match != projectID {
						return "", errors.New("任务目录匹配到多个 Codex 会话项目")
					}
					match = projectID
				}
			}
		}
		if response["nextCursor"] == nil {
			break
		}
		cursor, ok := response["nextCursor"].(string)
		_, seen := seenCursors[cursor]
		if !ok || strings.TrimSpace(cursor) == "" || seen {
			return "", errors.New("Codex 会话项目列表的分页游标无效")
		}
		seenCursors[cursor] = struct{}{}
		params["cursor"] = cursor
	}
	if match == "" {
		return "", errors.New("Codex 会话项目列表中没有与任务目录匹配的项目")
	}
	return match, nil
}
