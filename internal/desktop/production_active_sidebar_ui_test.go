package desktop

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/ui"
)

func TestProductionActiveSidebarSearchAndNavigation(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark-%t", dark), func(t *testing.T) {
			s, v, first, backend, window := productionRequestFixture(t)
			state := s.ensureProduction()
			v.Selection.GroupID, v.Preview.Target.GroupID, first.Target.GroupID = "", "", ""
			first = productionConflictBatch(first, "feature")
			first.ReleaseCreatedAt = time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339Nano)

			other := application.Service{ID: "operation-center", Name: "operation-center", RepositoryID: "repo-two", MasterBranch: "origin/master"}
			s.snapshot.Services = append(s.snapshot.Services, other)
			s.snapshot.Repositories = append(s.snapshot.Repositories, application.Repository{ID: "repo-two", Name: "operations", RootPath: "C:/synthetic/repo-two"})
			choice := productionChoice(other, s.snapshot)
			state.choices = append(state.choices, choice)
			selection := production.Selection{ServiceID: other.ID}
			otherView := &productionView{Selection: selection}
			state.views[productionKey(selection)] = otherView
			second := production.Batch{
				ID: strings.Repeat("c", 32), Target: production.Target{Selection: selection, ServiceName: other.Name, RepositoryID: other.RepositoryID,
					Repository: choice.RepositoryPath, Remote: "origin", MainBranch: "master"},
				Version: "7.2.0", ReleaseBranch: "release/7.2.0", Phase: "PAUSED", InitialSHA: first.InitialSHA,
				ReleaseSHA: first.ReleaseSHA, ReleaseCreatedAt: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano), ReleaseReused: true,
			}
			state.batches = []production.Batch{first, second}

			const search = "搜索生产发布服务"
			const heading = "发布中 · 2"
			const query = "synthetic-repo"
			firstRow, secondRow := "查看发布中服务 "+first.Target.ServiceName, "查看发布中服务 "+other.Name
			tester := productionCardsTester(s, 1440, dark)
			if _, shown := tester.AccessByRole(ui.RoleButton, other.Name); !shown {
				t.Fatal("second service is missing from the unfiltered service list")
			}
			if err := tester.Click(search); err != nil {
				t.Fatal(err)
			}
			tester.Type(query)
			if _, shown := tester.AccessByRole(ui.RoleButton, other.Name); shown {
				t.Fatal("the all-services search did not filter the second service")
			}
			if !productionExactText(tester, heading) {
				t.Fatal("the active list lost its service count under search")
			}
			searchBounds := productionAlignmentRect(t, tester, search)
			newest := productionAlignmentRect(t, tester, secondRow)
			older := productionAlignmentRect(t, tester, firstRow)
			detail := productionAlignmentRect(t, tester, "生产发布操作区")
			if searchBounds.X+searchBounds.W > newest.X || newest.X+newest.W > detail.X || newest.Y >= older.Y {
				t.Fatalf("expected separate active column sorted by release readiness: search=%+v newest=%+v older=%+v detail=%+v", searchBounds, newest, older, detail)
			}
			for status, row := range map[string]ui.Rect{"已暂停": newest, "等待解决冲突": older} {
				bounds := productionAlignmentRect(t, tester, status)
				if !row.Contains(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2}) {
					t.Fatalf("expected batch status %q inside its active row: status=%+v row=%+v", status, bounds, row)
				}
			}
			captureProductionSummary(t, tester, fmt.Sprintf("active-services-wide-dark-%t", dark))

			if err := tester.Click(secondRow); err != nil {
				t.Fatal(err)
			}
			if call := productionTestCall(t, backend); call.Kind != "production.list" {
				t.Fatalf("expected the existing local batch read when switching service, got %+v", call)
			}
			backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batches: []production.Batch{first, second}}}}
			productionTestUpdate(t, window)
			if call := productionTestCall(t, backend); call.Kind != "production.release-branches" || call.ServiceID != other.ID || call.Payload["batchId"] != second.ID {
				t.Fatalf("the active row did not open the selected service batch: %+v", call)
			}
			preview := production.Preview{Target: second.Target, ReleaseSHA: second.ReleaseSHA, Branches: []string{second.ReleaseBranch}}
			backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batch: &second, Preview: &preview}}}
			productionTestUpdate(t, window)
			tester.Frame()
			if s.productionView() != otherView || otherView.BatchID != second.ID || !productionExactText(tester, second.ReleaseBranch) {
				t.Fatal("the details did not switch to the active service and its current release")
			}
			if *s.input("production-service-query", "") != query {
				t.Fatal("switching services cleared the all-services search")
			}

			tester = productionCardsTester(s, 800, dark)
			if err := tester.Click("全部服务"); err != nil {
				t.Fatal(err)
			}
			if _, shown := tester.Find(search); !shown || productionExactText(tester, secondRow) {
				t.Fatal("the narrow all-services tab must show its search and hide the active rows")
			}
			clearButton := productionAlignmentRect(t, tester, productionHistoryClearLabel)
			allDetails := productionAlignmentRect(t, tester, "生产发布操作区")
			if err := tester.Click(heading); err != nil {
				t.Fatal(err)
			}
			if _, shown := tester.Find(search); shown {
				t.Fatal("the active tab left the all-services list and search visible")
			}
			if _, shown := tester.Find(productionHistoryClearLabel); shown {
				t.Fatal("the active tab left the all-services footer visible")
			}
			narrowRow := productionAlignmentRect(t, tester, secondRow)
			activeDetails := productionAlignmentRect(t, tester, "生产发布操作区")
			if narrowRow.X+narrowRow.W > activeDetails.X || activeDetails.X != allDetails.X || activeDetails.W != allDetails.W ||
				activeDetails.X+activeDetails.W > 800 || !productionExactText(tester, second.ReleaseBranch) {
				t.Fatalf("switching the narrow sidebar must preserve the detail layout: all=%+v active=%+v", allDetails, activeDetails)
			}
			captureProductionSummary(t, tester, fmt.Sprintf("active-services-narrow-dark-%t", dark))
			if err := tester.Click("全部服务"); err != nil {
				t.Fatal(err)
			}
			if searchInput, shown := tester.AccessNamed(search); !shown || searchInput.Value != query || s.productionView() != otherView {
				t.Fatalf("switching the sidebar lost the search or selected release: %+v", searchInput)
			}
			if productionAlignmentRect(t, tester, productionHistoryClearLabel) != clearButton {
				t.Fatal("returning to all services did not restore its fixed footer")
			}
			if err := tester.Click(heading); err != nil {
				t.Fatal(err)
			}
			s.requestProductionEnd(otherView, second.ID, "")
			if call := productionTestCall(t, backend); call.Kind != "production.end" || call.Payload["batchId"] != second.ID {
				t.Fatalf("unexpected mock end request: %+v", call)
			}
			ended := second
			ended.Ended, ended.Phase = true, "ENDED"
			backend.replies <- productionTestAnswer{result: application.ActionResult{Data: production.Report{Batch: &ended}}}
			productionTestUpdate(t, window)
			tester.Frame()
			if !productionExactText(tester, "发布中 · 1") || productionExactText(tester, secondRow) || !productionExactText(tester, firstRow) {
				t.Fatal("ending a batch did not remove only its active row and update the count")
			}
		})
	}
}

