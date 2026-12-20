package genbuapi

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const VirtualServicePath = "/genbu/basic/api/virtualService"

type ServiceTrafficRequest struct {
	Service     string `json:"service"`
	Environment string `json:"environment"`
}

// ServiceTrafficSnapshot describes traffic weights in one environment.
type ServiceTrafficSnapshot struct {
	Service         string                  `json:"service"`
	Environment     string                  `json:"environment"`
	VirtualServices []TrafficVirtualService `json:"virtual_services"`
}

type TrafficVirtualService struct {
	Namespace string         `json:"namespace"`
	Name      string         `json:"name"`
	Hosts     string         `json:"hosts"`
	Gateways  string         `json:"gateways"`
	Routes    []TrafficRoute `json:"routes"`
}

type TrafficRoute struct {
	Matches      []map[string]any     `json:"matches"`
	Destinations []TrafficDestination `json:"destinations"`
}

type TrafficDestination struct {
	Host     string   `json:"host"`
	Subset   string   `json:"subset"`
	Workload string   `json:"workload"`
	Weight   *int     `json:"weight"`
	Tags     []string `json:"tags,omitempty"`
}

type ServiceTrafficGroupError struct {
	Environment string
	GroupName   string
	Err         error
}

func (e *ServiceTrafficGroupError) Error() string {
	return fmt.Sprintf("%s Pod Group %q 的流量配置查询失败：%v", e.Environment, e.GroupName, e.Err)
}

func (e *ServiceTrafficGroupError) Unwrap() error { return e.Err }

// QueryServiceTraffic reads VirtualService rules and their targets' Ready Pod
// versions in the requested application and environment.
func (client *Client) QueryServiceTraffic(ctx context.Context, request ServiceTrafficRequest) (ServiceTrafficSnapshot, error) {
	environment, err := normalizeEnvironmentName(request.Environment)
	if err != nil {
		return ServiceTrafficSnapshot{}, err
	}
	service := strings.TrimSpace(request.Service)
	if service == "" {
		return ServiceTrafficSnapshot{}, errors.New("请指定 Genbu 服务")
	}
	var result ServiceTrafficSnapshot
	err = client.requestToken(ctx, func(worker *genbuClient, token string) error {
		snapshot, err := worker.queryServiceTraffic(service, environment, token)
		if err != nil {
			return err
		}
		prepareTrafficRoutes(snapshot.VirtualServices, []string{client.ConfigSnapshot().Password, token})
		result = snapshot
		return nil
	})
	return result, err
}

func (client *genbuClient) queryServiceTraffic(service, environment, token string) (ServiceTrafficSnapshot, error) {
	resolved, err := client.resolveServiceContext(service, token)
	if err != nil {
		return ServiceTrafficSnapshot{}, err
	}
	groups, err := client.queryPodGroups(environment, token, resolved.AppID)
	if err != nil {
		return ServiceTrafficSnapshot{}, fmt.Errorf("%s Pod Group 列表查询失败：%w", environment, err)
	}
	virtualServices, err := client.queryTrafficForGroups(groups, environment, token, resolved.AppID)
	if err != nil {
		return ServiceTrafficSnapshot{}, err
	}
	if err := client.attachTrafficTags(virtualServices, groups, environment, token, resolved.AppID); err != nil {
		return ServiceTrafficSnapshot{}, err
	}
	return ServiceTrafficSnapshot{Service: resolved.Name, Environment: environment, VirtualServices: virtualServices}, nil
}

func (client *genbuClient) queryTrafficForGroups(groups []podGroup, environment, token, appID string) ([]TrafficVirtualService, error) {
	virtualServices := []TrafficVirtualService{}
	byNamespaceAndName := map[[2]string]int{}
	for _, group := range groups {
		items, err := client.queryTrafficForGroup(group, environment, token, appID)
		groupName := group.Name
		if groupName == "" || !validTrafficText(groupName) {
			groupName = strconv.Itoa(group.ID)
		}
		if err != nil {
			return nil, &ServiceTrafficGroupError{Environment: environment, GroupName: groupName, Err: err}
		}
		for _, item := range items {
			key := [2]string{item.Namespace, item.Name}
			if previous, exists := byNamespaceAndName[key]; exists {
				if !reflect.DeepEqual(virtualServices[previous], item) {
					err := fmt.Errorf("VirtualService %q 的路由配置在各组查询中不一致，请重新查询", item.Namespace+"/"+item.Name)
					return nil, &ServiceTrafficGroupError{Environment: environment, GroupName: groupName, Err: err}
				}
				continue
			}
			byNamespaceAndName[key] = len(virtualServices)
			virtualServices = append(virtualServices, item)
		}
	}
	withRoutes := virtualServices[:0]
	for _, item := range virtualServices {
		if len(item.Routes) > 0 {
			withRoutes = append(withRoutes, item)
		}
	}
	return withRoutes, nil
}

