package production

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

// BatchRecordToken binds a confirmation to all fields of the loaded record.
// It is transient confirmation data, never part of the on-disk format.
func BatchRecordToken(b Batch) (string, error) {
	data, err := json.Marshal(b)
	if err != nil {
		return "", err
	}
	token := sha256.Sum256(data)
	return hex.EncodeToString(token[:]), nil
}

// Delete removes only an ended batch's local JSON record. In particular it
// never resolves a repository, contacts a remote, or cleans retained worktrees.
func (s *Service) Delete(ctx context.Context, id, expectedToken string) error {
	return s.deleteConfirmedRecord(ctx, id, expectedToken, true, func(current Batch) error {
		if !current.Ended {
			return errors.New("只能删除已结束的生产批次")
		}
		return nil
	})
}

// ClearOldRelease discards the confirmed active history record in one locked
// operation. A failed removal leaves the batch and its recovery data intact.
func (s *Service) ClearOldRelease(ctx context.Context, id, serviceID, expectedToken string) error {
	return s.deleteConfirmedRecord(ctx, id, expectedToken, false, func(current Batch) error {
		return confirmOldRelease(current, serviceID)
	})
}

// A single-batch reset is an explicit choice to discard that batch. The
// all-services action must also protect unresolved operations and builds.
func (s *Service) ClearOldHistoryRecord(ctx context.Context, id, serviceID, expectedToken string) error {
	return s.deleteConfirmedRecord(ctx, id, expectedToken, false, func(current Batch) error {
		if err := confirmOldRelease(current, serviceID); err != nil {
			return err
		}
		if reason := BatchEndBlocker(current); reason != "" {
			return errors.New(reason)
		}
		return nil
	})
}

func confirmOldRelease(current Batch, serviceID string) error {
	if serviceID == "" || current.Target.ServiceID != serviceID || !current.IsOldRelease(time.Now()) {
		return errors.New("旧发布批次已变化，请重新读取后确认")
	}
	return nil
}

func (s *Service) deleteConfirmedRecord(ctx context.Context, id, expectedToken string, missingOK bool, eligible func(Batch) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if token, err := hex.DecodeString(expectedToken); err != nil || len(token) != sha256.Size {
		return errors.New("请重新打开批次并确认删除")
	}
	return s.withBatchRecordLock(id, func() error {
		current, err := s.Store.Load(id)
		if missingOK && os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := eligible(current); err != nil {
			return err
		}
		token, err := BatchRecordToken(current)
		if err != nil {
			return err
		}
		if token != expectedToken {
			return errors.New("批次记录已变化，请重新打开后确认删除")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.BeforeBatchDelete != nil {
			if err := s.BeforeBatchDelete(ctx, current); err != nil {
				return fmt.Errorf("未能保全生产交付回执，原批次仍保留：%w", err)
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return s.Store.remove(id)
	})
}
