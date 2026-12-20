package platform

import (
	"context"
	"strings"
	"time"

	"silverwing-go/internal/codexdesktop"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/supervision"
)

// Resolve only a desktop account's visible, non-archived main thread. A
// directory match alone is insufficient: require either an explicit default
// binding or membership of the task's registered Codex project.
func (s *Service) SupervisionAccount(ctx context.Context, cfg domain.AppConfig, cwd, thread string) (string, string, error) {
	if !codexThreadIDPattern.MatchString(thread) {
		return "", "", supervision.ErrUnavailable
	}
	command, err := codexdesktop.ChatListCLI(ctx)
	if err != nil {
		return "", "", err
	}
	return s.supervisionAccount(ctx, cfg, command, cwd, thread)
}

func (s *Service) supervisionAccount(ctx context.Context, cfg domain.AppConfig, command, cwd, thread string) (string, string, error) {
	bound, err := s.BoundCodexThread(cwd)
	if err != nil {
		return "", "", err
	}
	var identity, relation string
	var pending bool
	err = s.withCodexDesktopRPCOptions(ctx, cfg, command, cwd, 4*time.Second, codexRPCSessionOptions{chatListOnly: true}, func(ctx context.Context, session *codexRPCSession) error {
		account, err := session.request(ctx, cfg, "account/read", map[string]any{"refreshToken": false}, 2*time.Second)
		if err != nil {
			return err
		}
		identity = supervision.AccountID(account)
		if identity == "" {
			return supervision.ErrUnavailable
		}
		explicit := bound != nil && strings.EqualFold(*bound, thread)
		project, err := session.findCodexProject(ctx, cfg, cwd)
		if err != nil {
			return err
		}
		if !explicit && project == "" {
			return supervision.ErrUnavailable
		}
		list := func(projectID string) error {
			query := map[string]any{"limit": 100, "sortKey": "updated_at", "archived": false, "currentAccountOnly": true, "useStateDbOnly": true}
			if projectID != "" {
				query["projectId"] = projectID
			} else {
				query["cwd"], query["projectId"] = cwd, nil
			}
			return session.walkCodexList(ctx, cfg, "thread/list", query, func(row map[string]any) error {
				if firstString(row, "id") != thread {
					return nil
				}
				_, ok, err := codexProjectThread(row, projectID, cwd)
				if err != nil || !ok || !codexdesktop.SameProjectDirectory(firstString(row, "cwd"), cwd) {
					return supervision.ErrUnavailable
				}
				if explicit {
					relation = "bound:" + thread
				} else if projectID != "" {
					relation = "project:" + projectID
				}
				return nil
			})
		}
		if project != "" {
			if err := list(project); err != nil {
				return err
			}
		}
		if explicit && relation == "" {
			if err := list(""); err != nil {
				return err
			}
		}
		if relation == "" {
			// Codex populates its sidebar index after the first submit hook
			// returns. Pin only the candidate identity; the caller must check
			// actual thread membership again before any review or delivery.
			pending = true
			relation = "project:" + project
			if explicit {
				relation = "bound:" + thread
			}
		}
		return nil
	})
	if err != nil {
		return "", "", err
	}
	current, err := s.BoundCodexThread(cwd)
	if err != nil || (current == nil) != (bound == nil) || current != nil && *current != *bound {
		return "", "", supervision.ErrUnavailable
	}
	if pending {
		return identity, relation, supervision.ErrNotIndexed
	}
	return identity, relation, nil
}
