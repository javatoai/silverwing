package desktop

import "context"

// A delete affects the task directory, including any retired sessions for it.
// The same task ID in another workspace must remain usable.
type terminalTaskKey struct{ home, root, id string }

func (id taskTerminalIdentity) taskKey() terminalTaskKey {
	return terminalTaskKey{id.home, id.taskRoot, id.id}
}

type taskTerminalDelete struct {
	controller *taskTerminalController
	key        terminalTaskKey
	owners     []*taskTerminalOwner
}

func (u *taskTerminalController) deletePending(id taskTerminalIdentity) bool {
	return u.deleting[id.taskKey()] != nil
}

// Capture and cancel on the UI thread. The worker only waits for the captured
// owners, so it never has to traverse the live session or tab maps.
func (s *app) prepareTaskTerminalDelete(taskID string) *taskTerminalDelete {
	u := &s.taskTerminalUnit
	key := terminalTaskKey{s.snapshot.Home, s.taskTerminalRootScope(), taskID}
	if u.deleting == nil {
		u.deleting = make(map[terminalTaskKey]*taskTerminalDelete)
	}
	pending := &taskTerminalDelete{controller: u, key: key}
	u.deleting[key] = pending
	for _, owner := range u.owners {
		if owner.identity.taskKey() != key {
			continue
		}
		pending.owners = append(pending.owners, owner)
		for _, session := range owner.sessions {
			session.cancel()
		}
		owner.sessions, owner.selected = nil, 0
		owner.updateView()
	}
	return pending
}

func (d *taskTerminalDelete) wait(ctx context.Context) error {
	if d == nil {
		return nil
	}
	for _, owner := range d.owners {
		if err := waitTaskTerminals(ctx, &owner.wg); err != nil {
			return err
		}
		d.controller.mu.Lock()
		err := unsettledTaskTerminalCloseErrors(owner.closeErrors)
		d.controller.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

// Only the matching completion may unblock new tabs on the UI thread.
func (d *taskTerminalDelete) release() {
	if d != nil && d.controller.deleting[d.key] == d {
		delete(d.controller.deleting, d.key)
	}
}
