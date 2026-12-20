package desktop

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
)

// PendingTagSubmission is a presentation-only admission receipt. Its nonce and
// selection keys are never operation IDs, persisted history, or backend input.
type PendingTagSubmission struct {
	Nonce      string
	Scope      application.TagJobScope
	Title      string
	Items      []pendingTagItem
	knownItems map[string]bool
	focus      bool
}

type pendingTagItem struct {
	selectionKey, serviceName, moduleName, sourceBranch, targetBranch, remote, mode, path string
}

func (s *app) preparePendingTagSubmission(scope application.TagJobScope, action application.Action, view *tagDesktopJobView) *PendingTagSubmission {
	if action.Kind != "tag.build" {
		return nil
	}
	keys := tagJobSelectionKeys(action.Payload)
	if action.ServiceID != "" {
		keys = []string{action.ServiceID + ":" + action.ModuleID}
	}
	t := s.taskUnit.currentTask()
	if all, _ := action.Payload["allServices"].(bool); all && len(keys) == 0 {
		for _, workspace := range t.workspaces {
			if workspace.Record.TagEnabled {
				keys = append(keys, tagBuildWorkspaceKey(workspace))
			}
		}
	}
	if len(keys) == 0 {
		return nil
	}
	pending := &PendingTagSubmission{Scope: scope, Title: firstNonEmpty(t.title, "Tag 构建"), knownItems: map[string]bool{}, focus: true}
	for _, item := range view.snapshot.Items {
		pending.knownItems[item.ID] = true
	}
	seen := map[string]bool{}
	for _, key := range keys {
		if seen[key] {
			continue
		}
		seen[key] = true
		found := false
		for _, workspace := range t.workspaces {
			if tagBuildWorkspaceKey(workspace) != key {
				continue
			}
			target := ""
			if workspace.Record.TagTargetRef != nil {
				target = *workspace.Record.TagTargetRef
			}
			remote := s.workspaceSoleRemote(workspace)
			pending.Items = append(pending.Items, pendingTagItem{
				selectionKey: key,
				serviceName:  firstNonEmpty(workspace.Record.ServiceName, workspace.Name, workspace.ServiceID),
				moduleName:   firstNonEmpty(workspace.Record.ModuleName, workspace.Name, workspace.ModuleID),
				sourceBranch: displayGitBranch(workspace.Record.Branch, remote),
				targetBranch: displayGitBranch(target, remote),
				remote:       workspace.Record.PushRemote, mode: string(workspace.Record.TagMode), path: workspace.Path,
			})
			found = true
			break
		}
		// Actual desktop controls pass canonical keys from the captured task.
		// An unknown/alias selection remains solely the backend's validation.
		if !found {
			return nil
		}
	}
	return pending
}

func samePendingTagItems(left, right *PendingTagSubmission) bool {
	if left.Scope != right.Scope || len(left.Items) != len(right.Items) {
		return false
	}
	byKey := make(map[string]pendingTagItem, len(left.Items))
	for _, item := range left.Items {
		byKey[item.selectionKey] = item
	}
	for _, item := range right.Items {
		if byKey[item.selectionKey] != item {
			return false
		}
	}
	return true
}

func hasPendingTagSubmission(view *tagDesktopJobView) bool {
	if view == nil {
		return false
	}
	for _, command := range view.commands {
		if command.pending != nil {
			return true
		}
	}
	return false
}

func visiblePendingTagItems(view *tagDesktopJobView, pending *PendingTagSubmission) []pendingTagItem {
	items := make([]pendingTagItem, 0, len(pending.Items))
	for _, candidate := range pending.Items {
		accepted := false
		for _, item := range view.snapshot.Items {
			if item.Kind == "tag.build" && item.SelectionKey == candidate.selectionKey && !pending.knownItems[item.ID] && item.Record != nil {
				accepted = true
				break
			}
		}
		if !accepted {
			items = append(items, candidate)
		}
	}
	return items
}

type tagPendingCard struct {
	pending *PendingTagSubmission
	items   []pendingTagItem
}

func (s *app) visibleTagPendingCards() []tagPendingCard {
	view := s.currentTagJobView()
	if view == nil || s.releaseUnit.state.tagJobs == nil {
		return nil
	}
	s.releaseUnit.state.tagJobs.mu.Lock()
	closed := s.releaseUnit.state.tagJobs.closed
	s.releaseUnit.state.tagJobs.mu.Unlock()
	if closed {
		return nil
	}
	scope := s.tagJobScope()
	var cards []tagPendingCard
	for _, command := range view.commands {
		pending := command.pending
		if pending == nil || pending.Scope != scope {
			continue
		}
		if items := visiblePendingTagItems(view, pending); len(items) != 0 {
			cards = append(cards, tagPendingCard{pending: pending, items: items})
		}
	}
	return cards
}

func renderPendingTagSubmission(p palette, view tagPendingCard) {
	pending, items := view.pending, view.items
	card := ui.Column().Key(pending.Nonce).Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(4), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(12)).Label("Tag 构建准备 · " + pending.Nonce)
	if pending.focus {
		card.ScrollIntoView(ui.ScrollIntoViewOptions{})
		pending.focus = false
	}
	card.Children(func() {
		label(pending.Title, 12, p.text).Style(style.FontWeight(600), style.SingleLine(true)).Tooltip(pending.Title)
		label(fmt.Sprintf("本次操作 %d 项 · 准备中 %d", len(items), len(items)), 11, p.muted).Style(style.Wrap(true))
		for index, item := range items {
			if index > 0 {
				ui.Divider()
			}
			ui.Column().Key(item.selectionKey).Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(5, 0), style.Gap(4)).Label("Tag 准备条目 · " + pending.Nonce + ":" + item.selectionKey).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(func() {
					name := item.serviceName
					if item.moduleName != item.serviceName {
						name += " · " + item.moduleName
					}
					label(name, 13, p.text).Style(style.FontWeight(600), style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(name)
					label("准备构建", 11, p.blue).Style(style.NoShrink(true), style.NoWrap(true))
				})
				branches := item.sourceBranch + " → " + firstNonEmpty(item.targetBranch, "目标待确认")
				label(branches, 11, p.muted).Style(style.Width(style.Fill), style.MinWidth(0), style.SingleLine(true)).Tooltip(branches)
			})
		}
	})
}
