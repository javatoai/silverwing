package genbuapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

const trafficUATFixture = `{"code":20000,"response":[{
	"name":"bp-data-sync-service-sidecar-svc","hosts":"bp-istio-uat.snbint.com","gateways":"bp-istio-uat",
	"https":[{"match":[{"uri":{"prefix":"/data-sync-service"}}],"route":[
		{"destination":{"host":"bp-data-sync-service-sidecar-svc","subset":"b"},"deployments":"bp-data-sync-service-sidecar-b","weight":10,"replicas":1,"created_time":"2026-12-09 10:23:43"},
		{"destination":{"host":"bp-data-sync-service-sidecar-svc","subset":"a"},"deployments":"bp-data-sync-service-sidecar-a","weight":90,"replicas":1,"created_time":"2026-08-26 17:44:51"}
	]}]
}]}`

const trafficPRODFixture = `{"code":20000,"response":[{
	"name":"bp-data-sync-service-sidecar-svc","gateways":"bp-istio-prod",
	"https":[{"match":[{"uri":{"prefix":"/data-sync-service"}}],"route":[
		{"destination":{"host":"bp-data-sync-service-sidecar-svc","subset":"a"},"deployments":"bp-data-sync-service-sidecar-a","replicas":1,"created_time":"2026-08-26 18:02:15"}
	]}]
}]}`

const trafficUATGroups = `{"code":20000,"response":{"groups":[
	{"group_id":4294,"pod_group_name":"bp-data-sync-service-sidecar-a","k8s_namespace":"bp","match_labels":"app=fixture-a","env":"UAT","app_id":11020055},
	{"group_id":4558,"pod_group_name":"bp-data-sync-service-sidecar-b","k8s_namespace":"bp","match_labels":"app=fixture-b","env":"UAT","app_id":11020055}
]}}`

const trafficPRODGroups = `{"code":20000,"response":{"groups":[
	{"group_id":4295,"pod_group_name":"bp-data-sync-service-sidecar-a","k8s_namespace":"bp","match_labels":"app=fixture-a","env":"PRD","app_id":11020055}
]}}`

