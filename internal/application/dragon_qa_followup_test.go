package application

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"silverwing-go/internal/dragon"
)

func addDragonQATestService(t *testing.T, a *App, task DragonQATask, service DragonQAService) {
	t.Helper()
	m, err := a.Manifests.Load(task.TaskPath)
	if err != nil {
		t.Fatal(err)
	}
	workspace := m.Services[0]
	workspace.GroupServiceID, workspace.ServiceName = service.ID, service.Name
	m.Services = append(m.Services, workspace)
	if err := a.Manifests.Save(task.TaskPath, m); err != nil {
		t.Fatal(err)
	}
}

func TestDragonQAListsUnmappedAndDeduplicatesCanonicalApplications(t *testing.T) {
	a, request, cli, _ := dragonQAFixture(t)
	unmapped := DragonQAService{ID: "feign", Name: "feign-client"}
	duplicate := DragonQAService{ID: "duplicate", Name: "bp-api-service"}
	addDragonQATestService(t, a, request.DragonQATask, unmapped)
	addDragonQATestService(t, a, request.DragonQATask, duplicate)
	state, err := a.DragonQAStatus(t.Context(), request.DragonQATask)
	if err != nil || len(state.Options) != 4 || state.Options[2].Unavailable == "" || state.Options[2].AppID != "" ||
		state.Options[3].Unavailable == "" || state.Options[3].AppID != state.Options[0].AppID {
		t.Fatalf("options=%+v err=%v", state.Options, err)
	}
	request.Services = append(slices.Clone(request.Services), duplicate, unmapped)
	if _, err := a.SubmitDragonQA(t.Context(), request); err == nil || cli.accountReads != 0 {
		t.Fatalf("unmapped service reached platform admission: %v", err)
	}
	request.Services = request.Services[:len(request.Services)-1]
	approval := dragonQATestApproval()
	cli.create = func(_, _ string, names []string) (dragon.Approval, error) {
		if !slices.Equal(names, []string{"api-service", "operation-app"}) {
			t.Fatalf("submitted aliases=%v", names)
		}
		return approval, nil
	}
	state, err = a.SubmitDragonQA(t.Context(), request)
	if err != nil || state.ApprovalID != approval.ID || !slices.Equal(state.Services, request.Services[:2]) {
		t.Fatalf("duplicate application was persisted as a second service: %+v, %v", state, err)
	}
}

func TestDragonQASupplementPreservesReceiptAndNeverReplaysAnUncertainAttempt(t *testing.T) {
	a, request, cli, _ := dragonQAFixture(t)
	ctx := t.Context()
	first := dragonQATestApproval()
	calls := 0
	cli.create = func(_, _ string, _ []string) (dragon.Approval, error) {
		calls++
		return first, nil
	}
	if state, err := a.SubmitDragonQA(ctx, request); err != nil || state.ApprovalID != first.ID {
		t.Fatalf("initial receipt not saved: %+v, %v", state, err)
	}
	newService := DragonQAService{ID: "new", Name: "fp-android-transit-service"}
	covered := DragonQAService{ID: "alias", Name: "bp-api"}
	addDragonQATestService(t, a, request.DragonQATask, newService)
	addDragonQATestService(t, a, request.DragonQATask, covered)
	first.Status, first.Handlers = "测试审批", []string{"验收同事"}
	cli.approvals = map[string]dragon.Approval{first.ID: first}
	state, err := a.RefreshDragonQAApproval(ctx, request.DragonQATask, first.ID)
	if err != nil || state.ApprovalStatus != first.Status || state.ApprovalCheckedAt.IsZero() ||
		!reflect.DeepEqual(state.ApprovalHandlers, first.Handlers) || len(state.Supplement) != 1 || state.Supplement[0].Service != newService ||
		len(state.Reapply) != 0 || calls != 1 {
		t.Fatalf("incorrect approval refresh or supplement scope: %+v, error=%v calls=%d", state, err, calls)
	}
	request.Followup, request.AfterApproval = DragonQASupplement, first.ID
	request.Services = []DragonQAService{covered}
	if _, err := a.SubmitDragonQA(ctx, request); err == nil || calls != 1 {
		t.Fatalf("already submitted application accepted as addition: %v", err)
	}
	request.Services = []DragonQAService{newService}
	cli.account = "changed-account"
	if _, err := a.SubmitDragonQA(ctx, request); err == nil || calls != 1 {
		t.Fatalf("follow-up under a different account: %v", err)
	}
	cli.account = "dragon-account"
	second := first
	second.ID, second.URL, second.Apps = "241", "https://dragon.snowballtech.com/#/workorder/detail/241", []string{"ats"}
	cli.create = func(_, _ string, names []string) (dragon.Approval, error) {
		calls++
		if !slices.Equal(names, []string{newService.Name}) {
			t.Fatalf("incorrect supplement services: %v", names)
		}
		return dragon.Approval{}, &dragon.CreateError{PossiblyCreated: true, ApprovalID: second.ID, Err: context.DeadlineExceeded}
	}
	state, err = a.SubmitDragonQA(ctx, request)
	if err != nil || state.Phase != DragonQAUnknown || state.ApprovalID != second.ID || len(state.Previous) != 1 || state.Previous[0].ID != first.ID {
		t.Fatalf("uncertain follow-up lost the original receipt: %+v, %v", state, err)
	}
	if _, err := a.SubmitDragonQA(ctx, request); err == nil || calls != 2 {
		t.Fatalf("uncertain follow-up was replayed: %v, calls=%d", err, calls)
	}
	cli.approvals[second.ID] = second
	state, err = a.RecheckDragonQA(ctx, request.DragonQATask, "")
	if err != nil || state.Phase != DragonQAApproved || state.ApprovalID != second.ID || len(state.Previous) != 1 ||
		state.Previous[0].URL != first.URL || len(state.Supplement) != 0 || calls != 2 {
		t.Fatalf("incorrect recovered supplement: %+v, %v", state, err)
	}
}

