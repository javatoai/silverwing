package desktop

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

type requirementNamingPreparationItemStatus uint8

const (
	requirementNamingItemQueued requirementNamingPreparationItemStatus = iota + 1
	requirementNamingItemRunning
	requirementNamingItemReady
	requirementNamingItemFailed
)

type requirementNamingPreparationItem struct {
	Status     requirementNamingPreparationItemStatus
	Suggestion domain.RequirementAiNamingSuggestion
	Message    string
	Retrying   bool
}

type requirementNamingPreparationSnapshot struct {
	Total, Completed, Pending, Failed int
	Running, Paused                   bool
	Items                             map[string]requirementNamingPreparationItem
}

type requirementNamingPreparationRead func(ctx context.Context, item application.Requirement, force bool) (domain.RequirementAiNamingSuggestion, error)

type requirementNamingPreparationWorker struct {
	epoch  uint64
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	read   requirementNamingPreparationRead
}

// The queue is serial; the backend reserves another naming slot for the form.
// Mutable preparation state is independent of both global busy and readers.
type requirementNamingPreparationQueue struct {
	mu        sync.Mutex
	epoch     uint64
	paused    bool
	closed    bool
	priority  string
	active    string
	pending   map[string]application.Requirement
	order     []string
	failed    map[string]string
	completed map[string]domain.RequirementAiNamingSuggestion
	retrying  map[string]bool
	current   *requirementNamingPreparationWorker
	running   map[*requirementNamingPreparationWorker]struct{}
	read      requirementNamingPreparationRead
	changed   func()
}

func newRequirementNamingPreparationQueue(changed func()) *requirementNamingPreparationQueue {
	return &requirementNamingPreparationQueue{running: make(map[*requirementNamingPreparationWorker]struct{}), changed: changed}
}

func (q *requirementNamingPreparationQueue) resetLocked() {
	q.epoch++
	if q.current != nil {
		q.current.cancel()
		q.current = nil
	}
	q.active = ""
	q.pending, q.failed = make(map[string]application.Requirement), make(map[string]string)
	q.completed, q.retrying = make(map[string]domain.RequirementAiNamingSuggestion), make(map[string]bool)
	q.order = nil
}

func (q *requirementNamingPreparationQueue) start(items []application.Requirement, enabled bool, read requirementNamingPreparationRead) {
	q.mu.Lock()
	paused := enabled && q.paused
	q.resetLocked()
	q.paused, q.read = paused, read
	if enabled && !q.closed {
		for _, item := range items {
			key := requirementKey(item)
			if domain.ParseFeishuWorkItemLink(item.URL) == nil {
				continue
			}
			if _, exists := q.pending[key]; !exists {
				q.pending[key] = item
				q.order = append(q.order, key)
			}
		}
	}
	q.promoteLocked(q.priority)
	q.startWorkerLocked()
	q.mu.Unlock()
	q.notify()
}

func (q *requirementNamingPreparationQueue) canRunLocked() bool {
	return len(q.order) > 0 && (!q.paused || q.retrying[q.order[0]])
}

func (q *requirementNamingPreparationQueue) startWorkerLocked() {
	if q.closed || q.current != nil || q.read == nil || !q.canRunLocked() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	worker := &requirementNamingPreparationWorker{epoch: q.epoch, ctx: ctx, cancel: cancel, done: make(chan struct{}), read: q.read}
	q.current = worker
	q.running[worker] = struct{}{}
	go q.run(worker)
}

func (q *requirementNamingPreparationQueue) run(worker *requirementNamingPreparationWorker) {
	defer func() {
		worker.cancel()
		q.mu.Lock()
		delete(q.running, worker)
		if q.current == worker {
			q.current, q.active = nil, ""
			q.startWorkerLocked()
		}
		close(worker.done)
		q.mu.Unlock()
		q.notify()
	}()
	for {
		q.mu.Lock()
		if worker.epoch != q.epoch || q.closed || worker.ctx.Err() != nil || !q.canRunLocked() {
			q.mu.Unlock()
			return
		}
		key := q.order[0]
		q.order = q.order[1:]
		item := q.pending[key]
		force := q.retrying[key]
		if force {
			q.paused = false
		}
		delete(q.pending, key)
		q.active = key
		q.mu.Unlock()
		q.notify()
		suggestion, err := worker.read(worker.ctx, item, force)
		q.mu.Lock()
		if worker.epoch == q.epoch && worker.ctx.Err() == nil && !q.closed {
			if err == nil {
				q.completed[key] = suggestion
				delete(q.failed, key)
			} else {
				q.failed[key] = requirementNamingFailureMessage(err)
				message := strings.ToLower(err.Error())
				for _, systemic := range []string{"login", "auth", "登录", "认证", "找不到 codex"} {
					q.paused = q.paused || strings.Contains(message, systemic)
				}
			}
			q.active = ""
			delete(q.retrying, key)
		}
		q.mu.Unlock()
		q.notify()
	}
}