func TestQueryServiceTrafficEnvironmentWeightsAndTags(t *testing.T) {
	ten, ninety, fullWeight := 10, 90, 100
	for _, tc := range []struct {
		env, wireEnv, groups string
		bodies               map[string]string
		pods                 map[string]string
		ids                  []string
		podReads             []string
		want                 []TrafficDestination
	}{
		{
			env: "uat", wireEnv: "UAT", groups: trafficUATGroups, ids: []string{"4294", "4558"},
			bodies: map[string]string{
				"4294": trafficUATFixture,
				// Replica counts and creation times do not change route weights.
				"4558": strings.NewReplacer(`"replicas":1`, `"replicas":2`, "17:44:51", "17:45:01").Replace(trafficUATFixture),
			},
			pods: map[string]string{
				"4294": trafficReadyPodFixture("UAT", "1.0.9.beta-1"),
				"4558": trafficReadyPodFixture("UAT", "1.0.8.beta-2"),
			},
			podReads: []string{
				trafficPodRequest("4558", "bp", "UAT", "app=fixture-b"),
				trafficPodRequest("4294", "bp", "UAT", "app=fixture-a"),
			},
			want: []TrafficDestination{
				{Host: "bp-data-sync-service-sidecar-svc", Subset: "b", Workload: "bp-data-sync-service-sidecar-b", Weight: &ten, Tags: []string{"1.0.8.beta-2"}},
				{Host: "bp-data-sync-service-sidecar-svc", Subset: "a", Workload: "bp-data-sync-service-sidecar-a", Weight: &ninety, Tags: []string{"1.0.9.beta-1"}},
			},
		},
		{
			env: "prod", wireEnv: "PRD", groups: trafficPRODGroups, ids: []string{"4295"},
			bodies:   map[string]string{"4295": trafficPRODFixture},
			pods:     map[string]string{"4295": trafficReadyPodFixture("PRD", "1.0.10")},
			podReads: []string{trafficPodRequest("4295", "bp", "PRD", "app=fixture-a")},
			want: []TrafficDestination{
				{Host: "bp-data-sync-service-sidecar-svc", Subset: "a", Workload: "bp-data-sync-service-sidecar-a", Weight: &fullWeight, Tags: []string{"1.0.10"}},
			},
		},
	} {
		t.Run(tc.env, func(t *testing.T) {
			client, reads := newTrafficFixtureClient(t, tc.wireEnv, tc.groups, tc.bodies, tc.pods)
			got, err := client.QueryServiceTraffic(t.Context(), ServiceTrafficRequest{Service: "data-sync-service", Environment: tc.env})
			if err != nil {
				t.Fatal(err)
			}
			if got.Service != "bp-data-sync-service" || got.Environment != tc.wireEnv || len(got.VirtualServices) != 1 {
				t.Fatalf("unexpected scoped snapshot or duplicated resource: %#v", got)
			}
			resource := got.VirtualServices[0]
			if resource.Namespace != "bp" || resource.Name != "bp-data-sync-service-sidecar-svc" || len(resource.Routes) != 1 {
				t.Fatalf("unexpected resource: %#v", resource)
			}
			rule := resource.Routes[0]
			wantMatches := []map[string]any{{"uri": map[string]any{"prefix": "/data-sync-service"}}}
			if !reflect.DeepEqual(rule.Matches, wantMatches) || !reflect.DeepEqual(rule.Destinations, tc.want) {
				t.Fatalf("unexpected route: %#v", rule)
			}

			wantReads := []string{podGroupPath + "?env=" + tc.wireEnv}
			for _, id := range tc.ids {
				wantReads = append(wantReads, VirtualServicePath+"?group_id="+id)
			}
			wantReads = append(wantReads, tc.podReads...)
			if got := trafficFixtureRequests(reads); !reflect.DeepEqual(got, wantReads) {
				t.Fatalf("got requests %v, want %v", got, wantReads)
			}
		})
	}
}

func TestQueryServiceTrafficDistinctRulesWeightDefaultsAndRedaction(t *testing.T) {
	fixture := `{"code":20000,"response":[{"name":"routes","https":[
		{"match":[{"uri":{"prefix":"/gray"},"headers":{
			"x-segment":{"exact":"trial"},
			"Authorization":{"exact":"test-authorization-value"},
			"cookie":{"regex":"test-cookie-value"},
			"x-api-key":{"exact":"test-key-value"}
		}}],"route":[{"destination":{"host":"backend","subset":"pre"},"deployments":"trial","weight":0}]},
		{"match":[{"uri":{"prefix":"/api"}}],"route":[{"destination":{"host":"backend","subset":"stable"},"weight":null}]},
		{"route":[{"destination":{"host":"fallback"}},{"destination":{"host":"secondary"},"weight":50}]}
	]}]}`
	client, _ := newTrafficFixtureClient(t, "PRD", trafficPRODGroups, map[string]string{"4295": fixture}, nil)
	got, err := client.QueryServiceTraffic(t.Context(), ServiceTrafficRequest{Service: "bp-data-sync-service", Environment: "prod"})
	if err != nil || len(got.VirtualServices) != 1 || len(got.VirtualServices[0].Routes) != 3 {
		t.Fatalf("expected three separate rules, got %#v, %v", got, err)
	}
	rules := got.VirtualServices[0].Routes
	zero := rules[0].Destinations[0].Weight
	full := rules[1].Destinations[0].Weight
	configured := rules[2].Destinations[1].Weight
	if zero == nil || *zero != 0 || full == nil || *full != 100 || rules[2].Destinations[0].Weight != nil ||
		configured == nil || *configured != 50 {
		t.Fatalf("single-target defaults or explicit weights were not preserved: %#v", rules)
	}
	if len(rules[2].Matches) != 0 {
		t.Fatalf("catch-all rule has unexpected matches: %#v", rules[2].Matches)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"weight":0`, `"weight":100`, `"weight":null`, `"x-segment":{"exact":"trial"}`, `"prefix":"/gray"`, `"prefix":"/api"`} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("JSON misses %s", want)
		}
	}
	for _, sensitive := range []string{"test-authorization-value", "test-cookie-value", "test-key-value"} {
		if strings.Contains(string(encoded), sensitive) {
			t.Error("JSON includes an unredacted header match")
		}
	}
}

func TestQueryServiceTrafficEmptyResult(t *testing.T) {
	for _, tc := range []struct {
		name, body string
	}{
		{"empty response", `{"code":20000,"response":[]}`},
		{"null response", `{"code":20000,"response":null}`},
		{"no routes", `{"code":20000,"response":[{"name":"no-routes","https":[]}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := newTrafficFixtureClient(t, "PRD", trafficPRODGroups, map[string]string{"4295": tc.body}, nil)
			got, err := client.QueryServiceTraffic(t.Context(), ServiceTrafficRequest{Service: "bp-data-sync-service", Environment: "prod"})
			if err != nil || got.VirtualServices == nil || len(got.VirtualServices) != 0 {
				t.Fatalf("expected an empty array, got %#v, %v", got, err)
			}
		})
	}
}

