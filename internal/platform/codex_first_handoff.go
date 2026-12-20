package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"silverwing-go/internal/codexdesktop"
)

func (s *Service) CodexDesktopFirstTurnCommand(ctx context.Context, verifiedCommand string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if filepath.IsAbs(verifiedCommand) {
		if info, err := os.Stat(verifiedCommand); err == nil && info.Mode().IsRegular() {
			return verifiedCommand, nil
		}
	}
	return codexdesktop.BundledCLI(ctx)
}

// OpenCodexFirstMessageDraft fills the composer using the registered desktop
// protocol. Opening this link does not send the message.
func (s *Service) OpenCodexFirstMessageDraft(ctx context.Context, cwd, message string) error {
	cwd, err := codexHandoffDirectory(cwd)
	if err != nil {
		return err
	}
	link, err := BuildCodexOpenURI(cwd, "", true)
	if err != nil {
		return err
	}
	return s.activateCodexDeepLink(ctx, link+"&prompt="+escapeCodexURIValue(message))
}

// BindCodexFirstThread keeps the exact chat available if desktop activation
// fails or a queue acknowledgement is lost.
func (s *Service) BindCodexFirstThread(ctx context.Context, cwd, threadID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cwd, err := codexHandoffDirectory(cwd)
	if err != nil {
		return err
	}
	if !codexThreadIDPattern.MatchString(threadID) {
		return fmt.Errorf("只能关联有效的 Codex 会话 ID")
	}
	threadID = strings.ToLower(threadID)
	return s.updateCodexBoundThread(cwd, &threadID, true)
}

// OpenCodexFirstThread optionally wakes the desktop-owned queue, then navigates
// to the same chat. Reopening never writes a new queue entry.
func (s *Service) OpenCodexFirstThread(ctx context.Context, cwd, threadID string, wake bool) error {
	cwd, err := codexHandoffDirectory(cwd)
	if err != nil {
		return err
	}
	if !codexThreadIDPattern.MatchString(threadID) {
		return fmt.Errorf("只能打开有效的 Codex 会话 ID")
	}
	link, err := BuildCodexOpenURI(cwd, threadID, false)
	if err != nil {
		return err
	}
	var wakeErr error
	if wake {
		wakeErr = s.activateCodexDeepLink(ctx, "codex://threads/wake/"+strings.ToLower(threadID))
	}
	return errors.Join(wakeErr, s.activateCodexDeepLink(ctx, link))
}

func codexHandoffDirectory(cwd string) (string, error) {
	if !filepath.IsAbs(cwd) {
		return "", fmt.Errorf("Codex 工作区路径必须是绝对路径")
	}
	cwd = filepath.Clean(cwd)
	info, err := os.Stat(cwd)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("Codex 工作区目录不存在：%s", cwd)
	}
	return cwd, nil
}
