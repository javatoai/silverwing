package delivery

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/production"
)

type tagProbeBarrierClient struct {
	mu      sync.Mutex
	calls   map[string]int
	started chan string
	slow    chan struct{}
}

func (r *tagProbeBarrierClient) Status(ctx context.Context, _ domain.AppConfig, _ string, key string) (domain.GenbuTagProbeStatus, error) {
	r.mu.Lock()
	r.calls[key]++
	r.mu.Unlock()
	r.started <- key
	if key == "slow" {
		select {
		case <-r.slow:
		case <-ctx.Done():
			return domain.GenbuTagProbeStatus{}, ctx.Err()
		}
	}
	return domain.GenbuTagProbeStatus{Build: domain.GenbuBuilding, UAT: domain.GenbuInitial, Production: domain.GenbuInitial}, nil
}

func (*tagProbeBarrierClient) Pods(context.Context, domain.AppConfig, string, string) (production.ServicePods, error) {
	return production.ServicePods{}, errors.New("unexpected Pod query")
}

func (*tagProbeBarrierClient) CheckScope(ctx context.Context) error { return ctx.Err() }

func tagProbeProgressFixture(t *testing.T) (*Service, domain.AppConfig, []domain.TaskManifest, []domain.TagOperation, *tagProbeBarrierClient) {
	t.Helper()
	task, _ := tagProgressTaskFixture(t)
	service := task.service
	client := &tagProbeBarrierClient{calls: map[string]int{}, started: make(chan string, 10), slow: make(chan struct{})}
	service.genbuClient = func(context.Context) (TagGenbu, error) { return client, nil }
	config := task.Config()
	config.Groups[0].Services = []domain.GroupServiceConfig{{ID: "fast-service", GenbuServiceName: "fast-service", GenbuProbeEnabled: true}, {ID: "slow-service", GenbuServiceName: "slow-service", GenbuProbeEnabled: true}}
	var operations []domain.TagOperation
	for i, key := range []string{"fast", "slow", "fast"} {
		operation := domain.TagOperation{OperationID: NewTagJobID(), FolderName: task.Manifest().FolderName, ServiceName: key, RepositoryID: "repository", SourceBranch: "feature/synthetic", Remote: "origin", TagMode: domain.TagBuildCurrentBranch, State: domain.TagOperationSuccess, CreatedAt: formatSilverwingTime(time.Now().Add(time.Duration(i) * time.Second)), UpdatedAt: formatSilverwingTime(time.Now()), Tag: &key, GroupServiceID: key + "-service", ModuleID: "module", ConflictFiles: []string{}, GenbuStatus: initialGenbuStatus()}
		if err := service.store.save(context.Background(), task.Directory(), operation); err != nil {
			t.Fatal(err)
		}
		operations = append(operations, operation)
	}
	return service, config, []domain.TaskManifest{task.Manifest()}, operations, client
}

func TestTagProbeStreamsFastCASBeforeSlowAndDeduplicatesTag(t *testing.T) {
	service, config, tasks, operations, runner := tagProbeProgressFixture(t)
	accepted := make(chan domain.TagOperation, 4)
	done := make(chan error, 1)
	go func() {
		_, err := service.ProbeWithProgress(context.Background(), config, tasks, false, nil, func(directory string, operation domain.TagOperation) {
			stored, readErr := service.store.load(directory, operation.OperationID)
			if readErr != nil || stored.GenbuStatus.Build != domain.GenbuBuilding {
				done <- errors.New("probe callback preceded CAS")
			}
			accepted <- operation
		})
		done <- err
	}()
	for range 2 {
		select {
		case <-runner.started:
		case <-time.After(time.Second):
			t.Fatal("different services did not start independently")
		}
	}
	select {
	case operation := <-accepted:
		if value(operation.Tag) != "fast" {
			t.Fatal("slow result arrived without barrier release")
		}
	case <-time.After(time.Second):
		t.Fatal("fast item waited for slow repository")
	}
	runner.mu.Lock()
	fastCalls := runner.calls["fast"]
	runner.mu.Unlock()
	if fastCalls != 1 {
		t.Fatal("identical service/tag was queried repeatedly")
	}
	close(runner.slow)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, operation := range operations {
		stored, err := service.store.load(filepath.Join(value(config.TaskRoot), tasks[0].TaskDirectoryName), operation.OperationID)
		if err != nil || stored.GenbuStatus.Build != domain.GenbuBuilding || stored.GenbuStatus.ProbeService != operation.GroupServiceID {
			t.Fatal("not every operation received accepted status")
		}
	}
}

func TestTagProbeForcesRefreshOfUnboundOrRenamedService(t *testing.T) {
	service, config, tasks, operations, _ := tagProbeProgressFixture(t)
	directory := filepath.Join(value(config.TaskRoot), tasks[0].TaskDirectoryName)
	operation := operations[0]
	operation.GenbuStatus.Build = domain.GenbuSuccess
	operation.GenbuStatus.UAT = domain.GenbuSuccess
	operation.GenbuStatus.StoppedByNewerRelease = true
	if err := service.store.save(t.Context(), directory, operation); err != nil {
		t.Fatal(err)
	}
	config.Groups[0].Services[0].GenbuServiceName = " refreshed-alias "
	changed, err := service.ProbeWithProgress(t.Context(), config, tasks, true, []string{operation.OperationID}, nil)
	if !changed || err != nil {
		t.Fatalf("forced refresh of legacy terminal observation: changed = %v, error = %v", changed, err)
	}
	stored, err := service.store.load(directory, operation.OperationID)
	if err != nil || stored.GenbuStatus.ProbeService != "refreshed-alias" ||
		stored.GenbuStatus.Build != domain.GenbuBuilding || stored.GenbuStatus.StoppedByNewerRelease {
		t.Fatalf("refresh did not bind and replace the prior observation: %+v, %v", stored.GenbuStatus, err)
	}
}