func TestQueryServiceTrafficRejectsInvalidGroupResults(t *testing.T) {
	for _, tc := range []struct {
		name, groups, body, detail string
	}{
		{"http failure", trafficPRODGroups, "", "HTTP 503"},
		{"wrong environment", strings.Replace(trafficPRODGroups, `"PRD"`, `"UAT"`, 1), trafficPRODFixture, "环境或服务不符"},
		{"wrong app", strings.Replace(trafficPRODGroups, `11020055`, `11020056`, 1), trafficPRODFixture, "环境或服务不符"},
		{"invalid group namespace", strings.Replace(trafficPRODGroups, `"bp"`, `"bp\u001brd"`, 1), trafficPRODFixture, "缺少有效的名称或命名空间"},
		{"wrong response namespace", trafficPRODGroups, strings.Replace(trafficPRODFixture, `"name":`, `"namespace":"other","name":`, 1), "命名空间不符"},
		{"wrong response environment", trafficPRODGroups, strings.Replace(trafficPRODFixture, `"name":`, `"env":"UAT","name":`, 1), "环境、服务或命名空间不符"},
		{"missing response", trafficPRODGroups, `{"code":20000}`, "response 不是数组"},
		{"invalid weight", trafficPRODGroups, strings.Replace(trafficPRODFixture, `"replicas":1`, `"weight":false`, 1), "weight 不是"},
		{"invalid workload", trafficPRODGroups, strings.Replace(trafficPRODFixture, `"deployments":"bp-data-sync-service-sidecar-a"`, `"deployments":"bp\nworkload"`, 1), "deployments 无效"},
		{"non-object condition", trafficPRODGroups, strings.Replace(trafficPRODFixture, `{"uri":{"prefix":"/data-sync-service"}}`, `false`, 1), "无效匹配条件"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, reads := newTrafficFixtureClient(t, "PRD", tc.groups, map[string]string{"4295": tc.body}, nil)
			got, err := client.QueryServiceTraffic(t.Context(), ServiceTrafficRequest{Service: "bp-data-sync-service", Environment: "prod"})
			var groupErr *ServiceTrafficGroupError
			if !errors.As(err, &groupErr) || groupErr.Environment != "PRD" || groupErr.GroupName != "bp-data-sync-service-sidecar-a" ||
				!strings.Contains(groupErr.Err.Error(), tc.detail) || got.VirtualServices != nil {
				t.Fatalf("expected group-scoped %q failure without partial results, got %#v, %v", tc.detail, got, err)
			}
			if tc.groups != trafficPRODGroups {
				if got := trafficFixtureRequests(reads); !reflect.DeepEqual(got, []string{podGroupPath + "?env=PRD"}) {
					t.Fatalf("queried a route in an invalid group: %v", got)
				}
			}
		})
	}
}

