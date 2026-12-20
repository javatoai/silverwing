package desktop

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type serviceModulePopupKind uint8

const (
	serviceModulePopupTag serviceModulePopupKind = iota
	serviceModulePopupCommands
)

type serviceModulePopup struct {
	key, session, moduleID string
	kind                   serviceModulePopupKind
	err                    string
	tag                    serviceModuleTagDraft
	commands               serviceModuleCommandsDraft
}

func (s *app) renderServiceModulePopupButtons(p palette, state *serviceEditorState, module *serviceModuleDraft) {
	changed := s.desktopState().changes
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
		ui.Show(func() bool { _ = changed.Get(); return s.configBool("tagEnabled", false) }, func() {
			ui.DynamicOn(func() bool {
				_ = changed.Get()
				return s.readServiceModuleTagDraft(module).Enabled
			}, func(enabled bool) {
				status := "已关闭"
				if enabled {
					status = "已启用"
				}
				action("service-editor-module-tag-"+module.id, "tag", "测试 Tag · "+status, p, false).
					OnClick(s.serviceAction(func() { s.openServiceModulePopup(state, module, serviceModulePopupTag) }))
			})
		})
		ui.DynamicOn(func() int { _ = changed.Get(); return len(module.commands) }, func(count int) {
			action("service-editor-module-commands-"+module.id, "terminal", fmt.Sprintf("快捷命令 · %d 条", count), p, false).
				OnClick(s.serviceAction(func() { s.openServiceModulePopup(state, module, serviceModulePopupCommands) }))
		})
	})
}

func (s *app) openServiceModulePopup(state *serviceEditorState, module *serviceModuleDraft, kind serviceModulePopupKind) {
	if state == nil || module == nil || state.modulePopup != nil {
		return
	}
	popup := &serviceModulePopup{session: state.session, moduleID: module.id, kind: kind}
	owner := s.serviceModulePopupOwner(state, popup)
	if owner == nil {
		return
	}
	switch kind {
	case serviceModulePopupTag:
		popup.tag = s.readServiceModuleTagDraft(owner)
	case serviceModulePopupCommands:
		popup.commands = s.readServiceModuleCommandsDraft(owner)
	default:
		return
	}
	popup.key = newDesktopEditorID("service-editor-module-popup")
	state.modulePopup = popup
}

func (s *app) serviceModulePopupOwner(state *serviceEditorState, popup *serviceModulePopup) *serviceModuleDraft {
	if state == nil || state != s.workspaceUnit.state.serviceEditor || !s.dialogOpen ||
		state.saving || state.section != "modules" || state.session != popup.session {
		return nil
	}
	if popup.kind == serviceModulePopupTag && !s.configBool("tagEnabled", false) {
		return nil
	}
	return findServiceModuleDraft(state.modules, popup.moduleID)
}

func (s *app) completeServiceModulePopup(state *serviceEditorState, popup *serviceModulePopup) {
	if state == nil || popup == nil || state.modulePopup != popup {
		return
	}
	module := s.serviceModulePopupOwner(state, popup)
	if module == nil {
		state.modulePopup = nil
		return
	}
	var err error
	switch popup.kind {
	case serviceModulePopupTag:
		_, err = popup.tag.targetForSave(soleGitRemote(state.remotes))
		if err == nil {
			s.applyServiceModuleTagDraft(module, popup.tag)
		}
	case serviceModulePopupCommands:
		err = s.applyServiceModuleCommandsDraft(module, &popup.commands)
	}
	if err != nil {
		popup.err = err.Error()
		return
	}
	state.modulePopup = nil
}

func (s *app) renderServiceModulePopup(p palette, state *serviceEditorState) {
	if state == nil {
		return
	}
	c := ui.Current()
	changed := s.desktopState().changes
	ui.Watch(changed.Get, func(_, _ uint64) {
		if popup := state.modulePopup; popup != nil && s.serviceModulePopupOwner(state, popup) == nil {
			state.modulePopup = nil
		}
	})
	ui.DynamicOn(func() *serviceModulePopup {
		_ = changed.Get()
		return state.modulePopup
	}, func(popup *serviceModulePopup) {
		if popup == nil {
			return
		}
		module := s.serviceModulePopupOwner(state, popup)
		if module == nil {
			return
		}
		moduleName := firstNonEmpty(module.name, module.id)
		if edited := s.inputs[s.serviceEditorKey("module:"+module.id+":name")]; edited != nil {
			moduleName = firstNonEmpty(*edited, "default")
		}
		title := "测试 Tag · " + moduleName
		maxWidth, maxHeight := float32(520), float32(420)
		if popup.kind == serviceModulePopupCommands {
			title = "快捷命令 · " + moduleName
			maxWidth, maxHeight = 620, 560
		}
		window := c.Size()
		bounds := func() style.Attr {
			size := window.Get()
			inset, padding, gap := float32(16), float32(18), float32(10)
			if size.Width < 480 || size.Height < 420 {
				inset, padding, gap = 8, 12, 8
			}
			return style.Of(style.Width(max(1, min(maxWidth, size.Width-2*inset))),
				style.MaxHeight(max(1, min(maxHeight, size.Height-2*inset))), style.Padding(padding), style.Gap(gap))
		}
		open := ui.NewSignal(true)
		dismiss := s.serviceAction(func() {
			if state.modulePopup == popup {
				state.modulePopup = nil
			}
		})
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.36)))
			panel.Key(popup.key).Label(title).Style(style.Dynamic(bounds), style.Background(p.surface),
				style.BorderWidth(1), style.BorderColor(p.line), style.Radius(14)).
				Children(func() {
					label(title, 17, p.text).Style(style.FontWeight(600), style.SingleLine(true)).Tooltip(title)
					ui.DynamicOn(func() int {
						_ = changed.Get()
						if popup.kind == serviceModulePopupCommands {
							return popup.commands.selected
						}
						return -1
					}, func(selection int) {
						bodyKey := fmt.Sprintf("%s-body-%d", popup.key, selection)
						ui.ScrollView().Key(bodyKey).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Padding(2), style.Gap(10)).
							Label("模块配置内容").Children(func() {
							if popup.kind == serviceModulePopupTag {
								s.renderServiceModuleTagPopup(p, state, popup)
							} else {
								s.renderServiceModuleCommandsPopup(p, popup)
							}
						})
					})
					err := func() string { _ = changed.Get(); return popup.err }
					ui.Show(func() bool { return err() != "" }, func() {
						ui.Text(err).Style(style.FontSize(12), style.TextColor(p.danger), style.Wrap(true), style.MaxHeight(46)).Tooltip(err)
					})
					ui.Divider()
					ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
						action(popup.key+"-cancel", "", "取消", p, false).OnClick(dismiss)
						action(popup.key+"-complete", "", "完成", p, true).OnClick(s.serviceAction(func() {
							s.completeServiceModulePopup(state, popup)
						}))
					})
				})
		})
		ui.Watch(open.Get, func(visible, _ bool) {
			if !visible {
				dismiss()
			}
		})
	})
}
