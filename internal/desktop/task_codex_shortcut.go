package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/asyncjob"
)

// One navigation intent across the virtualized list. Only the worker and
// its cancelable lease leave the UI thread.
type taskCodexShortcutJobs struct {
	lifecycle asyncjob.Group
	active    *taskCodexShortcut
}

func (j *taskCodexShortcutJobs) close(ctx context.Context) error {
	j.lifecycle.Close()
	return j.lifecycle.Wait(ctx)
}

type taskCodexShortcut struct {
	jobs       *taskCodexShortcutJobs
	reader     application.TaskCodexSessionReader
	window     *ui.Context
	trigger    ui.Element
	busy, open *ui.Signal[bool]
	lease      *asyncjob.Lease
	target     application.TaskCodexTarget
	current    func() bool
	list       application.TaskCodexSessions
	failure    string
	byPointer  bool
	wantNew    bool
	menuError  func(error)
}

func (b *taskCodexShortcut) dismiss() {
	if b.jobs.active != b {
		return
	}
	b.jobs.active = nil
	if b.lease != nil {
		b.lease.Cancel()
		b.lease = nil
	}
	b.open.Set(false)
	b.busy.Set(false)
	b.list = application.TaskCodexSessions{}
	b.failure = ""
	b.wantNew = false
}

func (b *taskCodexShortcut) lookup() {
	if b.busy.Peek() || !b.current() {
		return
	}
	if previous := b.jobs.active; previous != nil && previous != b {
		previous.dismiss()
	}
	b.jobs.active = b
	reader, target := b.reader, b.target
	b.run(func(ctx context.Context) func() {
		list, err := reader.ReadTaskCodexSessions(ctx, target)
		return func() {
			if err != nil {
				b.fail(err)
				return
			}
			if list.Open == nil {
				b.fail(errors.New("无法确认 Codex 会话，请重试"))
				return
			}
			b.list = list
			if b.wantNew {
				b.newChat()
				return
			}
			switch len(list.Threads) {
			case 0:
				b.choose("")
			case 1:
				b.choose(list.Threads[0].ID)
			default:
				b.open.Set(true)
			}
		}
	})
}

func (b *taskCodexShortcut) choose(id string) {
	if b.list.Open == nil {
		return
	}
	open := b.list.Open
	b.activate(func(ctx context.Context) error { return open(ctx, id) })
}

func (b *taskCodexShortcut) newChat() {
	if b.list.New == nil {
		b.fail(errors.New("当前无法新建 Codex 会话，请重试"))
		return
	}
	b.wantNew = true
	b.activate(b.list.New)
}

func (b *taskCodexShortcut) activate(open func(context.Context) error) {
	if b.jobs.active != b || b.busy.Peek() || !b.current() {
		return
	}
	b.run(func(ctx context.Context) func() {
		err := open(ctx)
		return func() {
			if err != nil {
				b.fail(err)
				return
			}
			b.dismiss()
		}
	})
}

func (b *taskCodexShortcut) fail(err error) {
	if b.menuError != nil {
		b.dismiss()
		b.menuError(err)
		return
	}
	b.list = application.TaskCodexSessions{}
	b.failure = err.Error()
	b.open.Set(true)
}

// Return to the UI thread between listing and activation. A canceled or
// recycled row must never open a chat, even if the RPC ignores cancellation.
func (b *taskCodexShortcut) run(work func(context.Context) func()) {
	group := &b.jobs.lifecycle
	lease, err := group.Begin(context.Background(), asyncjob.Options{CancelOnClose: true})
	if err != nil {
		b.dismiss()
		return
	}
	b.lease = lease
	b.failure = ""
	b.busy.Set(true)
	b.open.Set(false)
	post := b.window.Post
	go func() {
		defer lease.Complete(nil)
		defer lease.Cancel()
		ctx, cancel := context.WithTimeout(lease.Context(), 25*time.Second)
		defer cancel()
		apply := work(ctx)
		if lease.Context().Err() != nil {
			return
		}
		timedOut := ctx.Err() != nil
		group.Post(func(f func()) bool { post(f); return true }, func() {
			if b.jobs.active != b || b.lease != lease {
				return
			}
			if !b.current() {
				b.dismiss()
				return
			}
			b.lease = nil
			b.busy.Set(false)
			if timedOut {
				b.fail(errors.New("连接 Codex 超时，请重试"))
				return
			}
			apply()
		})
	}()
}
