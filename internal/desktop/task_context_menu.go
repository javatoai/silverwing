package desktop

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/taskmenu"
)

var nativeMenuIcons = struct {
	sync.Mutex
	bySVG map[*ui.SVG]ui.MenuIcon
}{bySVG: make(map[*ui.SVG]ui.MenuIcon)}

func menuIcon(name string) ui.MenuIcon {
	return menuIconSVG(icons[name])
}

func menuIconSVG(svg *ui.SVG) ui.MenuIcon {
	if svg == nil {
		return nil
	}
	nativeMenuIcons.Lock()
	defer nativeMenuIcons.Unlock()
	if cached, ok := nativeMenuIcons.bySVG[svg]; ok {
		return cached
	}
	icon, err := mygo.NewMenuIconSVG(svg, true)
	if err != nil {
		nativeMenuIcons.bySVG[svg] = nil
		return nil
	}
	nativeMenuIcons.bySVG[svg] = icon
	return icon
}

func (s *app) taskContextMenu(clipboard textClipboard, t task, menu *ui.Menu) {
	if _, valid := s.taskActionScopeFor(t); !valid || (s.page != "tasks" && s.page != "archive") {
		return
	}
	// A retained row can outlive updates to its task's data. Bind the menu and
	// its handlers to the task as it exists when the menu is opened.
	t = s.taskUnit.taskByID(t.id)
	scope, _ := s.taskMenuScopeFor(t)
	menu.UseViewportHeight().MaxWidth(292).Style(
		style.Width(292), style.Padding(5), style.Radius(12), style.Background(style.Palette.Surface),
		style.Shadow(style.BoxShadow{Y: 6, Blur: 20, Color: style.RGBA(0, 0, 0, 0.18)}),
	)

	for _, item := range taskmenu.Items(s.taskMenuState(t)) {
		if item.Command == taskmenu.Separator {
			menu.Separator()
			continue
		}
		button := menu.Item(item.Label).Icon(menuIcon(item.Icon)).Disabled(item.Disabled).
			Tooltip(item.Label).Content(func(ui.MenuItemContent) {
			ui.Row().Style(style.Height(26), style.MinWidth(0), style.Align(style.Center)).Children(func() {
				ui.Text(item.Label).Style(style.FontSize(12), style.MinWidth(0), style.SingleLine(true))
			})
		}).OnClick(func() { s.runTaskMenuCommand(clipboard, scope, item.Command) })
		if item.Danger {
			button.Danger()
		}
	}
}
