package application

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/dragon"
	"silverwing-go/internal/snowball/dragonapi"
	"silverwing-go/internal/snowball/genbuapi"
	"silverwing-go/internal/storage"
)

type externalUATDeliveryFixture struct {
	tag            genbuapi.TagStatus
	group          genbuapi.UATPodOperationResult
	pods           genbuapi.PodSnapshot
	readinessReads int
}

func (f *externalUATDeliveryFixture) QueryTag(context.Context, genbuapi.QueryTagRequest) (genbuapi.TagStatus, error) {
	return f.tag, nil
}

func (f *externalUATDeliveryFixture) PreviewUATPodOperation(context.Context, genbuapi.UATPodOperationRequest) (genbuapi.UATPodOperationResult, error) {
	f.readinessReads++
	return f.group, nil
}

func (f *externalUATDeliveryFixture) QueryServicePods(context.Context, genbuapi.ServicePodsRequest) (genbuapi.PodSnapshot, error) {
	f.readinessReads++
	return f.pods, nil
}

func TestExternalUATDeliveryObservesExactTagAndReadyGroup(t *testing.T) {
	target := externalUATDeliveryTarget{Tag: "1.2.3.beta-1", GenbuService: "fp-android-transit-service", OperationCreated: "2026-12-14T12:00:00Z"}
	f := &externalUATDeliveryFixture{
		tag: genbuapi.TagStatus{
			Service: target.GenbuService, AppID: "app-id", VersionID: 987, VersionName: target.Tag, Tag: target.Tag,
			BuildStatus: genbuapi.PipelineSuccess, UATStatus: genbuapi.PipelineBuilding,
			UATStep: &genbuapi.PipelineStep{Step: genbuapi.UATStepNumber, StepName: "UAT", CreatedTime: "2026-12-14 20:01:00"},
		},
		group: genbuapi.UATPodOperationResult{
			Action: "release", Status: "preview", Service: target.GenbuService, AppID: "app-id", GroupID: 43,
			Environment: "UAT", Namespace: "namespace", Group: "group", Tag: target.Tag, PodCount: 1,
		},
		pods: genbuapi.PodSnapshot{Service: target.GenbuService, Environment: "UAT", Pods: []genbuapi.Pod{{
			Name: "pod", Namespace: "namespace", GroupName: "group", GroupID: 43, AppVersion: target.Tag, Ready: true, Phase: "Running",
		}}},
	}
	ctx := t.Context()
	got, err := readExternalUATDelivery(ctx, f, target, false)
	if err != nil || len(got) != 1 || f.readinessReads != 0 || !strings.Contains(got[0].Text, "流水线执行中") ||
		strings.Contains(got[0].Text, "已提交") || strings.Contains(got[0].Text, "就绪") {
		t.Fatalf("in-flight evidence: %+v %v, readiness reads %d", got, err, f.readinessReads)
	}
	if _, err := readExternalUATDelivery(ctx, f, target, true); err == nil || f.readinessReads != 0 {
		t.Fatal("in-flight pipeline accepted as ready")
	}
	f.tag.UATStatus = genbuapi.PipelineSuccess
	ready, err := readExternalUATDelivery(ctx, f, target, true)
	if err != nil || len(ready) != 2 || !strings.Contains(ready[1].Text, "1/1 个目标 Pod 已就绪") ||
		ready[1].RequestID == got[0].RequestID || f.readinessReads != 2 {
		t.Fatalf("ready evidence: %+v %v", ready, err)
	}
	repeated, err := readExternalUATDelivery(ctx, f, target, true)
	if err != nil || len(repeated) != 2 || repeated[1] != ready[1] {
		t.Fatalf("ready evidence replay: %+v %v", repeated, err)
	}
	f.pods.Incomplete = true
	if _, err := readExternalUATDelivery(ctx, f, target, true); err == nil {
		t.Fatal("incomplete Pod coverage accepted")
	}
	f.pods.Incomplete = false
	f.pods.Pods[0].GroupID = 44
	if _, err := readExternalUATDelivery(ctx, f, target, true); err == nil {
		t.Fatal("Pods from a different group with the same display name accepted")
	}
	f.pods.Pods[0].GroupID = 43
	f.pods.Pods[0].AppVersion = "older-tag"
	if _, err := readExternalUATDelivery(ctx, f, target, true); err == nil {
		t.Fatal("Pods for another Tag accepted")
	}
	f.tag.UATStatus = genbuapi.PipelineInitial
	if _, err := readExternalUATDelivery(ctx, f, target, false); err == nil {
		t.Fatal("initial pipeline accepted as release evidence")
	}
	f.tag.UATStatus = genbuapi.PipelineSuccess
	f.tag.UATStep.CreatedTime = "2026-12-13T00:00:00Z"
	if _, err := readExternalUATDelivery(ctx, f, target, false); err == nil {
		t.Fatal("older pipeline accepted for a new Tag operation")
	}
}