func TestQueryServiceTrafficRejectsInconsistentSharedRules(t *testing.T) {
	withSensitiveMatch := strings.Replace(trafficUATFixture, `"uri":`, `"headers":{"authorization":{"exact":"fixture-first-auth-value"}},"uri":`, 1)
	for _, tc := range []struct {
		name, first, second string
	}{
		{"weight changed", trafficUATFixture, strings.Replace(trafficUATFixture, `"weight":10`, `"weight":20`, 1)},
		{"masked condition changed", withSensitiveMatch, strings.Replace(withSensitiveMatch, "fixture-first-auth-value", "fixture-second-auth-value", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := newTrafficFixtureClient(t, "UAT", trafficUATGroups, map[string]string{"4294": tc.first, "4558": tc.second}, nil)
			got, err := client.QueryServiceTraffic(t.Context(), ServiceTrafficRequest{Service: "bp-data-sync-service", Environment: "uat"})
			var groupErr *ServiceTrafficGroupError
			if !errors.As(err, &groupErr) || groupErr.GroupName != "bp-data-sync-service-sidecar-b" ||
				!strings.Contains(err.Error(), "请重新查询") || got.VirtualServices != nil ||
				strings.Contains(err.Error(), "auth-value") {
				t.Fatalf("shared route mismatch was not reported safely: %#v, %v", got, err)
			}
		})
	}
}

func TestQueryServiceTrafficSeparatesNamespaces(t *testing.T) {
	// Read a resource of the same name in each namespace.
	groups := strings.Replace(trafficUATGroups, `"bp-data-sync-service-sidecar-b","k8s_namespace":"bp"`, `"bp-data-sync-service-sidecar-b","k8s_namespace":"other"`, 1)
	client, reads := newTrafficFixtureClient(t, "UAT", groups, map[string]string{"4294": trafficUATFixture, "4558": trafficUATFixture}, map[string]string{
		"4294": trafficReadyPodFixture("UAT", "1.0.9.beta-1"),
		"4558": trafficReadyPodFixture("UAT", "1.0.8.beta-2"),
	})
	got, err := client.QueryServiceTraffic(t.Context(), ServiceTrafficRequest{Service: "bp-data-sync-service", Environment: "uat"})
	if err != nil || len(got.VirtualServices) != 2 || got.VirtualServices[0].Namespace != "bp" || got.VirtualServices[1].Namespace != "other" {
		t.Fatalf("distinct namespaced routes were not preserved: %#v, %v", got, err)
	}
	bp := got.VirtualServices[0].Routes[0].Destinations
	other := got.VirtualServices[1].Routes[0].Destinations
	if len(bp[0].Tags) != 0 || !reflect.DeepEqual(bp[1].Tags, []string{"1.0.9.beta-1"}) ||
		!reflect.DeepEqual(other[0].Tags, []string{"1.0.8.beta-2"}) || len(other[1].Tags) != 0 {
		t.Fatalf("traffic targets inherited Tags from another namespace: %#v, %#v", bp, other)
	}
	wantReads := []string{podGroupPath + "?env=UAT", VirtualServicePath + "?group_id=4294", VirtualServicePath + "?group_id=4558",
		trafficPodRequest("4294", "bp", "UAT", "app=fixture-a"), trafficPodRequest("4558", "other", "UAT", "app=fixture-b")}
	if requests := trafficFixtureRequests(reads); !reflect.DeepEqual(requests, wantReads) {
		t.Fatalf("unexpected namespace-scoped requests: %v", requests)
	}
}

