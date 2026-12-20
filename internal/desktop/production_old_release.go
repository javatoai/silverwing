package desktop

import (
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
)

type productionReleaseReminderKey struct{ home, batchID string }

const productionClearOldStart = "clear-old-start"

func productionReleaseCreatedTime(b production.Batch) time.Time {
	return b.ReleaseCreatedTime()
}

func productionReleaseIsOld(b production.Batch, now time.Time) bool {
	return b.IsOldRelease(now)
}

func (s *app) maybePromptOldProductionRelease(v *productionView, b production.Batch) bool {
	if s.page != "production" || !s.productionAvailable() || v == nil || v.Busy || v.BatchID == "" || v.BatchID != b.ID || !productionReleaseIsOld(b, time.Now()) {
		return false
	}
	state := s.releaseUnit.state.production
	if state == nil || state.views[state.selected] != v || state.diffDialog != nil || state.worktreesDialog != nil || state.historyDialog != nil {
		return false
	}
	key := productionReleaseReminderKey{s.snapshot.Home, b.ID}
	if _, shown := s.releaseUnit.state.productionReminders[key]; shown || time.Now().Before(state.oldReminderAfter[key]) {
		return false
	}
	token, err := production.BatchRecordToken(b)
	if err != nil {
		return false
	}
	selected := s.productionConfirmationCurrent(v)
	current := func() bool {
		if !selected() || v.Busy || state.loadedHome != key.home {
			return false
		}
		active := s.productionCurrentBatch(v)
		return active != nil && active.ID == b.ID && productionMatchesConfirmedRecord(*active, token, false)
	}
	title, clearLabel := "检测到旧发布，是否清空旧发布并开启新发布？", "清空并开启新发布"
	follow := productionClearOldStart
	if !s.productionServiceConfigured(v) {
		title, clearLabel = "检测到旧发布，是否清空旧发布？", "清空旧发布"
		follow = ""
	}
	if !current() || !s.showConfirmationDialog(title, "", "", []confirmationDialogButton{
		{label: clearLabel}, {label: "继续发布", primary: true}, {label: "延后 2 小时"},
	}, 1, 1, func(index int) {
		if !current() {
			return
		}
		if index == 0 {
			s.productionRequestFor(v, application.Action{Kind: "production.clear-old", ServiceID: b.Target.ServiceID, Payload: map[string]any{
				"batchId": b.ID, "recordToken": token, "expectedHome": key.home, "confirmed": true,
			}}, follow)
		} else if index == 2 {
			if state.oldReminderAfter == nil {
				state.oldReminderAfter = make(map[productionReleaseReminderKey]time.Time)
			}
			state.oldReminderAfter[key] = time.Now().Add(2 * time.Hour)
			s.inspectSelectedProductionRelease(v)
		} else {
			if s.releaseUnit.state.productionReminders == nil {
				s.releaseUnit.state.productionReminders = make(map[productionReleaseReminderKey]struct{})
			}
			s.releaseUnit.state.productionReminders[key] = struct{}{}
			s.inspectSelectedProductionRelease(v)
		}
	}) {
		return false
	}
	dialog := s.confirmationDialog
	dialog.Current = current
	dialog.Summary = []confirmationDialogField{
		{Label: "服务", Value: b.Target.ServiceName},
		{Label: "分支", Value: b.ReleaseBranch},
		{Label: "创建时间", Value: productionHistoryCreated(b)},
	}
	dialog.Notices = []string{"只清空这个批次的本地记录，保留远端分支、Tag 和工作区。"}
	return true
}

func (s *app) finishProductionOldReleaseClear(state *productionUIState, v *productionView, worker *productionWorker, action application.Action, follow string, report production.Report, message string, err error) {
	identity := worker.identity
	current := v.request == worker && v.Generation == identity.Generation &&
		v.Selection == identity.Selection && v.BatchID == identity.BatchID
	if v.request == worker {
		v.Busy, v.request = false, nil
	}
	if s.releaseUnit.state.production != state || s.snapshot.Home != identity.Home || state.loadedHome != identity.Home {
		return
	}
	id, _ := action.Payload["batchId"].(string)
	token, _ := action.Payload["recordToken"].(string)
	if err != nil || id == "" || id != identity.BatchID || report.ClearedBatchID != id || !state.productionRecordUnchanged(id, token, false) {
		if current {
			v.Error = "无法确认旧发布已清空，请重新读取批次。"
			if err != nil {
				v.Error = err.Error()
			}
		}
		return
	}

	startNext := follow == productionClearOldStart && current && s.page == "production" &&
		s.productionView() == v && s.currentProductionScope() == identity.ConfigScope
	s.forgetProductionBatch(state, id)
	s.lastMessage = message
	if startNext && s.productionServiceConfigured(v) {
		s.inspectProductionOnSelection(v)
	}
}
