package desktop

import (
	"context"
	"slices"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"

	"github.com/egoist/mygo/ui"
)

type taskProgressOverviewSource interface {
	ReadTaskProgressOverview(context.Context, []application.TaskProgressTarget) ([]application.TaskProgressOverviewItem, error)
}

type progressDashboardScope struct {
	home, profile, config string
	tasks                 *dashboardTasks
	loading               bool
}

// Navigation republishes the task index even if the tasks are identical.
// Keep the same view and in-flight read until a dashboard input changes.
type dashboardTasks struct {
	source *taskIndexCatalog
	keys   []dashboardTaskKey
}

type dashboardTaskKey struct {
	target                                           application.TaskProgressTarget
	materials                                        application.MaterialsPermissions
	title, requirementID, requirementTitle, services string
	archived                                         bool
}

func (s *app) progressDashboardScope() progressDashboardScope {
	source := s.taskUnit.taskCatalog()
	var tasks *dashboardTasks
	if v := s.progressOverview; v != nil {
		tasks = v.scope.tasks
	}
	if tasks == nil || tasks.source != source {
		keys := make([]dashboardTaskKey, len(s.taskUnit.state.tasks))
		for i, t := range s.taskUnit.state.tasks {
			keys[i] = dashboardTaskKey{dashboardTarget(t), t.materials, t.title, t.requirementID, t.requirementTitle, strings.Join(t.services, " "), t.archived}
		}
		if tasks == nil || !slices.Equal(tasks.keys, keys) {
			tasks = &dashboardTasks{keys: keys}
		}
		tasks.source = source
	}
	return progressDashboardScope{
		home: s.snapshot.Home, profile: s.snapshot.ProfileID, config: s.settingsUnit.state.configJSON,
		tasks: tasks, loading: s.loading,
	}
}

const (
	progressActive   = "未归档"
	progressAll      = "全部任务"
	progressArchived = "已归档"
	progressBlocked  = "卡点"
	progressPlanned  = "待办"
	progressToday    = "今日更新"
	progressMissing  = "未记录"
	progressFailed   = "读取失败"
	progressRecent   = "最新动态"
)

type progressDashboardFilters struct {
	category, query, filter string
}

type dashboardWorkKey struct {
	target   application.TaskProgressTarget
	kind, id string
}

// Lives across visits to a task, but never across workspace/account changes.
type progressDashboardState struct {
	progressDashboardFilters
	home, profile, root string
	scroll              *ui.ScrollState
	expanded            map[dashboardWorkKey]bool
	revealScope         progressScope
	revealID            string
}

type progressDashboard struct {
	app        *app
	scope      progressDashboardScope
	users      int
	post       func(func()) bool
	rows       *ui.Signal[*dashboardSnapshot]
	refreshed  *ui.Signal[string]
	busy       *ui.Signal[bool]
	failure    *ui.Signal[string]
	request    *asyncjob.Lease
	pending    bool
	watches    map[application.TaskProgressTarget]*materialsLiveRefreshState
	dirty      []application.TaskProgressTarget
	tabUpdates []application.TaskProgressOverviewItem
}

type dashboardSnapshot struct {
	at          time.Time
	cards       []*dashboardCard
	activePlans int
}

type dashboardCard struct {
	application.TaskProgressOverviewItem
	item             task
	metadata, search string
}

// A task name, service or requirement can qualify a more specific text search.
func (c *dashboardCard) bodyTerms(terms []string) []string {
	var body []string
	for _, term := range terms {
		if !strings.Contains(c.metadata, term) {
			body = append(body, term)
		}
	}
	return body
}

type dashboardWorkList struct {
	kind  string
	items []application.TaskProgressWork
}

func (c *dashboardCard) workLists() [2]dashboardWorkList {
	return [2]dashboardWorkList{{progressBlocked, c.Blockers}, {progressPlanned, c.Plans}}
}

type dashboardActivity struct {
	application.TaskProgressActivity
	card *dashboardCard
}

type dashboardWorkGroup struct {
	card  *dashboardCard
	items []application.TaskProgressWork
}

type dashboardResult struct {
	count    map[string]int // open entries for 卡点/待办, tasks for the other counters
	cards    []*dashboardCard
	groups   []dashboardWorkGroup
	activity []dashboardActivity
}

func dashboardTarget(t task) application.TaskProgressTarget {
	return application.TaskProgressTarget{TaskID: t.id, Path: t.path, CreatedAt: t.createdAt, Requirement: t.requirementURL}
}

