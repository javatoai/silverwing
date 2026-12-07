package desktop

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
)

const productionHistoryClearLabel = "清空全部发布历史"

func (s *app) renderProductionHistoryClear(p palette, state *productionUIState) {
	text := productionHistoryClearLabel
	if state.historyClear != nil {
		text = "正在清空…"
	}
	hasHistory := slices.ContainsFunc(state.batches, func(batch production.Batch) bool {
		return batch.Ended && !state.deletedBatches[batch.ID]
	})
	disabled := !hasHistory || state.historyClear != nil || state.entryRead != nil || state.entryError != "" ||
		state.loadedHome != s.snapshot.Home || s.productionConfirmationVisible() || s.settingsUnit.state.settingsPickerBusy
	p.text = p.danger
	tagRecordAction(p, "production-history-clear-all", "delete", text, disabled).FocusRing(true).OnClick(s.productionAction(func() {
		s.confirmProductionHistoryClear(state)
	}))
}

func (s *app) confirmProductionHistoryClear(state *productionUIState) {
	home := s.snapshot.Home
	current := func() bool {
		return s.page == "production" && s.productionAvailable() && s.releaseUnit.state.production == state &&
			home != "" && s.snapshot.Home == home && state.loadedHome == home && state.historyClear == nil
	}
	if !current() {
		return
	}
	tokens := make(map[string]string)
	names := make(map[string]string)
	services := make(map[string]bool)
	for _, batch := range state.batches {
		if !batch.Ended || state.deletedBatches[batch.ID] {
			continue
		}
		token, err := production.BatchRecordToken(batch)
		if err != nil {
			s.lastError = "无法确认批次记录：" + err.Error()
			return
		}
		name := firstNonEmpty(batch.Target.ServiceName, batch.Target.ServiceID)
		tokens[batch.ID] = token
		names[batch.ID] = name + " · " + productionHistoryTitle(batch)
		services[firstNonEmpty(batch.Target.ServiceID, name)] = true
	}
	if len(tokens) == 0 {
		return
	}
	message := fmt.Sprintf("清空 %d 个服务的 %d 条已结束发布记录？", len(services), len(tokens))
	buttons := []confirmationDialogButton{{label: "确认清空"}, {label: "取消"}}
	if s.showConfirmationDialog(productionHistoryClearLabel, message, "仅删除 Silverwing 本地记录，工作区、远端分支和 Tag 均保留。", buttons, 1, 1, func(index int) {
		if index == 0 && current() {
			s.requestProductionHistoryClear(state, home, tokens, names)
		}
	}) {
		s.confirmationDialog.Current = current
	}
}

func (s *app) requestProductionHistoryClear(state *productionUIState, home string, tokens, names map[string]string) {
	action := application.Action{Kind: "production.clear-history", Payload: map[string]any{
		"expectedHome": home, "confirmed": true, "recordTokens": tokens,
	}}
	s.dispatchProductionBackground(state, context.Background(), &state.historyClear, action, func(result application.ActionResult, err error) {
		if s.snapshot.Home != home || state.loadedHome != home {
			return
		}
		s.finishProductionHistoryClear(state, tokens, names, result, err)
	})
}

func (s *app) finishProductionHistoryClear(state *productionUIState, tokens, names map[string]string, result application.ActionResult, err error) {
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
		if _, confirmed := tokens[id]; confirmed {
			cleared[id] = true
		}
	}
	for _, batch := range state.batches {
		if cleared[batch.ID] && !productionMatchesConfirmedRecord(batch, tokens[batch.ID], true) {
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
		reasons = append(reasons, names[failure.BatchID]+"："+failure.Reason)
	}
	s.lastMessage = ""
	s.lastError = fmt.Sprintf("已清空 %d 条，剩余 %d 条未清空。\n%s", len(report.Cleared), len(report.Failures), strings.Join(reasons, "\n"))
}
