package desktop

import (
	"slices"
	"time"

	"silverwing-go/internal/production"
)

const productionReleaseAgeLimit = 12 * time.Hour

type productionActiveService struct {
	Choice  productionServiceChoice
	Phase   string
	readyAt time.Time
}

func (state *productionUIState) activeProductionServices(now time.Time) (entries []productionActiveService, nextExpiry time.Time) {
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
		// A batch is still visible exactly twelve hours after confirmation.
		expiresAt := readyAt.Add(productionReleaseAgeLimit + time.Nanosecond)
		if !now.Before(expiresAt) {
			continue
		}
		entries = append(entries, productionActiveService{Choice: choice, Phase: productionPhase(batch.Phase), readyAt: readyAt})
		if nextExpiry.IsZero() || expiresAt.Before(nextExpiry) {
			nextExpiry = expiresAt
		}
	}
	slices.SortStableFunc(entries, func(a, b productionActiveService) int {
		return b.readyAt.Compare(a.readyAt)
	})
	return entries, nextExpiry
}
