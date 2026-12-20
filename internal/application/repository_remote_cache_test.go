package application

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestRepositoryRemoteChoiceCacheRefreshesExpiredList(t *testing.T) {
	var app App
	cache := app.repositoryChoicesCache()
	identity := repositoryChoiceIdentity{repositoryID: "repo"}
	ctx := context.Background()
	names := []string{"origin"}
	load := func(context.Context) ([]string, error) { return names, nil }
	first, err := cache.listRemotes(ctx, identity, false, load)
	if err != nil || !slices.Equal(first, names) {
		t.Fatalf("initial remote list = %q, %v", first, err)
	}
	cache.remotes[identity] = cachedRepositoryRemotes{names: first, loadedAt: time.Now().Add(-time.Minute)}
	names = append(names, "upstream")
	next, err := cache.listRemotes(ctx, identity, false, load)
	if err != nil || !slices.Equal(next, names) {
		t.Fatalf("expired remote list = %q, %v", next, err)
	}
}
