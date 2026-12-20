package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"silverwing-go/internal/documents"
	"silverwing-go/internal/domain"
	"silverwing-go/internal/storage"
	"silverwing-go/internal/taskprogress"
)

// Startup is the only consumer of the old materials journals. Normal reads,
// background projections, CLI writes and delivery receipts only use process.json.
type legacyProgressSource struct {
	scope   documents.MaterialsScope
	data    []byte
	move    bool
	receipt string
}

func legacyAnnualProgress(m domain.TaskManifest, config domain.AppConfig) (documents.MaterialsScope, bool) {
	m = documents.ResolveBoundTaskMaterials(m, config)
	return documents.AnnualScope(value(m.RequirementMaterials.WriteRoot))
}

func progressOwnerCounts(entries []storage.ManifestEntry, config domain.AppConfig) map[string]int {
	counts := make(map[string]int)
	for _, entry := range entries {
		if scope, ok := legacyAnnualProgress(entry.Manifest, config); ok {
			counts[strings.ToLower(scope.Owned)]++
		}
	}
	return counts
}

// The task lock is already held by startup reconciliation. The repository
// lock also excludes the old writer and both Git synchronizers during import.
func (a *App) importTaskProgress(t commandTask, owners map[string]int) error {
	local := documents.LocalTaskMaterials(t.Path)
	scopes := []documents.MaterialsScope{local}
	m := documents.ResolveBoundTaskMaterials(t.Manifest, t.config)
	if shared, ok := documents.AnnualScope(value(m.RequirementMaterials.WriteRoot)); ok && m.RequirementMaterials.Status == domain.MaterialsReady {
		scopes = append(scopes, shared)
	}
	var sources []legacyProgressSource
	backupDir := filepath.Join(a.Paths.Backups, "task-progress")
	for _, scope := range scopes {
		path := filepath.Join(scope.Owned, documents.LegacyTaskProgressFile)
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		// A tracked legacy file remains in place. Never pull in subsequent
		// remote edits after a verified import for this task identity.
		key := t.Manifest.TaskDirectoryName + "\x00" + t.Manifest.CreatedAt + "\x00" + t.Manifest.RequirementLink + "\x00" + path
		receipt := filepath.Join(backupDir, fmt.Sprintf("retained-%x.done", sha256.Sum256([]byte(key))))
		if info, err := os.Lstat(receipt); err == nil {
			if !info.Mode().IsRegular() {
				return errors.New("旧进展迁移回执异常")
			}
			if _, err := os.Lstat(filepath.Join(t.Path, documents.TaskProgressFile)); err == nil {
				continue
			} else if !os.IsNotExist(err) {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if scope != local {
			if err := validAnnualTaskMaterials(m, t.config); err != nil {
				return err
			}
			if owners[strings.ToLower(scope.Owned)] != 1 {
				return fmt.Errorf("多项任务共用同一份旧进展，已保留 %s", path)
			}
			release, err := MaterialsGitScope(a.Paths.Home, t.config).AcquireRepositoryLock()
			if err != nil {
				return err
			}
			defer release()
		}
		data, err := scope.ReadLegacyTaskProgress()
		if err != nil {
			return err
		}
		if data == nil {
			continue
		}
		move, err := a.canRetireProgress(t.config, scope)
		if err != nil {
			return err
		}
		sources = append(sources, legacyProgressSource{scope: scope, data: data, move: move, receipt: receipt})
	}
	if len(sources) == 0 {
		return nil
	}
	baseline, err := documents.ReadTaskProgress(t.Path)
	if err != nil {
		return err
	}
	var journals []taskprogress.Journal
	if baseline != nil {
		current, err := decodeTaskJournal(baseline)
		if err != nil {
			return fmt.Errorf("本机 process.json 无效，已保留全部文件：%w", err)
		}
		journals = append(journals, current)
	}
	for _, src := range sources {
		j, err := decodeTaskJournal(src.data)
		if err != nil {
			return fmt.Errorf("旧进展无效，已保留 %s：%w", src.scope.Owned, err)
		}
		journals = append(journals, j)
	}
	merged, err := taskprogress.Merge(t.progressRequirementID(), journals...)
	if err != nil {
		return err
	}
	// Prepare and verify every backup before touching even an existing
	// valid target. A failed import may be retried without losing a source.
	if err := documents.PrepareProgressBackups(a.Paths.Backups); err != nil {
		return err
	}
	for _, src := range sources {
		if err := src.backup(backupDir); err != nil {
			return err
		}
	}
	if baseline == nil || !reflect.DeepEqual(merged, journals[0]) {
		data, err := json.MarshalIndent(merged, "", "  ")
		if err != nil {
			return err
		}
		if err = documents.SaveTaskProgress(t.Path, baseline, append(data, '\n')); err != nil {
			return err
		}
	}
	// Re-open the durable copy. Verify entries, corrections and open work
	// before retiring either original. A retry can resume after this point.
	saved, err := documents.ReadTaskProgress(t.Path)
	if err != nil {
		return err
	}
	verified, err := decodeTaskJournal(saved)
	if err != nil || !reflect.DeepEqual(merged, verified) || !reflect.DeepEqual(merged.Snapshot(true), verified.Snapshot(true)) {
		return errors.New("本机进展回读校验失败，已保留旧文件")
	}
	for _, src := range sources {
		if !src.move {
			if err := storage.WriteFileAtomic(src.receipt, []byte(fmt.Sprintf("%x\n", sha256.Sum256(src.data))), 0600); err != nil {
				return err
			}
			continue
		}
		// A user may have staged the original while the import was running.
		if ok, err := a.canRetireProgress(t.config, src.scope); err != nil {
			return err
		} else if !ok {
			return errors.New("旧进展的 Git 状态已变化，已保留原文件")
		}
		if err := src.scope.RetireLegacyTaskProgress(src.data); err != nil {
			return err
		}
	}
	return nil
}

func (src legacyProgressSource) backup(folder string) error {
	dest := filepath.Join(folder, fmt.Sprintf("%x.json", sha256.Sum256(src.data)))
	if info, err := os.Lstat(dest); os.IsNotExist(err) {
		if err := storage.WriteFileAtomic(dest, src.data, 0600); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return errors.New("旧进展备份路径不是普通文件")
	}
	backup, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(src.data, backup) {
		return errors.New("迁移备份校验失败，已保留旧进展")
	}
	return nil
}

// Only a positive untracked result permits deletion in Git. A task may
// itself be inside a checkout. Preserve staged, tracked and ignored sources.
func (a *App) canRetireProgress(config domain.AppConfig, scope documents.MaterialsScope) (bool, error) {
	path := filepath.Join(scope.Owned, documents.LegacyTaskProgressFile)
	for root := scope.Owned; root != filepath.Dir(root); root = filepath.Dir(root) {
		if _, err := os.Lstat(filepath.Join(root, ".git")); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return false, err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return false, err
		}
		rel = filepath.ToSlash(rel)
		result, err := a.git(config).RunContext(context.Background(), root, 5*time.Second, true, true,
			"--literal-pathspecs", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--", rel)
		if err != nil {
			return false, err
		}
		return result.Stdout == "?? "+rel+"\x00", nil
	}
	// Only the private fallback can be retired without a repository.
	_, local := documents.LocalScope(scope.Owned)
	return local, nil
}
