package desktop

import (
	"fmt"
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestStatusColorCategories(t *testing.T) {
	for _, tc := range []struct{ text, category string }{
		{"技术设计中", "development"}, {"研发中", "development"}, {"进行中", "development"},
		{"TO DO", "planning"}, {"待排期", "planning"}, {"待提测", "awaiting-submission"},
		{"待测试", "awaiting-test"}, {"开发完成，待测试", "awaiting-test"},
		{"测试中", "testing"}, {" TESTING ", "testing"}, {"待验收", "awaiting-acceptance"},
		{"待评审", "review"}, {"待测试用例评审", "review"}, {"已验收", "done"},
		{"提测失败", "failed"}, {"测试中止，已取消", "neutral"},
		{"DONE", "done"}, {"CLOSED", "done"}, {"已完成", "done"}, {"未完成", "neutral"},
		{"not completed", "neutral"}, {"取消", "neutral"}, {"未读取", "neutral"},
		{"读取失败", "failed"}, {"FAILED", "failed"}, {"未标记", "neutral"},
		{"构建成功", "done"}, {"未成功", "neutral"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got := statusColorCategory(tc.text); got != tc.category {
				t.Fatalf("%q: got %s, want %s", tc.text, got, tc.category)
			}
		})
	}
}

func TestTaskStageColorFollowsRefresh(t *testing.T) {
	for _, width := range []int{130, 320} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			app, items := taskIndexGroupFixture([]taskIndexGroupFixtureRow{
				{"跨端开卡费用查询和支付渠道配置的长任务名", "待提测", "2026-11-26T06:00:00Z"},
			})
			app.listWidth = float32(width)
			view := taskNavigationTester(app, width, 250)
			item := items[0]
			seen := map[color.RGBA]string{}
			for _, status := range []string{"待提测", "待测试", "测试中", "待验收", "已验收"} {
				meta := app.requirementUnit.state.taskRequirementMetadata[item.id]
				meta.Metadata.Status = &status
				app.setTaskRequirementMetadata(item.id, meta)
				app.refreshDesktop()
				view.Frame()
				bounds, ok := view.Find(status)
				if !ok {
					t.Fatalf("missing updated status %q", status)
				}
				// In the wide row, sample the padding immediately before the label.
				x := bounds.X - 3
				if app.taskIndexCompact() {
					x = bounds.Center().X
				}
				pixel := view.Image().RGBAAt(int(x), int(bounds.Center().Y))
				if previous, found := seen[pixel]; found {
					t.Errorf("%s and %s rendered in the same color %v", previous, status, pixel)
				}
				seen[pixel] = status
			}
		})
	}
}

func TestWorkItemStatusPalette(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    palette
		dark bool
	}{
		{"light", colors(false), false},
		{"white", classicWhitePalette, false},
		{"dark", colors(true), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.p
			theme := newDesktopTheme(p, tc.dark)
			foregrounds, backgrounds := map[s.Color]string{}, map[s.Color]string{}
			for _, group := range [][]string{
				{"开发中", "进行中"}, {"待提测"}, {"待测试", "开发完成，待测试"},
				{"测试中", " TESTING "}, {"待验收"}, {"已验收", "DONE"},
			} {
				name := group[0]
				bg, fg := workItemStatusColors(name, p)
				for _, label := range group {
					b, f := workItemStatusColors(label, desktopPaletteFor(p.classicWhite))
					if theme.Resolve(b) != bg || theme.Resolve(f) != fg {
						t.Errorf("%q did not resolve to the colors for %q", label, name)
					}
				}
				if foregrounds[fg] != "" || backgrounds[bg] != "" {
					t.Errorf("%s shares text color with %q or background with %q", name, foregrounds[fg], backgrounds[bg])
				}
				foregrounds[fg], backgrounds[bg] = name, name
				for surface, base := range map[string]s.Color{"badge": bg, "row": p.soft, "hover": p.side, "selected": p.selected} {
					a, b := srgbRelativeLuminance(fg), srgbRelativeLuminance(base)
					if contrast := (max(a, b) + .05) / (min(a, b) + .05); contrast < 4.5 {
						t.Errorf("%s on %s contrast %.2f, want at least 4.5", name, surface, contrast)
					}
				}
			}
			for _, label := range []string{"待提测", "待测试", "测试中", "待验收", "待评审"} {
				if bg, fg := statusBadgeColors(label, p); bg != p.amberBg || fg != p.amber {
					t.Errorf("unrelated operational badge %q changed", label)
				}
			}
		})
	}
}
