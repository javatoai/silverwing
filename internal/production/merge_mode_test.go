package production

import (
	"context"
	"strings"
	"testing"

	"silverwing-go/internal/domain"
)

func TestConfiguredProductionMerge(t *testing.T) {
	for _, mode := range []string{"merge", "ff-only", "squash"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			_, err := f.s.Config.Update(func(c domain.AppConfig) (domain.AppConfig, error) {
				c.Services[0].ProductionMergeMode = mode
				return c, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			b := f.create()
			before := b.ReleaseSHA
			source := f.feature("feature/mode", "mode.txt", "change\n", before)
			b = f.merge(b, "feature/mode", source)
			parents := strings.Fields(f.run(f.remote, "show", "-s", "--format=%P", b.ReleaseSHA))
			if len(parents) == 0 || parents[0] != before {
				t.Fatal(parents)
			}
			switch mode {
			case "merge":
				if len(parents) != 2 || parents[1] != source {
					t.Fatal(parents)
				}
			case "ff-only":
				if b.ReleaseSHA != source {
					t.Fatal("expected exact fast-forward")
				}
				diverged := f.feature("feature/diverged", "other.txt", "independent\n", before)
				if _, err := f.s.MergeFeature(context.Background(), b.ID, "feature/diverged", diverged, b.ReleaseSHA); err == nil || f.run(f.remote, "rev-parse", b.ReleaseBranch) != source {
					t.Fatal("divergence must stop before push")
				}
			case "squash":
				if len(parents) != 1 || b.ReleaseSHA == source || f.run(f.remote, "show", b.ReleaseSHA+":mode.txt") != "change" {
					t.Fatal("expected one new squash commit")
				}
				again := f.merge(b, "feature/mode", source)
				if again.ReleaseSHA != b.ReleaseSHA || len(again.Branches) != 1 {
					t.Fatal("duplicate squash")
				}
				conflict := f.feature("feature/conflict", "mode.txt", "different\n", before)
				stopped, err := f.s.MergeFeature(context.Background(), b.ID, "feature/conflict", conflict, b.ReleaseSHA)
				if err == nil || stopped.Phase != "CONFLICT" || f.run(f.remote, "rev-parse", b.ReleaseBranch) != b.ReleaseSHA {
					t.Fatalf("conflict did not stop: %v", err)
				}
				path := stopped.Intent.Merge.Worktree
				f.write(path, "mode.txt", "resolved\n")
				f.run(path, "add", "mode.txt")
				f.run(path, "commit", "-m", "manual resolution")
				if _, err = f.s.Resume(context.Background(), b.ID); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
