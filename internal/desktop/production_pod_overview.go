package desktop

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type productionReadScope struct {
	home, profile, config string
	connection            context.Context
}

func (s *app) productionReadScope() productionReadScope {
	return productionReadScope{s.snapshot.Home, s.snapshot.ProfileID, s.currentProductionScope(), s.integrationContext("genbu")}
}

func (scope productionReadScope) current(s *app, state *productionUIState) bool {
	return scope.connection.Err() == nil && s.releaseUnit.state.production == state && s.page == "production" &&
		s.productionAvailable() && state.loadedHome == scope.home && s.snapshot.Home == scope.home &&
		s.snapshot.ProfileID == scope.profile && s.currentProductionScope() == scope.config
}

type productionPodOverview struct {
	view    *productionView
	scope   productionReadScope
	request *productionWorker
	result  *application.TaskServicePodOverviewResult
	failure string
}

func (state *productionUIState) closeProductionPodOverview() {
	if panel := state.podOverview; panel != nil {
		if panel.request != nil {
			panel.request.cancel()
		}
		state.podOverview = nil
	}
}

func (s *app) observeProductionPodOverviewNavigation(state *productionUIState) {
	panel := state.podOverview
	if panel != nil && (!panel.scope.current(s, state) || state.views[state.selected] != panel.view) {
		state.closeProductionPodOverview()
	}
}

func (s *app) productionReadPodsAction(serviceID, genbuName, kind string) (application.Action, bool) {
	cfg, err := s.readCurrentAppConfig()
	if err != nil {
		return application.Action{}, false
	}
	service, err := cfg.Service(serviceID)
	if err != nil || !service.Enabled || !service.GenbuProbeEnabled || service.GenbuServiceName == "" ||
		(genbuName != "" && service.GenbuServiceName != genbuName) {
		return application.Action{}, false
	}
	return application.Action{Kind: kind, ServiceID: service.ID, Payload: map[string]any{
		"environment": "prod",
		"serviceRuntimeContext": application.ServiceRuntimeContext{Home: s.snapshot.Home, GenbuServiceName: service.GenbuServiceName,
			QueryIdentity: application.TaskServiceQueryIdentity(cfg)},
	}}, true
}

func (s *app) readProductionPodOverview(state *productionUIState, panel *productionPodOverview) {
	if state.podOverview != panel || panel.request != nil || !panel.scope.current(s, state) ||
		state.views[state.selected] != panel.view {
		return
	}
	// An existing batch supplies the immutable Genbu mapping. A new batch
	// uses the selected service's saved mapping.
	batch := s.productionBatch(panel.view)
	genbuName := ""
	if batch != nil && !batch.Ended {
		genbuName = batch.Target.GenbuService
	}
	action, ok := s.productionReadPodsAction(panel.view.Selection.ServiceID, genbuName, "service.runtime.pod-overview")
	if !ok {
		panel.failure = "当前配置没有匹配的 Genbu 服务。"
		return
	}
	expected := action.Payload["serviceRuntimeContext"].(application.ServiceRuntimeContext)
	panel.failure = ""
	s.dispatchProductionBackground(state, panel.scope.connection, &panel.request, action, func(reply application.ActionResult, err error) {
		if state.podOverview != panel || !panel.scope.current(s, state) || state.views[state.selected] != panel.view {
			return
		}
		result, err := genbuReadData[application.TaskServicePodOverviewResult](reply, err)
		if err != nil {
			panel.failure = err.Error()
			return
		}
		if result.ServiceID != action.ServiceID || result.GenbuServiceName != expected.GenbuServiceName || result.Environment != "prod" {
			panel.failure = "Pod 查询结果与当前生产服务不一致。"
			return
		}
		panel.result = &result
		current := s.productionBatch(panel.view)
		if current != nil && current.Target.GenbuService == result.GenbuServiceName {
			state.rememberProductionRuntime(current.Target, panel.scope, application.TaskServicePodsResult{
				ServiceID: result.ServiceID, GenbuServiceName: result.GenbuServiceName, Environment: result.Environment,
				FetchedAt: result.FetchedAt, Pods: result.Overview.Pods, Incomplete: result.Overview.Incomplete,
			})
		}
	})
}

