package desktop

import (
	"context"
	"fmt"
	"strings"
	"time"

	"silverwing-go/internal/application"
)

type uatBatchRuntimeKey struct {
	scope         uatBatchScope
	configuration string
	item          application.UATBatchReleaseItem
	createdAt     string
}

type uatBatchRuntime struct {
	connection context.Context
	startedAt  time.Time
	checkedAt  time.Time
	text       string
	ready      bool
}

func (s *app) checkSubmittedUATBatchPods(d *uatBatchReleaseDialog) {
	win, backend := s.win, s.backend
	if win == nil || win.IsDestroyed() || backend == nil || d.connection == nil || d.connection.Err() != nil ||
		s.taskServicesUnit.stopped || s.snapshot.ProfileID != d.scope.profile ||
		s.snapshot.Home != d.scope.owner.home || s.tagConfigurationIdentity() != d.configuration {
		return
	}
	cfg, err := s.readSnapshotAppConfig()
	if err != nil {
		return
	}
	type check struct {
		receipt application.CLIUATOperationResult
		action  application.Action
		keys    []uatBatchRuntimeKey
	}
	reads := make(map[application.CLIUATOperationResult]*check)
	started := time.Now()
	for i, row := range d.rows {
		receipt := row.release
		if row.status != "submitted" || receipt.GroupID <= 0 || receipt.Group == "" || receipt.Namespace == "" || receipt.PodCount <= 0 {
			continue
		}
		target := d.targets[i]
		key := uatBatchRuntimeKey{scope: d.scope, configuration: d.configuration, item: target.item, createdAt: target.createdAt}
		s.publishUATBatchRuntime(key, uatBatchRuntime{connection: d.connection, startedAt: started, text: "已提交 · 正在核验 Pod"})
		request := reads[receipt]
		if request == nil {
			owner := d.scope.owner
			row := &taskServiceRow{serviceID: target.item.ServiceID, genbuName: target.alias, environment: "uat"}
			view := &taskServicesView{identity: owner, queryIdentity: application.TaskServiceQueryIdentity(cfg)}
			request = &check{receipt: receipt, action: s.taskServiceAction(view, row, "task.services.pods")}
			reads[receipt] = request
		}
		request.keys = append(request.keys, key)
	}
	if len(reads) == 0 {
		return
	}
	if state := s.releaseUnit.state.tagGenbuAutoProbe; state != nil && state.current != nil && s.tagBatchReleaseCurrent(d.scope, d.history) {
		for _, request := range reads {
			for _, key := range request.keys {
				state.current.forceRecords[key.item.OperationID] = true
			}
		}
		s.startDueTagGenbuProbes(state.current, win)
	}
	unit := &s.taskServicesUnit
	if unit.uatBatchReadCtx == nil {
		unit.uatBatchReadCtx, unit.uatBatchStopReads = context.WithCancel(context.Background())
	}
	shutdown := unit.uatBatchReadCtx
	wg := &unit.wg
	for _, request := range reads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(d.connection, 25*time.Second)
			defer cancel()
			stop := context.AfterFunc(shutdown, cancel)
			defer stop()
			observed := uatBatchRuntime{connection: d.connection, startedAt: started, text: "已提交 · 暂未核实 Pod"}
			for attempt := range 3 {
				if attempt != 0 {
					timer := time.NewTimer(time.Duration(attempt*3) * time.Second)
					select {
					case <-ctx.Done():
						timer.Stop()
					case <-timer.C:
					}
				}
				if ctx.Err() != nil || win.IsDestroyed() {
					break
				}
				result, err := executeServiceOperation(ctx, backend, request.action)
				if pods, ok := result.Data.(application.TaskServicePodsResult); err == nil && ok && pods.ServiceID == request.action.ServiceID {
					if text, ready := uatBatchPodReadiness(pods, request.receipt); text != "" {
						observed.text, observed.ready, observed.checkedAt = text, ready, time.Now()
					}
				}
				if observed.ready {
					break
				}
			}
			if d.connection.Err() == nil && !win.IsDestroyed() {
				s.postDesktop(win, func() {
					if s.taskServicesUnit.stopped || d.connection.Err() != nil || win.IsDestroyed() {
						return
					}
					for _, key := range request.keys {
						s.publishUATBatchRuntime(key, observed)
					}
				})
			}
		}()
	}
}

func uatBatchPodReadiness(pods application.TaskServicePodsResult, release application.CLIUATOperationResult) (string, bool) {
	if pods.Environment != "uat" || pods.GenbuServiceName != release.GenbuService || pods.Incomplete ||
		release.GroupID <= 0 || release.PodCount <= 0 {
		return "", false
	}
	total, matching := 0, 0
	names := make(map[string]bool)
	for _, pod := range pods.Pods {
		if pod.GroupID != release.GroupID || pod.GroupName != release.Group || pod.Namespace != release.Namespace {
			continue
		}
		if pod.Name == "" || names[pod.Name] {
			return "", false
		}
		names[pod.Name] = true
		total++
		if strings.EqualFold(strings.TrimSpace(pod.Phase), "Running") && pod.Ready && !pod.ReadyUnknown && pod.Version == release.Tag {
			matching++
		}
	}
	ready := matching == total && matching == release.PodCount
	if ready {
		return fmt.Sprintf("已提交 · 目标版本 Pod 就绪 %d/%d", matching, total), true
	}
	return fmt.Sprintf("已提交 · 目标版本 Pod 就绪 %d · 计划 %d", matching, release.PodCount), false
}

func (s *app) publishUATBatchRuntime(key uatBatchRuntimeKey, observed uatBatchRuntime) {
	unit := &s.taskServicesUnit
	if unit.uatBatchRuntime == nil {
		unit.uatBatchRuntime = make(map[uatBatchRuntimeKey]uatBatchRuntime)
	}
	if latest, exists := unit.uatBatchRuntime[key]; exists && latest.startedAt.After(observed.startedAt) {
		return
	}
	for other, read := range unit.uatBatchRuntime {
		if read.connection.Err() != nil || time.Since(read.startedAt) > 30*time.Minute {
			delete(unit.uatBatchRuntime, other)
		}
	}
	if _, exists := unit.uatBatchRuntime[key]; !exists && len(unit.uatBatchRuntime) >= 128 {
		for other := range unit.uatBatchRuntime {
			delete(unit.uatBatchRuntime, other)
			break
		}
	}
	unit.uatBatchRuntime[key] = observed
}

func (s *app) tagUATBatchRuntime(record application.TagRecord) string {
	scope := s.tagBatchReleaseScope(strings.TrimSpace(record.BatchID))
	key := uatBatchRuntimeKey{
		scope: scope, configuration: s.tagConfigurationIdentity(), createdAt: record.CreatedAt,
		item: application.UATBatchReleaseItem{OperationID: record.ID, ServiceID: record.ServiceID, ModuleID: record.ModuleID, Tag: record.Tag},
	}
	observation, ok := s.taskServicesUnit.uatBatchRuntime[key]
	if !ok || observation.connection.Err() != nil || time.Since(observation.startedAt) > 30*time.Minute {
		return ""
	}
	if observation.checkedAt.IsZero() {
		return observation.text
	}
	return observation.text + " · " + observation.checkedAt.Format("15:04:05")
}