func TestQueryServiceTrafficReusesMixedTagLookupForRepeatedTargets(t *testing.T) {
	fixture := `{"code":20000,"response":[{"name":"routes","https":[
		{"match":[{"uri":{"prefix":"/api"}}],"route":[
			{"destination":{"host":"backend","subset":"a"},"deployments":"bp-data-sync-service-sidecar-a","weight":60},
			{"destination":{"host":"backend","subset":"b"},"deployments":"untracked","weight":40}
		]},
		{"route":[{"destination":{"host":"backend","subset":"a"},"deployments":"bp-data-sync-service-sidecar-a"}]}
	]}]}`
	pods := `{"code":20000,"response":[
		{"pod_name":"new","app_version":"1.0.10","phase":"Running","ready":true,"restart_count":0},
		{"pod_name":"stable","app_version":"1.0.9.beta-1","phase":"Running","ready":true,"restart_count":0},
		{"pod_name":"duplicate","app_version":"1.0.10","phase":"Running","ready":true,"restart_count":0},
		{"pod_name":"waiting","app_version":"1.0.11","phase":"Running","ready":false,"restart_count":0}
	]}`
	client, reads := newTrafficFixtureClient(t, "PRD", trafficPRODGroups, map[string]string{"4295": fixture}, map[string]string{"4295": pods})
	result, err := client.QueryServiceTraffic(t.Context(), ServiceTrafficRequest{Service: "bp-data-sync-service", Environment: "prod"})
	if err != nil {
		t.Fatal(err)
	}
	routes := result.VirtualServices[0].Routes
	want := []string{"1.0.10", "1.0.9.beta-1"}
	first, untracked, second := routes[0].Destinations[0], routes[0].Destinations[1], routes[1].Destinations[0]
	if !reflect.DeepEqual(first.Tags, want) || !reflect.DeepEqual(second.Tags, want) || len(untracked.Tags) != 0 ||
		first.Weight == nil || *first.Weight != 60 || untracked.Weight == nil || *untracked.Weight != 40 ||
		second.Weight == nil || *second.Weight != 100 {
		t.Fatalf("mixed-version lookup changed the destination weights or Tags: %#v", routes)
	}
	wantReads := []string{podGroupPath + "?env=PRD", VirtualServicePath + "?group_id=4295", trafficPodRequest("4295", "bp", "PRD", "app=fixture-a")}
	if reads := trafficFixtureRequests(reads); !reflect.DeepEqual(reads, wantReads) {
		t.Fatalf("expected one scoped lookup for the repeated Pod Group: %v", reads)
	}
}

