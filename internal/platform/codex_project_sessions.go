package platform

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/codexdesktop"
	"silverwing-go/internal/domain"
)

// CodexProjectThread contains sidebar metadata only. Opening a chat never
// resumes a turn, changes the directory binding, or queues a message.
type CodexProjectThread struct {
	ID, Title string
	UpdatedAt time.Time
	Bound     bool
}

func (s *Service) CodexProjectThreads(ctx context.Context, cfg domain.AppConfig, cwd string) ([]CodexProjectThread, error) {
	cwd, err := codexHandoffDirectory(cwd)
	if err != nil {
		return nil, err
	}
	command, err := codexdesktop.ChatListCLI(ctx)
	if err != nil {
		return nil, err
	}
	return s.readCodexProjectThreads(ctx, cfg, command, cwd)
}

func (s *Service) readCodexProjectThreads(ctx context.Context, cfg domain.AppConfig, command, cwd string) ([]CodexProjectThread, error) {
	bound, err := s.codexBoundThread(cwd)
	if err != nil {
		return nil, err
	}
	var threads []CodexProjectThread
	seen := make(map[string]bool)
	opts := codexRPCSessionOptions{chatListOnly: true}
	err = s.withCodexDesktopRPCOptions(ctx, cfg, command, cwd, 15*time.Second, opts, func(ctx context.Context, session *codexRPCSession) error {
		project, err := session.findCodexProject(ctx, cfg, cwd)
		if err != nil {
			return err
		}
		list := func(projectID string) error {
			params := map[string]any{
				"limit": 100, "sortKey": "updated_at", "archived": false,
				"currentAccountOnly": true, "useStateDbOnly": true,
			}
			if projectID != "" {
				// Project members can use a separate worktree.
				params["projectId"] = projectID
			} else {
				params["cwd"], params["projectId"] = cwd, nil
			}
			return session.walkCodexList(ctx, cfg, "thread/list", params, func(row map[string]any) error {
				thread, visible, err := codexProjectThread(row, projectID, cwd)
				if err != nil || !visible || seen[thread.ID] {
					return err
				}
				seen[thread.ID] = true
				thread.Bound = bound != nil && strings.EqualFold(thread.ID, *bound)
				threads = append(threads, thread)
				return nil
			})
		}
		if project != "" {
			if err := list(project); err != nil {
				return err
			}
		}
		// The desktop sidebar also includes unassigned chats in the exact
		// directory, even after that directory becomes a registered project.
		return list("")
	})
	if err != nil {
		return nil, fmt.Errorf("查询 Codex 会话失败：%w", err)
	}
	slices.SortStableFunc(threads, func(a, b CodexProjectThread) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return threads, nil
}

func codexProjectThread(row map[string]any, project, cwd string) (CodexProjectThread, bool, error) {
	var thread CodexProjectThread
	// thread/list defaults to interactive sources. Also reject children,
	// attached chats and temporary threads from older servers.
	source, _ := row["source"].(string)
	sourceObject, _ := row["source"].(map[string]any)
	if sourceObject["subAgent"] != nil || strings.HasPrefix(source, "subAgent") || source == "exec" ||
		row["parentThreadId"] != nil || row["attachedToThreadId"] != nil || row["ephemeral"] == true || row["archived"] == true {
		return thread, false, nil
	}
	if firstString(row, "projectId") != project || (project == "" && !codexdesktop.SameProjectDirectory(firstString(row, "cwd"), cwd)) {
		return thread, false, errors.New("会话与当前 Codex 项目不匹配")
	}
	id := firstString(row, "id")
	updated, ok := row["updatedAt"].(float64)
	if !codexThreadIDPattern.MatchString(id) || !ok || updated <= 0 || row["ephemeral"] != false || source == "" {
		return thread, false, errors.New("Codex 返回的会话信息不完整")
	}
	thread.ID = strings.ToLower(id)
	thread.UpdatedAt = time.Unix(int64(updated), 0)
	thread.Title = strings.Join(strings.Fields(firstString(row, "name", "preview")), " ")
	if thread.Title == "" {
		thread.Title = "未命名会话 · " + thread.ID[:8]
	}
	if title := []rune(thread.Title); len(title) > 120 {
		thread.Title = string(title[:120]) + "…"
	}
	return thread, true, nil
}

// ActivateCodexChat only follows a desktop URI. An empty ID opens a blank
// composer at cwd. Selection and membership are checked by the task reader.
func (s *Service) ActivateCodexChat(ctx context.Context, cwd, id string) error {
	cwd, err := codexHandoffDirectory(cwd)
	if err != nil {
		return err
	}
	link, err := BuildCodexOpenURI(cwd, id, id == "")
	if err != nil {
		return err
	}
	return s.activateCodexDeepLink(ctx, link)
}
