package application

import (
	"context"
	"errors"
	"slices"
	"testing"

	"silverwing-go/internal/domain"
)

type taskChatClientFixture struct {
	threads []TaskCodexSession
	failure error
	lookups []string
	opened  []string
}

func (f *taskChatClientFixture) CodexProjectThreads(_ context.Context, _ domain.AppConfig, path string) ([]TaskCodexSession, error) {
	f.lookups = append(f.lookups, path)
	return slices.Clone(f.threads), f.failure
}

func (f *taskChatClientFixture) ActivateCodexChat(ctx context.Context, path, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.opened = append(f.opened, path+"#"+id)
	return nil
}

func TestTaskCodexSessionsDoNotBindOrCreateOnFailure(t *testing.T) {
	a, _, m, path := taskContextScopeFixture(t)
	target := TaskCodexTarget{Home: a.Paths.Home, ProfileID: a.Paths.ProfileID, TaskID: m.TaskDirectoryName, Path: path, CreatedAt: m.CreatedAt}
	ctx := t.Context()
	f := &taskChatClientFixture{failure: errors.New("offline")}
	bad, err := a.readTaskCodexSessions(ctx, target, f)
	if err == nil || bad.Open != nil || bad.New != nil || len(f.opened) != 0 {
		t.Fatal("failed lookup allowed activation")
	}
	f.failure = nil
	blank, err := a.readTaskCodexSessions(ctx, target, f)
	if err != nil {
		t.Fatal(err)
	}
	if blank.Open(ctx, "unexpected") == nil || blank.Open(ctx, "") != nil {
		t.Fatal("empty composer policy")
	}
	f.threads = []TaskCodexSession{{ID: "one"}}
	one, err := a.readTaskCodexSessions(ctx, target, f)
	if err != nil {
		t.Fatal(err)
	}
	one.Threads[0].ID = "changed"
	if one.Open(ctx, "") == nil || one.Open(ctx, "changed") == nil || one.Open(ctx, "one") != nil {
		t.Fatal("lookup snapshot allowed a different session")
	}
	if len(f.lookups) != 3 || !slices.Equal(f.opened, []string{path + "#", path + "#one"}) {
		t.Fatalf("extra lookup or activation: %+v", f)
	}
	f.threads = []TaskCodexSession{{ID: "bound", Bound: true}, {ID: "picked"}}
	list, err := a.readTaskCodexSessions(ctx, target, f)
	if err != nil {
		t.Fatal(err)
	}
	if err = list.Open(ctx, "picked"); err != nil || f.opened[2] != path+"#picked" {
		t.Fatalf("temporary choice failed: %v", err)
	}
	f.threads = f.threads[:1]
	if list.Open(ctx, "picked") == nil || len(f.opened) != 3 {
		t.Fatal("stale chat activated or replaced by bound chat")
	}
	if one.New == nil || list.New == nil || one.New(ctx) != nil || list.New(ctx) != nil ||
		!slices.Equal(f.opened[3:], []string{path + "#", path + "#"}) {
		t.Fatalf("an explicit new chat must open only a blank composer in the same project: %v", f.opened)
	}
}

func TestTaskCodexSessionsValidateTaskBeforeOpen(t *testing.T) {
	a, _, m, path := taskContextScopeFixture(t)
	target := TaskCodexTarget{Home: a.Paths.Home, ProfileID: a.Paths.ProfileID, TaskID: m.TaskDirectoryName, Path: path, CreatedAt: m.CreatedAt}
	f := &taskChatClientFixture{threads: []TaskCodexSession{{ID: "only"}}}
	for _, change := range []func(*TaskCodexTarget){
		func(x *TaskCodexTarget) { x.CreatedAt += "new" },
		func(x *TaskCodexTarget) { x.Archived = true },
		func(x *TaskCodexTarget) { x.Path += "other" },
		func(x *TaskCodexTarget) { x.ProfileID += "other" },
		func(x *TaskCodexTarget) { x.Home += "other" },
	} {
		wrong := target
		change(&wrong)
		if _, err := a.readTaskCodexSessions(t.Context(), wrong, f); err == nil || len(f.lookups) > 0 {
			t.Fatal("stale target queried")
		}
	}
	list, err := a.readTaskCodexSessions(t.Context(), target, f)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = list.Open(ctx, "only"); !errors.Is(err, context.Canceled) {
		t.Fatalf("ignored cancellation: %v", err)
	}
	m.LifecycleStatus = domain.TaskArchived
	if err = a.Manifests.Save(path, m); err != nil {
		t.Fatal(err)
	}
	if list.Open(t.Context(), "only") == nil || list.New(t.Context()) == nil || len(f.opened) > 0 {
		t.Fatal("task was archived while querying")
	}
	target.Archived = true
	archive, err := a.readTaskCodexSessions(t.Context(), target, f)
	if err != nil {
		t.Fatal(err)
	}
	if err = archive.Open(t.Context(), "only"); err != nil || len(f.opened) != 1 {
		t.Fatalf("explicit archive row failed: %v", err)
	}
	m.CreatedAt = "2026-11-20T13:00:00Z"
	if err = a.Manifests.Save(path, m); err != nil {
		t.Fatal(err)
	}
	if archive.Open(t.Context(), "only") == nil || len(f.opened) != 1 {
		t.Fatal("reused task directory incorrectly activated")
	}
}
