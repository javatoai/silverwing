package codexdesktop

import (
	"context"
	"errors"
	"os/exec"
)

func readLocalProjectsSQLite(ctx context.Context, path string) ([]byte, error) {
	output, err := exec.CommandContext(ctx, "/usr/bin/sqlite3", "-readonly", "-batch", "-noheader", "-init", "/dev/null", path, localProjectQuery).Output()
	if len(output) > maxProjectRegistrySize {
		return nil, errors.New("Codex 项目登记数据过大")
	}
	return output, err
}
