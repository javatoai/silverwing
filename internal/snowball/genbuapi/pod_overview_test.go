package genbuapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestQueryServicePodOverviewReadsPodsAndSharedTrafficOnce(t *testing.T) {
	const mixedPods = `{"code":20000,"response":[
		{"pod_name":"a-old","app_version":"1.0.9.beta-1","phase":"Running","ready":true,"restart_count":0},
		{"pod_name":"a-new","app_version":"1.0.10","phase":"Running","ready":true,"restart_count":0},
		{"pod_name":"a-unready","app_version":"1.0.11","phase":"Pending","ready":false,"restart_count":0}
	]}`
	client, reads := newTrafficFixtureClient(t, "UAT", trafficUATGroups, map[string]string{
		"4294": trafficUATFixture,
		"4558": strings.Replace(trafficUATFixture, `"replicas":1`, `"replicas":2`, 1),
	}, map[string]string{
		"4294": mixedPods,
		"4558": trafficReadyPodFixture("UAT", "1.0.8.beta-2"),
	})
	got, err := client.QueryServicePodOverview(t.Context(), ServicePodsRequest{Service: "data-sync-service", Environment: "uat"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Service != "bp-data-sync-service" || got.Environment != "UAT" || len(got.Groups) != 2 ||
		got.TrafficUnavailable || got.MultipleRoutes || got.UnmatchedTraffic {
		t.Fatalf("unexpected overview scope: %#v", got)
	}
	wantMatches := []map[string]any{{"uri": map[string]any{"prefix": "/data-sync-service"}}}
	for index, want := range []struct {
		name   string
		tags   []string
		pods   int
		weight int
	}{
		{"bp-data-sync-service-sidecar-a", []string{"1.0.10", "1.0.9.beta-1"}, 3, 90},
		{"bp-data-sync-service-sidecar-b", []string{"1.0.8.beta-2"}, 1, 10},
	} {
		group := got.Groups[index]
		if group.Name != want.name || group.Namespace != "bp" || len(group.Pods) != want.pods || !slices.Equal(group.Tags, want.tags) {
			t.Fatalf("unexpected group or versions: %#v", group)
		}
		if len(group.Traffic) != 1 {
			t.Fatalf("duplicated shared VirtualService: %#v", group.Traffic)
		}
		rule := group.Traffic[0]
		if rule.Source != "bp/bp-data-sync-service-sidecar-svc" || rule.Rule != 1 ||
			!reflect.DeepEqual(rule.Matches, wantMatches) || rule.Weight == nil || *rule.Weight != want.weight {
			t.Fatalf("unexpected traffic rule: %#v", rule)
		}
	}
	requests := trafficFixtureRequests(reads)
	want := []string{
		podGroupPath + "?env=UAT",
		trafficPodRequest("4294", "bp", "UAT", "app=fixture-a"),
		trafficPodRequest("4558", "bp", "UAT", "app=fixture-b"),
		VirtualServicePath + "?group_id=4294",
		VirtualServicePath + "?group_id=4558",
	}
	slices.Sort(requests)
	slices.Sort(want)
	if !slices.Equal(requests, want) {
		t.Fatalf("requests = %v, want one read per group and resource %v", requests, want)
	}
}

func TestQueryServicePodsValidatesOptionalGroupEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, envelope, pod string
		valid               bool
	}{
		{name: "legacy response without group fields", valid: true},
		{name: "matching aliases", envelope: `"group_id":4295,`, pod: `"groupId":"4295",`, valid: true},
		{name: "wrong response group", envelope: `"groupId":402,`},
		{name: "wrong Pod group", pod: `"group_id":"402",`},
		{name: "contradictory aliases", pod: `"group_id":4295,"groupId":402,`},
		{name: "explicit null group", envelope: `"group_id":null,`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := newTrafficFixtureClient(t, "PRD", trafficPRODGroups, nil, map[string]string{
				"4295": `{"code":20000,` + tc.envelope + `"response":[{` + tc.pod + `"pod_name":"runtime","restart_count":0,"phase":"Running","ready":true}]}`,
			})
			result, err := client.QueryServicePods(t.Context(), ServicePodsRequest{Service: "data-sync-service", Environment: "prod"})
			if tc.valid {
				if err != nil || len(result.Pods) != 1 || result.Pods[0].GroupID != 4295 {
					t.Fatalf("compatible Pod response lost the queried group: %+v, %v", result, err)
				}
			} else if err == nil || len(result.Pods) != 0 {
				t.Fatalf("conflicting Pod scope was accepted: %+v, %v", result, err)
			}
		})
	}
}