func (s *app) renderProductionPodOverview(p palette, state *productionUIState, v *productionView) {
	changed := s.productionPresentationState().changed
	ui.Dynamic(func() {
		changed.Get()
		panel := state.podOverview
		if panel == nil || panel.view != v || !panel.scope.current(s, state) {
			productionButton("production-pods-open", "查看生产 Pod 和流量", p, false, false).
				OnClick(s.productionAction(func() {
					if s.productionView() != v {
						return
					}
					state.closeProductionPodOverview()
					panel := &productionPodOverview{view: v, scope: s.productionReadScope()}
					state.podOverview = panel
					s.readProductionPodOverview(state, panel)
				}))
			return
		}
		productionCard(p, "production-pod-overview", "生产 Pod 和流量", productionCardStatus{}, func() {
			if panel.request != nil {
				label("正在读取生产 Pod 和路由…", 12, p.muted).Style(style.Wrap(true))
			}
			if panel.failure != "" {
				label(panel.failure, 12, p.danger).Style(style.Wrap(true)).Selectable()
			}
			if panel.result == nil {
				return
			}
			renderProductionPodOverviewResult(p, *panel.result, panel.failure != "")
		}, func() {
			productionButton("production-pods-refresh", "刷新 Pod 和流量", p, false, panel.request != nil).
				OnClick(s.productionAction(func() { s.readProductionPodOverview(state, panel) }))
			productionButton("production-pods-close", "收起", p, false, false).
				OnClick(s.productionAction(func() { state.closeProductionPodOverview() }))
		})
	})
}

func renderProductionPodOverviewResult(p palette, result application.TaskServicePodOverviewResult, previous bool) {
	stamp := "查询时间未知"
	if observed, err := time.Parse(time.RFC3339Nano, result.FetchedAt); err == nil {
		stamp = "查询于 " + observed.Local().Format("2006-01-02 15:04:05")
	}
	if previous {
		stamp = "显示上次结果 · " + stamp
	}
	label(stamp+" · 路由数据为配置权重", 12, p.muted).Style(style.Wrap(true))
	overview := result.Overview
	if len(overview.Groups) == 0 {
		label("暂无生产 Pod 分组。", 12, p.muted).Style(style.Wrap(true))
		return
	}
	if overview.Incomplete {
		label("部分分组的 Pod 数据不完整，请核对分组配置和权限。", 12, p.amber).Style(style.Wrap(true))
	}
	if overview.TrafficStatus == "unavailable" {
		label("本次未能读取路由权重。", 12, p.amber).Style(style.Wrap(true))
	}
	if overview.UnmatchedTraffic {
		label("部分路由目标未匹配到 Pod 分组。", 12, p.amber).Style(style.Wrap(true))
	}
	if versions := productionRuntimeVersions(overview.Pods); len(versions) > 1 {
		label("检测到多个运行版本 "+strings.Join(versions, "、")+"。生产基线须核对唯一版本及对应的远端 Tag。", 12, p.amber).
			Style(style.Wrap(true)).Selectable()
	}
	for i, group := range overview.Groups {
		ui.Column().Key("production-pod-group-"+strconv.Itoa(i)).Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(4)).Children(func() {
			name := firstNonEmpty(group.GroupName, "未命名分组")
			if group.Namespace != "" {
				name = group.Namespace + " / " + name
			}
			renderTaskServicePodGroupHeader(p, group, name, overview.TrafficStatus, true)
			label("运行版本 "+firstNonEmpty(strings.Join(productionRuntimeVersions(group.Pods), "、"), "未知"), 12, p.muted).
				Style(style.Wrap(true), style.Padding(2, 10)).Selectable()
			if overview.TrafficStatus != "unavailable" {
				for _, route := range group.Traffic {
					renderTaskServicePodRoute(p, route, true, len(group.Tags) > 1)
				}
			}
		})
	}
}

func productionRuntimeVersions(pods []production.RuntimePod) []string {
	var tags []string
	for _, pod := range pods {
		if version := strings.TrimSpace(pod.Version); version != "" {
			tags = append(tags, version)
		}
	}
	slices.Sort(tags)
	return slices.Compact(tags)
}