func TestDragonQAReapplyRequiresFreshDenialAndKeepsTheRejectedReceipt(t *testing.T) {
	a, request, cli, comments := dragonQAFixture(t)
	ctx := t.Context()
	first := dragonQATestApproval()
	calls := 0
	cli.create = func(_, _ string, _ []string) (dragon.Approval, error) {
		calls++
		return first, nil
	}
	if _, err := a.SubmitDragonQA(ctx, request); err != nil {
		t.Fatal(err)
	}
	first.Denied, first.Status = true, "已拒绝"
	cli.approvals = map[string]dragon.Approval{first.ID: first}
	state, err := a.RefreshDragonQAApproval(ctx, request.DragonQATask, first.ID)
	if err != nil || len(state.Reapply) != len(request.Services) {
		t.Fatalf("verified denial unavailable: %+v, %v", state, err)
	}
	request.Followup, request.AfterApproval = DragonQAReapply, first.ID
	first.Denied = false // A status label cannot independently authorize a second write.
	cli.approvals[first.ID] = first
	if _, err := a.SubmitDragonQA(ctx, request); err == nil || !strings.Contains(err.Error(), "尚未确认") || calls != 1 {
		t.Fatalf("stale denial allowed reapply: %v, calls=%d", err, calls)
	}
	first.Denied = true
	cli.approvals[first.ID] = first
	cli.create = func(_, _ string, _ []string) (dragon.Approval, error) {
		calls++
		return dragon.Approval{}, &dragon.CreateError{Err: errors.New("request rejected before creation")}
	}
	if state, err = a.SubmitDragonQA(ctx, request); err == nil || state.Phase != DragonQAApproved || state.ApprovalID != first.ID {
		t.Fatalf("definite failure replaced existing approval: %+v, %v", state, err)
	}
	second := first
	second.Denied, second.Status, second.ID = false, "测试审批", "411"
	second.URL = "https://dragon.snowballtech.com/#/workorder/detail/411"
	cli.create = func(_, _ string, _ []string) (dragon.Approval, error) {
		calls++
		return second, nil
	}
	state, err = a.SubmitDragonQA(ctx, request)
	if err != nil || state.ApprovalID != second.ID || len(state.Previous) != 1 || state.Previous[0].Status != "已拒绝" ||
		state.Previous[0].ID != first.ID || calls != 3 || comments.sent != 0 {
		t.Fatalf("incorrect follow-up history: %+v, %v, creates=%d comments=%d", state, err, calls, comments.sent)
	}
	if _, err := a.SubmitDragonQA(ctx, request); err == nil || calls != 3 {
		t.Fatalf("stale receipt created a duplicate submission: %v, creates=%d", err, calls)
	}
	if loaded, err := a.DragonQAStatus(ctx, request.DragonQATask); err != nil || loaded.ApprovalID != second.ID || len(loaded.Previous) != 1 {
		t.Fatalf("follow-up receipt was not readable after reload: %+v, %v", loaded, err)
	}
}