// The navigation badge and overview share one read and one workspace snapshot.
// The page can unmount without dropping the data needed for its next first frame.
func (s *app) withProgressDashboard(render func(*progressDashboard)) {
	changes := s.desktopState().changes
	ui.DynamicOn(func() progressDashboardScope { changes.Get(); return s.progressDashboardScope() }, func(scope progressDashboardScope) {
		if scope.loading {
			return
		}
		v := s.progressOverview
		if v == nil || v.scope != scope {
			c := ui.Current()
			v = &progressDashboard{app: s, scope: scope, post: func(fn func()) bool { c.Post(fn); return true },
				rows: ui.NewSignal((*dashboardSnapshot)(nil)), refreshed: ui.NewSignal(""),
				busy: ui.NewSignal(false), failure: ui.NewSignal("")}
			s.progressOverview = v
			v.refresh()
		}
		v.users++
		ui.OnCleanup(func() {
			v.users--
			if v.users == 0 {
				v.stop()
				if s.progressOverview == v {
					s.progressOverview = nil
				}
			}
		})
		render(v)
	})
}

func (s *app) renderProgressOverview(p palette, size ui.Reader[ui.Size]) {
	s.withProgressDashboard(func(v *progressDashboard) {
		root := s.configString("taskRoot")
		f := &s.progressBrowsing
		scope := v.scope
		if f.scroll == nil || f.home != scope.home || f.profile != scope.profile || f.root != root {
			*f = progressDashboardState{
				progressDashboardFilters: progressDashboardFilters{category: progressActive},
				home:                     scope.home, profile: scope.profile, root: root,
				scroll: ui.NewScrollState(), expanded: make(map[dashboardWorkKey]bool),
			}
		}
		if v.users > 1 {
			v.reload(true)
		}
		v.render(p, size)
	})
}

func (v *progressDashboard) current() bool {
	s := v.app
	return s.progressOverview == v && s.progressDashboardScope() == v.scope
}

func (v *progressDashboard) settled() bool {
	return v.current() && v.request == nil && (v.rows.Peek() != nil || v.failure.Peek() != "")
}

func (v *progressDashboard) stop() {
	if v.request != nil {
		v.request.Cancel()
		v.request = nil
	}
	v.pending = false
	v.dirty = nil
	v.tabUpdates = nil
	for _, live := range v.watches {
		live.cancel()
	}
	v.watches = nil
}

func (v *progressDashboard) refresh() {
	v.reload(false)
}

func (v *progressDashboard) reload(background bool) {
	// On focus the visible tab has already started a full journal read.
	// Keep its cached projection until the tab delivers that result.
	if tab := v.app.progressTab; background && v.request == nil && v.rows.Peek() != nil && tab != nil && tab.request != nil && tab.current() {
		targets := make([]application.TaskProgressTarget, 0, len(v.scope.tasks.keys))
		for _, item := range v.scope.tasks.keys {
			if item.target != tab.scope.target {
				targets = append(targets, item.target)
			}
		}
		if len(targets) > 0 {
			v.read(true, targets)
		}
		return
	}
	v.read(background, nil)
}

func (v *progressDashboard) read(background bool, changed []application.TaskProgressTarget) {
	if !v.current() {
		return
	}
	if owner := v.app.materialsUnit.state.materialsLiveRefreshLifecycle; owner != nil && (owner.closed || owner.barrier != nil) {
		return
	}
	if v.request != nil {
		for _, target := range changed {
			if !slices.Contains(v.dirty, target) {
				v.dirty = append(v.dirty, target)
			}
		}
		// Automatic checks can join an in-flight read. Keep an explicit refresh.
		if !background {
			v.pending = true
		}
		return
	}
	tasks := v.scope.tasks.keys
	if len(tasks) == 0 {
		v.publish(&dashboardSnapshot{at: time.Now()})
		return
	}
	reader, ok := v.app.backend.(taskProgressOverviewSource)
	if !ok {
		v.failure.Set("当前无法读取进展总览")
		return
	}
	jobs := v.app.foregroundGroup()
	lease, err := jobs.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		return
	}
	v.request = lease
	v.busy.Set(!background || v.rows.Peek() == nil)
	if v.watches == nil {
		v.watches = make(map[application.TaskProgressTarget]*materialsLiveRefreshState)
		for _, item := range tasks {
			if item.archived {
				continue
			}
			target := item.target
			if live := v.app.watchJournal(target.Path, v.post, func() { v.journalChanged(target) }); live != nil {
				v.watches[target] = live
			}
		}
	}
	targets := changed
	partial := len(changed) > 0 && v.rows.Peek() != nil
	if !partial {
		targets = make([]application.TaskProgressTarget, len(tasks))
		for i, item := range tasks {
			targets[i] = item.target
		}
	}
	watching := v.watches
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		ctx, cancel := context.WithTimeout(lease.Context(), 30*time.Second)
		defer cancel()
		for _, target := range targets {
			if live := watching[target]; live != nil {
				select {
				case <-live.ready:
				case <-ctx.Done():
				}
			}
		}
		items, err := reader.ReadTaskProgressOverview(ctx, targets)
		jobs.Post(v.post, func() {
			if !v.current() || v.request != lease {
				return
			}
			v.request = nil
			if len(v.tabUpdates) > 0 {
				items = slices.Concat(items, v.tabUpdates)
				v.tabUpdates = nil
			}
			if err != nil {
				v.failure.Set(err.Error())
			} else {
				v.failure.Set("")
				if partial {
					v.patch(items)
				} else {
					v.publish(newDashboardSnapshot(v.app.taskUnit.state.tasks, items, time.Now()))
				}
			}
			waiting := v.dirty
			v.dirty = nil
			if v.pending {
				v.pending = false
				v.refresh()
				return
			}
			if len(waiting) > 0 {
				v.read(true, waiting)
				return
			}
			v.busy.Set(false)
		})
	}()
}

