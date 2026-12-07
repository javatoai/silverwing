package desktop

import (
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/application"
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

// A menu or confirmation belongs to a task incarnation and application context,
// independently of the task currently open in the detail pane.
type taskActionScope struct {
	taskID, taskPath, taskCreatedAt string
	home, taskRoot, page            string
	archived                        bool
}

func (s *app) taskActionScopeFor(t task) (taskActionScope, bool) {
	current := s.taskUnit.taskByID(t.id)
	if t.id == "" || current.id == "" || current.path != t.path ||
		current.createdAt != t.createdAt || current.archived != t.archived {
		return taskActionScope{}, false
	}
	return taskActionScope{
		taskID: t.id, taskPath: t.path, taskCreatedAt: t.createdAt, archived: t.archived,
		home: s.snapshot.Home, taskRoot: s.configString("taskRoot"), page: s.page,
	}, true
}

// Menu choices also depend on the material association and configuration shown
// when opening. Keep these transient details out of persisted task identity.
type taskMenuScope struct {
	taskActionScope
	configJSON, groupID, branch, requirementURL, requirementID string
	materialsPath, materialsStatus, materialsFailureReason     string
}

func (s *app) taskMenuScopeFor(t task) (taskMenuScope, bool) {
	base, valid := s.taskActionScopeFor(t)
	return taskMenuScope{taskActionScope: base, configJSON: s.settingsUnit.state.configJSON, groupID: t.groupID, branch: t.branch,
		requirementURL: t.requirementURL, requirementID: t.requirementID, materialsPath: t.materialsPath,
		materialsStatus: t.materialsStatus, materialsFailureReason: t.materialsFailureReason}, valid
}

func (s *app) taskMenuScopeCurrent(expected taskMenuScope) bool {
	actual, valid := s.taskMenuScopeFor(s.taskUnit.taskByID(expected.taskID))
	return valid && actual == expected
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

	add := func(label, icon string, available func(task) bool, choose func(task)) *ui.MenuItem {
		return menu.Item(label).Icon(menuIcon(icon)).Disabled(available != nil && !available(t)).
			Tooltip(label).Content(func(ui.MenuItemContent) {
			ui.Row().Style(style.Height(26), style.MinWidth(0), style.Align(style.Center)).Children(func() {
				ui.Text(label).Style(style.FontSize(12), style.MinWidth(0), style.SingleLine(true))
			})
		}).OnClick(func() {
			current := s.taskUnit.taskByID(scope.taskID)
			actual, valid := s.taskMenuScopeFor(current)
			if !valid || actual != scope || (available != nil && !available(current)) {
				return
			}
			s.markReadingInteraction()
			choose(current)
			s.refreshDesktop()
		})
	}
	canRun := func(task) bool { return !s.busy && s.backend != nil }
	hasBackend := func(task) bool { return s.backend != nil }
	hasPath := func(t task) bool { return t.path != "" }
	canRunInTask := func(t task) bool { return canRun(t) && hasPath(t) }
	idle := func(task) bool { return !s.busy }
	openDirectory := func(t task, path string) {
		s.dispatchScopedSystemOpen(application.Action{
			Kind: "system.open", TaskID: t.id, Path: path, Payload: map[string]any{"desktopSystemOpenDirectory": true},
		}, &scope)
	}

	pinned := s.taskIsPinned(t)
	pinLabel := "置顶任务"
	if pinned {
		pinLabel = "取消置顶"
	}
	if containsString(stringArray(s.configArray("defaultWorkspaceToolIds")), "codex") {
		add("在 Codex 中打开", "launch", canRunInTask, func(t task) {
			s.dispatchTaskContextAction(application.Action{Kind: "codex.run", TaskID: t.id, Path: t.path}, &scope)
		})
		menu.Separator()
	}
	if t.requirementURL == "" {
		add("关联需求", "file", canRun, s.openTaskRequirementForm)
	}
	add("同步需求评论", "refresh", s.canRetryTaskRequirementCommentSync, s.retryTaskRequirementCommentSync)
	add("批量合并主分支", "branch", func(t task) bool {
		return canRun(t) && !t.archived && s.taskHasMainBranchMergeBatch(t)
	}, s.openWorkspaceMergeBatch)
	menu.Separator()
	add("打开任务目录", "folder", func(t task) bool { return hasBackend(t) && hasPath(t) }, func(t task) {
		openDirectory(t, t.path)
	})
	add("复制任务目录", "copy", hasPath, func(t task) { s.copyTextToClipboard(clipboard, t.path, "已复制任务目录") })
	add(regenerateTaskInstructionsLabel, "file", canRunInTask, func(task) { s.regenerateTaskInstructions(scope) })
	menu.Separator()

	retryMaterials := func(t task) {
		s.dispatchTaskContextAction(application.Action{Kind: "task.materials-retry", TaskID: t.id}, &scope)
	}
	switch {
	case t.materialsReady():
		add("打开任务资料目录", "folder", hasBackend, func(t task) { openDirectory(t, t.materialsPath) })
		add("复制任务资料路径", "copy", nil, func(t task) {
			s.copyTextToClipboard(clipboard, t.materialsPath, "已复制任务资料路径")
		})
	case t.requirementURL == "":
		add("准备本地任务资料", "folder", canRun, retryMaterials)
	default:
		configured := strings.TrimSpace(s.configString("requirementMaterialsRoot")) != "" && strings.TrimSpace(s.configString("requirementMaterialsSubdirectory")) != ""
		if !configured {
			add("配置任务资料", "settings", nil, func(task) {
				s.page, s.settingsUnit.state.settingsTab, s.settingsUnit.state.settingsPage, s.settingsUnit.state.settingsLoaded = "settings", "资料与说明", "paths", ""
			})
		} else {
			label := "关联任务资料"
			if t.materialsFailed() {
				label = "重试关联任务资料"
			}
			add(label, "refresh", canRun, retryMaterials)
		}
	}
	menu.Separator()
	add(pinLabel, "pin", nil, func(t task) { s.setTaskPinned(t, !pinned) })
	menu.Separator()
	if t.archived {
		add("恢复归档", "archive", idle, func(t task) {
			s.dispatchTaskContextAction(application.Action{Kind: "task.restore", TaskID: t.id, Path: t.path}, &scope)
		})
	} else {
		add("归档任务", "archive", idle, s.openTaskArchiveDialog)
	}
	add("恢复已回收工作区", "refresh", canRun, func(t task) {
		s.dispatchTaskContextAction(application.Action{Kind: "task.restore-recycled-workspaces", TaskID: t.id, Path: t.path}, &scope)
	})
	menu.Separator()
	add("删除任务", "delete", idle, s.openTaskDeleteDialog).Danger()
}
