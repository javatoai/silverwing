package documents

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"silverwing-go/internal/storage"
)

const (
	TaskProgressFile       = "process.json"
	LegacyTaskProgressFile = "任务进展.json"
	maxProgressFileSize    = 16 << 20
)

// Only the journal at the top of the task's own materials is managed by
// sw. Temporary files and similarly named documents elsewhere stay ordinary.
func (s MaterialsScope) IsTaskProgress(path string) bool {
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.Root, path)
	}
	if s.Owned == "" || !samePathName(path, filepath.Join(s.Owned, LegacyTaskProgressFile)) {
		return false
	}
	scope, ok := TaskMaterialsScope(s.Owned)
	return ok && samePathName(scope.Root, s.Root)
}

// An absent file and a damaged empty file are distinct.
func readProgressFile(dir, name string) ([]byte, error) {
	path, err := safePath(dir, name, true)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || isUnsafeDirectory(info, path) {
		return nil, fmt.Errorf("进展文件必须是普通文件：%s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("读取进展时文件已变化，请重试")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxProgressFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxProgressFileSize {
		return nil, fmt.Errorf("进展文件超过 16 MiB：%s", path)
	}
	return data, nil
}

func (s MaterialsScope) progressScope() (MaterialsScope, error) {
	if s.local() {
		return s.canonicalLocalScope()
	}
	if scope, ok := AnnualScope(s.Owned); ok && scope == s {
		return scope, nil
	}
	return MaterialsScope{}, errors.New("无法确认本人资料目录")
}

// ReadLegacyTaskProgress is only for the one-time import. Never write a
// progress journal through a materials scope.
func (s MaterialsScope) ReadLegacyTaskProgress() ([]byte, error) {
	scope, err := s.progressScope()
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(scope.Owned); os.IsNotExist(err) {
		return nil, nil
	}
	return readProgressFile(scope.Owned, LegacyTaskProgressFile)
}

func ReadTaskProgress(taskPath string) ([]byte, error) {
	dir, err := validatedLocalTaskPath(taskPath)
	if err != nil {
		return nil, err
	}
	return readProgressFile(dir, TaskProgressFile)
}

// The caller holds the task lock. Pin the directory and compare the baseline
// before replacing the journal, including the absent vs empty distinction.
func SaveTaskProgress(taskPath string, baseline, data []byte) error {
	if len(data) > maxProgressFileSize {
		return errors.New("进展文件超过 16 MiB，未写入")
	}
	dir, err := validatedLocalTaskPath(taskPath)
	if err != nil {
		return err
	}
	directory, err := captureMaterialsDirectory(dir, false)
	if err != nil {
		return err
	}
	defer directory.close()
	current, err := readProgressFile(dir, TaskProgressFile)
	if err != nil {
		return err
	}
	if (current == nil) != (baseline == nil) || !bytes.Equal(current, baseline) {
		return errors.New("进展已被其他操作更新，请重新查询")
	}
	if err := directory.check(); err != nil {
		return err
	}
	return storage.WriteFileAtomic(filepath.Join(dir, TaskProgressFile), data, 0o600)
}

// PrepareProgressBackups creates the two application-owned levels without
// following symlinks or junctions into a different directory.
func PrepareProgressBackups(backups string) error {
	for _, dir := range []string{backups, filepath.Join(backups, "task-progress")} {
		if err := validateRealAncestors(dir, true); err != nil {
			return err
		}
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		if _, err := validatedLocalTaskPath(dir); err != nil {
			return err
		}
	}
	return nil
}

// Call only after checking Git ownership and verifying the imported copy.
func (s MaterialsScope) RetireLegacyTaskProgress(expected []byte) error {
	scope, err := s.progressScope()
	if err != nil {
		return err
	}
	directory, err := captureMaterialsDirectory(scope.Owned, false)
	if err != nil {
		return err
	}
	defer directory.close()
	current, err := scope.ReadLegacyTaskProgress()
	if err != nil || current == nil || !bytes.Equal(current, expected) {
		return errors.New("旧进展在迁移过程中发生变化，已保留原文件")
	}
	if err := directory.check(); err != nil {
		return err
	}
	return os.Remove(filepath.Join(scope.Owned, LegacyTaskProgressFile))
}