func TestDragonQARefreshRejectsAChangedApplicationScope(t *testing.T) {
	a, request, cli, _ := dragonQAFixture(t)
	initial := dragonQATestApproval()
	cli.create = func(_, _ string, _ []string) (dragon.Approval, error) { return initial, nil }
	if _, err := a.SubmitDragonQA(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	conflicting := initial
	conflicting.Apps, conflicting.Status, conflicting.Denied = []string{"ats", "app"}, "已拒绝", true
	cli.approvals = map[string]dragon.Approval{initial.ID: conflicting}
	state, err := a.RefreshDragonQAApproval(t.Context(), request.DragonQATask, initial.ID)
	if err == nil || state.ApprovalID != initial.ID || state.ApprovalStatus != "" || len(state.Reapply) != 0 {
		t.Fatalf("mismatched upstream approval altered the saved receipt: %+v, %v", state, err)
	}
}

func TestDragonQAHistoricalReapplyAfterRetriedSubset(t *testing.T) {
	a, request, cli, _ := dragonQAFixture(t)
	ctx := t.Context()
	first := dragonQATestApproval()
	retryA, retryB := first, first
	retryA.ID, retryA.URL, retryA.Apps = "412", "https://dragon.snowballtech.com/#/workorder/detail/412", []string{"api"}
	retryB.ID, retryB.URL, retryB.Apps = "413", "https://dragon.snowballtech.com/#/workorder/detail/413", []string{"app"}
	var writes [][]string
	cli.create = func(_, _ string, names []string) (dragon.Approval, error) {
		writes = append(writes, slices.Clone(names))
		return []dragon.Approval{first, retryA, retryB}[len(writes)-1], nil
	}
	if _, err := a.SubmitDragonQA(ctx, request); err != nil {
		t.Fatal(err)
	}
	first.Denied, first.Status = true, "已拒绝"
	cli.approvals = map[string]dragon.Approval{first.ID: first}
	serviceA, serviceB := request.Services[0], request.Services[1]
	request.Followup, request.AfterApproval = DragonQAReapply, first.ID
	request.Services = []DragonQAService{serviceA}
	state, err := a.SubmitDragonQA(ctx, request)
	if err != nil || state.ApprovalID != retryA.ID || len(state.Previous) != 1 ||
		len(state.Previous[0].Reapply) != 1 || state.Previous[0].Reapply[0].Service != serviceB {
		t.Fatalf("reapplying one app hid another rejected app: %+v, %v", state, err)
	}
	request.OriginApproval = first.ID
	request.Services = []DragonQAService{serviceB}
	if _, err := a.SubmitDragonQA(ctx, request); err == nil || len(writes) != 2 {
		t.Fatalf("stale head was accepted: %v, writes=%v", err, writes)
	}
	request.AfterApproval = retryA.ID
	request.Services = []DragonQAService{serviceA, serviceB}
	if _, err := a.SubmitDragonQA(ctx, request); err == nil || len(writes) != 2 {
		t.Fatalf("covered application was resubmitted: %v, writes=%v", err, writes)
	}
	request.Services = []DragonQAService{serviceB}
	stale := first
	stale.Denied = false
	cli.approvals[first.ID] = stale
	if _, err := a.SubmitDragonQA(ctx, request); err == nil || len(writes) != 2 {
		t.Fatalf("historical reapply trusted stale denial: %v, writes=%v", err, writes)
	}
	cli.approvals[first.ID] = first
	state, err = a.SubmitDragonQA(ctx, request)
	if err != nil || state.ApprovalID != retryB.ID || len(state.Previous) != 2 ||
		state.Previous[0].ID != first.ID || state.Previous[1].ID != retryA.ID || len(state.Previous[0].Reapply) != 0 ||
		!reflect.DeepEqual(writes, [][]string{{serviceA.Name, serviceB.Name}, {serviceA.Name}, {serviceB.Name}}) {
		t.Fatalf("historical reapply lost history or accepted an incorrect scope: %+v, %v, writes=%v", state, err, writes)
	}
}

func TestDragonQARefreshHistoricalDenialAfterSupplement(t *testing.T) {
	a, request, cli, _ := dragonQAFixture(t)
	ctx := t.Context()
	first := dragonQATestApproval()
	first.Apps = []string{"api"}
	serviceA := request.Services[0]
	request.Services = []DragonQAService{serviceA}
	cli.create = func(_, _ string, _ []string) (dragon.Approval, error) { return first, nil }
	if _, err := a.SubmitDragonQA(ctx, request); err != nil {
		t.Fatal(err)
	}
	serviceB := DragonQAService{ID: "ats", Name: "fp-android-transit-service"}
	addDragonQATestService(t, a, request.DragonQATask, serviceB)
	supplement := first
	supplement.ID, supplement.URL, supplement.Apps = "423", "https://dragon.snowballtech.com/#/workorder/detail/423", []string{"ats"}
	cli.approvals = map[string]dragon.Approval{first.ID: first}
	cli.create = func(_, _ string, _ []string) (dragon.Approval, error) { return supplement, nil }
	request.Followup, request.AfterApproval = DragonQASupplement, first.ID
	request.Services = []DragonQAService{serviceB}
	if state, err := a.SubmitDragonQA(ctx, request); err != nil || state.ApprovalID != supplement.ID {
		t.Fatalf("supplement failed: %+v, %v", state, err)
	}
	first.Denied, first.Status, first.Handlers = true, "已拒绝", []string{"青龙审核人"}
	cli.approvals[first.ID] = first
	state, err := a.RefreshDragonQAApproval(ctx, request.DragonQATask, first.ID)
	if err != nil || state.ApprovalID != supplement.ID || state.ApprovalStatus != "" || len(state.Previous) != 1 {
		t.Fatalf("historical refresh changed latest receipt: %+v, %v", state, err)
	}
	prior := state.Previous[0]
	if prior.ID != first.ID || prior.Status != first.Status || !slices.Equal(prior.Handlers, first.Handlers) ||
		prior.CheckedAt.IsZero() || len(prior.Reapply) != 1 || prior.Reapply[0].Service != serviceA {
		t.Fatalf("historical denial or application scope missing: %+v", prior)
	}
	request.Followup, request.AfterApproval, request.OriginApproval = DragonQAReapply, supplement.ID, first.ID
	request.Services = []DragonQAService{serviceA}
	calls := 0
	cli.create = func(_, _ string, names []string) (dragon.Approval, error) {
		calls++
		if !slices.Equal(names, []string{serviceA.Name}) {
			t.Fatalf("unexpected historical application scope: %v", names)
		}
		return dragon.Approval{}, &dragon.CreateError{PossiblyCreated: true, ApprovalID: "424", Err: context.DeadlineExceeded}
	}
	cli.account = "other-account"
	if _, err := a.SubmitDragonQA(ctx, request); err == nil || calls != 0 {
		t.Fatalf("historical approval was retried under another account: %v", err)
	}
	cli.account = "dragon-account"
	state, err = a.SubmitDragonQA(ctx, request)
	if err != nil || state.Phase != DragonQAUnknown || len(state.Previous) != 2 || len(state.Previous[0].Reapply) != 0 {
		t.Fatalf("uncertain historical retry lost its guard or history: %+v, %v", state, err)
	}
	if _, err := a.SubmitDragonQA(ctx, request); err == nil || calls != 1 {
		t.Fatalf("uncertain historical retry was replayed: %v, writes=%d", err, calls)
	}
	state, err = a.RefreshDragonQAApproval(ctx, request.DragonQATask, first.ID)
	if err != nil || state.Phase != DragonQAUnknown || state.ApprovalID != "424" || len(state.Previous) != 2 {
		t.Fatalf("refreshing historical approval removed the newest hold: %+v, %v", state, err)
	}
}
