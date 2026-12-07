package desktop

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
)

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
