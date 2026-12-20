package production

import (
	"context"
	"errors"
	"strings"

	"silverwing-go/internal/domain"
	"silverwing-go/internal/snowball/genbuapi"
)

type ServicePodOverview struct {
	Service          string            `json:"service"`
	Environment      string            `json:"environment"`
	Pods             []RuntimePod      `json:"pods"`
	Groups           []ServicePodGroup `json:"groups"`
	TrafficStatus    string            `json:"traffic_status"`
	Incomplete       bool              `json:"incomplete,omitempty"`
	UnmatchedTraffic bool              `json:"unmatched_traffic,omitempty"`
	MultipleRoutes   bool              `json:"-"`
}

type ServicePodGroup struct {
	Namespace string                   `json:"namespace"`
	GroupName string                   `json:"group_name"`
	Tag       *string                  `json:"tag"`
	Tags      []string                 `json:"tags,omitempty"`
	Ready     *int                     `json:"ready"`
	Total     *int                     `json:"total"`
	Traffic   []ServicePodGroupTraffic `json:"traffic"`
	Pods      []RuntimePod             `json:"-"`
}

type ServicePodGroupTraffic = genbuapi.PodOverviewTraffic

func (g NativeGenbu) PodOverview(ctx context.Context, cfg domain.AppConfig, env, service string) (ServicePodOverview, error) {
	env, err := serviceEnvironment(env)
	if err != nil {
		return ServicePodOverview{}, err
	}
	service = strings.TrimSpace(service)
	if !genbuName(service) {
		return ServicePodOverview{}, errors.New("请先配置有效的 Genbu 服务名")
	}
	ctx, client, err := g.client(ctx, cfg)
	if err != nil {
		return ServicePodOverview{}, err
	}
	wire, err := client.QueryServicePodOverview(ctx, genbuapi.ServicePodsRequest{Service: service, Environment: env})
	if scopeErr := checkGenbuReadScope(ctx); scopeErr != nil {
		return ServicePodOverview{}, scopeErr
	}
	if err != nil {
		return ServicePodOverview{}, genbuReadError(ctx, cfg, client, err)
	}
	if genbuResponseEnvironment(wire.Environment) != env || wire.Service != genbuapi.ResolveService(service).Name {
		return ServicePodOverview{}, errors.New("Genbu 返回的 Pod 概览服务或环境不匹配")
	}
	return summarizePodOverview(wire, env)
}

func summarizePodOverview(wire genbuapi.ServicePodOverview, env string) (ServicePodOverview, error) {
	result := ServicePodOverview{
		Service: wire.Service, Environment: env, Pods: []RuntimePod{},
		Groups: make([]ServicePodGroup, 0, len(wire.Groups)), TrafficStatus: "ok",
		MultipleRoutes: wire.MultipleRoutes, UnmatchedTraffic: wire.UnmatchedTraffic,
	}
	if wire.TrafficUnavailable {
		result.TrafficStatus = "unavailable"
	}
	seen := map[[2]string]bool{}
	for _, group := range wire.Groups {
		summary := ServicePodGroup{Namespace: group.Namespace, GroupName: group.Name, Traffic: group.Traffic}
		if len(group.Tags) == 1 {
			summary.Tag = &group.Tags[0]
		} else {
			summary.Tags = group.Tags
		}
		if group.Pods == nil {
			result.Incomplete = true
		} else {
			if err := summarizeGroupPods(group.Pods, &summary); err != nil {
				return ServicePodOverview{}, err
			}
			for _, pod := range summary.Pods {
				key := [2]string{pod.Namespace, pod.Name}
				if !seen[key] {
					seen[key] = true
					result.Pods = append(result.Pods, pod)
				}
			}
		}
		result.Groups = append(result.Groups, summary)
	}
	return result, nil
}

func summarizeGroupPods(wire []genbuapi.Pod, group *ServicePodGroup) error {
	pods := make([]RuntimePod, 0, len(wire))
	seen := make(map[[2]string]bool, len(wire))
	ready, readyUnknown := 0, false
	for _, pod := range wire {
		item, err := runtimeGenbuPod(pod)
		if err != nil {
			return err
		}
		key := [2]string{item.Namespace, item.Name}
		if seen[key] {
			continue
		}
		seen[key] = true
		pods = append(pods, item)
		if item.Ready {
			ready++
		}
		readyUnknown = readyUnknown || item.ReadyUnknown
	}
	group.Pods = pods
	total := len(pods)
	group.Total = &total
	if !readyUnknown {
		group.Ready = &ready
	}
	return nil
}
