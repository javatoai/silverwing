package desktop

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"silverwing-go/internal/production"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *app) renderTaskServicePodOverview(p palette, v *taskServicesView, detail *taskServiceDialog, changed ui.Reader[uint64]) {
	if detail.vertical == nil {
		detail.vertical = ui.NewScrollState()
	}
	loading := func() bool { changed.Get(); return detail.podsLoading }
	errorText := func() string { changed.Get(); return detail.podsError }
	overview := func() *production.ServicePodOverview { changed.Get(); return detail.podOverview }
	ui.ScrollView().Key("task-service-pod-rows").TrackScroll(detail.vertical).
		Style(style.Width(style.Fill), style.MinHeight(0), style.Shrink(1), style.Gap(12)).
		Children(func() {
			ui.Show(loading, func() {
				label("正在读取 Pod…", 12, p.muted).Style(style.Wrap(true))
			})
			ui.Show(func() bool { return errorText() != "" }, func() {
				taskCreationText(errorText, 12, p.danger).Style(style.Width(style.Fill), style.Wrap(true))
				ui.Show(func() bool { return overview() != nil }, func() {
					label("当前显示上次读取结果", 12, p.muted).Style(style.Wrap(true))
				})
			})
			ui.DynamicOn(overview, func(result *production.ServicePodOverview) {
				if result == nil {
					return
				}
				if result.TrafficStatus == "unavailable" {
					label("流量查询失败", 12, p.amber).Style(style.Wrap(true))
				}
				if result.UnmatchedTraffic {
					label("部分路由目标未关联 Pod 分组", 12, p.amber).Style(style.Wrap(true))
				}
			})
			ui.Show(func() bool {
				result := overview()
				return errorText() != "" || result != nil && (result.TrafficStatus == "unavailable" || result.Incomplete)
			}, func() {
				ui.Button("重试").Key("retry-pods").Style(style.AlignSelf(style.Start)).Disabled(loading).OnClick(func() {
					s.requestTaskServicePodOverview(v, detail)
					s.refreshDesktop()
				})
			})
			ui.DynamicOn(overview, func(result *production.ServicePodOverview) {
				if result == nil {
					return
				}
				if len(result.Groups) == 0 {
					label("该环境当前没有 Pod 分组。", 12, p.muted).Style(style.Wrap(true))
					return
				}
				renderTaskServicePodGroups(p, result)
			})
		})
}

func renderTaskServicePodGroups(p palette, result *production.ServicePodOverview) {
	titles := make([]string, len(result.Groups))
	occurrences := make(map[string]int, len(result.Groups))
	sources := make(map[string]bool)
	for i, group := range result.Groups {
		title := firstNonEmpty(group.GroupName, group.Namespace, "未命名分组")
		if group.Tag != nil {
			title = *group.Tag
		} else if len(group.Tags) > 0 {
			title = strings.Join(group.Tags, " / ")
		}
		titles[i] = title
		occurrences[title]++
		for _, route := range group.Traffic {
			sources[route.Source] = true
		}
	}
	for i, group := range result.Groups {
		title := titles[i]
		if occurrences[title] > 1 {
			identity := taskServicePodGroupIdentity(group, title)
			if identity != "" {
				title += " · " + identity
			}
		}
		ui.Column().Key("task-service-pod-group-"+strconv.Itoa(i)).
			Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true)).Children(func() {
			multiRoute := result.MultipleRoutes || len(group.Traffic) > 1
			renderTaskServicePodGroupHeader(p, group, title, result.TrafficStatus, multiRoute)
			if multiRoute && result.TrafficStatus != "unavailable" {
				for _, route := range group.Traffic {
					renderTaskServicePodRoute(p, route, len(sources) > 1, len(group.Tags) > 1)
				}
			}
			if len(group.Pods) > 0 {
				renderTaskServicePodRows(p, group)
			}
		})
	}
}

func taskServicePodGroupIdentity(group production.ServicePodGroup, title string) string {
	if group.GroupName == "" || group.GroupName == title {
		if group.Namespace == title {
			return ""
		}
		return group.Namespace
	}
	if group.Namespace == "" {
		return group.GroupName
	}
	return group.Namespace + "/" + group.GroupName
}

