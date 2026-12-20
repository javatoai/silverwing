//go:build !windows

package progressnotify

import "context"

// Show 在非 Windows 平台为空实现。
func Show(ctx context.Context, task, kind, title, id string) error {
	return nil
}