func TestExternalDragonDeliveryBindsApprovalAndKeepsVerifiedHistory(t *testing.T) {
	a, m, path := deliveryTask(t)
	m.Services[0].ServiceName = "Alipay-Applet"
	if err := a.Manifests.Save(path, m); err != nil {
		t.Fatal(err)
	}
	a.optionalCLIRequire = func(context.Context, string) error { return nil }
	const id = "453"
	client := &dragonQATestClient{
		account: "test-account",
		create: func(string, string, []string) (dragon.Approval, error) {
			t.Fatal("registering a delivery attempted to create an approval")
			return dragon.Approval{}, nil
		},
		approvals: map[string]dragon.Approval{},
	}
	a.dragonQAClient = client
	approval := dragon.Approval{
		Summary: dragon.Summary{ID: id, CreatedAt: "2026-12-14T10:00:00Z", Status: "审批中"},
		URL:     dragonapi.DefaultDragonURL + "/#/workorder/detail/" + id,
		Meego:   "123", Apps: []string{"Alipay-Applet"},
		Remark: "Must not be copied",
	}
	client.approvals[id] = approval
	request := TaskDeliveryRequest{Location: TaskLocation{TaskID: m.TaskDirectoryName}, DragonApproval: id}
	if _, err := a.RecordTaskDelivery(t.Context(), request); err == nil {
		t.Fatal("approval outside the current account accepted")
	}
	client.rows = []dragon.Summary{approval.Summary}
	wrong := approval
	wrong.Meego = "124"
	client.approvals[id] = wrong
	if _, err := a.RecordTaskDelivery(t.Context(), request); err == nil {
		t.Fatal("approval for a different requirement accepted")
	}
	wrong = approval
	wrong.Apps = []string{"mobile-gateway"}
	client.approvals[id] = wrong
	if _, err := a.RecordTaskDelivery(t.Context(), request); err == nil {
		t.Fatal("approval for an unrelated app accepted")
	}
	if got := deliveryFacts(t, a, m); len(got) != 0 {
		t.Fatalf("invalid evidence was written: %+v", got)
	}
	client.approvals[id] = approval
	first, err := a.RecordTaskDelivery(t.Context(), request)
	if err != nil || first.Recorded == nil || first.Recorded.Source != "青龙审批状态" || first.Duplicate {
		t.Fatalf("first receipt: %+v %v", first, err)
	}
	repeat, err := a.RecordTaskDelivery(t.Context(), request)
	if err != nil || repeat.Recorded == nil || repeat.Recorded.ID != first.Recorded.ID || !repeat.Duplicate {
		t.Fatalf("duplicate receipt: %+v %v", repeat, err)
	}
	approval.Status = "已拒绝"
	client.approvals[id] = approval
	if _, err := a.RecordTaskDelivery(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	facts := deliveryFacts(t, a, m)
	if len(facts) != 3 {
		t.Fatalf("want one submission and two observed states: %+v", facts)
	}
	for _, fact := range facts {
		if strings.Contains(fact.Text, "Must not be copied") || strings.Contains(fact.Text, client.account) {
			t.Fatalf("private platform metadata in progress: %+v", fact)
		}
	}
	approval.Status = "审批中"
	client.approvals[id] = approval
	for _, duplicate := range []bool{false, true} {
		got, err := a.RecordTaskDelivery(t.Context(), request)
		if err != nil || got.Recorded == nil || got.Duplicate != duplicate || got.Recorded.ID == first.Recorded.ID {
			t.Fatalf("approval returned to prior state: %+v %v", got, err)
		}
	}
	if facts := deliveryFacts(t, a, m); len(facts) != 4 || !strings.Contains(facts[3].Text, "审批中") {
		t.Fatalf("lost or repeated state transition: %+v", facts)
	}
}

func TestExternalDragonDeliveryRequiresUniqueTaskOrOriginalReceipt(t *testing.T) {
	a, m, path := deliveryTask(t)
	m.Services[0].ServiceName = "Alipay-Applet"
	if err := a.Manifests.Save(path, m); err != nil {
		t.Fatal(err)
	}
	other := m
	other.TaskDirectoryName, other.FolderName, other.FeatureBranch = "second", "Second", "feature/second"
	otherPath := filepath.Join(filepath.Dir(path), other.TaskDirectoryName)
	other.Services = slices.Clone(m.Services)
	other.Services[0].Branch, other.Services[0].WorktreePath = other.FeatureBranch, filepath.Join(otherPath, "api")
	if err := a.Manifests.Save(otherPath, other); err != nil {
		t.Fatal(err)
	}
	a.optionalCLIRequire = func(context.Context, string) error { return nil }
	const id = "453"
	approval := dragon.Approval{
		Summary: dragon.Summary{ID: id, CreatedAt: "2026-12-14T10:00:00Z", Status: "审批中"},
		URL:     dragonapi.DefaultDragonURL + "/#/workorder/detail/" + id,
		Meego:   "123", Apps: []string{"Alipay-Applet"},
	}
	client := &dragonQATestClient{account: "test-account", rows: []dragon.Summary{approval.Summary},
		approvals: map[string]dragon.Approval{id: approval}}
	a.dragonQAClient = client
	record := func(task string) error {
		_, err := a.RecordTaskDelivery(t.Context(), TaskDeliveryRequest{Location: TaskLocation{TaskID: task}, DragonApproval: id})
		return err
	}
	for _, task := range []string{m.TaskDirectoryName, other.TaskDirectoryName} {
		if err := record(task); err == nil || !strings.Contains(err.Error(), "多个任务") {
			t.Fatalf("ambiguous claim by %s: %v", task, err)
		}
	}
	if len(deliveryFacts(t, a, m))+len(deliveryFacts(t, a, other)) != 0 {
		t.Fatal("ambiguous receipt changed task progress")
	}
	store := a.dragonQAStore(DragonQATask{TaskID: m.TaskDirectoryName, TaskCreatedAt: m.CreatedAt, TaskPath: path})
	unlock, err := store.lock()
	if err != nil {
		t.Fatal(err)
	}
	err = store.save(dragonQARecord{
		DragonQAState: DragonQAState{TaskID: m.TaskDirectoryName, RequirementURL: m.RequirementLink,
			Phase: DragonQAApproved, ApprovalID: id, ApprovalURL: approval.URL},
		Account: client.account, RequirementID: "123", AttemptedAt: time.Now(),
	})
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := record(other.TaskDirectoryName); err == nil || !strings.Contains(err.Error(), "提测回执") {
		t.Fatalf("ignored original task receipt: %v", err)
	}
	if err := record(m.TaskDirectoryName); err != nil {
		t.Fatal(err)
	}
	if err := record(other.TaskDirectoryName); err == nil || !strings.Contains(err.Error(), "已关联其他任务") {
		t.Fatalf("reassigned pinned approval to another task: %v", err)
	}
	if len(deliveryFacts(t, a, m)) != 2 || len(deliveryFacts(t, a, other)) != 0 {
		t.Fatal("receipt was not kept by the originating task")
	}
}

func TestExternalDragonDeliveryUsesDetachedCurrentAndPriorReceipts(t *testing.T) {
	for _, scenario := range []struct {
		name, move, phase   string
		approvalCreatedAt   string
		prior, pinned, noID bool
	}{
		{name: "removed-manifest", move: "remove"},
		{name: "moved-prior", move: "move", prior: true, phase: DragonQAUnknown, noID: true},
		{name: "changed-requirement", move: "change"},
		{name: "conflicting-pin", move: "move", prior: true, pinned: true},
		{name: "pending-id", move: "remove", phase: DragonQAUnknown},
		{name: "pending-id-conflicting-pin", move: "change", phase: DragonQAUnknown, pinned: true},
		{name: "pending-without-id", move: "move", phase: DragonQAUnknown, noID: true},
		{name: "pending-without-id-shanghai-time", move: "move", phase: DragonQAUnknown, noID: true, approvalCreatedAt: "2026-12-14 18:00:00"},
		{name: "interrupted-without-id", move: "change", phase: DragonQASubmitting, noID: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			a, original, originalPath := deliveryTask(t)
			original.Services[0].ServiceName = "Alipay-Applet"
			if err := a.Manifests.Save(originalPath, original); err != nil {
				t.Fatal(err)
			}
			other := original
			other.TaskDirectoryName, other.FolderName, other.FeatureBranch = "existing", "Existing", "feature/existing"
			other.CreatedAt = "2026-10-18T10:00:00Z"
			otherPath := filepath.Join(filepath.Dir(originalPath), other.TaskDirectoryName)
			other.Services = slices.Clone(original.Services)
			other.Services[0].Branch, other.Services[0].WorktreePath = other.FeatureBranch, filepath.Join(otherPath, "api")
			if err := a.Manifests.Save(otherPath, other); err != nil {
				t.Fatal(err)
			}
			const id = "453"
			const account = "original-account"
			createdAt := scenario.approvalCreatedAt
			if createdAt == "" {
				createdAt = "2026-12-14T10:00:00Z"
			}
			approval := dragon.Approval{
				Summary: dragon.Summary{ID: id, CreatedAt: createdAt, Status: "审批中"},
				URL:     dragonapi.DefaultDragonURL + "/#/workorder/detail/" + id,
				Meego:   "123",
				Apps:    []string{"Alipay-Applet"},
				Remark:  "原任务提测",
			}
			client := &dragonQATestClient{account: account, rows: []dragon.Summary{approval.Summary},
				approvals: map[string]dragon.Approval{id: approval}}
			a.dragonQAClient = client
			a.optionalCLIRequire = func(context.Context, string) error { return nil }
			dragonTask := DragonQATask{TaskID: original.TaskDirectoryName, TaskCreatedAt: original.CreatedAt, TaskPath: originalPath}
			store := a.dragonQAStore(dragonTask)
			unlock, err := store.lock()
			if err != nil {
				t.Fatal(err)
			}
			// Importing only reads the saved receipt, even when a desktop
			// operation still holds the original task's approval store lock.
			defer func() {
				if unlock != nil {
					unlock()
				}
			}()
			receipt := dragonQARecord{
				DragonQAState: DragonQAState{TaskID: original.TaskDirectoryName, RequirementURL: original.RequirementLink,
					Phase: DragonQAApproved, ApprovalID: id, ApprovalURL: approval.URL,
					Services: []DragonQAService{{ID: original.Services[0].GroupServiceID, Name: original.Services[0].ServiceName}}},
				Account: account, RequirementID: "123", Remark: approval.Remark,
				AttemptedAt: time.Date(2026, time.December, 14, 9, 59, 0, 0, time.UTC),
			}
			head := receipt
			if scenario.prior {
				head.ApprovalID, head.ApprovalURL = "454", dragonapi.DefaultDragonURL+"/#/workorder/detail/454"
				head.Prior = []dragonQARecord{receipt}
			}
			if scenario.phase != "" {
				head.Phase, head.ApprovalURL = scenario.phase, ""
				if scenario.noID {
					head.ApprovalID = ""
				}
			}
			if err := store.save(head); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(filepath.Dir(store.path), "unrelated.json"), []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			moved := filepath.Join(a.Paths.Home, "moved-original")
			switch scenario.move {
			case "remove":
				if err := os.Remove(filepath.Join(originalPath, storage.TaskManifestFileName)); err != nil {
					t.Fatal(err)
				}
			case "move":
				if err := os.Rename(originalPath, moved); err != nil {
					t.Fatal(err)
				}
			case "change":
				changed := original
				changed.RequirementLink = "https://project.feishu.cn/demo/userstory/detail/124"
				if err := a.Manifests.Save(originalPath, changed); err != nil {
					t.Fatal(err)
				}
			}
			pinPath := filepath.Join(a.Paths.Home, "dragon-qa", "delivery", id+".owner")
			var priorPin string
			if scenario.pinned {
				link := domain.ParseFeishuWorkItemLink(other.RequirementLink)
				priorPin = deliveryID("青龙审批归属", other.TaskDirectoryName, other.CreatedAt, link.Space, link.Kind, link.WorkItemID)
				if err := os.MkdirAll(filepath.Dir(pinPath), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(pinPath, []byte(priorPin), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			register := func(taskID string) error {
				_, err := a.RecordTaskDelivery(t.Context(), TaskDeliveryRequest{Location: TaskLocation{TaskID: taskID}, DragonApproval: id})
				return err
			}
			pendingCurrent := scenario.phase != "" && !scenario.prior
			conflict := "其他任务的提测回执"
			if pendingCurrent && scenario.noID {
				conflict = "匹配本机待核实的提测记录"
			}
			if err := register(other.TaskDirectoryName); err == nil || !strings.Contains(err.Error(), conflict) {
				t.Fatalf("ignored original desktop receipt outside the current task list: %v", err)
			}
			if len(deliveryFacts(t, a, other)) != 0 {
				t.Fatal("wrong task imported the older desktop receipt")
			}
			data, err := os.ReadFile(pinPath)
			if scenario.pinned {
				if err != nil || string(data) != priorPin {
					t.Fatal("conflicting pin should remain available for inspection")
				}
				return
			}
			if !os.IsNotExist(err) {
				t.Fatalf("rejected import created a binding: %v", err)
			}
			if pendingCurrent && scenario.noID {
				unrelated := approval
				unrelated.ID, unrelated.Remark = "456", "另一条独立审批"
				unrelated.URL = dragonapi.DefaultDragonURL + "/#/workorder/detail/" + unrelated.ID
				client.rows = append(client.rows, unrelated.Summary)
				client.approvals[unrelated.ID] = unrelated
				_, err := a.RecordTaskDelivery(t.Context(), TaskDeliveryRequest{
					Location: TaskLocation{TaskID: other.TaskDirectoryName}, DragonApproval: unrelated.ID,
				})
				if err != nil || len(deliveryFacts(t, a, other)) != 2 {
					t.Fatalf("nonmatching external approval was blocked: %v", err)
				}
			}
			if scenario.move == "move" {
				if err := os.Rename(moved, originalPath); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.Manifests.Save(originalPath, original); err != nil {
				t.Fatal(err)
			}
			if !pendingCurrent || !scenario.noID {
				client.account = "different-account"
				if err := register(original.TaskDirectoryName); err == nil || !strings.Contains(err.Error(), "原提测回执的 Dragon 账号") {
					t.Fatalf("archive receipt bypassed its account check: %v", err)
				}
				if len(deliveryFacts(t, a, original)) != 0 {
					t.Fatal("unmatched account imported the receipt")
				}
				client.account = account
			}
			if pendingCurrent {
				if err := register(original.TaskDirectoryName); err == nil || !strings.Contains(err.Error(), "待核实") {
					t.Fatalf("original task could import before recovering the receipt: %v", err)
				}
				_, err := os.Stat(pinPath)
				if !os.IsNotExist(err) || len(deliveryFacts(t, a, original)) != 0 {
					t.Fatalf("pending receipt created a binding or delivery entry: %v", err)
				}
				unlock()
				unlock = nil
				state, err := a.RecheckDragonQA(t.Context(), dragonTask, id)
				if err != nil || state.Phase != DragonQAApproved || state.ApprovalID != id {
					t.Fatalf("desktop could not confirm the original receipt: %+v, %v", state, err)
				}
			}
			if err := register(original.TaskDirectoryName); err != nil || len(deliveryFacts(t, a, original)) != 2 {
				t.Fatalf("original task could not import the confirmed desktop receipt: %v", err)
			}
		})
	}
}
