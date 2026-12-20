// Package taskmenu defines the commands available for one task at a point in
// time. It has no dependency on a window, a selected row, or a backend.
package taskmenu

type Command uint8

const (
	Separator Command = iota
	OpenCodex
	LinkRequirement
	RefreshStatuses
	SyncComments
	MergeMain
	OpenDirectory
	CopyDirectory
	RegenerateInstructions
	OpenMaterials
	CopyMaterials
	PrepareMaterials
	ConfigureMaterials
	AssociateMaterials
	RetryMaterials
	Pin
	Unpin
	Archive
	Restore
	RestoreWorkspaces
	Delete
	NewCodex
	CodexRules
)

type State struct {
	HasBackend, Busy, HasPath, Codex                     bool
	HasChatPicker, CurrentTask                           bool
	Archived, Pinned, Linked                             bool
	Refreshing, CanSyncComments, CanMerge                bool
	MaterialsReady, MaterialsFailed, MaterialsConfigured bool
}

type Item struct {
	Command          Command
	Label, Icon      string
	Disabled, Danger bool
}

func Items(s State) []Item {
	items := make([]Item, 0, 20)
	add := func(cmd Command, label, icon string, enabled bool) {
		items = append(items, Item{Command: cmd, Label: label, Icon: icon, Disabled: !enabled, Danger: cmd == Delete})
	}
	separator := func() { items = append(items, Item{Command: Separator}) }
	run := s.HasBackend && !s.Busy
	if s.Codex {
		add(OpenCodex, "在 Codex 中打开", "launch", run && s.HasPath)
		if s.HasChatPicker {
			add(NewCodex, "新建 Codex 会话", "plus", run && s.HasPath)
			if s.CurrentTask {
				add(CodexRules, "查看 Codex 生效规则", "file", run && s.HasPath)
			}
		}
		separator()
	}
	if !s.Linked {
		add(LinkRequirement, "关联需求", "file", run)
	}
	add(RefreshStatuses, "刷新全部需求状态", "refresh", s.HasBackend && !s.Refreshing)
	add(SyncComments, "同步需求评论", "refresh", s.CanSyncComments)
	add(MergeMain, "批量合并主分支", "branch", run && !s.Archived && s.CanMerge)
	separator()
	add(OpenDirectory, "打开任务目录", "folder", s.HasBackend && s.HasPath)
	add(CopyDirectory, "复制任务目录", "copy", s.HasPath)
	add(RegenerateInstructions, "重新生成任务说明", "file", run && s.HasPath)
	separator()
	switch {
	case s.MaterialsReady:
		add(OpenMaterials, "打开任务资料目录", "folder", s.HasBackend)
		add(CopyMaterials, "复制任务资料路径", "copy", true)
	case !s.Linked:
		add(PrepareMaterials, "准备本地任务资料", "folder", run)
	case !s.MaterialsConfigured:
		add(ConfigureMaterials, "配置任务资料", "settings", true)
	case s.MaterialsFailed:
		add(RetryMaterials, "重试关联任务资料", "refresh", run)
	default:
		add(AssociateMaterials, "关联任务资料", "refresh", run)
	}
	separator()
	if s.Pinned {
		add(Unpin, "取消置顶", "pin", true)
	} else {
		add(Pin, "置顶任务", "pin", true)
	}
	separator()
	if s.Archived {
		add(Restore, "恢复归档", "archive", !s.Busy)
	} else {
		add(Archive, "归档任务", "archive", !s.Busy)
	}
	add(RestoreWorkspaces, "恢复已回收工作区", "refresh", run)
	separator()
	add(Delete, "删除任务", "delete", !s.Busy)
	return items
}

// Allows uses the same rules as rendering, including commands whose meaning
// changes while a native menu is open (pin/unpin, archive/restore, etc.).
func (s State) Allows(command Command) bool {
	for _, item := range Items(s) {
		if item.Command == command {
			return command != Separator && !item.Disabled
		}
	}
	return false
}