func TestProductionActiveSidebarMarksOldBatchWhileViewing(t *testing.T) {
	s, v, batch, backend, _ := productionRequestFixture(t)
	v.Selection.GroupID, v.Preview.Target.GroupID, batch.Target.GroupID = "", "", ""
	row := "查看发布中服务 " + batch.Target.ServiceName
	var deadline time.Time
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		if deadline.IsZero() {
			deadline = c.Now().Add(time.Second)
			batch.ReleaseCreatedAt = deadline.Add(-12 * time.Hour).UTC().Format(time.RFC3339Nano)
			s.ensureProduction().batches[0] = batch
		}
		s.renderProductionPage(setTheme(false))
	}, float32(1440), float32(900), ui.TesterOptions{Now: time.Now()})
	if !productionExactText(tester, "发布中 · 1") || !productionExactText(tester, row) {
		t.Fatal("an unfinished batch within 12 hours is missing")
	}
	ordinaryRow, shown := tester.AccessByRole(ui.RoleButton, batch.Target.ServiceName)
	activeRow := productionAlignmentRect(t, tester, row)
	if !shown || activeRow.H != ordinaryRow.Bounds.H {
		t.Fatalf("an active row with an ordinary phase must match the all-services row height: active=%+v all=%+v", activeRow, ordinaryRow.Bounds)
	}
	if status, shown := tester.Find("进行中"); shown && activeRow.Contains(ui.Point{X: status.X + status.W/2, Y: status.Y + status.H/2}) {
		t.Fatal("the ordinary active row repeats the ongoing status as a subtitle")
	}
	captureProductionSummary(t, tester, "active-service-compact-row")
	tester.Advance(500 * time.Millisecond)
	if !productionExactText(tester, row) || productionExactText(tester, productionOldReleaseLabel) {
		t.Fatal("the batch must remain visible without the age marker before 12 hours")
	}
	tester.Advance(time.Second)
	if !productionExactText(tester, row) || !productionExactText(tester, "发布中 · 1") || !productionExactText(tester, productionOldReleaseLabel) {
		t.Fatal("the active sidebar must retain and mark the batch after 12 hours")
	}
	if s.productionView() != v || v.BatchID != batch.ID || !productionExactText(tester, batch.ReleaseBranch) || !productionExactText(tester, "结束批次") {
		t.Fatal("marking the row must leave the batch open and actionable")
	}
	select {
	case call := <-backend.calls:
		t.Fatalf("marking an old batch unexpectedly dispatched %+v", call)
	default:
	}
}