func TestQueryServiceTrafficLeavesUnconfirmedTagsEmpty(t *testing.T) {
	const ready = `{"pod_name":"known","app_version":"1.0.10","phase":"Running","ready":true,"restart_count":0}`
	for _, tc := range []struct {
		name, pods string
	}{
		{"no ready pods", `{"pod_name":"waiting","app_version":"1.0.10","phase":"Running","ready":false,"restart_count":0}`},
		{"missing ready version", ready + `,{"pod_name":"unversioned","phase":"Running","ready":true,"restart_count":0}`},
		{"unknown readiness", ready + `,{"pod_name":"unknown","app_version":"1.0.11","phase":"Running","restart_count":0}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := newTrafficFixtureClient(t, "PRD", trafficPRODGroups, map[string]string{"4295": trafficPRODFixture}, map[string]string{
				"4295": `{"code":20000,"response":[` + tc.pods + `]}`,
			})
			result, err := client.QueryServiceTraffic(t.Context(), ServiceTrafficRequest{Service: "bp-data-sync-service", Environment: "prod"})
			if err != nil {
				t.Fatal(err)
			}
			destination := result.VirtualServices[0].Routes[0].Destinations[0]
			if len(destination.Tags) != 0 || destination.Weight == nil || *destination.Weight != 100 {
				t.Fatalf("unconfirmed tags must keep their configured traffic weight: %#v", destination)
			}
		})
	}
}

func TestQueryServiceTrafficSkipsAmbiguousGroup(t *testing.T) {
	groups := strings.Replace(trafficPRODGroups, "]}}", `,{"group_id":4296,"pod_group_name":"bp-data-sync-service-sidecar-a","k8s_namespace":"bp","match_labels":"app=other","env":"PRD","app_id":11020055}]}}`, 1)
	client, reads := newTrafficFixtureClient(t, "PRD", groups, map[string]string{"4295": trafficPRODFixture, "4296": trafficPRODFixture}, nil)
	result, err := client.QueryServiceTraffic(t.Context(), ServiceTrafficRequest{Service: "bp-data-sync-service", Environment: "prod"})
	if err != nil || len(result.VirtualServices) != 1 || len(result.VirtualServices[0].Routes[0].Destinations[0].Tags) != 0 {
		t.Fatalf("ambiguous group was used to assign a tag: %#v, %v", result, err)
	}
	want := []string{podGroupPath + "?env=PRD", VirtualServicePath + "?group_id=4295", VirtualServicePath + "?group_id=4296"}
	if reads := trafficFixtureRequests(reads); !reflect.DeepEqual(reads, want) {
		t.Fatalf("read Pods for an ambiguous group: %v", reads)
	}
}

func TestQueryServiceTrafficReportsPodLookupErrors(t *testing.T) {
	for _, tc := range []struct {
		name, pods, detail string
	}{
		{"HTTP failure", "", "HTTP 503"},
		{"wrong environment", trafficReadyPodFixture("UAT", "wrong-tag"), "环境或服务不符"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := newTrafficFixtureClient(t, "PRD", trafficPRODGroups, map[string]string{"4295": trafficPRODFixture}, map[string]string{"4295": tc.pods})
			result, err := client.QueryServiceTraffic(t.Context(), ServiceTrafficRequest{Service: "bp-data-sync-service", Environment: "prod"})
			var groupError *ServiceTrafficGroupError
			if !errors.As(err, &groupError) || groupError.Environment != "PRD" || groupError.GroupName != "bp-data-sync-service-sidecar-a" ||
				!strings.Contains(err.Error(), tc.detail) || result.VirtualServices != nil {
				t.Fatalf("expected a scoped Pod lookup failure, got %#v, %v", result, err)
			}
		})
	}
}

func trafficReadyPodFixture(env, tag string) string {
	return fmt.Sprintf(`{"code":20000,"response":[{"pod_name":"fixture-pod","app_version":%q,"phase":"Running","ready":true,"restart_count":0,"env":%q,"app_id":11020055}]}`, tag, env)
}

func trafficPodRequest(id, namespace, env, labels string) string {
	return podPath + "?" + (url.Values{"group_id": {id}, "namespace": {namespace}, "env": {env}, "match_labels": {labels}}).Encode()
}

func newTrafficFixtureClient(t *testing.T, expectedEnv, groups string, responses, pods map[string]string) (*Client, <-chan string) {
	t.Helper()
	requests := make(chan string, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.RequestURI()
		if r.Method != http.MethodGet || r.Header.Get("App-Id") != "11020055" || r.Header.Get("System-Code") != systemCode ||
			r.Header.Get("X-Token") != "fixture-traffic-token" {
			t.Errorf("unexpected request method or missing scope: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case podGroupPath:
			if r.URL.RawQuery != "env="+expectedEnv {
				t.Errorf("queried the wrong environment: %s", r.URL.RawQuery)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprint(w, groups)
		case VirtualServicePath:
			id := r.URL.Query().Get("group_id")
			body, ok := responses[id]
			if !ok || r.URL.RawQuery != "group_id="+id {
				t.Errorf("queried an unexpected Pod Group: %s", r.URL.RawQuery)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if body == "" {
				http.Error(w, "fixture unavailable", http.StatusServiceUnavailable)
				return
			}
			_, _ = fmt.Fprint(w, body)
		case podPath:
			query := r.URL.Query()
			body, ok := pods[query.Get("group_id")]
			if !ok || len(query) != 4 || query.Get("env") != expectedEnv || query.Get("namespace") == "" || query.Get("match_labels") == "" {
				t.Errorf("read Pods outside the expected scoped target: %s", r.URL.RawQuery)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if body == "" {
				http.Error(w, "fixture unavailable", http.StatusServiceUnavailable)
				return
			}
			_, _ = fmt.Fprint(w, body)
		default:
			t.Errorf("unexpected API path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{GenbuURL: server.URL, BeastURL: server.URL, Token: "fixture-traffic-token", Timeout: time.Second, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return client, requests
}

func trafficFixtureRequests(requests <-chan string) []string {
	var result []string
	for {
		select {
		case request := <-requests:
			result = append(result, request)
		default:
			return result
		}
	}
}
