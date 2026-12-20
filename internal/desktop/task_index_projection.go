package desktop

import (
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

// Publication is the authority for content changes. This constant-time stamp
// also tolerates legacy callers replacing or splicing the task slice without
// publishing; it deliberately does not detect arbitrary in-place field edits.
type taskIndexStructure struct {
	length int
	first  *task
}

func taskIndexStructureOf(tasks []task) taskIndexStructure {
	structure := taskIndexStructure{length: len(tasks)}
	if len(tasks) > 0 {
		structure.first = &tasks[0]
	}
	return structure
}

type taskIndexCatalog struct {
	structure  taskIndexStructure
	keys       []string
	byID       map[string]int
	categories [2][]int
}

func newTaskIndexCatalog(tasks []task) *taskIndexCatalog {
	index := &taskIndexCatalog{structure: taskIndexStructureOf(tasks), keys: make([]string, len(tasks)), byID: make(map[string]int, len(tasks))}
	for i, item := range tasks {
		index.keys[i] = taskNavigationKey(item)
		if _, exists := index.byID[item.id]; !exists {
			index.byID[item.id] = i
		}
		category := 0
		if item.archived {
			category = 1
		}
		index.categories[category] = append(index.categories[category], i)
	}
	return index
}

func (s *taskController) taskCatalog() *taskIndexCatalog {
	if index := s.state.taskCatalog; index != nil && index.structure != taskIndexStructureOf(s.state.tasks) {
		s.invalidateTaskIndex()
	}
	if s.state.taskCatalog == nil {
		s.state.taskCatalog = newTaskIndexCatalog(s.state.tasks)
	}
	return s.state.taskCatalog
}

func (s *taskController) invalidateTaskIndex() {
	s.state.tasksRevision++
	s.state.taskCatalog = nil
	s.state.taskSearch = taskIndexSearchProjection{}
}

type taskSearchSources struct {
	tasks, groups, metadata uint64
	// Sprint changes replace the list. Individual work-item refreshes also
	// publish linked task metadata, advancing the metadata revision.
	firstRequirement *application.Requirement
	requirementCount int
}

type taskIndexProjectionKey struct {
	taskSearchSources
	pins         uint64
	home, search string
}

type taskIndexProjection struct {
	key          taskIndexProjectionKey
	valid        bool
	rows         []int
	positions    map[int]int
	keyPositions map[string]int
	headings     map[int]taskIndexGroupHeading
}

type taskIndexSearchProjection struct {
	sources taskSearchSources
	valid   bool
	text    []string
}

func (s *app) cachedTaskIndexRows(archived bool) []int {
	// Check legacy structural mutations before the revision-only cache hit.
	catalog := s.taskUnit.taskCatalog()
	state := s.taskIndexBrowsingFor(archived)
	navigation := s.taskNavigationFor()
	sources := taskSearchSources{tasks: s.taskUnit.state.tasksRevision, groups: s.workspaceUnit.state.serviceCatalogRevision, metadata: s.taskUnit.state.metadataRevision}
	query := strings.ToLower(strings.TrimSpace(state.search))
	requirements := s.requirementUnit.state.requirements
	if query != "" && len(requirements) > 0 {
		sources.firstRequirement, sources.requirementCount = &requirements[0], len(requirements)
	}
	key := taskIndexProjectionKey{taskSearchSources: sources, pins: navigation.revision, home: navigation.home, search: query}
	if state.projection.valid && state.projection.key == key {
		return state.projection.rows
	}
	terms := strings.Fields(key.search)
	var text []string
	if len(terms) > 0 {
		search := &s.taskUnit.state.taskSearch
		if !search.valid || search.sources != sources {
			listed := taskSearchRequirements(requirements)
			*search = taskIndexSearchProjection{sources: sources, valid: true, text: make([]string, len(s.taskUnit.state.tasks))}
			for i, item := range s.taskUnit.state.tasks {
				search.text[i] = s.taskSearchText(item, listed)
			}
		}
		text = search.text
	}
	rows, headings := s.projectTaskIndexRows(s.taskUnit.state.tasks, catalog, navigation, archived, func(i int) bool {
		return len(terms) == 0 || taskMatchesSearch(text[i], terms)
	})
	projection := taskIndexProjection{key: key, valid: true, rows: rows, headings: headings,
		positions: make(map[int]int, len(rows)), keyPositions: make(map[string]int, len(rows))}
	for position, index := range rows {
		projection.positions[index] = position
		projection.keyPositions[catalog.keys[index]] = position
	}
	state.projection = projection
	return rows
}

type taskIndexGroup int

const (
	taskIndexGroupPinned taskIndexGroup = iota
	taskIndexGroupDesign
	taskIndexGroupDevelopment
	taskIndexGroupTesting
	taskIndexGroupAcceptance
	taskIndexGroupComplete
	taskIndexGroupUnknown
)

var taskIndexGroupTitles = [...]string{
	taskIndexGroupPinned:      "置顶",
	taskIndexGroupDesign:      "设计",
	taskIndexGroupDevelopment: "开发",
	taskIndexGroupTesting:     "测试",
	taskIndexGroupAcceptance:  "待验收",
	taskIndexGroupComplete:    "已结束",
	taskIndexGroupUnknown:     "其他",
}

type taskIndexGroupHeading struct {
	group taskIndexGroup
	count int
}

func taskIndexStatusGroup(status string) taskIndexGroup {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "需求提出", "产品设计中", "待评审", "待技术调研", "技术设计中", "设计中", "待技术评审", "待测试用例评审":
		return taskIndexGroupDesign
	case "待排期", "待开发", "待办", "TO DO", "开发中", "进行中", "IN PROGRESS":
		return taskIndexGroupDevelopment
	case "待提测", "待测试", "测试中", "TESTING":
		return taskIndexGroupTesting
	case "待验收":
		return taskIndexGroupAcceptance
	case "已验收", "DONE", "CLOSED", "已终止", "已完成":
		return taskIndexGroupComplete
	default:
		return taskIndexGroupUnknown
	}
}

