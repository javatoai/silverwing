package desktop

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"silverwing-go/internal/workspace"
)

// renderBranchReuseConflict presents the preflight evidence. Each form owns
// its acknowledgement and submission gates.
func renderBranchReuseConflict(p palette, conflict workspace.BranchReuseConflict) {
	renderBranchReuseConflictDetails(p, conflict, true)
}

func renderBranchReuseConflictSummary(p palette, conflict workspace.BranchReuseConflict) {
	renderBranchReuseConflictDetails(p, conflict, false)
}

func renderBranchReuseConflictDetails(p palette, conflict workspace.BranchReuseConflict, includeRepositoryIdentity bool) {
	serviceName := firstNonEmpty(conflict.ServiceName, "未命名服务")
	moduleName := firstNonEmpty(conflict.ModuleName, "模块")
	if includeRepositoryIdentity {
		serviceName = firstNonEmpty(conflict.ServiceName, conflict.ServiceID)
		moduleName = firstNonEmpty(conflict.ModuleName, conflict.Key.RepositoryID)
	}
	// TODO(mygo 1.0): .Background(p.surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Padding(8), s.Gap(3), s.Background(p.surface), s.Radius(7)).Children(func() {
		label(serviceName+" · "+moduleName, 11, p.text).Style(s.FontWeight(600))
		label("分支："+conflict.Key.Branch, 11, p.text)
		if includeRepositoryIdentity {
			label("仓库："+conflict.Key.RepositoryID, 10, p.muted).Selectable()
			label("状态指纹："+conflict.Key.StateFingerprint, 10, p.muted).Selectable()
		}
		if conflict.LocalExists {
			label("本地分支已存在", 10, p.muted)
		}
		if len(conflict.RemoteRefs) > 0 {
			label("远程分支："+strings.Join(conflict.RemoteRefs, ", "), 10, p.muted)
		}
		for _, path := range conflict.OccupiedWorktreePaths {
			label("已被 Worktree 检出："+path, 10, p.amber).Selectable()
		}
		for _, path := range conflict.LockedWorktreePaths {
			label("Worktree 已锁定，需先在 Git 中 unlock："+path, 10, p.amber).Selectable()
		}
	})
}
