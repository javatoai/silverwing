package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const serviceCatalogActionHeight = 32

func serviceCatalogButton(p palette, key string) ui.Element {
	return ui.ButtonBase().Key(key).Style(
		style.Height(serviceCatalogActionHeight), style.NoShrink(true), style.Padding(0, 10), style.Radius(8),
		style.Align(style.Center), style.Justify(style.Center), style.Background(p.surface),
		style.BorderWidth(1), style.BorderColor(p.line), style.Hover(style.Background(p.soft)),
	).FocusRing(true)
}

func serviceCatalogTextAction(p palette, key, text, accessibleLabel, reason string, busy bool) ui.Element {
	disabled := busy || reason != ""
	button := serviceCatalogButton(p, key).Label(accessibleLabel).Description(reason).
		Tooltip(firstNonEmpty(reason, accessibleLabel)).Disabled(disabled)
	color := p.text
	if disabled {
		color = p.muted
	}
	return button.Children(func() { label(text, 12, color).Style(style.NoWrap(true)) })
}

func (s *app) renderServiceCatalogActions(p palette, id, name string, busy bool) {
	ui.Row().Key("catalog-row-actions-"+id).Style(style.NoShrink(true), style.Gap(6), style.Align(style.Center)).Children(func() {
		serviceCatalogTextAction(p, "service-config-"+id, "仓库配置", "配置仓库 "+name, "", busy).
			OnClick(s.serviceAction(func() { s.openServiceEditor(id, "basic") }))
		key := "catalog-row-menu-" + id
		trigger := serviceCatalogButton(p, key).Style(style.Width(serviceCatalogActionHeight), style.Padding(0))
		s.renderOverflowMenu(p, trigger, key, "查看更多 "+name, busy,
			ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 4}, func(menu *overflowMenuBuilder) {
				service, _ := s.serviceCatalog().service(id)
				repo := s.serviceCatalog().repositories[service.RepositoryID]
				if repo.Managed {
					menu.Item("delete-managed", "删除托管克隆").Icon("delete").Dangerous().OnChoose(s.serviceAction(func() {
						s.confirmNative("删除托管克隆？", "将取消注册并永久删除整个托管目录，包括未提交和未推送的内容。", repo.RootPath, func() {
							s.act("service.remove", "", id, "", "", "", map[string]any{"deleteManaged": true})
						})
					}))
				}
				removeLabel := "取消注册"
				if !repo.Direct && !repo.Managed {
					removeLabel = "移除"
				}
				menu.Item("remove", removeLabel).Icon("delete").Dangerous().OnChoose(s.serviceAction(func() {
					s.confirmNative("移除仓库？", "这不会删除本地 Git 仓库，也不会改动已有任务；如果仍被任务引用，后端会阻止移除。", name, func() {
						s.act("service.remove", "", id, "", "", "", nil)
					})
				}))
			})
	})
}
