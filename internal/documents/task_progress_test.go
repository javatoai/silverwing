package documents

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTaskProgressFileGuards(t *testing.T) {
	scope := LocalTaskMaterials(t.TempDir())
	data, err := ReadTaskProgress(scope.Base)
	if data != nil || err != nil {
		t.Fatal(string(data), err)
	}
	if _, err := os.Stat(scope.Owned); !os.IsNotExist(err) {
		t.Fatal("lookup prepared directories")
	}
	if err := SaveTaskProgress(scope.Base, nil, []byte("original")); err != nil {
		t.Fatal(err)
	}
	if err := SaveTaskProgress(scope.Base, nil, []byte("wrong")); err == nil {
		t.Fatal("replaced an unexpected file")
	}
	if err := SaveTaskProgress(scope.Base, []byte("stale"), []byte("wrong")); err == nil {
		t.Fatal("accepted stale progress")
	}
	data, err = ReadTaskProgress(scope.Base)
	if err != nil || string(data) != "original" {
		t.Fatal(string(data), err)
	}
	if err := SaveTaskProgress(scope.Base, data, []byte("next")); err != nil {
		t.Fatal(err)
	}
	data, err = ReadTaskProgress(scope.Base)
	if err != nil || string(data) != "next" {
		t.Fatal(string(data), err)
	}
}

func TestTaskProgressFileRejectsSymlinks(t *testing.T) {
	for _, dir := range []bool{true, false} {
		outside := t.TempDir()
		file := filepath.Join(outside, TaskProgressFile)
		if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
		scope := LocalTaskMaterials(t.TempDir())
		target, link := file, filepath.Join(scope.Base, TaskProgressFile)
		if dir {
			scope.Base = filepath.Join(scope.Base, "alias")
			target, link = outside, scope.Base
		}
		if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if _, err := ReadTaskProgress(scope.Base); err == nil {
			t.Fatal("read through link")
		}
		if err := SaveTaskProgress(scope.Base, []byte("keep"), []byte("overwritten")); err == nil {
			t.Fatal("wrote through link")
		}
		if raw, err := os.ReadFile(file); err != nil || string(raw) != "keep" {
			t.Fatal(string(raw), err)
		}
	}
}
