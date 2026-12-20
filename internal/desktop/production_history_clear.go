package desktop

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
)

const productionHistoryClearLabel = "清空全部发布历史"

type productionHistoryClearScope struct {
	tokens      map[string]string
	names       map[string]string
	oldServices map[string]string
}

func (state *productionUIState) historyClearCandidate(b production.Batch, now time.Time) bool {
	return !state.deletedBatches[b.ID] && (b.Ended || b.IsOldRelease(now))
}

func (s *app) renderProductionHistoryClear(p palette, state *productionUIState) {
	text := productionHistoryClearLabel
	if state.historyClear != nil {
		text = "正在清空…"
	}
	clock := ui.Current()
	now := clock.Now()
	hasHistory := slices.ContainsFunc(state.batches, func(batch production.Batch) bool {
		return state.historyClearCandidate(batch, now)
	})
	disabled := !hasHistory || state.historyClear != nil || state.entryRead != nil || state.entryError != "" ||
		state.loadedHome != s.snapshot.Home || s.productionConfirmationVisible() || s.settingsUnit.state.settingsPickerBusy
	p.text = p.danger
	tagRecordAction(p, "production-history-clear-all", "delete", text, disabled).FocusRing(true).OnClick(s.productionAction(func() {
		s.confirmProductionHistoryClear(state, clock.Now())
	}))
}

func (s *app) confirmProductionHistoryClear(state *productionUIState, now time.Time) {
	home := s.snapshot.Home
	current := func() bool {
		return s.page == "production" && s.productionAvailable() && s.releaseUnit.state.production == state &&
			home != "" && s.snapshot.Home == home && state.loadedHome == home && state.historyClear == nil
	}
	if !current() {
		return
	}
	scope := productionHistoryClearScope{tokens: map[string]string{}, names: map[string]string{}, oldServices: map[string]string{}}
	services := make(map[string]bool)
	var oldNames, protected []string
	for _, batch := range state.batches {
		if !state.historyClearCandidate(batch, now) {
			continue
		}
		name := firstNonEmpty(batch.Target.ServiceName, batch.Target.ServiceID)
		title := name + " · " + productionHistoryTitle(batch)
		if !batch.Ended {
			reason := s.productionBatchEndBlocker(state, batch)
			if batch.Target.ServiceID == "" {
				reason = "缺少服务标识"
			}
			if reason != "" {
				protected = append(protected, title+" · "+reason)
				continue
			}
			oldNames = append(oldNames, title)
			scope.oldServices[batch.ID] = batch.Target.ServiceID
		}
		token, err := production.BatchRecordToken(batch)
		if err != nil {
			s.lastError = "无法确认批次记录：" + err.Error()
			return
		}
		scope.tokens[batch.ID] = token
		scope.names[batch.ID] = title
		services[firstNonEmpty(batch.Target.ServiceID, name)] = true
	}
	if len(scope.tokens) == 0 {
		if len(protected) != 0 {
			s.showConfirmationDialog(productionHistoryClearLabel, "超时批次仍有操作待核对，暂时无法批量清空。", strings.Join(protected, "\n"),
				[]confirmationDialogButton{{label: "关闭"}}, 0, 0, func(int) {})
		}
		return
	}
	message := fmt.Sprintf("清空 %d 个服务的 %d 条已结束发布记录？", len(services), len(scope.tokens))
	if len(oldNames) != 0 {
		message = fmt.Sprintf("清空 %d 个服务的 %d 条本地记录？其中已结束 %d 条，发布中已超 12 小时 %d 条。", len(services), len(scope.tokens), len(scope.tokens)-len(oldNames), len(oldNames))
	}
	buttons := []confirmationDialogButton{{label: "确认清空"}, {label: "取消"}}
	if s.showConfirmationDialog(productionHistoryClearLabel, message, "仅删除以上范围的本地批次记录。保留其他发布、工作区、远端分支和 Tag。", buttons, 1, 1, func(index int) {
		if index == 0 && current() {
			s.requestProductionHistoryClear(state, home, scope)
		}
	}) {
		s.confirmationDialog.Current = current
		if len(oldNames) > 0 {
			s.confirmationDialog.Summary = append(s.confirmationDialog.Summary, confirmationDialogField{Label: "超时", Value: strings.Join(oldNames, "\n")})
		}
		if len(protected) > 0 {
			s.confirmationDialog.Summary = append(s.confirmationDialog.Summary, confirmationDialogField{Label: "保留", Value: strings.Join(protected, "\n")})
		}
	}
}

func (s *app) requestProductionHistoryClear(state *productionUIState, home string, scope productionHistoryClearScope) {
	action := application.Action{Kind: "production.clear-history", Payload: map[string]any{
		"expectedHome": home, "confirmed": true, "recordTokens": scope.tokens, "oldReleaseServices": scope.oldServices,
	}}
	s.dispatchProductionBackground(state, context.Background(), &state.historyClear, action, func(result application.ActionResult, err error) {
		if s.snapshot.Home != home || state.loadedHome != home {
			return
		}
		s.finishProductionHistoryClear(state, scope, result, err)
	})
}

func (s *app) finishProductionHistoryClear(state *productionUIState, scope productionHistoryClearScope, result application.ActionResult, err error) {
	if err != nil {
		s.lastMessage, s.lastError = "", err.Error()
		return
	}
	report, ok := result.Data.(application.ProductionHistoryClearResult)
	if !ok {
		s.lastMessage, s.lastError = "", "无法读取发布历史清空结果"
		return
	}
	cleared := make(map[string]bool)
	for _, id := range report.Cleared {
		if _, confirmed := scope.tokens[id]; confirmed {
			cleared[id] = true
		}
	}
	for _, batch := range state.batches {
		_, old := scope.oldServices[batch.ID]
		if cleared[batch.ID] && !productionMatchesConfirmedRecord(batch, scope.tokens[batch.ID], !old) {
			delete(cleared, batch.ID)
		}
	}
	if len(cleared) > 0 {
		s.forgetProductionBatches(state, slices.Collect(maps.Keys(cleared))...)
	}
	if len(report.Failures) == 0 {
		s.lastError = ""
		s.lastMessage = fmt.Sprintf("已清空 %d 条发布历史", len(report.Cleared))
		return
	}

	reasons := make([]string, 0, len(report.Failures))
	for _, failure := range report.Failures {
		if failure.Current != nil {
			state.mergeBatch(*failure.Current)
		}
		reasons = append(reasons, scope.names[failure.BatchID]+"："+failure.Reason)
	}
	s.lastMessage = ""
	s.lastError = fmt.Sprintf("已清空 %d 条，剩余 %d 条未清空。\n%s", len(report.Cleared), len(report.Failures), strings.Join(reasons, "\n"))
}