func TestQueryServicePodOverviewSeparatesKnownEmptyAndUnknownPods(t *testing.T) {
	route := strings.Replace(trafficPRODFixture, "bp-istio-prod", "bp-istio-uat", 1)
	client, _ := newTrafficFixtureClient(t, "UAT", trafficUATGroups, map[string]string{
		"4294": route,
		"4558": `{"code":20000,"response":[]}`,
	}, map[string]string{
		"4294": `{"code":20000,"response":[]}`,
		"4558": "",
	})
	got, err := client.QueryServicePodOverview(t.Context(), ServicePodsRequest{Service: "data-sync-service", Environment: "uat"})
	if err != nil || got.TrafficUnavailable || len(got.Groups) != 2 {
		t.Fatalf("expected both groups with known traffic: %#v, %v", got, err)
	}
	empty, unknown := got.Groups[0], got.Groups[1]
	if empty.Pods == nil || len(empty.Pods) != 0 || len(empty.Traffic) != 1 || empty.Traffic[0].Weight == nil || *empty.Traffic[0].Weight != 100 {
		t.Fatalf("expected confirmed zero Pods and 100%% from the single-destination rule: %#v", empty)
	}
	if unknown.Pods != nil || unknown.Traffic == nil || len(unknown.Traffic) != 0 {
		t.Fatalf("expected unknown Pods and known unassociated traffic: %#v", unknown)
	}
}

func TestQueryServicePodOverviewKeepsEachRouteAndSumsMatchingDestinations(t *testing.T) {
	const fixture = `{"code":20000,"response":[{"name":"routes","https":[
		{"match":[{"uri":{"prefix":"/gray"},"headers":{"authorization":{"exact":"secret-header"}}}],"route":[
			{"destination":{"host":"backend","subset":"a"},"deployments":"bp-data-sync-service-sidecar-a","weight":30},
			{"destination":{"host":"backend-2","subset":"a"},"deployments":"bp-data-sync-service-sidecar-a","weight":20},
			{"destination":{"host":"other","subset":"b"},"deployments":"untracked","weight":50}
		]},
		{"match":[{"uri":{"prefix":"/api"}}],"route":[
			{"destination":{"host":"backend","subset":"a"},"deployments":"bp-data-sync-service-sidecar-a","weight":90},
			{"destination":{"host":"backend-2","subset":"a"},"deployments":"bp-data-sync-service-sidecar-a","weight":90}
		]},
		{"route":[{"destination":{"host":"backend","subset":"a"},"deployments":"bp-data-sync-service-sidecar-a","weight":0}]}
	]}]}`
	client, _ := newTrafficFixtureClient(t, "PRD", trafficPRODGroups, map[string]string{"4295": fixture}, map[string]string{
		"4295": trafficReadyPodFixture("PRD", "stable"),
	})
	got, err := client.QueryServicePodOverview(t.Context(), ServicePodsRequest{Service: "data-sync-service", Environment: "prod"})
	if err != nil || got.Environment != "PRD" || !got.MultipleRoutes || !got.UnmatchedTraffic || got.TrafficUnavailable || len(got.Groups) != 1 {
		t.Fatalf("unexpected overview for multiple routes and an unmatched target: %#v, %v", got, err)
	}
	routes := got.Groups[0].Traffic
	if len(routes) != 3 || routes[0].Rule != 1 || routes[1].Rule != 2 || routes[2].Rule != 3 ||
		routes[0].Weight == nil || *routes[0].Weight != 50 || routes[1].Weight != nil || routes[2].Weight == nil || *routes[2].Weight != 0 {
		t.Fatalf("expected separate routes with summed, unknown and explicitly zero weights: %#v", routes)
	}
	encoded, err := json.Marshal(routes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "secret-header") || !strings.Contains(string(encoded), `"matches":[{"`) ||
		!strings.Contains(string(encoded), `"source":"bp/routes","rule":3,"weight":0`) || !strings.Contains(string(encoded), `"weight":null`) {
		t.Fatalf("route matches or JSON fields are invalid: %s", encoded)
	}
}