// Each active task has a shallow file watch. Its open tab owns the read when
// visible. Otherwise only this one target is requested, even on another page.
func (v *progressDashboard) journalChanged(target application.TaskProgressTarget) {
	if !v.current() {
		return
	}
	if tab := v.app.progressTab; tab != nil && tab.scope.target == target && tab.current() {
		if len(tab.watches) == 0 {
			tab.refresh()
		}
		return
	}
	v.read(true, []application.TaskProgressTarget{target})
}

func (v *progressDashboard) receiveTab(row application.TaskProgressOverviewItem) {
	if !v.current() {
		return
	}
	if v.request != nil {
		// Apply again after the in-flight read, whose file snapshot can be older.
		v.tabUpdates = append(v.tabUpdates, row)
	}
	if v.rows.Peek() != nil {
		v.patch([]application.TaskProgressOverviewItem{row})
	}
}

func (v *progressDashboard) patch(changes []application.TaskProgressOverviewItem) {
	old := v.rows.Peek()
	if old == nil {
		return
	}
	// newDashboardSnapshot uses the last row for each full task identity.
	rows := make([]application.TaskProgressOverviewItem, 0, len(old.cards)+len(changes))
	for _, card := range old.cards {
		rows = append(rows, card.TaskProgressOverviewItem)
	}
	v.publish(newDashboardSnapshot(v.app.taskUnit.state.tasks, append(rows, changes...), time.Now()))
}

// Match the full identity again before navigating. The index is free to
// change while a desktop snapshot or a new task is being published.
func (v *progressDashboard) open(card *dashboardCard) {
	v.openRecord(card, "")
}

func (v *progressDashboard) openRecord(card *dashboardCard, id string) {
	s := v.app
	if !v.current() || s.page != "progress" {
		return
	}
	i, ok := s.taskUnit.taskCatalog().byID[card.item.id]
	if !ok {
		return
	}
	t := s.taskUnit.state.tasks[i]
	if dashboardTarget(t) != card.Target || t.archived != card.item.archived {
		return
	}
	defer s.refreshDesktop()
	if !s.prepareTaskContentTab(taskProgressTab) || !s.selectTaskIndex(i) {
		return
	}
	s.page = "tasks"
	if t.archived {
		s.page = "archive"
	}
	if !slices.Contains(s.taskIndexRows(t.archived), i) {
		s.revealTaskInIndex(t)
	} else {
		s.taskIndexBrowsingFor(t.archived).revealTaskKey = taskNavigationKey(t)
	}
	s.initialGenbuRoute = false
	s.taskTabExplicit = true
	s.progressBrowsing.revealScope, s.progressBrowsing.revealID = s.progressScope(), id
	s.activateTaskContentTab(taskProgressTab)
}

func newDashboardSnapshot(tasks []task, items []application.TaskProgressOverviewItem, now time.Time) *dashboardSnapshot {
	byTarget := make(map[application.TaskProgressTarget]*application.TaskProgressOverviewItem, len(items))
	for i := range items {
		byTarget[items[i].Target] = &items[i]
	}
	d := &dashboardSnapshot{at: now}
	for _, t := range tasks {
		target := dashboardTarget(t)
		c := &dashboardCard{item: t}
		if data := byTarget[target]; data != nil {
			c.TaskProgressOverviewItem = *data
			if !t.archived && data.Failure == "" {
				d.activePlans += len(data.Plans)
			}
		} else {
			c.Target = target
			c.Failure = "任务已变更，请刷新后重试"
		}
		c.metadata = strings.ToLower(strings.Join([]string{t.title, t.id, t.requirementID, t.requirementTitle, strings.Join(t.services, " ")}, " "))
		fields := []string{c.metadata, c.Stage, c.Summary, c.Next}
		for _, list := range c.workLists() {
			for _, entry := range list.items {
				fields = append(fields, entry.Text)
			}
		}
		c.search = strings.ToLower(strings.Join(fields, " "))
		d.cards = append(d.cards, c)
	}
	priority := func(c *dashboardCard) int {
		if len(c.Blockers) > 0 {
			return 0
		}
		if len(c.Plans) > 0 {
			return 1
		}
		return 2
	}
	slices.SortStableFunc(d.cards, func(a, b *dashboardCard) int {
		if rank := priority(a) - priority(b); rank != 0 {
			return rank
		}
		return b.Updated.Compare(a.Updated)
	})
	return d
}

