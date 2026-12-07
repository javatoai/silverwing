package desktop

import (
	"context"
	"fmt"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/ui"
)

type productionTagRuntime struct {
	batchID, home, profile, scope string
	target                        production.Target
	history                       *productionHistoryDialog
	connection                    context.Context
	request                       *productionWorker
	result                        *application.TaskServicePodsResult
	failure                       string
}

func (state *productionUIState) clearProductionTagRuntime() {
	if runtime := state.tagRuntime; runtime != nil {
		if runtime.request != nil {
			runtime.request.cancel()
		}
		state.tagRuntime = nil
	}
}

func (s *app) visibleProductionTagBatch(state *productionUIState) (*production.Batch, *productionHistoryDialog) {
	if s.releaseUnit.state.production != state || s.page != "production" || !s.productionAvailable() ||
		state.loadedHome != s.snapshot.Home || state.configScope != s.currentProductionScope() {
		return nil, nil
	}
	if history := state.historyDialog; s.productionHistoryCurrent(history) {
		return s.productionHistoryDetail(history), history
	}
	if b := s.productionBatch(state.views[state.selected]); b != nil && !b.Ended {
		return b, nil
	}
	return nil, nil
}

func (s *app) productionTagRuntimeCurrent(state *productionUIState, runtime *productionTagRuntime, batch *production.Batch, history *productionHistoryDialog) bool {
	return runtime != nil && batch != nil && len(batch.Tags) != 0 && batch.ID == runtime.batchID && batch.Target == runtime.target &&
		history == runtime.history && s.snapshot.Home == runtime.home && s.snapshot.ProfileID == runtime.profile &&
		state.configScope == runtime.scope && runtime.connection.Err() == nil
}

func (s *app) observeProductionTagRuntimeNavigation(state *productionUIState) {
	if runtime := state.tagRuntime; runtime != nil {
		batch, history := s.visibleProductionTagBatch(state)
		if !s.productionTagRuntimeCurrent(state, runtime, batch, history) {
			state.clearProductionTagRuntime()
		}
	}
}

type productionTagRuntimeKey struct {
	batchID, home, profile, scope string
	target                        production.Target
	history                       *productionHistoryDialog
}

func (s *app) watchProductionTagRuntime(state *productionUIState) {
	changed := s.productionPresentationState().changed
	ui.Watch(func() productionTagRuntimeKey {
		changed.Get()
		batch, history := s.visibleProductionTagBatch(state)
		if batch == nil || len(batch.Tags) == 0 {
			return productionTagRuntimeKey{}
		}
		return productionTagRuntimeKey{batch.ID, s.snapshot.Home, s.snapshot.ProfileID, state.configScope, batch.Target, history}
	}, func(key, _ productionTagRuntimeKey) {
		s.observeProductionTagRuntimeNavigation(state)
		if key.batchID == "" {
			return
		}
		if batch, _ := s.visibleProductionTagBatch(state); batch != nil {
			s.productionTagRuntimeFor(*batch, false)
		}
	})
}

func (s *app) productionTagRuntimeFor(b production.Batch, refresh bool) *productionTagRuntime {
	state := s.releaseUnit.state.production
	if state == nil || b.Target.GenbuService == "" || s.productionGenbuProbeDisabled(b.Target.ServiceID) {
		return nil
	}
	batch, history := s.visibleProductionTagBatch(state)
	if batch == nil || batch.ID != b.ID || batch.Target != b.Target || len(batch.Tags) == 0 {
		return nil
	}
	runtime := state.tagRuntime
	if !s.productionTagRuntimeCurrent(state, runtime, batch, history) {
		state.clearProductionTagRuntime()
		runtime = &productionTagRuntime{batchID: b.ID, target: b.Target, history: history, home: s.snapshot.Home,
			profile: s.snapshot.ProfileID, scope: state.configScope, connection: s.integrationContext("genbu")}
		state.tagRuntime = runtime
		refresh = true
	}
	if refresh {
		if pending := runtime.request; pending != nil {
			runtime.request = nil
			pending.cancel()
		}
		s.readProductionTagRuntime(state, runtime)
	}
	return runtime
}

func (s *app) readProductionTagRuntime(state *productionUIState, runtime *productionTagRuntime) {
	runtime.result, runtime.failure = nil, ""
	cfg, err := s.readCurrentAppConfig()
	if err != nil {
		runtime.failure = "无法读取服务配置"
		return
	}
	service, err := cfg.Service(runtime.target.ServiceID)
	if err != nil || !service.Enabled || !service.GenbuProbeEnabled || service.GenbuServiceName != runtime.target.GenbuService {
		runtime.failure = "当前配置没有匹配此批次的 Genbu 服务"
		return
	}
	action := application.Action{Kind: "service.runtime.pods", ServiceID: service.ID, Payload: map[string]any{
		"environment": "prod",
		"serviceRuntimeContext": application.ServiceRuntimeContext{Home: runtime.home, GenbuServiceName: service.GenbuServiceName,
			QueryIdentity: application.TaskServiceQueryIdentity(cfg)},
	}}
	s.dispatchProductionBackground(state, runtime.connection, &runtime.request, action, func(result application.ActionResult, err error) {
		batch, history := s.visibleProductionTagBatch(state)
		if state.tagRuntime != runtime || !s.productionTagRuntimeCurrent(state, runtime, batch, history) {
			return
		}
		pods, err := genbuReadData[application.TaskServicePodsResult](result, err)
		if err != nil {
			runtime.failure = err.Error()
		} else if pods.ServiceID != service.ID || pods.GenbuServiceName != service.GenbuServiceName || pods.Environment != "prod" {
			runtime.failure = "Pod 查询结果与生产服务不一致"
		} else {
			runtime.result = &pods
		}
	})
}

func (runtime *productionTagRuntime) status(tag string) productionCardStatus {
	status := productionCardStatus{Text: "生产状态未知"}
	if runtime == nil {
		return status
	}
	if runtime.request != nil {
		status.Tooltip = "正在查询生产 Pod"
		return status
	}
	if runtime.result == nil {
		status.Tooltip = runtime.failure
		return status
	}
	ready, matched := 0, 0
	incomplete := runtime.result.Incomplete
	for _, pod := range runtime.result.Pods {
		if strings.TrimSpace(pod.Version) == "" {
			incomplete = true
			continue
		}
		if strings.TrimSpace(pod.Version) != tag {
			continue
		}
		matched++
		if pod.ReadyUnknown {
			incomplete = true
		} else if pod.Ready {
			ready++
		}
	}
	status.Tooltip = fmt.Sprintf("匹配的就绪实例 %d 个", ready)
	if observed, err := time.Parse(time.RFC3339Nano, runtime.result.FetchedAt); err == nil {
		status.Tooltip += " · 查询于 " + observed.Local().Format("2006-01-02 15:04:05")
	}
	switch {
	case ready > 0:
		status.Text, status.State = "生产在线", "complete"
	case incomplete:
		status.Tooltip = "生产 Pod 数据不完整"
	case matched > 0:
		status.Text, status.State = "生产未就绪", "warning"
	default:
		status.Text = "生产未运行"
	}
	return status
}
