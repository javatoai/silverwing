package desktop

import (
	"context"
	"errors"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo"
)

func TestLatestUATBetaTagUsesCreationTime(t *testing.T) {
	items := []production.GenbuTagItem{
		{Tag: "9.0.0", CreatedAt: "2026-11-30 19:00:00"},
		{Tag: "9.0.0.beta-7", CreatedAt: "2026-11-30 17:00:00"},
		{Tag: "3.3.35.BETA-1", CreatedAt: " 2026-11-30T10:41:51Z "},
		{Tag: "3.3.35.beta-10", CreatedAt: "2026-11-30 18:30:00"},
		{Tag: "10.0.0.beta-10", CreatedAt: "invalid"},
	}
	if got := latestUATBetaTag(items); got != "3.3.35.BETA-1" {
		t.Fatalf("latest Beta Tag = %q, want 3.3.35.BETA-1", got)
	}
	if got := latestUATBetaTag([]production.GenbuTagItem{items[0], items[4], {Tag: "undated-beta"}}); got != "" {
		t.Fatalf("selected %q without a dated Beta Tag", got)
	}
}

func TestUATDefaultTagDoesNotReleaseUntilClicked(t *testing.T) {
	s := catalogRuntimeDialogFixture(t)
	s.win = &mygo.Window{}
	calls := make(chan genbuReadTestCall, 3)
	finishSubmit, stop := asyncLifecycleGate(t)
	s.backend = &asyncLifecycleBackend{dispatch: func(ctx context.Context, action application.Action) (application.ActionResult, error) {
		select {
		case calls <- genbuReadTestCall{ctx: ctx, action: action}:
		case <-ctx.Done():
			return application.ActionResult{}, ctx.Err()
		}
		if action.Kind == "service.runtime.uat-submit" {
			<-finishSubmit
		} else {
			<-ctx.Done()
		}
		return application.ActionResult{}, nil
	}}
	t.Cleanup(func() {
		stop()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := s.closeTaskServices(ctx); err != nil {
			t.Error(err)
		}
	})
	s.openCatalogUATPodAction("s1", uatRelease)
	read := genbuAwaitRead(t, calls)
	expectCatalogRuntimeAction(t, s, read.action, "uat-tags", "s1", "uat", "alias-one")
	if read.action.Payload["keyword"] != "" || read.action.Payload["page"] != 1 {
		t.Fatal("opening did not load the normal first Tag page")
	}
	d := s.taskServicesUnit.uatDialog
	const latest = "3.3.35.beta-1"
	cancelGenbuRead(&d.tagsRequest)
	s.finishUATTagSearch(d, true, application.ActionResult{Data: production.GenbuTagPage{
		Page: 1, PageSize: 10, Total: 27,
		Items: []production.GenbuTagItem{
			{Tag: "3.3.35", CreatedAt: "2026-11-17 18:59:54"},
			{Tag: "3.3.34.beta-1", CreatedAt: "2026-11-11 17:06:25"},
			{Tag: latest, CreatedAt: "2026-11-17 17:41:51"},
		},
	}}, nil)
	tester := newUATDesktopTester(s)
	tester.Frame()
	if d.tag != latest || d.tagsRequest != nil || d.previewRequest != nil || s.taskServicesUnit.uatSubmission != nil || len(calls) != 0 {
		t.Fatal("initial choice did not select the latest Beta Tag or started an extra operation")
	}
	if err := tester.Click(uatReleaseLabel); err != nil {
		t.Fatal(err)
	}
	previewRead := genbuAwaitRead(t, calls).action
	expectCatalogRuntimeAction(t, s, previewRead, "uat-preview", "s1", "uat", "alias-one")
	if previewRead.Payload["tag"] != latest {
		t.Fatal("Publish did not preflight the default Tag")
	}
	cancelGenbuRead(&d.previewRequest)
	preview := uatPreviewFixture(d)
	s.finishUATPodPreview(d, latest, application.ActionResult{Data: *preview}, nil)
	submit := genbuAwaitRead(t, calls).action
	expectCatalogRuntimeAction(t, s, submit, "uat-submit", "s1", "uat", "alias-one")
	if submit.Payload["tag"] != latest || submit.Payload["preflight"] != preview.Preflight {
		t.Fatal("Publish did not submit the exact preflighted Tag")
	}
}