// Apply display defaults after the original routes have been compared and deduplicated.
func prepareTrafficRoutes(services []TrafficVirtualService, secrets []string) {
	for _, service := range services {
		for _, route := range service.Routes {
			if len(route.Destinations) == 1 && route.Destinations[0].Weight == nil {
				fullWeight := 100
				route.Destinations[0].Weight = &fullWeight
			}
			for index, match := range route.Matches {
				route.Matches[index] = redactApprovalJSON(match, secrets).(map[string]any)
			}
		}
	}
}

func podGroupsByWorkload(groups []podGroup) map[[2]string]podGroup {
	groupsByWorkload := make(map[[2]string]podGroup, len(groups))
	for _, group := range groups {
		key := [2]string{group.Namespace, group.Name}
		if previous, exists := groupsByWorkload[key]; exists && previous != group {
			// A workload name shared by distinct Pod Groups cannot identify a single group.
			groupsByWorkload[key] = podGroup{}
			continue
		}
		groupsByWorkload[key] = group
	}
	return groupsByWorkload
}

func (client *genbuClient) attachTrafficTags(services []TrafficVirtualService, groups []podGroup, environment, token, appID string) error {
	groupsByWorkload := podGroupsByWorkload(groups)
	tagsByGroup := make(map[podGroup][]string)
	for _, service := range services {
		for _, route := range service.Routes {
			for index, destination := range route.Destinations {
				group := groupsByWorkload[[2]string{service.Namespace, destination.Workload}]
				if group.ID == 0 || group.MatchLabels == "" {
					continue
				}
				tags, cached := tagsByGroup[group]
				if !cached {
					var err error
					tags, err = client.queryTrafficGroupTags(group, environment, token, appID)
					if err != nil {
						return &ServiceTrafficGroupError{Environment: environment, GroupName: group.Name, Err: err}
					}
					tagsByGroup[group] = tags
				}
				route.Destinations[index].Tags = tags
			}
		}
	}
	return nil
}

func (client *genbuClient) queryTrafficGroupTags(group podGroup, environment, token, appID string) ([]string, error) {
	pods, err := client.queryPodsForGroup(group, environment, token, appID)
	if err != nil {
		return nil, fmt.Errorf("读取运行 Tag 失败：%w", err)
	}
	return trafficReadyTags(pods)
}

func trafficReadyTags(pods []genbuPod) ([]string, error) {
	tags := map[string]struct{}{}
	incomplete := false
	for _, pod := range pods {
		if pod.scopeMismatch {
			return nil, serviceReadScopeError("Genbu 返回了与查询环境或服务不符的 Pod")
		}
		if pod.ReadyUnknown && (pod.Phase == "" || strings.EqualFold(pod.Phase, "Running")) {
			incomplete = true
		}
		if !pod.Ready {
			continue
		}
		if pod.AppVersion == "" || strings.IndexFunc(pod.AppVersion, unicode.IsSpace) >= 0 || !validTrafficText(pod.AppVersion) {
			incomplete = true
			continue
		}
		tags[pod.AppVersion] = struct{}{}
	}
	if incomplete {
		return nil, nil
	}
	return slices.Sorted(maps.Keys(tags)), nil
}

func (client *genbuClient) queryTrafficForGroup(group podGroup, environment, token, appID string) ([]TrafficVirtualService, error) {
	if group.scopeMismatch {
		return nil, serviceReadScopeError("Genbu 返回了与查询环境或服务不符的 Pod Group")
	}
	if group.Name == "" || group.Namespace == "" || !validTrafficText(group.Name) || !validTrafficText(group.Namespace) {
		return nil, errors.New("Genbu Pod Group 缺少有效的名称或命名空间")
	}
	query := url.Values{"group_id": {strconv.Itoa(group.ID)}}
	response, _, err := client.requestJSON(http.MethodGet, client.genbuURL+VirtualServicePath+"?"+query.Encode(), nil, token, appID)
	if err != nil {
		return nil, err
	}
	record, ok := response.(map[string]any)
	if !ok {
		return nil, errors.New("VirtualService 响应格式错误")
	}
	if !matchesNamespacedServiceScope(record, group.Namespace, environment, appID) {
		return nil, serviceReadScopeError("VirtualService 响应与查询范围不符")
	}
	value, present := record["response"]
	if present && value == nil {
		return nil, nil
	}
	rows, ok := value.([]any)
	if !ok {
		return nil, errors.New("VirtualService 响应格式错误，response 不是数组")
	}

	items := make([]TrafficVirtualService, 0, len(rows))
	for index, row := range rows {
		record, ok := row.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("VirtualService 响应格式错误，第 %d 项不是对象", index+1)
		}
		if !matchesNamespacedServiceScope(record, group.Namespace, environment, appID) {
			return nil, serviceReadScopeError(fmt.Sprintf("VirtualService 第 %d 项与查询环境、服务或命名空间不符", index+1))
		}
		item, err := readTrafficVirtualService(record, group.Namespace)
		if err != nil {
			return nil, fmt.Errorf("VirtualService 第 %d 项格式错误：%w", index+1, err)
		}
		items = append(items, item)
	}
	return items, nil
}

