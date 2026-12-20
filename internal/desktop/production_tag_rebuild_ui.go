package desktop

import (
	"slices"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
)

const (
	productionRebuildTagAction = "production.rebuild-tag"
	productionTagRebuildLabel  = "重新构建"
)

func (s *app) productionTagRebuildAvailable(v *productionView, b production.Batch) bool {
	if b.Ended || v == nil || v.Selection != b.Target.Selection || strings.TrimSpace(b.Target.GenbuService) == "" || !s.productionAvailable() {
		return false
	}
	cfg, err := s.readCurrentAppConfig()
	if err != nil {
		return false
	}
	service, err := cfg.Service(b.Target.ServiceID)
	return err == nil && service.Enabled && service.GenbuProbeEnabled && service.GenbuServiceName == b.Target.GenbuService
}

func (s *app) confirmProductionTagRebuild(v *productionView, b production.Batch, tag production.Tag) {
	if !s.productionDisplayedBatchCurrent(v, b) {
		return
	}
	selected := s.productionConfirmationCurrent(v)
	profile := s.snapshot.ProfileID
	current := func() bool {
		if !selected() || s.snapshot.ProfileID != profile || v.Busy || !s.productionDisplayedBatchCurrent(v, b) {
			return false
		}
		active := s.productionBatch(v)
		return s.productionTagRebuildAvailable(v, *active) && slices.ContainsFunc(active.Tags, func(item production.Tag) bool {
			return item.Name == tag.Name && item.Commit == tag.Commit && item.Object == tag.Object && item.CanRebuild()
		})
	}
	if !current() || !s.showConfirmationDialog("重新构建生产 Tag", "", "", []confirmationDialogButton{
		{label: productionTagRebuildLabel, primary: true}, {label: "取消"},
	}, 1, 1, func(index int) {
		if index == 0 && current() {
			s.productionRequestFor(v, application.Action{Kind: productionRebuildTagAction, ServiceID: b.Target.ServiceID, Payload: map[string]any{
				"batchId": b.ID, "tag": tag.Name, "tagCommit": tag.Commit, "tagObject": tag.Object, "target": b.Target, "confirmed": true,
			}}, "")
		}
	}) {
		return
	}
	s.confirmationDialog.Current = current
	s.confirmationDialog.Summary = []confirmationDialogField{
		{Label: "服务", Value: firstNonEmpty(b.Target.ServiceName, b.Target.ServiceID)},
		{Label: "Genbu 服务", Value: b.Target.GenbuService},
		{Label: "Tag", Value: tag.Name},
	}
}
