package production

import (
	"testing"

	"silverwing-go/internal/snowball/genbuapi"
)

func TestPodOverviewKeepsKnownAndUnknownCountsSeparate(t *testing.T) {
	wire := genbuapi.ServicePodOverview{
		Service: "svc", TrafficUnavailable: true,
		Groups: []genbuapi.PodOverviewGroup{
			{Namespace: "bp", Name: "empty", Pods: []genbuapi.Pod{}},
			{Namespace: "bp", Name: "unreadable"},
			{Namespace: "bp", Name: "running", Pods: []genbuapi.Pod{
				{Namespace: "bp", GroupName: "running", Name: "running-1", AppVersion: "1.0.10", Ready: true},
				{Namespace: "bp", GroupName: "running", Name: "running-1", AppVersion: "1.0.10", Ready: true},
				{Namespace: "bp", GroupName: "running", Name: "running-2", AppVersion: "1.0.10", ReadyUnknown: true},
			}},
		},
	}
	result, err := summarizePodOverview(wire, "uat")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Incomplete || result.TrafficStatus != "unavailable" || len(result.Pods) != 2 || !result.Pods[1].ReadyUnknown {
		t.Fatalf("unexpected overview or legacy pod data: %+v", result)
	}
	empty, unreadable, running := result.Groups[0], result.Groups[1], result.Groups[2]
	if empty.Ready == nil || *empty.Ready != 0 || empty.Total == nil || *empty.Total != 0 {
		t.Fatalf("an observed empty group should report zero pods: %+v", empty)
	}
	if unreadable.Ready != nil || unreadable.Total != nil {
		t.Fatalf("an unreadable group should have unknown counts: %+v", unreadable)
	}
	if running.Total == nil || *running.Total != 2 || running.Ready != nil || len(running.Pods) != 2 {
		t.Fatalf("confirmed pod count and unknown readiness should be preserved separately: %+v", running)
	}
}
