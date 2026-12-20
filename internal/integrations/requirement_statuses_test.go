package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/domain"
)

func requirementStatusFixtureResponse(root, mode, project, requested string) any {
	if mode == "switch-on-status" {
		_ = os.WriteFile(filepath.Join(root, "account"), []byte("account-b"), 0600)
	}
	results, failures := []any{}, []any{}
	for _, id := range strings.Split(requested, ",") {
		if project == "project-b" {
			results = append(results, requirementStatusFixtureItem(id, "已验收"))
			continue
		}
		switch id {
		case "124":
			failures = append(failures, map[string]any{"work_item_id": json.Number(id), "message": "没有权限"})
		case "125":
			// The batch may omit an item the server cannot return.
		case "126":
			results = append(results, requirementStatusFixtureItem(id, "测试中"), requirementStatusFixtureItem(id, "待验收"))
		case "127":
			results = append(results, requirementStatusFixtureItem(id, true))
		default:
			results = append(results, requirementStatusFixtureItem(id, "待验收"))
		}
	}
	return map[string]any{"results": results, "errors": failures}
}

func requirementStatusFixtureItem(id string, status any) map[string]any {
	return map[string]any{
		"work_item_id": json.Number(id),
		"data": map[string]any{"work_item_attribute": map[string]any{
			"name": "要求保留的标题", "work_item_status": map[string]any{"name": status},
		}},
	}
}