type taskIndexSortEntry struct {
	index   int
	group   taskIndexGroup
	updated time.Time
}

func (s *app) projectTaskIndexRows(tasks []task, catalog *taskIndexCatalog, navigation *taskNavigationState, archived bool, matches func(int) bool) ([]int, map[int]taskIndexGroupHeading) {
	if archived {
		return projectTaskIndexOrder(catalog.categories[1], catalog.keys, navigation.value.Pinned, matches), nil
	}
	rows := projectTaskIndexOrder(catalog.categories[0], catalog.keys, navigation.value.Pinned, matches)
	firstUnpinned := 0
	for firstUnpinned < len(rows) && navigation.pinned[catalog.keys[rows[firstUnpinned]]] {
		firstUnpinned++
	}
	entries := make([]taskIndexSortEntry, 0, len(rows)-firstUnpinned)
	for _, index := range rows[firstUnpinned:] {
		item := tasks[index]
		group := taskIndexGroupUnknown
		if strings.TrimSpace(item.requirementURL) != "" {
			// A refresh keeps metadata for the same link while the badge is loading.
			if status := s.taskRequirementMetadataFor(item).Metadata.Status; status != nil {
				group = taskIndexStatusGroup(*status)
			}
		}
		updated, err := domain.ParseSilverWingTime(strings.TrimSpace(item.updated))
		if err != nil {
			updated, _ = domain.ParseSilverWingTime(strings.TrimSpace(item.createdAt))
		}
		entries = append(entries, taskIndexSortEntry{index: index, group: group, updated: updated})
	}
	slices.SortStableFunc(entries, func(a, b taskIndexSortEntry) int {
		if a.group != b.group {
			return int(a.group - b.group)
		}
		return b.updated.Compare(a.updated)
	})
	headings := make(map[int]taskIndexGroupHeading)
	if firstUnpinned > 0 {
		headings[rows[0]] = taskIndexGroupHeading{group: taskIndexGroupPinned, count: firstUnpinned}
	}
	for start := 0; start < len(entries); {
		first := entries[start]
		end := start
		for end < len(entries) && entries[end].group == first.group {
			rows[firstUnpinned+end] = entries[end].index
			end++
		}
		headings[first.index] = taskIndexGroupHeading{group: first.group, count: end - start}
		start = end
	}
	return rows, headings
}