func renderTaskServicePodGroupHeader(p palette, group production.ServicePodGroup, title, trafficStatus string, multiRoute bool) {
	ui.Row().Style(
		style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Wrap(true), style.Align(style.Center),
		style.Justify(style.SpaceBetween), style.GapX(12), style.GapY(6), style.Padding(8, 10), style.Background(p.soft), style.Radius(7),
	).Children(func() {
		label(title, 14, p.text).Role(ui.RoleHeading).Level(2).
			Style(style.FontWeight(600), style.MinWidth(0), style.MaxWidth(style.Percent(100)), style.Wrap(true))
		ui.Row().Style(style.MinWidth(0), style.MaxWidth(style.Percent(100)), style.Wrap(true), style.Align(style.Center), style.GapX(14), style.GapY(5)).Children(func() {
			if trafficStatus != "unavailable" {
				switch {
				case len(group.Traffic) == 0:
					label("未关联路由", 12, p.muted)
				case !multiRoute:
					label(taskServicePodTrafficWeight(group.Traffic[0].Weight, len(group.Tags) > 1), 13, p.text).
						Style(style.FontWeight(600))
				}
			}
			label(taskServicePodReadiness(group), 12, p.muted).Style(style.Wrap(true))
		})
	})
}

func taskServicePodReadiness(group production.ServicePodGroup) string {
	switch {
	case group.Total == nil:
		return "Pod 数量未知"
	case *group.Total == 0:
		return "暂无 Pod"
	case group.Ready == nil:
		return fmt.Sprintf("Pod 就绪未知 · 共 %d 个", *group.Total)
	default:
		return fmt.Sprintf("Pod %d/%d 就绪", *group.Ready, *group.Total)
	}
}

func taskServicePodTrafficWeight(weight *int, mixedTags bool) string {
	if weight == nil {
		return "流量未配置"
	}
	label := "流量 "
	if mixedTags {
		label = "流量合计 "
	}
	return fmt.Sprintf("%s%d%%", label, *weight)
}

func renderTaskServicePodRoute(p palette, route production.ServicePodGroupTraffic, multipleSources, mixedTags bool) {
	caption := fmt.Sprintf("规则 %d", route.Rule)
	if multipleSources {
		caption = route.Source + " · " + caption
	}
	match, tooltip := "全部请求", ""
	if len(route.Matches) > 0 {
		match = "条件匹配"
		if len(route.Matches) == 1 && len(route.Matches[0]) == 1 {
			uri, _ := route.Matches[0]["uri"].(map[string]any)
			if len(uri) == 1 {
				for _, key := range []string{"prefix", "exact", "regex"} {
					if path, ok := uri[key].(string); ok && path != "" {
						match = path
						break
					}
				}
			}
		}
		if match == "条件匹配" {
			encoded, _ := json.Marshal(route.Matches)
			tooltip = string(encoded)
		}
	}
	ui.Row().Style(
		style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Justify(style.SpaceBetween),
		style.Wrap(true), style.GapX(10), style.GapY(4), style.Padding(5, 10),
	).Children(func() {
		label(caption+" · "+match, 12, p.muted).Style(style.MinWidth(0), style.MaxWidth(style.Percent(100)), style.Wrap(true)).Tooltip(tooltip)
		label(taskServicePodTrafficWeight(route.Weight, mixedTags), 12, p.text).Style(style.FontWeight(600))
	})
}

func renderTaskServicePodRows(p palette, group production.ServicePodGroup) {
	// A pending Pod can still be on a different version from all currently ready Pods.
	showVersion := false
	for _, pod := range group.Pods {
		if group.Tag != nil {
			showVersion = showVersion || pod.Version != *group.Tag
		} else {
			showVersion = showVersion || pod.Version != ""
		}
	}
	renderRow := func(status, version, createdTime string, heading bool) {
		color, weight := p.text, 400
		if heading {
			color, weight = p.muted, 600
		}
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(10), style.Padding(6, 10)).Children(func() {
			label(status, 12, color).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true), style.FontWeight(weight))
			if showVersion {
				label(version, 12, color).Style(style.Width(style.Percent(26)), style.NoShrink(true), style.Wrap(true), style.FontWeight(weight))
			}
			label(createdTime, 12, color).Style(
				style.Width(142), style.MaxWidth(style.Percent(44)), style.NoShrink(true),
				style.Wrap(true), style.TextAlign(style.End), style.FontWeight(weight),
			)
		})
	}
	renderRow("状态", "运行版本", "创建时间", true)
	for _, pod := range group.Pods {
		ui.Divider()
		phase := firstNonEmpty(pod.Phase, "未知状态")
		switch {
		case pod.ReadyUnknown:
			phase += " · 就绪未知"
		case !pod.Ready:
			phase += " · 未就绪"
		}
		renderRow(phase, firstNonEmpty(pod.Version, "未知"), firstNonEmpty(pod.CreatedTime, "—"), false)
	}
}
