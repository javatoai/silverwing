package production

import (
	"context"
	"errors"
	"testing"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/snowball/genbuapi"
)

type rebuildFixtureGenbu struct {
	*fakeGenbu
	previous, observed domain.GenbuTagProbeStatus
	submitErr          error
	service, tag       string
	submissions        int
}

func (g *rebuildFixtureGenbu) rebuildTag(_ context.Context, _ domain.AppConfig, service, tag string) (domain.GenbuTagProbeStatus, error) {
	g.service, g.tag = service, tag
	g.submissions++
	return g.previous, g.submitErr
}

func (g *rebuildFixtureGenbu) Status(_ context.Context, _ domain.AppConfig, _, tag string) (domain.GenbuTagProbeStatus, error) {
	if tag == g.tag {
		return g.observed, nil
	}
	return g.previous, nil
}

func TestProductionRebuildTracksOnlyTheConfirmedExistingTag(t *testing.T) {
	f := newFixture(t)
	b := f.create()
	previous := domain.GenbuTagProbeStatus{Build: domain.GenbuSuccess, BuildStepTime: "2026-12-03 10:00:00", Production: domain.GenbuSuccess}
	g := &rebuildFixtureGenbu{fakeGenbu: f.g, previous: previous, observed: previous}
	f.s.Genbu = g
	selected := Tag{Name: "2.3.44", Commit: b.ReleaseSHA, Object: b.ReleaseSHA, PushedAt: timestamp(), Status: previous}
	b.Tags = []Tag{selected, {Name: "2.3.44.1", Status: previous}}
	if err := f.s.Store.Save(&b); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := f.s.RebuildTag(ctx, b.ID, b.Target, selected.Name, "stale", selected.Object); err == nil || g.submissions != 0 {
		t.Fatalf("stale record reached Genbu: submissions=%d err=%v", g.submissions, err)
	}
	start := func() (Batch, error) {
		return f.s.RebuildTag(ctx, b.ID, b.Target, selected.Name, selected.Commit, selected.Object)
	}
	g.submitErr = genbuapi.ErrTagRebuildSubmitRejected
	if rejected, err := start(); !errors.Is(err, g.submitErr) || rejected.Tags[0].Rebuild != nil || rejected.Tags[0].Status.Build != domain.GenbuSuccess {
		t.Fatalf("rejected request changed the original tag: %+v / %v", rejected.Tags[0], err)
	}
	g.submitErr = nil
	queued, err := start()
	if err != nil || g.submissions != 2 || g.service != b.Target.GenbuService || g.tag != selected.Name {
		t.Fatalf("request did not target the existing Tag: %+v / %v", g, err)
	}
	if len(queued.Tags) != 2 || queued.Tags[0].CanRebuild() || queued.Tags[0].Status.Build != domain.GenbuInitial ||
		queued.Tags[0].Status.Production != domain.GenbuSuccess || queued.Tags[1].Status.Build != domain.GenbuSuccess ||
		queued.Tags[0].Commit != selected.Commit || queued.Tags[0].Object != selected.Object || queued.Tags[0].PushedAt != selected.PushedAt {
		t.Fatalf("wrong queued Tag record: %+v", queued.Tags)
	}
	if _, err := start(); err == nil || g.submissions != 2 {
		t.Fatalf("duplicate request reached Genbu: submissions=%d err=%v", g.submissions, err)
	}
	stale, err := f.s.RefreshBuild(ctx, b.ID)
	if err != nil || stale.Tags[0].Status.Build != domain.GenbuInitial || stale.Tags[0].Rebuild == nil {
		t.Fatalf("old compilation result completed the new request: %+v / %v", stale.Tags, err)
	}
	g.observed.BuildStepTime = "2026-12-03 10:01:05"
	completed, err := f.s.RefreshBuild(ctx, b.ID)
	if err != nil || completed.Tags[0].Status.Build != domain.GenbuSuccess || completed.Tags[0].Rebuild != nil || !completed.Tags[0].CanRebuild() {
		t.Fatalf("new compilation result did not complete the request: %+v / %v", completed.Tags, err)
	}
	g.submitErr = genbuapi.ErrTagRebuildSubmitUnknown
	g.previous = g.observed
	uncertain, err := start()
	if !errors.Is(err, g.submitErr) || uncertain.Tags[0].Status.Build != domain.GenbuUnknown || uncertain.Tags[0].CanRebuild() {
		t.Fatalf("uncertain receipt failed to preserve its pending state: %+v / %v", uncertain.Tags, err)
	}
	uncertain.Tags[0].Rebuild.RequestedAt = time.Now().Add(-3 * time.Minute).Format(time.RFC3339Nano)
	uncertain.Tags[0].observeBuild(g.previous)
	if !uncertain.Tags[0].CanRebuild() || uncertain.Tags[0].Status.Build != domain.GenbuUnknown {
		t.Fatalf("expired wait should allow a checked retry without showing the previous success: %+v", uncertain.Tags[0])
	}
}