func (q *requirementNamingPreparationQueue) snapshot() requirementNamingPreparationSnapshot {
	q.mu.Lock()
	defer q.mu.Unlock()
	result := requirementNamingPreparationSnapshot{
		Pending: len(q.pending),
		Running: q.current != nil,
		Paused:  q.paused,
		Items:   make(map[string]requirementNamingPreparationItem, len(q.completed)+len(q.failed)+len(q.pending)+1),
	}
	for key, suggestion := range q.completed {
		result.Items[key] = requirementNamingPreparationItem{Status: requirementNamingItemReady, Suggestion: suggestion}
	}
	for key, message := range q.failed {
		result.Items[key] = requirementNamingPreparationItem{
			Status: requirementNamingItemFailed, Suggestion: q.completed[key], Message: message,
		}
	}
	for key := range q.pending {
		result.Items[key] = requirementNamingPreparationItem{
			Status: requirementNamingItemQueued, Suggestion: q.completed[key], Retrying: q.retrying[key],
		}
	}
	if q.active != "" {
		result.Items[q.active] = requirementNamingPreparationItem{
			Status: requirementNamingItemRunning, Suggestion: q.completed[q.active], Retrying: q.retrying[q.active],
		}
	}
	result.Total = len(result.Items)
	for _, item := range result.Items {
		switch item.Status {
		case requirementNamingItemReady:
			result.Completed++
		case requirementNamingItemFailed:
			result.Failed++
		}
	}
	return result
}

func (q *requirementNamingPreparationQueue) promoteLocked(key string) {
	if _, exists := q.pending[key]; !exists {
		return
	}
	first := 0
	if !q.retrying[key] {
		for first < len(q.order) && q.retrying[q.order[first]] {
			first++
		}
	}
	for index := first; index < len(q.order); index++ {
		if q.order[index] == key {
			copy(q.order[first+1:index+1], q.order[first:index])
			q.order[first] = key
			return
		}
	}
}

func (q *requirementNamingPreparationQueue) prioritize(item application.Requirement) {
	q.mu.Lock()
	q.priority = requirementKey(item)
	q.promoteLocked(q.priority)
	q.mu.Unlock()
}

func (q *requirementNamingPreparationQueue) setPaused(paused bool) {
	q.mu.Lock()
	q.paused = paused
	q.startWorkerLocked()
	q.mu.Unlock()
	q.notify()
}

func (q *requirementNamingPreparationQueue) retry(item application.Requirement) {
	key := requirementKey(item)
	q.mu.Lock()
	if q.closed || q.read == nil || key == q.active || q.retrying[key] {
		q.mu.Unlock()
		return
	}
	if _, pending := q.pending[key]; !pending {
		q.order = append(q.order, key)
	}
	q.pending[key], q.retrying[key] = item, true
	q.promoteLocked(key)
	q.startWorkerLocked()
	q.mu.Unlock()
	q.notify()
}

func (q *requirementNamingPreparationQueue) cancel() {
	q.mu.Lock()
	q.resetLocked()
	q.paused = false
	q.mu.Unlock()
	q.notify()
}

func (q *requirementNamingPreparationQueue) close(ctx context.Context) error {
	q.mu.Lock()
	q.closed = true
	q.resetLocked()
	workers := make([]*requirementNamingPreparationWorker, 0, len(q.running))
	for worker := range q.running {
		worker.cancel()
		workers = append(workers, worker)
	}
	q.mu.Unlock()
	for _, worker := range workers {
		select {
		case <-worker.done:
		case <-ctx.Done():
			return fmt.Errorf("等待需求命名预热清理：%w", ctx.Err())
		}
	}
	return nil
}

func (q *requirementNamingPreparationQueue) notify() {
	if q.changed != nil {
		q.changed()
	}
}

var requirementNamingCredentials = regexp.MustCompile(`(https?://)[^/\s]*@`)

func requirementNamingFailureMessage(err error) string {
	message := strings.TrimSpace(strings.SplitN(err.Error(), "\n", 2)[0])
	message = requirementNamingCredentials.ReplaceAllString(message, "$1[已隐藏]@")
	if message == "" {
		return "命名生成失败"
	}
	return truncateDisplayRunes(message, 200)
}
