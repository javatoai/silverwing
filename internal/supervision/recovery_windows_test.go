package supervision

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"
)

func TestLoopRestartRequiresLiveMatchingHook(t *testing.T) {
	calls := 0
	opts := loopOptions(t)
	opts.Review = func(context.Context, ReviewInput) (Verdict, error) {
		calls++
		return syntheticVerdict("检查结果"), nil
	}
	first := New(opts)
	defer first.Close()
	if err := first.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	start := eventFor(first, "UserPromptSubmit")
	runEvent(first, start)
	first.Close()
	raw, err := os.ReadFile(first.resumePath())
	if err != nil || bytes.Contains(raw, []byte(start.Prompt)) || bytes.Contains(raw, []byte(start.Thread)) {
		t.Fatal("unexpected checkpoint", err)
	}
	second := New(opts)
	defer second.Close()
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first.resumePath()); !os.IsNotExist(err) {
		t.Fatal("checkpoint replay")
	}
	second.mu.Lock()
	second.now = func() time.Time { return time.Now().Add(time.Hour) }
	second.mu.Unlock()
	second.check(second.ctx)
	other := eventFor(second, "Stop")
	other.Turn = "unrelated"
	if runEvent(second, other) != "" || calls != 0 {
		t.Fatal("passive restart replayed work")
	}
	if runEvent(second, eventFor(second, "Stop")) == "" || calls != 1 {
		t.Fatal("live turn did not resume")
	}
	second.Close()
	if _, err := os.Stat(first.resumePath()); !os.IsNotExist(err) {
		t.Fatal("unconfirmed delivery persisted")
	}
}

func TestLoopSwitchOffCannotRestore(t *testing.T) {
	s := testLoop(t, func(context.Context, ReviewInput) (Verdict, error) {
		t.Fatal("unexpected model call")
		return Verdict{}, nil
	})
	runEvent(s, eventFor(s, "UserPromptSubmit"))
	if err := s.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := os.Stat(s.resumePath()); !os.IsNotExist(err) {
		t.Fatal("disabled service wrote checkpoint")
	}
}
