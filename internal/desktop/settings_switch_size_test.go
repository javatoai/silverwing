package desktop

import (
	"fmt"
	"testing"
	"time"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/ui"
)

func TestSettingsClassicWhiteSelectionPersists(t *testing.T) {
	for _, width := range []int{settingsAppearanceSelectBreakpoint - 1, settingsAppearanceSelectBreakpoint, settingsAppearanceStackBreakpoint} {
		t.Run(fmt.Sprintf("width-%d", width), func(t *testing.T) {
			backend := &settingsAuditCaptureBackend{calls: make(chan application.Action, 1)}
			s := newApp(backend, Options{Page: "settings", CapturePath: "classic-white-theme-test"})
			s.loading = false
			s.snapshot.Home = t.TempDir()
			s.settingsUnit.state.configJSON = `{"theme":"LIGHT"}`

			const height = 720
			tester := settingsShellTester(s, width, height)
			if width < settingsAppearanceSelectBreakpoint {
				if err := tester.Click("浅色"); err != nil {
					t.Fatal(err)
				}
			}
			for _, theme := range []string{"跟随系统", "浅色", "经典白色", "深色"} {
				assertSettingsVisibleBounds(t, tester, theme, width, height)
			}
			if err := tester.Click("经典白色"); err != nil {
				t.Fatal(err)
			}
			var action application.Action
			select {
			case action = <-backend.calls:
			case <-time.After(2 * time.Second):
				t.Fatal("classic white did not dispatch a settings save")
			}
			if action.Kind != "config.fields.save" {
				t.Fatalf("unexpected action after choosing classic white: %s", action.Kind)
			}
			app, err := application.New(s.snapshot.Home)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := app.Dispatch(t.Context(), action); err != nil {
				t.Fatal(err)
			}
			saved, err := app.Config.Load()
			if err != nil || saved.Theme != domain.ThemeClassicWhite {
				t.Fatalf("saved theme = %q, err = %v", saved.Theme, err)
			}
		})
	}
}

func TestSettingsAppearanceSwitchKeepsSizeAndHitTarget(t *testing.T) {
	const switchName = "折叠工作空间导航"
	for _, width := range []float32{1240, 720} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("width-%.0f-dark-%t", width, dark), func(t *testing.T) {
				s := &app{navigationCollapsed: true}
				s.snapshot.Home = t.TempDir()
				tester := ui.NewTester(func() { s.settingsBasic(setTheme(dark)) }, width, 360)
				switchInfo, found := tester.AccessByRole(ui.RoleSwitch, switchName)
				bounds := switchInfo.Bounds
				if !found || !switchInfo.Checked || !switchInfo.Focusable || bounds.W != 52 || bounds.H != 32 {
					t.Fatalf("appearance switch should retain its 52×32 bounds and native states: %+v", switchInfo)
				}
				nextRow, found := tester.Find("界面主题")
				if !found || bounds.X < 0 || bounds.X+bounds.W > width || nextRow.Y <= bounds.Y+bounds.H {
					t.Fatalf("the switch should fit before the theme row: switch=%+v theme=%+v", bounds, nextRow)
				}
				tester.ClickAt(ui.Point{X: bounds.X + 2, Y: bounds.Y + bounds.H/2})
				if s.navigationCollapsed || s.lastError != "" {
					t.Fatalf("clicking the outer part of the switch did not save the new setting: %q", s.lastError)
				}
				for range 6 {
					if tester.Focused(switchName) {
						break
					}
					tester.Key(0, ui.KeyTab)
				}
				if !tester.Focused(switchName) {
					t.Fatal("the switch is not keyboard reachable")
				}
				tester.Key(0, ui.KeySpace)
				if !s.navigationCollapsed || s.lastError != "" {
					t.Fatalf("Space did not switch the saved setting back: %q", s.lastError)
				}
			})
		}
	}
}
