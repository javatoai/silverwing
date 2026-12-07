package desktop

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const serviceCatalogDirectActionsMinWidth = 960

func catalogRuntimeDisabledReason(service map[string]any) string {
	switch {
	case !mapBool(service, "enabled", true):
		return "此服务已停用"
	case strings.TrimSpace(mapString(service, "genbuServiceName")) == "":
		return "请在仓库配置填写 Genbu 服务名"
	}
	return ""
}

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

func (s *app) renderServiceCatalogActions(p palette, id, name, environment, reason string, runtimeVisible, compact, busy, uatWrite bool) {
	uat := environment == "uat"
	showUAT := runtimeVisible && reason == "" && uat
	uatBusy := busy || uatWrite
	target := name + " " + strings.ToUpper(environment)
	type runtimeAction struct {
		key, label string
		kind       taskServiceDetailKind
	}
	actions := []runtimeAction{
		{"pods", "Pod 明细", taskServicePodsDetail},
		{"config", "查看配置", taskServiceConfigDetail},
	}
	if uat {
		actions = append(actions, runtimeAction{"edit", "修改配置", taskServiceConfigEditDetail})
	}
	ui.Row().Key("catalog-row-actions-"+id).Style(style.NoShrink(true), style.Gap(6), style.Align(style.Center)).Children(func() {
		if showUAT {
			uatReleaseButton(p, "catalog-uat-release-"+id, name, serviceCatalogActionHeight, uatBusy).
				OnClick(s.serviceAction(func() { s.openCatalogUATPodAction(id, uatRelease) }))
		}
		if runtimeVisible && !compact {
			for _, action := range actions {
				serviceCatalogTextAction(p, "catalog-runtime-"+action.key+"-"+id, action.label,
					target+" "+action.label, reason, busy).
					OnClick(s.serviceAction(func() { s.openCatalogRuntimeDialog(id, action.kind) }))
			}
		}
		serviceCatalogTextAction(p, "service-config-"+id, "仓库配置", "配置仓库 "+name, "", busy).
			OnClick(s.serviceAction(func() { s.openServiceEditor(id, "basic") }))
		key := "catalog-row-menu-" + id
		trigger := serviceCatalogButton(p, key).Style(style.Width(serviceCatalogActionHeight), style.Padding(0))
		s.renderOverflowMenu(p, trigger, key, "查看更多 "+name, busy,
			ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 4}, func(menu *overflowMenuBuilder) {
				if runtimeVisible && (compact || uat) {
					if compact {
						for _, action := range actions {
							menu.Item(action.key, action.label).DisabledReason(reason).
								OnChoose(s.serviceAction(func() { s.openCatalogRuntimeDialog(id, action.kind) }))
						}
					}
					if uat {
						menu.Item("approvals", "查看配置审批").DisabledReason(reason).
							OnChoose(s.serviceAction(func() { s.openCatalogRuntimeApprovals(id) }))
					}
					if showUAT {
						menu.Item("uat-restart", uatRestartLabel).Icon("refresh").Disabled(uatBusy).
							OnChoose(s.serviceAction(func() { s.openCatalogUATPodAction(id, uatRestart) }))
					}
					menu.Separator()
				}
				menu.Item("remove", "移除").Icon("delete").Dangerous().OnChoose(s.serviceAction(func() {
					s.confirmNative("移除仓库？", "这不会删除本地 Git 仓库，也不会改动已有任务；如果仍被任务引用，后端会阻止移除。", name, func() {
						s.act("service.remove", "", id, "", "", "", nil)
					})
				}))
			})
	})
}
