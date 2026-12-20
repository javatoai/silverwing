package production

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/snowball/genbuapi"
)

const tagRebuildWait = 2 * time.Minute

type tagRebuildAttempt struct {
	RequestedAt  string                  `json:"requestedAt"`
	Previous     domain.GenbuStageStatus `json:"previous"`
	PreviousTime string                  `json:"previousTime,omitempty"`
}

func (a tagRebuildAttempt) waiting() bool {
	requestedAt, err := time.Parse(time.RFC3339Nano, a.RequestedAt)
	return err == nil && time.Since(requestedAt) < tagRebuildWait
}

func (tag Tag) CanRebuild() bool {
	return tag.Status.Build != domain.GenbuBuilding && (tag.Rebuild == nil || !tag.Rebuild.waiting())
}

type genbuTagRebuilder interface {
	rebuildTag(context.Context, domain.AppConfig, string, string) (domain.GenbuTagProbeStatus, error)
}

// RebuildTag resubmits an existing Genbu build for the confirmed record.
func (s *Service) RebuildTag(ctx context.Context, id string, target Target, name, commit, object string) (Batch, error) {
	var batch Batch
	err := s.withBatchRecordLock(id, func() error {
		var err error
		batch, err = s.Store.Load(id)
		if err != nil {
			return err
		}
		if batch.Ended || batch.Target != target || target.GenbuService == "" {
			return errors.New("生产批次或 Genbu 服务已变化，请重新确认")
		}
		index := slices.IndexFunc(batch.Tags, func(tag Tag) bool {
			return tag.Name == name && tag.Commit == commit && tag.Object == object
		})
		if index < 0 || name == "" {
			return errors.New("生产 Tag 记录已变化，请重新确认")
		}
		tag := &batch.Tags[index]
		if !tag.CanRebuild() {
			return errors.New("此 Tag 正在构建或等待确认，请先查看构建状态")
		}
		rebuilder, ok := s.Genbu.(genbuTagRebuilder)
		if !ok {
			return errors.New("Genbu 客户端不支持重新构建")
		}
		return s.withTargetLock(ctx, target, func(cfg domain.AppConfig) error {
			service, err := cfg.Service(target.ServiceID)
			if err != nil || !service.GenbuProbeEnabled || service.GenbuServiceName != target.GenbuService {
				return errors.New("此服务的 Genbu 连接不可用，请重新核对配置")
			}
			status, submitErr := rebuilder.rebuildTag(ctx, cfg, target.GenbuService, tag.Name)
			switch {
			case errors.Is(submitErr, genbuapi.ErrTagRebuildRunning):
				tag.Status = status
			case submitErr == nil || errors.Is(submitErr, genbuapi.ErrTagRebuildSubmitUnknown):
				tag.Rebuild = &tagRebuildAttempt{RequestedAt: timestamp(), Previous: status.Build, PreviousTime: status.BuildStepTime}
				status.Build, status.BuiltCompletedAt = domain.GenbuInitial, nil
				if submitErr != nil {
					status.Build = domain.GenbuUnknown
					message := submitErr.Error()
					status.FailureReason = &message
				}
				tag.Status = status
			default:
				return submitErr
			}
			if err := s.save(&batch); err != nil {
				return errors.Join(submitErr, fmt.Errorf("Genbu 已响应，但无法保存本地构建状态，请先核对 Genbu：%w", err))
			}
			return submitErr
		})
	})
	return batch, err
}

func (tag *Tag) observeBuild(status domain.GenbuTagProbeStatus) {
	if attempt := tag.Rebuild; attempt != nil {
		switch status.Build {
		case domain.GenbuBuilding:
			tag.Status = normalizeStatus(status)
			return
		case domain.GenbuSuccess, domain.GenbuFailed:
			if status.Build != attempt.Previous || (status.BuildStepTime != "" && status.BuildStepTime != attempt.PreviousTime) {
				tag.Rebuild = nil
			}
		}
		if tag.Rebuild != nil {
			// The last finished build can still be returned just after submission.
			if !attempt.waiting() && tag.Status.Build != domain.GenbuBuilding {
				message := "Genbu 尚未显示本次重新构建，请查看构建日志或刷新状态。"
				tag.Status.Build, tag.Status.FailureReason = domain.GenbuUnknown, &message
			}
			return
		}
	}
	tag.Status = normalizeStatus(status)
}
