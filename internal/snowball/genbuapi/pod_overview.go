package genbuapi

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ServicePodOverview combines Pod Group state with its VirtualService rules.
type ServicePodOverview struct {
	Service            string
	Environment        string
	Groups             []PodOverviewGroup
	TrafficUnavailable bool
	MultipleRoutes     bool
	UnmatchedTraffic   bool
}

type PodOverviewGroup struct {
	Namespace string
	Name      string
	Pods      []Pod // A nil slice means the Pod read could not be confirmed.
	Tags      []string
	Traffic   []PodOverviewTraffic // A nil slice means traffic could not be confirmed.
}

type PodOverviewTraffic struct {
	Source  string           `json:"source"`
	Rule    int              `json:"rule"`
	Matches []map[string]any `json:"matches,omitempty"`
	Weight  *int             `json:"weight"`
}

// QueryServicePodOverview reads the selected service's Pod Groups once and uses
// each group's Pod response for both details and the running Tag summary.
func (client *Client) QueryServicePodOverview(ctx context.Context, request ServicePodsRequest) (ServicePodOverview, error) {
	environment, err := normalizeEnvironmentName(request.Environment)
	if err != nil {
		return ServicePodOverview{}, err
	}
	service := strings.TrimSpace(request.Service)
	if service == "" {
		return ServicePodOverview{}, errors.New("请指定 Genbu 服务")
	}
	var result ServicePodOverview
	err = client.requestToken(ctx, func(worker *genbuClient, token string) error {
		secrets := []string{client.ConfigSnapshot().Password, token}
		var err error
		result, err = worker.queryServicePodOverview(service, environment, token, secrets)
		return err
	})
	return result, err
}

func (client *genbuClient) queryServicePodOverview(service, environment, token string, secrets []string) (ServicePodOverview, error) {
	resolved, err := client.resolveServiceContext(service, token)
	if err != nil {
		return ServicePodOverview{}, err
	}
	groups, err := client.queryPodGroups(environment, token, resolved.AppID)
	if err != nil {
		return ServicePodOverview{}, fmt.Errorf("%s Pod Group 列表查询失败：%w", environment, err)
	}
	groups, err = distinctOverviewGroups(groups)
	if err != nil {
		return ServicePodOverview{}, err
	}
	result := ServicePodOverview{Service: resolved.Name, Environment: environment, Groups: make([]PodOverviewGroup, 0, len(groups))}
	for _, group := range groups {
		item := PodOverviewGroup{Namespace: group.Namespace, Name: group.Name}
		if group.MatchLabels != "" && group.Namespace != "" {
			pods, err := client.queryPodsForGroup(group, environment, token, resolved.AppID)
			if err := client.ctx.Err(); err != nil {
				return ServicePodOverview{}, err
			}
			if err == nil {
				item.Tags, err = trafficReadyTags(pods)
			}
			if isHardPodOverviewReadError(err) {
				return ServicePodOverview{}, fmt.Errorf("%s Pod Group %q 的 Pod 查询失败：%w", environment, group.Name, err)
			}
			if err == nil {
				item.Pods = pods
			}
		}
		result.Groups = append(result.Groups, item)
	}
	virtualServices, err := client.queryTrafficForGroups(groups, environment, token, resolved.AppID)
	if err := client.ctx.Err(); err != nil {
		return ServicePodOverview{}, err
	}
	if isHardPodOverviewReadError(err) {
		return ServicePodOverview{}, err
	}
	if err != nil {
		result.TrafficUnavailable = true
		return result, nil
	}
	prepareTrafficRoutes(virtualServices, secrets)
	attachPodOverviewTraffic(&result, groups, virtualServices)
	return result, nil
}

func distinctOverviewGroups(groups []podGroup) ([]podGroup, error) {
	byID := make(map[int]podGroup, len(groups))
	distinct := groups[:0]
	for _, group := range groups {
		if group.scopeMismatch {
			return nil, serviceReadScopeError("Genbu 返回了与查询环境或服务不符的 Pod Group")
		}
		if !validTrafficText(group.Namespace) || !validTrafficText(group.Name) {
			return nil, fmt.Errorf("Genbu Pod Group %d 的名称或命名空间无效", group.ID)
		}
		if existing, found := byID[group.ID]; found {
			if existing != group {
				return nil, fmt.Errorf("Genbu Pod Group %d 的数据不一致，请重新查询", group.ID)
			}
			continue
		}
		byID[group.ID] = group
		distinct = append(distinct, group)
	}
	return distinct, nil
}

func isHardPodOverviewReadError(err error) bool {
	var scope serviceReadScopeError
	var notSent RequestNotSentError
	return errors.As(err, &scope) || errors.As(err, &notSent) || isAuthenticationError(err)
}

func attachPodOverviewTraffic(overview *ServicePodOverview, groups []podGroup, services []TrafficVirtualService) {
	groupsByWorkload := podGroupsByWorkload(groups)
	indexByID := make(map[int]int, len(groups))
	for index, group := range groups {
		indexByID[group.ID] = index
		overview.Groups[index].Traffic = []PodOverviewTraffic{}
	}
	routeCount := 0
	for _, service := range services {
		source := service.Namespace + "/" + service.Name
		for index, route := range service.Routes {
			routeCount++
			for _, destination := range route.Destinations {
				group := groupsByWorkload[[2]string{service.Namespace, destination.Workload}]
				if group.ID == 0 {
					overview.UnmatchedTraffic = true
					continue
				}
				item := &overview.Groups[indexByID[group.ID]]
				traffic := PodOverviewTraffic{Source: source, Rule: index + 1, Matches: route.Matches, Weight: destination.Weight}
				item.Traffic = appendPodOverviewRoute(item.Traffic, traffic)
			}
		}
	}
	overview.MultipleRoutes = routeCount > 1
}

func appendPodOverviewRoute(routes []PodOverviewTraffic, traffic PodOverviewTraffic) []PodOverviewTraffic {
	if len(routes) > 0 {
		last := &routes[len(routes)-1]
		if last.Source == traffic.Source && last.Rule == traffic.Rule {
			var total *int
			if last.Weight != nil && traffic.Weight != nil {
				weight := *last.Weight + *traffic.Weight
				if weight <= 100 {
					total = &weight
				}
			}
			last.Weight = total
			return routes
		}
	}
	return append(routes, traffic)
}