func readTrafficVirtualService(record map[string]any, namespace string) (TrafficVirtualService, error) {
	name, nameOK := trafficString(record, "name")
	hosts, hostsOK := trafficString(record, "hosts")
	gateways, gatewaysOK := trafficString(record, "gateways")
	if name == "" || !nameOK || !hostsOK || !gatewaysOK {
		return TrafficVirtualService{}, errors.New("name、hosts 或 gateways 无效")
	}
	rows, ok := record["https"].([]any)
	if !ok {
		return TrafficVirtualService{}, errors.New("https 不是数组")
	}
	item := TrafficVirtualService{
		Namespace: namespace, Name: name, Hosts: hosts, Gateways: gateways, Routes: []TrafficRoute{},
	}
	for index, row := range rows {
		route, err := readTrafficRoute(row)
		if err != nil {
			return TrafficVirtualService{}, fmt.Errorf("第 %d 条路由：%w", index+1, err)
		}
		if len(route.Destinations) > 0 {
			item.Routes = append(item.Routes, route)
		}
	}
	return item, nil
}

func readTrafficRoute(value any) (TrafficRoute, error) {
	record, ok := value.(map[string]any)
	if !ok {
		return TrafficRoute{}, errors.New("路由不是对象")
	}
	route := TrafficRoute{Matches: []map[string]any{}, Destinations: []TrafficDestination{}}
	// Catch-all routes may omit the match conditions.
	if match := record["match"]; match != nil {
		matches, ok := match.([]any)
		if !ok {
			return TrafficRoute{}, errors.New("match 不是数组")
		}
		for _, match := range matches {
			condition, ok := match.(map[string]any)
			if !ok {
				return TrafficRoute{}, errors.New("match 包含无效匹配条件")
			}
			route.Matches = append(route.Matches, condition)
		}
	}
	destinations, ok := record["route"].([]any)
	if !ok {
		return TrafficRoute{}, errors.New("route 不是数组")
	}
	for index, raw := range destinations {
		destination, err := readTrafficDestination(raw)
		if err != nil {
			return TrafficRoute{}, fmt.Errorf("第 %d 个目标：%w", index+1, err)
		}
		route.Destinations = append(route.Destinations, destination)
	}
	return route, nil
}

func readTrafficDestination(value any) (TrafficDestination, error) {
	row, ok := value.(map[string]any)
	if !ok {
		return TrafficDestination{}, errors.New("路由目标不是对象")
	}
	target, ok := row["destination"].(map[string]any)
	if !ok {
		return TrafficDestination{}, errors.New("destination 不是对象")
	}
	host, hostOK := trafficString(target, "host")
	subset, subsetOK := trafficString(target, "subset")
	workload, workloadOK := trafficString(row, "deployments")
	if host == "" || !hostOK || !subsetOK || !workloadOK {
		return TrafficDestination{}, errors.New("host、subset 或 deployments 无效")
	}
	destination := TrafficDestination{Host: host, Subset: subset, Workload: workload}
	if row["weight"] != nil {
		weight, err := valueInt(row, "weight")
		if err != nil || weight < 0 || weight > 100 {
			return TrafficDestination{}, errors.New("weight 不是 0 到 100 的整数")
		}
		destination.Weight = &weight
	}
	return destination, nil
}

func trafficString(record map[string]any, key string) (string, bool) {
	if record[key] == nil {
		return "", true
	}
	value, ok := record[key].(string)
	value = strings.TrimSpace(value)
	return value, ok && validTrafficText(value)
}

func validTrafficText(value string) bool { return strings.IndexFunc(value, unicode.IsControl) == -1 }
