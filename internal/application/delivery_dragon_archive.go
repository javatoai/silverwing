package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/dragon"
)

// Desktop receipts outlive the current task manifest. Read them directly
// under the caller's approval lock. Desktop saves replace the record
// atomically, so this read never needs the desktop's submission lock.
func (a *App) confirmDragonArchiveOwner(ctx context.Context, task commandTask, account string, requirement domain.FeishuWorkItemLink, row dragon.Summary, approval dragon.Approval) (bool, error) {
	manifest := task.Manifest
	store := a.dragonQAStore(DragonQATask{TaskID: manifest.TaskDirectoryName, TaskCreatedAt: manifest.CreatedAt, TaskPath: task.Path})
	dir := filepath.Dir(store.path)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, errors.New("青龙提测存档不是普通目录")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil {
		return false, err
	}
	if !os.SameFile(info, opened) {
		return false, errors.New("青龙提测存档目录已变化，请重新核对")
	}
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return false, err
	}
	confirmed := false
	pendingRecovery := false
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		name := file.Name()
		if !isDragonQAArchiveName(name) {
			continue
		}
		record, err := readDragonQAArchive(root, name)
		if err != nil {
			return false, fmt.Errorf("无法核对本机青龙提测存档 %s：%w", name, err)
		}
		receipt, _ := record.approvalReceipt(approval.ID)
		if receipt == nil {
			if record.Phase != DragonQAUnknown && record.Phase != DragonQASubmitting {
				continue
			}
			if record.ApprovalID != approval.ID {
				// A lost response without an ID can never confirm ownership.
				// If the desktop could recover this approval, defer the import
				// until an operator verifies the original submission.
				if record.ApprovalID == "" && record.Account == account && record.matchesArchivedRequirement(requirement) &&
					record.couldRecoverFrom(row) && record.matchesRecoveryDetail(row.ID, approval) {
					pendingRecovery = true
				}
				continue
			}
			receipt = &record
		}
		// The digest includes the task creation identity. Matching the
		// name inside the receipt alone would accept a recreated task.
		if !strings.EqualFold(name, filepath.Base(store.path)) || receipt.TaskID != manifest.TaskDirectoryName {
			return false, errors.New("该青龙审批已有其他任务的提测回执，请核对原任务")
		}
		if receipt.Account != account {
			return false, errors.New("请使用原提测回执的 Dragon 账号核对审批")
		}
		if !receipt.matchesArchivedRequirement(requirement) {
			return false, errors.New("青龙审批的原提测需求与当前任务关联不一致")
		}
		if receipt.Phase != DragonQAApproved {
			return false, errors.New("该青龙审批回执待核实，请先到原任务核对审批结果")
		}
		confirmed = true
	}
	if pendingRecovery && !confirmed {
		return false, errors.New("该青龙审批匹配本机待核实的提测记录，请先到原任务核对审批结果")
	}
	return confirmed, nil
}

func (r dragonQARecord) matchesArchivedRequirement(requirement domain.FeishuWorkItemLink) bool {
	if r.RequirementID != requirement.WorkItemID {
		return false
	}
	if r.RequirementURL == "" {
		return true
	}
	linked := domain.ParseFeishuWorkItemLink(r.RequirementURL)
	return linked != nil && linked.Space == requirement.Space && linked.Kind == requirement.Kind && linked.WorkItemID == requirement.WorkItemID
}

func isDragonQAArchiveName(name string) bool {
	const hashSize = sha256.Size * 2
	if len(name) != hashSize+len(".json") || !strings.EqualFold(name[hashSize:], ".json") {
		return false
	}
	_, err := hex.DecodeString(name[:hashSize])
	return err == nil
}

func readDragonQAArchive(root *os.Root, name string) (dragonQARecord, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return dragonQARecord{}, err
	}
	if !info.Mode().IsRegular() {
		return dragonQARecord{}, errors.New("提测回执不是普通文件")
	}
	file, err := root.Open(name)
	if err != nil {
		return dragonQARecord{}, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return dragonQARecord{}, err
	}
	if !os.SameFile(info, opened) {
		return dragonQARecord{}, errors.New("核对期间提测回执已变化，请重试")
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return dragonQARecord{}, err
	}
	return decodeDragonQARecord(data)
}