// Retain pin order followed by the source's stable order.
func projectTaskIndexOrder(candidates []int, keys, pins []string, matches func(int) bool) []int {
	rows := make([]int, 0, len(candidates))
	byKey := make(map[string]int, len(candidates))
	for _, i := range candidates {
		if matches(i) {
			rows = append(rows, i)
			byKey[keys[i]] = i
		}
	}
	ordered := make([]int, 0, len(rows))
	for _, key := range pins {
		if i, found := byKey[key]; found {
			ordered = append(ordered, i)
			delete(byKey, key)
		}
	}
	for _, i := range rows {
		if _, found := byKey[keys[i]]; found {
			ordered = append(ordered, i)
		}
	}
	return ordered
}

func taskSearchRequirements(requirements []application.Requirement) map[string]string {
	listed := make(map[string]string, len(requirements))
	for _, req := range requirements {
		link := firstNonEmpty(req.URL, req.WorkItem.URL)
		if key := requirementRefreshKey(link); key != "" {
			listed[key] = strings.Join([]string{req.ID, req.WorkItem.ID, req.Title, req.WorkItem.Title}, "\n")
		}
	}
	return listed
}

func (s *app) taskSearchText(item task, listed map[string]string) string {
	fields := []string{item.id, item.title, item.requirementID, item.requirementTitle, item.requirementURL, item.branch}
	fields = append(fields, item.services...)
	metadata := s.taskRequirementMetadataFor(item).Metadata
	fields = append(fields, metadata.ID)
	if metadata.Title != nil {
		fields = append(fields, *metadata.Title)
	}
	if len(listed) > 0 && item.requirementURL != "" {
		fields = append(fields, listed[requirementRefreshKey(item.requirementURL)])
	}
	return strings.ToLower(strings.Join(fields, "\n"))
}

// Store detached strings, rather than retaining metadata pointers/maps, so a
// producer that mutates a Title pointer and republishes still invalidates.
type taskIndexMetadataValue struct {
	url, id, title, status string
	state                  requirementMetadataState
	hasTitle, hasStatus    bool
}

func taskIndexMetadataProjection(value taskRequirementMetadataState) taskIndexMetadataValue {
	projection := taskIndexMetadataValue{url: value.URL, state: value.Status, id: value.Metadata.ID}
	if value.Metadata.Title != nil {
		projection.title, projection.hasTitle = *value.Metadata.Title, true
	}
	if value.Metadata.Status != nil {
		projection.status, projection.hasStatus = *value.Metadata.Status, true
	}
	return projection
}

func (s *app) setTaskRequirementMetadata(taskID string, value taskRequirementMetadataState) {
	if s.requirementUnit.state.taskRequirementMetadata == nil {
		s.requirementUnit.state.taskRequirementMetadata = make(map[string]taskRequirementMetadataState)
	}
	if s.taskUnit.state.metadataValues == nil {
		s.taskUnit.state.metadataValues = make(map[string]taskIndexMetadataValue)
	}
	projection := taskIndexMetadataProjection(value)
	previous, known := s.taskUnit.state.metadataValues[taskID]
	if !known || previous != projection {
		s.taskUnit.state.metadataRevision++
	}
	s.taskUnit.state.metadataValues[taskID] = projection
	s.requirementUnit.state.taskRequirementMetadata[taskID] = value
}

func (s *app) deleteTaskRequirementMetadata(taskID string) {
	if _, exists := s.requirementUnit.state.taskRequirementMetadata[taskID]; exists {
		s.taskUnit.state.metadataRevision++
	}
	delete(s.requirementUnit.state.taskRequirementMetadata, taskID)
	delete(s.taskUnit.state.metadataValues, taskID)
}

type taskMetadataDiscoveryKey struct {
	tasks, metadata uint64
	config          string
}