func (v *progressDashboard) publish(data *dashboardSnapshot) {
	v.refreshed.Set(data.at.Format("15:04 刷新"))
	// A new timestamp alone must not recreate the list, focus or scroll state.
	if old := v.rows.Peek(); old != nil && old.at.Local().Format("2006-01-02") == data.at.Local().Format("2006-01-02") &&
		slices.EqualFunc(old.cards, data.cards, sameDashboardCard) {
		return
	}
	state := &v.app.progressBrowsing
	if len(state.expanded) > 0 {
		// Only prune against the full snapshot, never a search or archive filter.
		keep := make(map[dashboardWorkKey]bool)
		for _, c := range data.cards {
			if c.Failure != "" {
				// A failed read is not evidence that a blocker was resolved.
				for key := range state.expanded {
					if key.target == c.Target {
						keep[key] = true
					}
				}
				continue
			}
			for _, list := range c.workLists() {
				for _, entry := range list.items {
					key := dashboardWorkKey{c.Target, list.kind, entry.ID}
					if state.expanded[key] {
						keep[key] = true
					}
				}
			}
		}
		state.expanded = keep
	}
	v.rows.Set(data)
}

func sameDashboardCard(a, b *dashboardCard) bool {
	return a.Target == b.Target && a.Updated == b.Updated && a.Stage == b.Stage &&
		a.Summary == b.Summary && a.Next == b.Next && a.Notice == b.Notice && a.Failure == b.Failure &&
		slices.Equal(a.Blockers, b.Blockers) && slices.Equal(a.Plans, b.Plans) && slices.Equal(a.Activity, b.Activity)
}

// A match on the task/service selects its whole group. Other search terms
// must occur together in the specific open entry, not in a sibling row.
func matchingWork(entries []application.TaskProgressWork, terms []string) []application.TaskProgressWork {
	if len(terms) == 0 {
		return entries
	}
	var found []application.TaskProgressWork
	for _, entry := range entries {
		if taskMatchesSearch(strings.ToLower(entry.Text), terms) {
			found = append(found, entry)
		}
	}
	return found
}

func (d *dashboardSnapshot) project(f progressDashboardFilters) *dashboardResult {
	r := &dashboardResult{count: make(map[string]int)}
	today := d.at.Local().Format("2006-01-02")
	terms := strings.Fields(strings.ToLower(f.query))
	for _, c := range d.cards {
		if f.category != progressAll && (f.category == progressArchived) != c.item.archived {
			continue
		}
		bodyTerms := c.bodyTerms(terms)
		matches := taskMatchesSearch(c.search, terms)
		if f.filter == progressRecent {
			for _, e := range c.Activity {
				if len(bodyTerms) == 0 || taskMatchesSearch(strings.ToLower(e.Text), bodyTerms) {
					r.activity = append(r.activity, dashboardActivity{e, c})
				}
			}
		}
		if !matches {
			continue
		}
		r.count[progressAll]++
		for _, list := range c.workLists() {
			found := matchingWork(list.items, bodyTerms)
			r.count[list.kind] += len(found)
			if f.filter == list.kind && len(found) != 0 {
				r.groups = append(r.groups, dashboardWorkGroup{c, found})
			}
		}
		selected := f.filter == ""
		count := func(filter string, ok bool) {
			if ok {
				r.count[filter]++
				selected = selected || filter == f.filter
			}
		}
		count(progressToday, !c.Updated.IsZero() && c.Updated.Local().Format("2006-01-02") == today)
		count(progressMissing, c.Failure == "" && c.Updated.IsZero())
		count(progressFailed, c.Failure != "")
		if selected {
			r.cards = append(r.cards, c)
		}
	}
	slices.SortStableFunc(r.activity, func(a, b dashboardActivity) int { return b.At.Compare(a.At) })
	if len(r.activity) > application.ProgressActivityLimit {
		r.activity = r.activity[:application.ProgressActivityLimit]
	}
	return r
}
