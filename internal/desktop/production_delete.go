package desktop

import (
	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
)

func (s *app) confirmProductionDelete(v *productionView, b production.Batch) {
	s.confirmProductionDeleteRecord(v, b, nil)
}

func (s *app) confirmProductionDeleteRecord(v *productionView, b production.Batch, history *productionHistoryDialog) {
	if v == nil || v.Busy || !b.Ended || v.Selection != b.Target.Selection || (history == nil && v.BatchID != b.ID) || (history != nil && !s.productionHistoryCurrent(history)) {
		return
	}
	token, err := production.BatchRecordToken(b)
	if err != nil {
		v.ActiveStep, v.Error = 0, "无法确认批次记录："+err.Error()
		return
	}
	previous := s.confirmationDialog
	s.confirmProduction(v, b.Target, productionConfirmationContent{
		Title: "删除批次", ConfirmLabel: "删除本地记录",
		Source: firstNonEmpty(b.ReleaseBranch, "初始化批次"), Destination: "删除本地记录",
		Detail:  productionTargetDetail(b.Target) + "\n批次 ID：" + b.ID + "\n创建时间：" + b.CreatedAt + "\n更新时间：" + b.UpdatedAt,
		Notices: []string{"仅删除本地批次记录，保留工作区及其中的修改、远端分支和 Tag。"},
	}, func() {
		s.productionRequestViewFromHistory(v, application.Action{Kind: "production.delete", Payload: map[string]any{"batchId": b.ID, "recordToken": token, "confirmed": true}}, "", history)
	})
	if d := s.confirmationDialog; d != nil && d != previous && d.Title == "删除批次" {
		current := d.Current
		d.Current = func() bool {
			if !current() || v.Busy || (history != nil && !s.productionHistoryCurrent(history)) {
				return false
			}
			for _, record := range s.releaseUnit.state.production.batches {
				if record.ID == b.ID {
					currentToken, err := production.BatchRecordToken(record)
					return record.Ended && err == nil && currentToken == token
				}
			}
			return false
		}
	}
}

func (state *productionUIState) replaceBatches(records []production.Batch) {
	state.batchRevision++
	ended := make(map[string]production.Batch)
	for _, b := range state.batches {
		if b.Ended {
			ended[b.ID] = b
		}
	}
	state.batches = nil
	for _, b := range records {
		if !state.deletedBatches[b.ID] {
			if previous, found := ended[b.ID]; found && !b.Ended {
				// A list read started before End can still return the active record.
				b = previous
			}
			state.batches = append(state.batches, b)
		}
	}
}

// A successful removal must not tombstone a different record recreated with
// the same ID while its result was queued for the UI thread.
func (state *productionUIState) productionDeleteRecordUnchanged(action application.Action) bool {
	id, _ := action.Payload["batchId"].(string)
	token, _ := action.Payload["recordToken"].(string)
	return state.productionRecordUnchanged(id, token, true)
}

func (state *productionUIState) productionRecordUnchanged(id, token string, ended bool) bool {
	for _, b := range state.batches {
		if b.ID == id {
			return productionMatchesConfirmedRecord(b, token, ended)
		}
	}
	return true
}

// Tombstones are process-local and scoped to loadedHome. They prevent an older
// list/status response from restoring a record after its confirmed deletion.
func (s *app) forgetProductionBatch(state *productionUIState, id string) {
	s.forgetProductionBatches(state, id)
}

func productionMatchesConfirmedRecord(batch production.Batch, expectedToken string, ended bool) bool {
	token, err := production.BatchRecordToken(batch)
	return batch.Ended == ended && err == nil && token == expectedToken
}

func (s *app) forgetProductionBatches(state *productionUIState, ids ...string) {
	if state.deletedBatches == nil {
		state.deletedBatches = make(map[string]bool)
	}
	for _, id := range ids {
		state.deletedBatches[id] = true
		state.stopProductionProbe(id)
	}
	records := state.batches
	state.replaceBatches(records)
	if state.diffDialog != nil && state.deletedBatches[state.diffDialog.BatchID] {
		s.closeProductionDiff()
	}
	for _, view := range state.views {
		if view == nil || !state.deletedBatches[view.BatchID] {
			continue
		}
		if view.request != nil && view.request.identity.BatchID == view.BatchID {
			view.request.cancel()
			view.Busy, view.request = false, nil
		}
		view.Generation++
		view.resetProductionRelease()
		if active := s.productionCurrentBatch(view); active != nil {
			view.BatchID, view.Version = active.ID, active.ReleaseBranch
		}
	}
	s.pruneProductionHistoricalChoices(state)
}

func (s *app) pruneProductionHistoricalChoices(state *productionUIState) {
	choices := state.choices[:0]
	for _, choice := range state.choices {
		key := productionKey(production.Selection{ServiceID: choice.ID})
		retained := !choice.Historical
		if d := state.historyDialog; d != nil && d.Open && productionKey(d.Selection) == key {
			// Keep the empty list visible until it is dismissed, including for
			// a service that was removed from configuration after its release.
			retained = true
		}
		for _, record := range state.batches {
			retained = retained || productionKey(record.Target.Selection) == key
		}
		if retained {
			choices = append(choices, choice)
		} else {
			delete(state.views, key)
			if state.selected == key {
				state.selected = ""
			}
		}
	}
	state.choices = choices
	if state.selected == "" && len(choices) > 0 {
		state.selected = productionKey(production.Selection{ServiceID: choices[0].ID})
	}
}
