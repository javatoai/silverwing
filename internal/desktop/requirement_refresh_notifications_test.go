package desktop

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestRequirementRefreshNotificationShowsImmediatelyAndEndsWithJob(t *testing.T) {
	for _, outcome := range []string{"success", "failure", "cancelled"} {
		t.Run(outcome, func(t *testing.T) {
			s, backend, window := refreshTestFixture(t)
			backend.commentsError = outcome == "failure"
			var shown []ui.Toast
			tester := ui.NewTester(func() {
				ui.Current().SetMenuPresentation(ui.PopoverMenus)
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					for _, item := range s.requirementUnit.state.requirements {
						s.requirementListItem(setTheme(false), item, false)
					}
				})
				bindRequirementRefreshTestNotifications(s, &shown, s.renderOperationNotifications)
			}, 340, 400)
			if len(shown) != 0 {
				t.Fatal("idle page shows a progress notification")
			}
			if err := tester.RightClick("B"); err != nil {
				t.Fatal(err)
			}
			if err := tester.Click("刷新"); err != nil {
				t.Fatal(err)
			}
			url := s.requirementUnit.state.requirements[1].URL
			job := s.requirementUnit.state.requirementRefreshJobs.current[requirementRefreshKey(url)]
			if len(shown) != 1 || shown[0].Title != "刷新中" || shown[0].Timeout != -1 {
				t.Fatalf("right-click refresh did not show persistent progress immediately: %+v", shown)
			}
			s.startRequirementRefresh(url)
			s.page = "tasks"
			s.refreshRequirementDesktop()
			tester.Frame()
			if len(shown) != 1 || shown[0].Title != "刷新中" || s.requirementUnit.state.selectedRequirement != 0 || s.materialsUnit.state.documentContent != "unsaved draft" {
				t.Fatal("coalescing/page switch duplicated progress or changed navigation/draft")
			}
			if outcome == "cancelled" {
				s.invalidateRequirementRefreshJobs()
				s.refreshRequirementDesktop()
			} else {
				close(backend.gate)
				finishRefreshTest(t, window, job)
			}
			tester.Frame()
			for _, toast := range shown {
				if toast.Title == "刷新中" {
					t.Fatal("finished or cancelled job left a progress notification")
				}
			}
			if outcome == "success" && (len(shown) != 1 || shown[0].Type != "success" || !strings.Contains(shown[0].Title, "刷新成功")) {
				t.Fatalf("missing completion feedback: %+v", shown)
			}
			if outcome == "failure" && (len(shown) != 1 || shown[0].Type != "error") {
				t.Fatalf("missing failure feedback: %+v", shown)
			}
		})
	}
}

func TestRequirementRefreshNotificationStaysUntilAllTargetsFinish(t *testing.T) {
	s, backend, window := refreshTestFixture(t)
	s.startRequirementRefresh(s.requirementUnit.state.requirements[0].URL)
	s.startRequirementRefresh(s.requirementUnit.state.requirements[1].URL)
	var shown []ui.Toast
	tester := ui.NewTester(func() {
		bindRequirementRefreshTestNotifications(s, &shown, s.renderRequirementRefreshProgressNotification)
	}, 340, 300)
	if len(shown) != 1 || shown[0].Title != "刷新中" {
		t.Fatalf("multiple targets need one progress notification: %+v", shown)
	}
	close(backend.gate)
	for completed := 0; completed < 2; completed++ {
		var update func()
		select {
		case update = <-window.updates:
		case <-time.After(time.Second):
			t.Fatal("refresh did not queue its completion")
		}
		update()
		tester.Frame()
		want := 1 - completed
		if len(shown) != want {
			t.Fatalf("progress after %d targets: %v", completed+1, shown)
		}
	}
}

func TestRequirementRefreshNotificationVisibleInBothThemes(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			s, _, _ := refreshTestFixture(t)
			tester := ui.NewTester(func() {
				ui.Current().SetMenuPresentation(ui.PopoverMenus)
				p := setTheme(dark)
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12), style.Gap(8), style.Background(p.bg)).Children(func() {
					for _, item := range s.requirementUnit.state.requirements {
						s.requirementListItem(p, item, false)
					}
				})
				bindRequirementRefreshTestNotifications(s, nil, s.renderOperationNotifications)
			}, 600, 400)
			if err := tester.RightClick("B"); err != nil {
				t.Fatal(err)
			}
			if err := tester.Click("刷新"); err != nil {
				t.Fatal(err)
			}
			// Capture the settled toast rather than its first transparent
			// entrance frame. The backend remains blocked throughout.
			tester.Advance(250 * time.Millisecond)
			notice, found := tester.Find("刷新中")
			if !found || notice.X < 0 || notice.Y < 0 || notice.X+notice.W > 600 || notice.Y+notice.H > 400 {
				t.Fatalf("refresh feedback is missing or clipped: %+v", notice)
			}
			saveRequirementRefreshImage(t, tester, fmt.Sprintf("refresh-notice-dark-%v.png", dark))
		})
	}
}

func bindRequirementRefreshTestNotifications(s *app, shown *[]ui.Toast, render func()) {
	if shown != nil {
		var items []*ui.Toast
		publish := func() {
			*shown = (*shown)[:0]
			for _, item := range items {
				*shown = append(*shown, *item)
			}
		}
		ui.ToastViewportBase(func(ui.Element) {}, func(parts ui.ToastParts) {
			item := parts.Toast
			items = append(items, &item)
			publish()
			ui.OnCleanup(func() {
				items = slices.DeleteFunc(items, func(candidate *ui.Toast) bool { return candidate == &item })
				publish()
			})
		})
	}
	ui.Watch(s.desktopState().changes.Get, func(uint64, uint64) { render() })
}