func TestQueryServicePodOverviewRetainsPodsOnTrafficFailure(t *testing.T) {
	for _, tc := range []struct {
		name, secondRoute string
	}{
		{"HTTP failure", ""},
		{"inconsistent shared rule", strings.Replace(trafficUATFixture, `"weight":10`, `"weight":20`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := newTrafficFixtureClient(t, "UAT", trafficUATGroups, map[string]string{"4294": trafficUATFixture, "4558": tc.secondRoute}, map[string]string{
				"4294": trafficReadyPodFixture("UAT", "stable"),
				"4558": trafficReadyPodFixture("UAT", "canary"),
			})
			got, err := client.QueryServicePodOverview(t.Context(), ServicePodsRequest{Service: "data-sync-service", Environment: "uat"})
			if err != nil || !got.TrafficUnavailable || len(got.Groups) != 2 {
				t.Fatalf("expected usable Pod results and unavailable traffic: %#v, %v", got, err)
			}
			for _, item := range got.Groups {
				if item.Traffic != nil || len(item.Pods) != 1 || !item.Pods[0].Ready || !slices.Equal(item.Tags, []string{item.Pods[0].AppVersion}) {
					t.Fatalf("expected verified Pods without uncertain route weights: %#v", item)
				}
			}
		})
	}
}

func TestQueryServicePodOverviewRejectsCrossScopeAndAuthenticationResults(t *testing.T) {
	ready := trafficReadyPodFixture("PRD", "stable")
	const unauthorized = `{"code":401,"message":"fixture unauthorized"}`
	for _, tc := range []struct {
		name, groups, pods, traffic string
		wantAuth                    bool
	}{
		{"cross-environment group", strings.Replace(trafficPRODGroups, `"PRD"`, `"UAT"`, 1), ready, trafficPRODFixture, false},
		{"cross-environment Pod", trafficPRODGroups, trafficReadyPodFixture("UAT", "foreign"), trafficPRODFixture, false},
		{"cross-environment rule", trafficPRODGroups, ready, strings.Replace(trafficPRODFixture, `"name":`, `"env":"UAT","name":`, 1), false},
		{"Pod authentication", trafficPRODGroups, unauthorized, trafficPRODFixture, true},
		{"traffic authentication", trafficPRODGroups, ready, unauthorized, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := newTrafficFixtureClient(t, "PRD", tc.groups, map[string]string{"4295": tc.traffic}, map[string]string{"4295": tc.pods})
			got, err := client.QueryServicePodOverview(t.Context(), ServicePodsRequest{Service: "data-sync-service", Environment: "prod"})
			var scopeError serviceReadScopeError
			if IsAuthenticationError(err) != tc.wantAuth || errors.As(err, &scopeError) == tc.wantAuth || got.Groups != nil {
				t.Fatalf("expected a hard authorization or scope error without partial data: %#v, %v", got, err)
			}
		})
	}
}

func TestQueryServicePodOverviewTreatsTransportTimeoutAsUnavailableTraffic(t *testing.T) {
	client, _ := newTrafficFixtureClient(t, "PRD", trafficPRODGroups, nil, map[string]string{
		"4295": trafficReadyPodFixture("PRD", "stable"),
	})
	base := client.httpClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.httpClient.Transport = configEditTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == VirtualServicePath {
			return nil, context.DeadlineExceeded
		}
		return base.RoundTrip(request)
	})
	got, err := client.QueryServicePodOverview(t.Context(), ServicePodsRequest{Service: "data-sync-service", Environment: "prod"})
	if err != nil || !got.TrafficUnavailable || len(got.Groups) != 1 || len(got.Groups[0].Pods) != 1 {
		t.Fatalf("expected verified Pod after only the traffic request timed out: %#v, %v", got, err)
	}
}
