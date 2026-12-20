package supervision

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
)

type hooksFileSnapshot struct {
	info os.FileInfo
	data []byte
}

func readHooksFile(path string) (hooksFileSnapshot, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return hooksFileSnapshot{}, nil
	}
	if err != nil {
		return hooksFileSnapshot{}, err
	}
	if !info.Mode().IsRegular() {
		return hooksFileSnapshot{}, errors.New("Codex hooks.json 必须是普通文件")
	}
	file, err := os.Open(path)
	if err != nil {
		return hooksFileSnapshot{}, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return hooksFileSnapshot{}, err
	}
	if !os.SameFile(info, opened) {
		return hooksFileSnapshot{}, errors.New("Codex hooks.json 在读取时已变更")
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return hooksFileSnapshot{}, err
	}
	return hooksFileSnapshot{info: opened, data: data}, nil
}

func writeHooksIfUnchanged(path string, before hooksFileSnapshot, data []byte) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".silverwing-hooks-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())

	mode := os.FileMode(0o600)
	if before.info != nil {
		mode = before.info.Mode().Perm()
	}
	if err = temporary.Chmod(mode); err == nil {
		_, err = temporary.Write(data)
	}
	if err == nil {
		err = temporary.Sync()
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}

	// The lock serializes Silverwing writers. Recheck the bytes and identity
	// after staging to detect edits by other programs before replacement.
	current, err := readHooksFile(path)
	if err != nil {
		return err
	}
	if before.info == nil && current.info == nil {
		return publishHooksFile(temporary.Name(), path, false)
	}
	if before.info == nil || current.info == nil || !os.SameFile(before.info, current.info) ||
		before.info.Mode() != current.info.Mode() || !bytes.Equal(before.data, current.data) {
		return errors.New("Codex hooks.json 已被其他进程修改，请重试")
	}
	return publishHooksFile(temporary.Name(), path, true)
}
