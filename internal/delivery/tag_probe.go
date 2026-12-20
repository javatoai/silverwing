package delivery

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"silverwing-go/internal/domain"
)

// ProbeWithProgress emits only accepted CAS writes. Different services run
// independently; operations of one service keep their newer-release ordering.
func (s *Service) ProbeWithProgress(ctx context.Context, config domain.AppConfig, tasks []domain.TaskManifest, force bool, ids []string, changedRecord func(string, domain.TagOperation)) (bool, error) {
	selected := map[string]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	snapshot, err := s.probeSnapshot(ctx, config, tasks)
	if err != nil {
		return false, err
	}
	byService := snapshot.candidates
	type result struct {
		changed bool
		err     error
	}
	results := make(chan result, len(byService))
	var callbacks sync.Mutex
	emit := func(directory string, operation domain.TagOperation) {
		if changedRecord != nil {
			callbacks.Lock()
			changedRecord(directory, operation)
			callbacks.Unlock()
		}
	}
	workerCount := 0
	for _, candidates := range byService {
		if len(selected) > 0 {
			wanted := false
			for _, item := range candidates {
				wanted = wanted || selected[item.operation.OperationID]
			}
			if !wanted {
				continue
			}
		}
		workerCount++
		go func(candidates []genbuCandidate) {
			client, err := s.requireGenbuClient(ctx)
			if err != nil {
				results <- result{err: err}
				return
			}
			changed, err := s.probeCandidates(ctx, client, config, candidates, force, selected, emit)
			results <- result{changed, err}
		}(append([]genbuCandidate(nil), candidates...))
	}
	changed := false
	var failure error
	for range workerCount {
		item := <-results
		changed = changed || item.changed
		if item.err != nil {
			failure = errors.Join(failure, item.err)
		}
	}
	return changed, failure
}

func (s *Service) probeCandidates(ctx context.Context, client TagGenbu, config domain.AppConfig, candidates []genbuCandidate, force bool, selected map[string]bool, emit func(string, domain.TagOperation)) (bool, error) {
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].operation.CreatedAt > candidates[j].operation.CreatedAt })
	changed := false
	// Deduplicate identical service/tag queries while still CAS-updating every
	// owning operation. Values are local to this service worker.
	type answer struct {
		value domain.GenbuTagProbeStatus
		err   error
	}
	queried := map[string]answer{}
	newerReleased := false
	for _, item := range candidates {
		if err := ctx.Err(); err != nil {
			return changed, err
		}
		service := strings.TrimSpace(item.service)
		released := confirmedUATRelease(item.operation.GenbuStatus, service)
		if !force && newerReleased && !released && !item.operation.GenbuStatus.StoppedByNewerRelease {
			current, didChange, err := s.store.updateIfUnchanged(ctx, item.directory, item.operation, func(current domain.TagOperation) domain.TagOperation {
				current.GenbuStatus.StoppedByNewerRelease = true
				return current
			})
			if err != nil {
				return changed, err
			}
			if didChange {
				changed = true
				emit(item.directory, current)
			}
			continue
		}
		newerReleased = newerReleased || released
		if (len(selected) > 0 && !selected[item.operation.OperationID]) || (!force && !TagProbeDue(item.operation, time.Now())) {
			continue
		}
		key := service + "\x00" + value(item.operation.Tag)
		response, exists := queried[key]
		if !exists {
			response.value, response.err = client.Status(ctx, config, service, value(item.operation.Tag))
			queried[key] = response
		}
		if err := client.CheckScope(ctx); err != nil {
			return changed, err
		}
		if err := ctx.Err(); err != nil {
			return changed, err
		}
		status := refreshedGenbuStatus(item.operation.GenbuStatus, response.value, service, response.err)
		current, didChange, err := s.store.updateIfUnchanged(ctx, item.directory, item.operation, func(current domain.TagOperation) domain.TagOperation { current.GenbuStatus = status; return current })
		if err != nil {
			return changed, err
		}
		if didChange {
			changed = true
			emit(item.directory, current)
			newerReleased = newerReleased || confirmedUATRelease(current.GenbuStatus, service)
		}
	}
	return changed, nil
}

func confirmedUATRelease(status domain.GenbuTagProbeStatus, service string) bool {
	status = status.ForProbeService(service)
	return status.UAT == domain.GenbuSuccess && !status.ObservationFailed()
}

// NotFound never permanently terminates polling. Recent confirmed pushes use
// the caller's active 5s cadence; after two minutes they use the 30s idle pace.
func TagProbeDue(operation domain.TagOperation, now time.Time) bool {
	if !domain.TagGenbuProbeEligible(operation.State, value(operation.Tag)) {
		return false
	}
	status := operation.GenbuStatus
	if status.UAT == domain.GenbuSuccess || status.Build == domain.GenbuFailed || status.StoppedByNewerRelease {
		return false
	}
	if !status.NotFound {
		return true
	}
	pushed, err := domain.ParseSilverWingTime(operation.UpdatedAt)
	if err == nil && now.Sub(pushed) < 2*time.Minute {
		return true
	}
	if status.CheckedAt == nil {
		return true
	}
	checked, err := domain.ParseSilverWingTime(*status.CheckedAt)
	return err != nil || now.Sub(checked) >= 30*time.Second
}
