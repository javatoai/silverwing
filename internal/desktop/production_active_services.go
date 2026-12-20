package desktop

import (
	"slices"
	"time"

	"silverwing-go/internal/production"
)

type productionActiveService struct {
	Choice    productionServiceChoice
	BatchID   string
	Selection production.Selection
	Phase     string
	Old       bool
	readyAt   time.Time
}

func (state *productionUIState) activeProductionServices(now time.Time) (entries []productionActiveService, nextAgeChange time.Time) {
	current := make(map[string]*production.Batch)
	for i := range state.batches {
		batch := &state.batches[i]
		if batch.Ended {
			continue
		}
		key := productionKey(batch.Target.Selection)
		if view := state.views[key]; view != nil && view.Selection != batch.Target.Selection {
			continue
		}
		if latest := current[key]; latest == nil || newerProductionBatch(*batch, *latest) {
			current[key] = batch
		}
	}
	for _, choice := range state.choices {
		key := productionKey(production.Selection{ServiceID: choice.ID})
		batch := current[key]
		if batch == nil {
			continue
		}
		delete(current, key)
		readyAt := productionReleaseCreatedTime(*batch)
		if readyAt.IsZero() || readyAt.After(now) {
			continue
		}
		old := productionReleaseIsOld(*batch, now)
		entries = append(entries, productionActiveService{Choice: choice, BatchID: batch.ID, Selection: batch.Target.Selection,
			Phase: productionPhase(batch.Phase), Old: old, readyAt: readyAt})
		if !old {
			oldAt := readyAt.Add(production.ReleaseAgeLimit + time.Nanosecond)
			if nextAgeChange.IsZero() || oldAt.Before(nextAgeChange) {
				nextAgeChange = oldAt
			}
		}
	}
	slices.SortStableFunc(entries, func(a, b productionActiveService) int {
		return b.readyAt.Compare(a.readyAt)
	})
	return entries, nextAgeChange
}
