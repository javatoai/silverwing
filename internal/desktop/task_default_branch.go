package desktop

import (
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"
)

func suggestedTaskDefaultBranch(t task) string {
	var branch string
	for _, ws := range t.workspaces {
		if ws.Strategy != string(domain.WorkspaceStandardWorktree) ||
			(ws.State != string(domain.WorkspaceReady) && ws.State != string(domain.WorkspaceReadyWithWarnings)) {
			continue
		}
		if current := strings.TrimSpace(ws.Branch); current != "" {
			if branch != "" && current != branch {
				return ""
			}
			branch = current
		}
	}
	return branch
}

func (s *app) openTaskDefaultBranch(t task) {
	scope, valid := s.taskMenuScopeFor(t)
	if !valid || s.busy || s.dialogOpen || s.backend == nil || t.archived || strings.TrimSpace(t.branch) != "" {
		return
	}
	s.openForm("task.default-branch", "设置任务默认分支", t.id, "", "", t.path,
		formField{key: "branch", label: "默认分支", value: suggestedTaskDefaultBranch(t), placeholder: "feature/需求名称"})
	s.form.taskScope = &scope
	s.form.text = "用于以后添加 Worktree，已有工作区保留原分支。设置后，未处理的旧申请需重新发起。"
}

func (s *app) submitTaskDefaultBranch(form actionForm, payload map[string]any) {
	branch := strings.TrimSpace(payloadString(payload, "branch"))
	message := ""
	switch {
	case branch == "" || strings.ContainsAny(branch, " \t\n\r") || domain.ContainsUnresolvedBranchPlaceholder(branch):
		message = "请填写合法的 Git 分支名称。"
	case form.taskScope == nil || !s.taskMenuScopeCurrent(*form.taskScope):
		message = "任务或配置已变化，请重新打开。"
	}
	for i := range s.form.fields {
		s.form.fields[i].error = message
	}
	if message != "" {
		return
	}
	s.dialogOpen = false
	s.dispatchTaskContextAction(application.Action{Kind: "task.default-branch", TaskID: form.taskID, Path: form.path,
		Payload: map[string]any{"branch": branch}}, form.taskScope)
}
