//go:build !windows && !darwin

package codexdesktop

import (
	"context"
	"errors"
)

func readLocalProjectsSQLite(context.Context, string) ([]byte, error) {
	return nil, errors.New("当前系统暂不支持读取 Codex 桌面端的项目登记")
}
