package desktop

import (
	"fmt"
	"strings"

	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type serviceModuleTagDraft struct {
	Enabled       bool
	Mode          string
	InheritTarget bool
	Target        string
	MessagePrefix string
}

func (s *app) readServiceModuleTagDraft(module *serviceModuleDraft) serviceModuleTagDraft {
	key := "module:" + module.id + ":"
	text := func(field, initial string) string {
		if value := s.inputs[s.serviceEditorKey(key+field)]; value != nil {
			return *value
		}
		return initial
	}
	flag := func(field string, initial bool) bool {
		if value := s.settingsUnit.state.settingsBoolInputs[s.serviceEditorKey(key+field)]; value != nil {
			return *value
		}
		return initial
	}
	return serviceModuleTagDraft{
		Enabled:       flag("tagEnabled", mapBool(module.raw, "tagEnabled", module.strategy == "STANDARD_WORKTREE")),
		Mode:          text("tagMode", module.tagMode),
		InheritTarget: flag("inherit-tag-target", module.tagTargetRef == ""),
		Target:        text("tagTargetRef", module.tagTargetRef),
		MessagePrefix: text("tagMessagePrefix", module.tagMessagePrefix),
	}
}

func (d serviceModuleTagDraft) targetForSave(soleRemote string) (*string, error) {
	switch domain.TagBuildMode(d.Mode) {
	case domain.TagBuildCurrentBranch:
		return nil, nil
	case domain.TagBuildMergeToTargetBranch:
		if d.InheritTarget {
			return nil, nil
		}
		target := strings.TrimSpace(d.Target)
		if !validRemoteBranch(target) {
			return nil, invalidServiceEditorBranch("Tag 目标", soleRemote)
		}
		if _, err := domain.ParseRemoteBranchRef(target); err != nil {
			return nil, fmt.Errorf("Tag 目标分支：%w", err)
		}
		return &target, nil
	default:
		return nil, fmt.Errorf("Tag 模式无效")
	}
}

func (s *app) applyServiceModuleTagDraft(module *serviceModuleDraft, draft serviceModuleTagDraft) {
	key := "module:" + module.id + ":"
	*s.serviceEditorBool(key+"tagEnabled", mapBool(module.raw, "tagEnabled", module.strategy == "STANDARD_WORKTREE")) = draft.Enabled
	*s.serviceEditorBool(key+"inherit-tag-target", module.tagTargetRef == "") = draft.InheritTarget
	*s.serviceEditorModuleText(module, "tagMode", module.tagMode) = draft.Mode
	*s.serviceEditorModuleText(module, "tagTargetRef", module.tagTargetRef) = draft.Target
	*s.serviceEditorModuleText(module, "tagMessagePrefix", module.tagMessagePrefix) = draft.MessagePrefix
}

func (s *app) renderServiceModuleTagPopup(p palette, state *serviceEditorState, popup *serviceModulePopup) {
	draft := &popup.tag
	changed := s.desktopState().changes
	enabled := serviceDraftSignal(s, &draft.Enabled)
	mode := serviceDraftSignal(s, &draft.Mode)
	inherit := serviceDraftSignal(s, &draft.InheritTarget)
	ui.Row().Key(popup.key+"-tag-enabled-row").Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Padding(3, 0)).
		Children(func() {
			label("启用测试 Tag", 12, p.text).Style(style.Grow(1))
			ui.Switch(enabled, "").Key(popup.key + "-tag-enabled").Label("启用测试 Tag")
		})
	// Keep rejected fields visible until the user has corrected the draft.
	showDisabled := ui.NewSignal(false)
	type validation struct {
		enabled bool
		error   string
		version uint64
	}
	ui.Watch(func() validation {
		_ = changed.Get()
		return validation{enabled.Get(), popup.err, state.draftRevision().Get()}
	}, func(snapshot, _ validation) {
		showDisabled.Set(!snapshot.enabled && (showDisabled.Peek() || snapshot.error != ""))
		if popup.err != "" {
			if _, err := draft.targetForSave(soleGitRemote(state.remotes)); err == nil {
				popup.err = ""
				s.refreshDesktop()
			}
		}
	})
	ui.Show(func() bool { return enabled.Get() || showDisabled.Get() }, func() {
		ui.Column().Style(style.Gap(6)).Children(func() {
			label("Tag 模式", 11, p.muted)
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(func() {
				for _, choice := range []struct {
					mode  domain.TagBuildMode
					title string
				}{
					{domain.TagBuildMergeToTargetBranch, "合并到目标分支后构建"},
					{domain.TagBuildCurrentBranch, "当前分支直接构建"},
				} {
					key := string(choice.mode)
					s.settingsBoundChoice(p, popup.key+"-tag-mode-"+key, choice.title,
						func() bool { return mode.Get() == key }, func() { mode.Set(key) })
				}
			})
		})
		ui.Show(func() bool { return mode.Get() == string(domain.TagBuildMergeToTargetBranch) }, func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				label("继承服务 Tag 目标", 11, p.text).Style(style.Grow(1))
				ui.Switch(inherit, "").Key(popup.key + "-tag-inherit").Label("继承服务 Tag 目标")
			})
			ui.Show(inherit, func() {
				ui.Text(func() string {
					_ = changed.Get()
					target := mapString(state.service, "testTagBaselineRef")
					if edited := s.inputs[s.serviceEditorKey("testTagBaselineRef")]; edited != nil {
						target = *edited
					}
					return "当前继承：" + displayGitRemoteRef(target, soleGitRemote(state.remotes))
				}).Style(style.FontSize(10), style.TextColor(p.muted))
			}, func() {
				s.renderServiceEditorBranchInput(p, state, &draft.Target, "Tag 目标分支", popup.key+"-tag-target")
			})
		})
		ui.Column().Style(style.Gap(4)).Children(func() {
			const title = "Tag 信息前缀"
			label(title, 11, p.muted)
			ui.TextInput(serviceDraftSignal(s, &draft.MessagePrefix)).Placeholder(title).Key(popup.key+"-tag-prefix").
				Style(style.Width(style.Fill), style.Height(36)).Label(title)
		})
	})
}
