package desktop

import (
	"slices"
	"strings"

	"silverwing-go/internal/application"
)

type requirementStatusEvidence struct {
	status    string
	fetchedAt int64
}

// A work item's status is shared by its task and Sprint views. Keep its
// timestamp separate from the Sprint timestamp, which also dates other fields.
type requirementStatusProjection struct {
	identity requirementListIdentity
	context  requirementIdentityContext
	items    map[string]requirementStatusEvidence
}

func (s *app) requirementStatuses() *requirementStatusProjection {
	projection := &s.requirementUnit.state.taskStatusRefresh.projection
	identity, context := s.currentRequirementListIdentity(), s.currentRequirementIdentityContext()
	if projection.identity != identity || projection.context != context {
		*projection = requirementStatusProjection{identity: identity, context: context}
	}
	return projection
}

func (projection *requirementStatusProjection) remember(link, status string, fetchedAt int64) bool {
	key, status := requirementLinkedKey(link), strings.TrimSpace(status)
	if key == "" || status == "" || fetchedAt <= projection.items[key].fetchedAt {
		return false
	}
	if projection.items == nil {
		projection.items = make(map[string]requirementStatusEvidence)
	}
	projection.items[key] = requirementStatusEvidence{status: status, fetchedAt: fetchedAt}
	return true
}

func (projection *requirementStatusProjection) overlay(items []application.Requirement, fetchedAt int64) []application.Requirement {
	if len(projection.items) == 0 {
		return items
	}
	copied := false
	for i, item := range items {
		evidence, exists := projection.items[requirementLinkedKey(item.URL)]
		statusAt := item.WorkItem.StatusTime(fetchedAt)
		if !exists || evidence.fetchedAt < statusAt ||
			(evidence.fetchedAt == statusAt && item.Status == evidence.status && item.WorkItem.Status != nil && *item.WorkItem.Status == evidence.status) {
			continue
		}
		if !copied {
			items = slices.Clone(items)
			copied = true
		}
		items[i].Status, items[i].WorkItem.Status = evidence.status, &evidence.status
		items[i].WorkItem.StatusFetchedAt = evidence.fetchedAt
	}
	return items
}

func (s *app) rememberRequirementListStatuses(items []application.Requirement, fetchedAt int64) {
	projection := s.requirementStatuses()
	changed := false
	for _, item := range items {
		changed = projection.remember(item.URL, item.Status, item.WorkItem.StatusTime(fetchedAt)) || changed
	}
	if changed {
		s.projectRequirementSnapshotStatuses(projection)
		s.projectRequirementTaskStatuses(projection)
	}
}

// A Sprint refresh can overtake an older task-only status request. Publish
// the newer evidence to each linked task without marking its details loaded.
func (s *app) projectRequirementTaskStatuses(projection *requirementStatusProjection) {
	refresh := &s.requirementUnit.state.taskStatusRefresh
	changed := false
	for _, item := range s.taskUnit.state.tasks {
		evidence, ok := projection.items[requirementLinkedKey(item.requirementURL)]
		if !ok {
			continue
		}
		previous := s.taskRequirementMetadataFor(item).Metadata
		if previous.Status != nil && previous.statusTime() >= evidence.fetchedAt {
			continue
		}
		if refresh.values == nil {
			refresh.values = make(map[string]taskRequirementStatusValue)
		}
		refresh.values[item.id] = taskRequirementStatusValue{taskRequirementStatusTargetFor(item), &evidence.status, evidence.fetchedAt}
		changed = changed || previous.Status == nil || *previous.Status != evidence.status
	}
	if changed {
		s.taskUnit.state.metadataRevision++
	}
}

func (s *app) projectRequirementSnapshotStatuses(projection *requirementStatusProjection) {
	if lists := s.requirementUnit.state.requirementListJobs; lists != nil {
		for key, snapshot := range lists.snapshots {
			if key.identity == projection.identity {
				snapshot.items = projection.overlay(snapshot.items, snapshot.fetchedAt)
				lists.snapshots[key] = snapshot
			}
		}
	}
}

func (s *app) projectRequirementStatuses(projection *requirementStatusProjection) {
	view := &s.requirementUnit.state
	if lists := view.requirementListJobs; lists == nil || !lists.hasIdentity || lists.identity == projection.identity {
		view.requirements = projection.overlay(view.requirements, view.requirementsFetchedAt)
	}
	s.projectRequirementSnapshotStatuses(projection)
	s.projectRequirementTaskStatuses(projection)
}