func TestTagProbeContinuesWithoutConfirmedNewerRelease(t *testing.T) {
	const serviceAlias = "current-fast-service"
	failure := "fixture query timeout"
	for _, test := range []struct {
		name, probeService string
		failureReason      *string
		notFound, force    bool
	}{
		{name: "prior-alias", probeService: "previous-fast-service"},
		{name: "unbound-legacy-status"},
		{name: "failed-probe", probeService: serviceAlias, failureReason: &failure},
		{name: "not-found", probeService: serviceAlias, notFound: true},
		{name: "forced-despite-success", probeService: serviceAlias, force: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, config, tasks, operations, runner := tagProbeProgressFixture(t)
			close(runner.slow)
			config.Groups[0].Services[0].GenbuServiceName = serviceAlias
			directory := filepath.Join(value(config.TaskRoot), tasks[0].TaskDirectoryName)
			newest, older := operations[2], operations[0]
			newTag := "another-fast-tag"
			newest.Tag = &newTag
			newest.GenbuStatus = domain.GenbuTagProbeStatus{
				Build: domain.GenbuSuccess, UAT: domain.GenbuSuccess, Production: domain.GenbuInitial, ProbeService: test.probeService,
				NotFound: test.notFound, FailureReason: test.failureReason,
			}
			older.GenbuStatus = domain.GenbuTagProbeStatus{
				Build: domain.GenbuBuilding, UAT: domain.GenbuInitial, Production: domain.GenbuInitial, ProbeService: serviceAlias,
			}
			for _, operation := range []domain.TagOperation{newest, older} {
				if err := service.store.save(t.Context(), directory, operation); err != nil {
					t.Fatal(err)
				}
			}
			changed, err := service.ProbeWithProgress(t.Context(), config, tasks, test.force, []string{older.OperationID}, nil)
			if !changed || err != nil {
				t.Fatalf("selected building Tag was not probed: changed = %v, error = %v", changed, err)
			}
			stored, err := service.store.load(directory, older.OperationID)
			if err != nil || stored.GenbuStatus.StoppedByNewerRelease || stored.GenbuStatus.CheckedAt == nil ||
				stored.GenbuStatus.ProbeService != serviceAlias || stored.GenbuStatus.Build != domain.GenbuBuilding {
				t.Fatalf("unconfirmed newer release suppressed the selected Tag: %+v, %v", stored.GenbuStatus, err)
			}
			runner.mu.Lock()
			queries, selected := len(runner.calls), runner.calls[value(older.Tag)]
			runner.mu.Unlock()
			if queries != 1 || selected != 1 {
				t.Fatalf("expected one query for the selected Tag, got %d queries across %d distinct Tags", selected, queries)
			}
		})
	}
}

func TestTagProbeSkipsUnpushedAndRejectsStaleCAS(t *testing.T) {
	service, config, tasks, operations, runner := tagProbeProgressFixture(t)
	directory := filepath.Join(value(config.TaskRoot), tasks[0].TaskDirectoryName)
	unpushed := operations[0]
	unpushed.State = domain.TagOperationLocalTagCreated
	if err := service.store.save(context.Background(), directory, unpushed); err != nil {
		t.Fatal(err)
	}
	changed := make(chan string, 4)
	done := make(chan error, 1)
	go func() {
		_, err := service.ProbeWithProgress(context.Background(), config, tasks, false, []string{unpushed.OperationID, operations[1].OperationID}, func(_ string, operation domain.TagOperation) { changed <- operation.OperationID })
		done <- err
	}()
	select {
	case key := <-runner.started:
		if key != "slow" {
			t.Fatal("an unpushed tag was probed")
		}
	case <-time.After(time.Second):
		t.Fatal("slow query did not start")
	}
	newer := operations[1]
	newTag := "replacement"
	newer.Tag = &newTag
	if err := service.store.save(context.Background(), directory, newer); err != nil {
		t.Fatal(err)
	}
	close(runner.slow)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
		t.Fatal("stale probe emitted a record after CAS rejected it")
	default:
	}
}

func TestTagProbeNotFoundGraceAndIdleNeverPermanentlyStops(t *testing.T) {
	now := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name         string
		age, checked time.Duration
		want         bool
	}{{"recent", 110 * time.Second, 0, true}, {"old-throttled", 3 * time.Minute, 0, false}, {"old-retries", 3 * time.Minute, 31 * time.Second, true}} {
		t.Run(test.name, func(t *testing.T) {
			checked := formatSilverwingTime(now.Add(-test.checked))
			tag := "synthetic-tag"
			operation := domain.TagOperation{State: domain.TagOperationSuccess, Tag: &tag, UpdatedAt: formatSilverwingTime(now.Add(-test.age)), GenbuStatus: domain.GenbuTagProbeStatus{NotFound: true, CheckedAt: &checked}}
			if got := TagProbeDue(operation, now); got != test.want {
				t.Fatalf("NotFound cadence got %v", got)
			}
			operation.GenbuStatus.UAT = domain.GenbuSuccess
			if TagProbeDue(operation, now) {
				t.Fatal("terminal UAT success restarted")
			}
		})
	}
}
