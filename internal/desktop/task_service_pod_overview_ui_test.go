package desktop

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
	"silverwing-go/internal/production"
)

func taskServicePodGroupFixture(name, tag string, weight int, pods ...production.RuntimePod) production.ServicePodGroup {
	ready, total := 0, len(pods)
	group := production.ServicePodGroup{
		Namespace: "pods-team", GroupName: name, Tag: &tag, Ready: &ready, Total: &total,
		Traffic: []production.ServicePodGroupTraffic{{Weight: &weight}},
		Pods:    make([]production.RuntimePod, 0, total),
	}
	for _, pod := range pods {
		pod.GroupName, pod.Namespace = group.GroupName, group.Namespace
		pod.Version = firstNonEmpty(pod.Version, tag)
		if pod.Ready {
			ready++
		}
		group.Pods = append(group.Pods, pod)
	}
	return group
}

func publishTaskServicePodOverviewTestResult(s *app, v *taskServicesView, trafficStatus string, groups ...production.ServicePodGroup) {
	dialog := v.dialog
	row := dialog.row
	overview := production.ServicePodOverview{
		Service: row.genbuName, Environment: row.environment, TrafficStatus: trafficStatus, Groups: groups,
	}
	for _, group := range groups {
		overview.Pods = append(overview.Pods, group.Pods...)
	}
	result := application.TaskServicePodOverviewResult{
		ServiceID: row.serviceID, GenbuServiceName: row.genbuName, Environment: row.environment,
		FetchedAt: "2026-12-09T00:05:00Z", Overview: overview,
	}
	s.finishTaskServicePodOverview(v, dialog, row.fetchedAt, application.ActionResult{Data: result}, nil)
	s.refreshDesktop()
}

func TestTaskServicePodOverviewGroupsKeepTheirPodsAndTraffic(t *testing.T) {
	const (
		aTag = "1.0.9.beta-1"
		bTag = "1.0.8.beta-2"
		a1   = "2026-12-08 08:01:00"
		a2   = "2026-12-08 08:02:00"
		b1   = "2026-12-08 09:01:00"
	)
	for _, scene := range []struct {
		name  string
		width float32
		dark  bool
	}{
		{name: "wide-light", width: 1100},
		{name: "narrow-dark", width: 460, dark: true},
	} {
		t.Run(scene.name, func(t *testing.T) {
			s := taskServicesDesktopFixture(t)
			v, row := activateTaskServicesFixture(t, s, "tasks", "uat")
			tester := ui.NewTester(func() {
				renderTaskServicesWithDialog(s, setTheme(scene.dark))
			}, scene.width, 620)
			tester.Frame()
			s.openTaskServiceDialog(v, row, taskServicePodsDetail)
			a := taskServicePodGroupFixture("group-sidecar-a", aTag, 90,
				production.RuntimePod{Name: "group-sidecar-a-ngdhq", Phase: "Running", Ready: true, CreatedTime: a1},
				production.RuntimePod{Name: "group-sidecar-a-qd454", Phase: "Pending", CreatedTime: a2})
			b := taskServicePodGroupFixture("group-sidecar-b", bTag, 10,
				production.RuntimePod{Name: "group-sidecar-b-bfynq", Phase: "Running", Ready: true, CreatedTime: b1})
			publishTaskServicePodOverviewTestResult(s, v, "ok", a, b)
			tester.Frame()

			for _, value := range []string{"Pod 明细", "Pod 1/2 就绪", "Pod 1/1 就绪", "Running", "Pending · 未就绪"} {
				if !tester.HasExactText(value) {
					t.Errorf("group modal omitted %q", value)
				}
			}
			for _, value := range []string{"group-sidecar", "Pod / 分组", "pods-team"} {
				if tester.HasText(value) {
					t.Errorf("group modal repeated low-level information %q", value)
				}
			}
			aHeader, ok := tester.Find(aTag)
			if !ok {
				t.Fatal("cannot find the first group")
			}
			positions := map[string]ui.Rect{}
			for _, value := range []string{a1, a2, bTag, b1, "流量 90%", "流量 10%"} {
				bounds, ok := tester.Find(value)
				if !ok || bounds.W <= 0 || bounds.X < 0 || bounds.X+bounds.W > scene.width {
					t.Fatalf("missing or clipped group data %q at %+v", value, bounds)
				}
				positions[value] = bounds
			}
			if !(aHeader.Y < positions[a1].Y && positions[a1].Y < positions[a2].Y &&
				positions[a2].Y < positions[bTag].Y && positions[bTag].Y < positions[b1].Y &&
				positions["流量 90%"].Y < positions[a1].Y && positions["流量 10%"].Y > positions[a2].Y &&
				positions["流量 10%"].Y < positions[b1].Y) {
				t.Fatalf("a group header, traffic, or Pod row was rendered out of order: %+v", positions)
			}
			captureDesktopTestFrame(t, tester, "task-service-pod-groups-"+scene.name)
		})
	}
}

func TestTaskServicePodOverviewKeepsPodRowsWhenTrafficReadFails(t *testing.T) {
	s := taskServicesDesktopFixture(t)
	v, row := activateTaskServicesFixture(t, s, "tasks", "prod")
	tester := newTaskServicesTester(s, 1100, 650)
	s.openTaskServiceDialog(v, row, taskServicePodsDetail)
	group := taskServicePodGroupFixture("group-prod", "2.15.87", 100, production.RuntimePod{
		Name: "private-pod-name", Phase: "Running", Ready: true, CreatedTime: "2026-11-26 20:19:03",
	})
	group.Traffic = nil
	publishTaskServicePodOverviewTestResult(s, v, "unavailable", group)
	tester.Frame()
	for _, value := range []string{"流量查询失败", "2.15.87", "Pod 1/1 就绪", "2026-11-26 20:19:03", "重试"} {
		if !tester.HasExactText(value) {
			t.Errorf("traffic failure modal omitted %q", value)
		}
	}
	if tester.HasText("流量 100%") || tester.HasText("未关联路由") || tester.HasText("private-pod-name") {
		t.Fatal("failed traffic read was presented as a known weight or revealed the Pod instance name")
	}
}

func TestTaskServicePodOverviewCloseCancelsOnlyDetailRead(t *testing.T) {
	s := taskServicesDesktopFixture(t)
	v, row := activateTaskServicesFixture(t, s, "tasks", "uat")
	calls := genbuPendingReads(t, s)
	s.requestTaskServicePods(v, row)
	summary := genbuAwaitRead(t, calls)
	tester := newTaskServicesTester(s, 1080, 650)
	s.openTaskServiceDialog(v, row, taskServicePodsDetail)
	detail := genbuAwaitRead(t, calls)
	tester.Frame()
	if detail.action.Kind != "task.services.pod-overview" || summary.action.Kind != "task.services.pods" {
		t.Fatalf("detail and summary issued the wrong requests: %q, %q", detail.action.Kind, summary.action.Kind)
	}
	if err := tester.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	if detail.ctx.Err() != context.Canceled || summary.ctx.Err() != nil || !row.loading || len(s.taskServicesUnit.jobs) != 1 {
		t.Fatal("closing Pod details cancelled or unnecessarily restarted the independent summary read")
	}
}