func TestUATDefaultTagFallsBackToBetaSearch(t *testing.T) {
	const beta = "3.3.34.beta-1"
	matches := production.GenbuTagPage{Page: 1, PageSize: 10, Total: 1,
		Items: []production.GenbuTagItem{{Tag: beta, CreatedAt: "2026-11-11 17:06:25"}}}
	for _, tc := range []struct {
		name     string
		response production.GenbuTagPage
		err      error
		want     string
	}{
		{name: "found", response: matches, want: beta},
		{name: "empty", response: production.GenbuTagPage{Page: 1, PageSize: 10}},
		{name: "failed", err: errors.New("beta query unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := catalogRuntimeDialogFixture(t)
			calls := genbuPendingReads(t, s)
			s.openCatalogUATPodAction("s1", uatRelease)
			genbuAwaitRead(t, calls)
			d := s.taskServicesUnit.uatDialog
			cancelGenbuRead(&d.tagsRequest)
			normal := production.GenbuTagPage{Page: 1, PageSize: 1, Total: 2,
				Items: []production.GenbuTagItem{{Tag: "3.3.35", CreatedAt: "2026-11-17 18:59:54"}}}
			s.finishUATTagSearch(d, true, application.ActionResult{Data: normal}, nil)
			fallback := genbuAwaitRead(t, calls).action
			expectCatalogRuntimeAction(t, s, fallback, "uat-tags", "s1", "uat", "alias-one")
			if fallback.Payload["keyword"] != "beta" || fallback.Payload["page"] != 1 || d.tag != "" || !d.tagsLoaded || d.tags.Total != normal.Total {
				t.Fatal("missing Beta Tag did not trigger the scoped server search and retain the normal page")
			}
			cancelGenbuRead(&d.tagsRequest)
			s.finishUATDefaultBetaSearch(d, application.ActionResult{Data: tc.response}, tc.err)
			if d.tag != tc.want || d.tagsError != "" || d.previewRequest != nil || s.taskServicesUnit.uatSubmission != nil || len(calls) != 0 {
				t.Fatal("fallback selected a different Tag, lost the normal list, or started an operation")
			}
			if tc.want != "" {
				if d.tagsKeyword != "beta" || d.tags.Total != tc.response.Total || len(d.tags.Items) != 1 || d.tags.Items[0].Tag != tc.want {
					t.Fatal("fallback selection and search page disagree")
				}
			} else if d.tagsKeyword != "" || d.tags.Total != normal.Total || len(d.tags.Items) != 1 || d.tags.Items[0] != normal.Items[0] {
				t.Fatal("empty or failed Beta search replaced the available tags")
			}
		})
	}
}

func TestUATManualTagSearchSkipsDefaultSelection(t *testing.T) {
	s := catalogRuntimeDialogFixture(t)
	calls := genbuPendingReads(t, s)
	s.openCatalogUATPodAction("s1", uatRelease)
	opening := genbuAwaitRead(t, calls)
	d := s.taskServicesUnit.uatDialog
	d.tag = "3.3"
	s.searchUATTags(d, d.tag, 1, false)
	manual := genbuAwaitRead(t, calls)
	if opening.ctx.Err() != context.Canceled || manual.action.Payload["keyword"] != d.tag {
		t.Fatal("manual search did not replace the opening lookup")
	}
	cancelGenbuRead(&d.tagsRequest)
	page := application.ActionResult{Data: production.GenbuTagPage{Page: 1, PageSize: 10, Total: 1,
		Items: []production.GenbuTagItem{{Tag: "3.3.35.beta-1", CreatedAt: "2026-11-17 17:41:51"}}}}
	s.finishUATTagSearch(d, false, page, nil)
	if d.tag != "3.3" || !d.tagsLoaded || d.tags.Total != 1 || len(calls) != 0 {
		t.Fatal("ordinary search replaced the manual input or started an additional operation")
	}
}
