package workspace

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestDoctorRepositoryLookupIsConcurrentAndRequestScoped(t *testing.T) {
	var calls atomic.Int32
	read := func(path string) (string, error) { calls.Add(1); return path + "/git", nil }
	for round := int32(1); round <= 2; round++ {
		lookup := cachedRepositories(read)
		var g sync.WaitGroup
		for i := range 12 {
			g.Go(func() {
				path := []string{"one", "two"}[i%2]
				got, err := lookup(path)
				if err != nil || got != path+"/git" {
					t.Errorf("wrong main directory %s: %v", got, err)
				}
			})
		}
		g.Wait()
		if calls.Load() != 2*round {
			t.Fatalf("round %d used %d lookups", round, calls.Load())
		}
	}
}
