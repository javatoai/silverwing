package production

import (
	"context"
	"errors"
)

type BatchEndSelection struct {
	BatchID     string `json:"batchId"`
	ServiceID   string `json:"serviceId"`
	RecordToken string `json:"recordToken"`
}

type BatchEndResult struct {
	BatchID   string `json:"batchId"`
	ServiceID string `json:"serviceId"`
	Batch     *Batch `json:"batch,omitempty"`
	Error     string `json:"error,omitempty"`
}

func BatchEndBlocker(b Batch) string {
	if b.Ended {
		return "该批次已结束"
	}
	if b.Intent != nil || b.Phase == "CONFLICT" || b.Phase == "ABORTING" || b.Phase == "PAUSED" ||
		b.Phase == "WAITING_MR" || b.Phase == "MR_REQUIRED" || b.Phase == "PUSH_TAG" {
		return "请先处理尚未完成的发布操作"
	}
	for _, tag := range b.Tags {
		if tag.PushedAt == "" || !tag.confirmedBuildResult() {
			return "请先核对未结束或未确认的 Tag 构建"
		}
	}
	return ""
}

// EndSelected ends reviewed records individually under their record locks.
// Each result names the original row even when another row cannot be ended.
func (s *Service) EndSelected(ctx context.Context, selected []BatchEndSelection) ([]BatchEndResult, error) {
	if len(selected) == 0 {
		return nil, errors.New("请先选择要结束的生产批次")
	}
	seen := make(map[string]bool, len(selected))
	for _, item := range selected {
		if !batchIDPattern.MatchString(item.BatchID) || item.ServiceID == "" || item.RecordToken == "" || seen[item.BatchID] {
			return nil, errors.New("批次选择无效或重复，请重新选择")
		}
		seen[item.BatchID] = true
	}
	results := make([]BatchEndResult, 0, len(selected))
	for _, item := range selected {
		row := BatchEndResult{BatchID: item.BatchID, ServiceID: item.ServiceID}
		err := s.withBatchRecordLock(item.BatchID, func() error {
			b, err := s.Store.Load(item.BatchID)
			if err != nil {
				return err
			}
			token, err := BatchRecordToken(b)
			if err != nil {
				return err
			}
			if b.Target.ServiceID != item.ServiceID || token != item.RecordToken {
				return errors.New("批次记录已变化，请重新核对后确认")
			}
			if reason := BatchEndBlocker(b); reason != "" {
				return errors.New(reason)
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			b.Ended, b.Phase, b.Message = true, "ENDED", "批次已结束，分支、Tag 和工作区记录保留"
			b.TagPlan = nil
			if err := s.save(&b); err != nil {
				return err
			}
			row.Batch = &b
			return nil
		})
		if err != nil {
			row.Error = err.Error()
		}
		results = append(results, row)
	}
	return results, nil
}
