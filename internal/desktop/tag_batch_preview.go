package desktop

import (
	"fmt"
	"slices"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func tagPreviewMatches(preview *application.TagBatchPreview, keys []string) bool {
	if preview == nil || preview.ID == "" || len(keys) == 0 || len(preview.Items) != len(keys) {
		return false
	}
	for i, item := range preview.Items {
		if item.SelectionKey != keys[i] || (preview.Ready && (item.Error != "" || len(item.ConflictFiles) > 0 || item.EstimatedTag == "")) {
			return false
		}
	}
	return true
}

func (s *app) tagFailedBuildConfirmed(record application.TagRecord) bool {
	if record.State != string(domain.TagOperationSuccess) || record.GenbuStatus.Build != domain.GenbuFailed || !s.integrationReady("genbu") {
		return false
	}
	cfg, err := s.readSnapshotAppConfig()
	if err != nil {
		return false
	}
	status := s.tagHistoryGenbuStatus(record.TaskID, record.ID, record.GenbuStatus)
	return status.ForProbeService(tagHistoryGenbuProbeService(cfg, record.ServiceID)).BuildEvidence() == domain.GenbuFailed
}

func (s *app) failedTagCurrent(record application.TagRecord) bool {
	return record.PreflightID != "" && !s.tagRecordBusy(record) &&
		slices.ContainsFunc(s.taskTagHistoryRecords(record.TaskID), func(current application.TagRecord) bool {
			return current.ID == record.ID && current.PreflightID == record.PreflightID && current.ServiceID == record.ServiceID &&
				current.ModuleID == record.ModuleID && current.Tag == record.Tag && s.tagFailedBuildConfirmed(current)
		})
}

// A completed preflight is single-use. Recheck a failed build with the
// current workspace and a fresh plan, preserving the old history record.
func (s *app) recheckFailedTag(history *tagHistoryViewState, record application.TagRecord) {
	if !s.tagHistoryStateCurrent(history) || history.TaskID != record.TaskID || !s.failedTagCurrent(record) {
		return
	}
	if open := s.releaseUnit.state.tagBuild; open != nil && open.Open {
		return
	}
	t := s.taskUnit.currentTask()
	for _, w := range t.workspaces {
		if w.ServiceID == record.ServiceID && w.ModuleID == record.ModuleID && s.tagWorkspaceCanBuild(t, w) {
			s.openTagBuildBatch(t)
			state := s.releaseUnit.state.tagBuild
			state.RetryOf = &record
			state.Selected[tagBuildWorkspaceKey(w)] = true
			s.previewTagBuildBatch(state)
			return
		}
	}
	history.Error = "当前任务已没有可构建的对应模块，请核对工作区。"
	s.refreshDesktop()
}

func (s *app) previewTagBuildBatch(state *tagBuildViewState) {
	defer s.refreshDesktop()
	if s.releaseUnit.state.tagBuild != state || !state.Open || state.Checking != nil || s.tagBuildSelectedBusy(state) {
		return
	}
	keys, scope := state.selectionKeys(), s.tagJobScope()
	if len(keys) == 0 || !s.tagBuildIdentityCurrent(state) {
		state.Error = "任务或选择已变化，请重新选择。"
		return
	}
	var previousID string
	if state.Preview != nil {
		if state.PreviewScope != scope || !tagPreviewMatches(state.Preview, keys) || state.Preview.Ready {
			return
		}
		previousID = state.Preview.ID
	}
	backend, ok := s.backend.(application.TagBatchPreviewer)
	win := s.tagJobWindow()
	if !ok || win == nil || win.IsDestroyed() {
		state.Error = "预检不可用，请重新打开任务后重试。"
		return
	}
	worker := s.newTagDesktopWorker()
	if worker == nil {
		return
	}
	state.Checking, state.Error = worker, ""
	go func() {
		defer s.finishTagDesktopWorker(worker)
		result, err := backend.PreviewTagBatch(worker.ctx, scope, keys, previousID)
		if worker.ctx.Err() != nil || win.IsDestroyed() {
			return
		}
		applied := make(chan struct{})
		s.postDesktop(win, func() {
			defer close(applied)
			if worker.ctx.Err() != nil || win.IsDestroyed() || s.releaseUnit.state.tagBuild != state || state.Checking != worker || !state.Open {
				return
			}
			state.Checking = nil
			switch {
			case scope != s.tagJobScope() || !s.tagBuildIdentityCurrent(state) || !slices.Equal(state.selectionKeys(), keys):
				state.Preview = nil
				state.Error = "任务或选择已变化，请重新预检。"
			case err != nil:
				state.Error = "预检失败：" + err.Error()
			case !tagPreviewMatches(&result, keys) || (previousID != "" && previousID != result.ID):
				state.Preview = nil
				state.Error = "预检结果与所选模块不一致，请重新预检。"
			default:
				state.Preview, state.PreviewScope = &result, scope
			}
		})
		select {
		case <-applied:
		case <-worker.ctx.Done():
		}
	}()
}

func tagPreviewName(w application.Workspace) string {
	service := firstNonEmpty(w.Record.ServiceName, w.Name, w.ServiceID)
	module := firstNonEmpty(w.Record.ModuleName, w.ModuleID)
	if module == "" || module == service {
		return service
	}
	return service + " · " + module
}

func (s *app) renderTagBatchPreview(state *tagBuildViewState, preview *application.TagBatchPreview, p palette) {
	names := map[string]string{}
	for _, w := range state.Workspaces {
		names[tagBuildWorkspaceKey(w)] = tagPreviewName(w)
	}
	if preview.Ready {
		label(fmt.Sprintf("%d 个模块预检通过，确认后推送分支并创建测试 Tag。", len(preview.Items)), 12, p.green).Style(style.Wrap(true))
	} else {
		label("尚未推送。请处理标记的问题后复检，或返回调整选择。", 12, p.amber).Style(style.Wrap(true))
	}
	ui.ScrollView().Style(style.Width(style.Fill), style.MinHeight(100), style.MaxHeight(420), style.Gap(7)).Children(func() {
		for _, item := range preview.Items {
			background := p.soft
			if item.Error != "" {
				background = p.amberBg
			}
			ui.Column().Key("tag-preview-"+item.SelectionKey).Style(style.Width(style.Fill), style.Padding(10), style.Gap(4), style.Background(background), style.Radius(9)).Children(func() {
				label(firstNonEmpty(names[item.SelectionKey], item.SelectionKey), 13, p.text).Style(style.FontWeight(600), style.Wrap(true))
				branch := item.Source + shortPreviewCommit(item.SourceSHA)
				if item.Target != "" {
					branch += " → " + item.Remote + "/" + item.Target + shortPreviewCommit(item.TargetSHA)
				}
				label(branch, 12, p.muted).Style(style.Wrap(true)).Selectable()
				if item.Error != "" {
					label(item.Error, 12, p.danger).Style(style.Wrap(true)).Selectable()
					if len(item.ConflictFiles) > 0 {
						label("冲突文件 · "+strings.Join(item.ConflictFiles, "、"), 12, p.text).Style(style.Wrap(true)).Selectable()
					}
					if item.Worktree != "" {
						label("隔离工作区 · "+item.Worktree, 12, p.text).Style(style.Wrap(true)).Selectable()
					}
					return
				}
				label("预计 Tag · "+item.EstimatedTag, 13, p.blue).Style(style.Wrap(true)).Selectable()
				label(tagPreviewSummary(item), 11, p.muted).Style(style.Wrap(true))
			})
		}
	})
}

func shortPreviewCommit(sha string) string {
	if sha == "" {
		return ""
	}
	return " (" + sha[:min(len(sha), 8)] + ")"
}

func tagPreviewSummary(item application.TagBatchPreviewItem) string {
	mode := "当前分支"
	switch item.MergeMode {
	case "ALREADY_MERGED":
		mode = "已合并"
	case "FAST_FORWARD":
		mode = "快进合并"
	case "MERGE_COMMIT":
		mode = "合并提交"
	}
	source := "源分支已同步"
	if item.NewBranch {
		source = "将创建远端源分支"
	} else if item.Ahead > 0 {
		source = fmt.Sprintf("将推送 %d 个提交", item.Ahead)
	}
	return fmt.Sprintf("%s · %d 个非合并提交 · %s", mode, item.CommitCount, source)
}