func TestRequirementStatusesReadOnlyStatusInProjectBatches(t *testing.T) {
	f := newRequirementReadFixture(t)
	f.config.MeegleProjects = append(f.config.MeegleProjects, domain.MeegleProjectConfig{ProjectKey: "project-b", SimpleName: "space-b"})
	if err := f.service.config.Save(f.config); err != nil {
		t.Fatal(err)
	}
	before := len(f.calls(t))

	const sameWorkItem = "https://project.feishu.cn/space/6785bc520a0621258bcf0583/detail/000123?from=task"
	const otherProject = "https://project.feishu.cn/space-b/userstory/detail/123"
	const badProject = "https://project.feishu.cn/missing/userstory/detail/123"
	urls := []string{f.item.URL, f.item.URL, sameWorkItem, otherProject, badProject}
	for id := 124; id < 174; id++ {
		urls = append(urls, fmt.Sprintf("https://project.feishu.cn/space/userstory/detail/%d", id))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	value, err := f.service.Execute(ctx, "requirements.statuses", map[string]any{"urls": urls, "expectedIdentity": f.token})
	result, ok := value.(RequirementStatusesReadResult)
	if err != nil || !ok || len(result.Items) != len(urls)-1 {
		t.Fatalf("result=%+v, err=%v", value, err)
	}
	for _, check := range []struct {
		index  int
		status string
	}{
		{0, "待验收"}, {1, "待验收"}, {2, "已验收"}, {3, ""},
		{4, ""}, {5, ""}, {6, ""}, {7, ""}, {8, "待验收"}, {53, "待验收"},
	} {
		item := result.Items[check.index]
		wantURL := urls[0]
		if check.index > 0 {
			wantURL = urls[check.index+1]
		}
		if item.Status != check.status || item.URL != wantURL || (item.Error == "") != (check.status != "") || (item.FetchedAt > 0) != (check.status != "") {
			t.Errorf("status row %d = %+v", check.index, item)
		}
	}
	if result.Items[0].FetchedAt != result.Items[1].FetchedAt || result.Items[4].Error != "没有权限" {
		t.Fatalf("result did not fan back or retain the item error: %+v", result)
	}

	calls := f.calls(t)[before:]
	var batches []string
	for _, call := range calls {
		switch {
		case strings.HasPrefix(call, "workitem +batch-get "):
			batches = append(batches, call)
		case strings.HasPrefix(call, "config profile "), strings.HasPrefix(call, "auth status "), strings.HasPrefix(call, "user me "):
		default:
			t.Fatalf("unrelated CLI command was executed: %s", call)
		}
	}
	ids := make([]string, 0, requirementStatusBatchSize)
	for id := 123; id < 173; id++ {
		ids = append(ids, fmt.Sprint(id))
	}
	want := []string{
		"workitem +batch-get --project-key project-a --work-item-ids " + strings.Join(ids, ",") + " --fields work_item_status --format json",
		"workitem +batch-get --project-key project-a --work-item-ids 173 --fields work_item_status --format json",
		"workitem +batch-get --project-key project-b --work-item-ids 123 --fields work_item_status --format json",
	}
	if !slices.Equal(batches, want) {
		t.Fatalf("batches=%v, want %v", batches, want)
	}
}

func TestRequirementStatusesSurviveRestartWithoutReplacingDetails(t *testing.T) {
	f := newRequirementReadFixture(t)
	ctx := t.Context()
	first, err := f.service.Execute(ctx, "requirements.metadata", f.payload())
	if err != nil {
		t.Fatal(err)
	}
	before := first.(RequirementMetadataReadResult)
	if before.Status == nil || *before.Status != "In Progress" {
		t.Fatalf("missing initial status: %+v", before)
	}
	if _, err = f.service.Execute(ctx, "requirements.statuses", map[string]any{
		"urls": []string{f.item.URL}, "expectedIdentity": f.token,
	}); err != nil {
		t.Fatal(err)
	}
	restarted := NewService(f.service.paths, f.service.config, nil)
	value, err := restarted.Execute(ctx, "requirements.metadata", f.payload())
	if err != nil {
		t.Fatal(err)
	}
	got := value.(RequirementMetadataReadResult)
	if got.Status == nil || *got.Status != "待验收" || got.WorkItem == nil || got.WorkItem.Status == nil || *got.WorkItem.Status != "待验收" {
		t.Fatalf("restarted with old status: %+v", got)
	}
	if got.Title == nil || *got.Title != "Fixture requirement" || got.FetchedAt != before.FetchedAt {
		t.Fatalf("a status-only refresh replaced or re-dated the details: %+v", got)
	}
	// The Sprint list was read between the old details and the new status.
	// Its own title and owners must remain authoritative.
	item := f.item
	item.Title, item.Status = "更新后的标题", refreshString("开发中")
	list := restarted.overlayRequirementList(f.raw, participatedResult{Items: []domain.ParticipatedWorkItem{item}, FetchedAt: before.FetchedAt + 1})
	if list.Items[0].Title != item.Title || valuePointer(list.Items[0].Status) != "待验收" {
		t.Fatalf("status and detail timestamps were conflated: %+v", list.Items[0])
	}
}

func TestRequirementStatusCacheOnlyRestoresPartialBatchWithoutFetching(t *testing.T) {
	f := newRequirementReadFixture(t)
	ctx := t.Context()
	const denied = "https://project.feishu.cn/space/userstory/detail/124"
	payload := f.payload()
	payload["url"] = denied
	if _, err := f.service.Execute(ctx, "requirements.metadata", payload); err != nil {
		t.Fatal(err)
	}
	batch := map[string]any{"urls": []string{f.item.URL, denied}, "expectedIdentity": f.token}
	if _, err := f.service.Execute(ctx, "requirements.statuses", batch); err != nil {
		t.Fatal(err)
	}
	restarted := NewService(f.service.paths, f.service.config, nil)
	batch["cacheOnly"] = true
	atRestart := len(f.calls(t))
	unconfirmed, err := restarted.Execute(ctx, "requirements.statuses", batch)
	if err != nil || unconfirmed.(RequirementStatusesReadResult).Items[0].Status != "" || len(f.calls(t)) != atRestart {
		t.Fatalf("cache-only read probed the CLI or exposed an unconfirmed account: %v", err)
	}
	if _, _, err := restarted.RequirementIdentity(ctx, f.config); err != nil {
		t.Fatal(err)
	}
	before := len(f.calls(t))
	raw, err := restarted.Execute(ctx, "requirements.statuses", batch)
	if err != nil {
		t.Fatal(err)
	}
	rows := raw.(RequirementStatusesReadResult).Items
	if len(rows) != 2 || rows[0].Status != "待验收" || rows[1].Status != "In Progress" || rows[0].FetchedAt <= 0 || rows[1].FetchedAt <= 0 {
		t.Fatalf("expected status-only success and retained old metadata: %+v", rows)
	}
	if calls := f.calls(t)[before:]; len(calls) != 0 {
		t.Fatalf("cache hit invoked CLI: %v", calls)
	}
	value, err := restarted.Execute(ctx, "requirements.metadata", f.payload())
	if err != nil {
		t.Fatal(err)
	}
	got := value.(RequirementMetadataReadResult)
	if got.Title == nil || *got.Title != "Fixture requirement" {
		t.Fatal("the status-only cache prevented loading full details")
	}
}

func TestRequirementStatusesDiscardsResultsAfterMeegleAccountChanges(t *testing.T) {
	f := newRequirementReadFixture(t)
	if err := os.WriteFile(filepath.Join(f.root, "mode"), []byte("switch-on-status"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	value, err := f.service.Execute(ctx, "requirements.statuses", map[string]any{"urls": []string{f.item.URL}, "expectedIdentity": f.token})
	var changed *RequirementIdentityChangedError
	if !errors.As(err, &changed) || changed.State != requirementIdentityAuthenticated || changed.Identity == f.token {
		t.Fatalf("identity changed mid-batch: value=%+v, err=%v", value, err)
	}
	if result, ok := value.(RequirementStatusesReadResult); ok && len(result.Items) != 0 {
		t.Fatalf("data from a stale account escaped the batch: %+v", result)
	}
	if saved, _, err := f.service.readRequirementMetadataCache(requirementCacheKey("metadata", f.raw, f.item)); err != nil || saved != nil {
		t.Fatalf("account change persisted a result: %+v %v", saved, err)
	}
}

func TestRequirementStatusSurvivesMissingMetadataAndLateBatch(t *testing.T) {
	f := newRequirementReadFixture(t)
	const status = "待验收"
	row := RequirementStatusReadItem{Status: status, FetchedAt: 200}
	if err := f.service.saveRequirementStatus(f.raw, f.item, &row); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, "mode"), []byte("empty-workitem-body"), 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := f.service.Execute(t.Context(), "requirements.metadata", f.payload())
	if err != nil {
		t.Fatal(err)
	}
	got := raw.(RequirementMetadataReadResult)
	if valuePointer(got.Status) != status || got.StatusFetchedAt != 200 || got.FetchedAt <= 200 || got.WorkItem == nil || valuePointer(got.WorkItem.Status) != status {
		t.Fatalf("incomplete detail read cleared or re-dated the last status: %+v", got)
	}
	late := RequirementStatusReadItem{Status: "开发中", FetchedAt: 100}
	if err := f.service.saveRequirementStatus(f.raw, f.item, &late); err != nil {
		t.Fatal(err)
	}
	saved, _, err := f.service.readRequirementMetadataCache(requirementCacheKey("metadata", f.raw, f.item))
	if err != nil || saved == nil || valuePointer(saved.Data.Status) != status || late.Status != status || late.FetchedAt != 200 {
		t.Fatalf("late result undid the latest status: %+v %v", late, err)
	}
}

func TestRequirementStatusReportsCacheFailureWithoutOverwritingInvalidData(t *testing.T) {
	f := newRequirementReadFixture(t)
	key := requirementCacheKey("metadata", f.raw, f.item)
	path := filepath.Join(f.service.paths.Cache, "requirement-metadata", requirementCacheDigest(key)+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const corrupt = "{broken"
	if err := os.WriteFile(path, []byte(corrupt), 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := f.service.Execute(t.Context(), "requirements.statuses", map[string]any{"urls": []string{f.item.URL}, "expectedIdentity": f.token})
	if err != nil {
		t.Fatal(err)
	}
	row := raw.(RequirementStatusesReadResult).Items[0]
	data, err := os.ReadFile(path)
	if err != nil || string(data) != corrupt || row.CacheError == "" || row.Status != "待验收" {
		t.Fatalf("expected transient result with a cache warning, got %+v, read error %v", row, err)
	}
}
