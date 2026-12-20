package desktop

import (
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type tagBuildViewState struct {
	Open                            bool
	TaskID, TaskPath, TaskCreatedAt string
	Home, TaskRoot                  string
	Workspaces                      []application.Workspace
	Selected                        map[string]bool
	Error                           string
	Checking                        *tagDesktopJobWorker
	Preview                         *application.TagBatchPreview
	PreviewScope                    application.TagJobScope
	RetryOf                         *application.TagRecord
}

// Task workspaces own their saved Tag mode, permission and destination. A
// later service-editor change only applies to subsequently created workspaces.
func (s *app) tagWorkspaceCanBuild(t task, w application.Workspace) bool {
	if t.id == "" || t.archived || !s.configBool("tagEnabled", false) || !w.Record.TagEnabled ||
		w.ServiceID == "" || w.ModuleID == "" {
		return false
	}
	return strings.EqualFold(w.State, "READY") || strings.EqualFold(w.State, "READY_WITH_WARNINGS")
}

func (s *app) workspaceTagActionLabel(w application.Workspace) string {
	if w.Record.TagMode == domain.TagBuildCurrentBranch {
		return "构建测试Tag · 当前分支 " + s.workspaceDisplayBranch(w, w.Record.Branch)
	}
	target := "未设置"
	if w.Record.TagTargetRef != nil && strings.TrimSpace(*w.Record.TagTargetRef) != "" {
		target = s.workspaceDisplayBranch(w, *w.Record.TagTargetRef)
	}
	return "构建测试Tag · 目标 " + target
}

func (s *app) beginWorkspaceTagBuild(t task, w application.Workspace) {
	if s.tagWorkspaceBusy(t, w) || !s.tagWorkspaceCanBuild(t, w) {
		return
	}
	current := s.taskUnit.currentTask()
	if current.id != t.id || current.path != t.path || current.createdAt != t.createdAt || !tagBuildWorkspaceCurrent(current, w) {
		s.lastError = "任务工作区已变化，请刷新后重新构建。"
		s.refreshDesktop()
		return
	}
	s.act("tag.build", t.id, w.ServiceID, w.ModuleID, w.Path, "", nil)
	s.showStartedTagBuild(t)
}

func (s *app) showStartedTagBuild(t task) bool {
	current := s.taskUnit.currentTask()
	if current.id != t.id || current.path != t.path || current.createdAt != t.createdAt {
		return false
	}
	if _, ok := s.backend.(application.TagJobBackend); ok {
		view := s.currentTagJobView()
		if view == nil || !hasPendingTagSubmission(view) && (view.snapshot.ID == "" || len(view.commands) != 0) {
			return false
		}
	} else if !s.busy || s.operationKind != "tag.build" {
		return false
	}
	s.markReadingInteraction()
	s.observeReadingSession()
	if !s.selectTaskContentTab(taskTagTab) {
		return false
	}
	s.observeReadingSession()
	return true
}

func (s *app) openTagBuildBatch(t task) {
	if t.archived {
		return
	}
	workspaces := make([]application.Workspace, 0, len(t.workspaces))
	for _, w := range t.workspaces {
		if s.tagWorkspaceCanBuild(t, w) {
			workspaces = append(workspaces, w)
		}
	}
	if len(workspaces) == 0 {
		return
	}
	s.releaseUnit.state.tagBuild = &tagBuildViewState{
		Open: true, TaskID: t.id, TaskPath: t.path, TaskCreatedAt: t.createdAt,
		Home: s.snapshot.Home, TaskRoot: s.configString("taskRoot"),
		Workspaces: workspaces, Selected: make(map[string]bool),
	}
	s.refreshDesktop()
}

func tagBuildWorkspaceKey(w application.Workspace) string { return w.ServiceID + ":" + w.ModuleID }

func tagBuildWorkspaceCurrent(t task, expected application.Workspace) bool {
	for _, w := range t.workspaces {
		if w.ServiceID == expected.ServiceID && w.ModuleID == expected.ModuleID && w.Path == expected.Path {
			a, b := w.Record, expected.Record
			return a.RepositoryID == b.RepositoryID && a.Branch == b.Branch && a.PushRemote == b.PushRemote &&
				a.TagEnabled == b.TagEnabled && a.TagMode == b.TagMode && a.TagMessagePrefix == b.TagMessagePrefix &&
				tagOptionalStringEqual(a.TagTargetRef, b.TagTargetRef)
		}
	}
	return false
}

func tagOptionalStringEqual(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (s *app) tagBuildIdentityCurrent(state *tagBuildViewState) bool {
	if state == nil || state.Home != s.snapshot.Home || state.TaskRoot != s.configString("taskRoot") {
		return false
	}
	t := s.taskUnit.currentTask()
	if t.id != state.TaskID || t.path != state.TaskPath || t.createdAt != state.TaskCreatedAt || t.archived {
		return false
	}
	for _, w := range state.Workspaces {
		if !s.tagWorkspaceCanBuild(t, w) || !tagBuildWorkspaceCurrent(t, w) {
			return false
		}
	}
	return true
}

func (state *tagBuildViewState) selectionKeys() []string {
	keys := make([]string, 0, len(state.Selected))
	for _, w := range state.Workspaces {
		key := tagBuildWorkspaceKey(w)
		if state.Selected[key] {
			keys = append(keys, key)
		}
	}
	return keys
}

func (s *app) submitTagBuildBatch() {
	defer s.refreshDesktop()
	state := s.releaseUnit.state.tagBuild
	if state == nil || !state.Open || state.Checking != nil || s.tagBuildSelectedBusy(state) {
		return
	}
	keys := state.selectionKeys()
	if !s.tagBuildIdentityCurrent(state) || state.PreviewScope != s.tagJobScope() ||
		!tagPreviewMatches(state.Preview, keys) || !state.Preview.Ready {
		state.Error = "任务、模块或预检结果已变化，请重新预检。"
		state.Preview = nil
		return
	}
	if state.RetryOf != nil && !s.publishedTagCurrent(*state.RetryOf) {
		state.Error = "原 Tag 的推送记录已变化，请核对最新结果。"
		return
	}
	t := s.taskUnit.currentTask()
	s.act("tag.build", state.TaskID, "", "", "", "", map[string]any{"selectionKeys": keys, "batch": true, "preflightId": state.Preview.ID})
	if s.showStartedTagBuild(t) {
		state.Open = false
		s.releaseUnit.state.tagBuild = nil
	}
}

func (s *app) renderTagBuildDialog(p palette) {
	state := s.releaseUnit.state.tagBuild
	if state == nil || !state.Open {
		return
	}
	size := ui.Current().Size()
	changes := s.desktopState().changes
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(show, _ bool) {
		if !show && s.releaseUnit.state.tagBuild == state {
			if state.Checking != nil {
				state.Checking.cancel()
			}
			state.Open = false
			s.releaseUnit.state.tagBuild = nil
			s.refreshDesktop()
		}
	})
	message := func() string {
		changes.Get()
		if !s.tagBuildIdentityCurrent(state) || (state.Preview != nil && state.PreviewScope != s.tagJobScope()) {
			return "任务工作区或测试目标已变化，请关闭后重新选择。"
		}
		return state.Error
	}
	selected := make(map[string]*ui.Signal[bool], len(state.Workspaces))
	for _, workspace := range state.Workspaces {
		key := tagBuildWorkspaceKey(workspace)
		selected[key] = ui.NewSignal(state.Selected[key])
	}
	setSelected := func(key string, value bool) {
		state.Error = ""
		selected[key].Set(value)
		if value {
			state.Selected[key] = true
		} else {
			delete(state.Selected, key)
		}
	}
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
		panel.Key("tag-build-batch-dialog").Style(
			style.Width(func() float32 { return max(320, min(680, size.Get().Width-48)) }),
			style.MaxHeight(func() float32 { return max(260, min(650, size.Get().Height-48)) }),
			style.Padding(18), style.Gap(12), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(14),
		).Children(func() {
			label("批量测试Tag", 18, p.text).Style(style.FontWeight(600))
			ui.DynamicOn(func() *application.TagBatchPreview { changes.Get(); return state.Preview }, func(preview *application.TagBatchPreview) {
				if preview != nil {
					s.renderTagBatchPreview(state, preview, p)
					return
				}
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					label("选择要构建的服务模块", 12, p.muted).Style(style.Grow(1))
					ui.Row().Style(style.Gap(8)).Children(func() {
						reactiveToolButton("tag-build-select-all", "全选", p, false, func() bool { changes.Get(); return state.Checking == nil }).OnClick(func() {
							t := s.taskUnit.currentTask()
							for _, workspace := range state.Workspaces {
								if !s.tagWorkspaceBusy(t, workspace) {
									setSelected(tagBuildWorkspaceKey(workspace), true)
								}
							}
							s.refreshDesktop()
						})
						reactiveToolButton("tag-build-select-none", "全不选", p, false, func() bool { changes.Get(); return state.Checking == nil }).OnClick(func() {
							for key := range selected {
								setSelected(key, false)
							}
							s.refreshDesktop()
						})
					})
				})
				ui.ScrollView().Style(style.Width(style.Fill), style.MinHeight(120), style.MaxHeight(420), style.Gap(6)).Children(func() {
					ui.For(func() []application.Workspace {
						changes.Get()
						return state.Workspaces
					}, tagBuildWorkspaceKey, func(workspace application.Workspace) {
						key := tagBuildWorkspaceKey(workspace)
						checked := selected[key]
						name := firstNonEmpty(workspace.Record.ModuleName, workspace.Record.ServiceName, workspace.Name)
						// A single checkbox owns the entire row, including its text and padding.
						ui.Checkbox(checked, "").Key("tag-build-row-"+key).Style(
							style.Width(style.Fill), style.Padding(8), style.Gap(10), style.Align(style.Center), style.Radius(8),
							style.Background(p.soft), style.Hover(style.Background(p.line)), style.Checked(style.Background(p.selected)),
						).Label("选择构建 " + name).Disabled(func() bool {
							changes.Get()
							return state.Checking != nil || s.tagWorkspaceBusy(s.taskUnit.currentTask(), workspace)
						}).OnChange(func() {
							setSelected(key, checked.Peek())
							s.refreshDesktop()
						}).Children(func() {
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
								label(name, 13, p.text).Style(style.FontWeight(600), style.Wrap(true))
								label(firstNonEmpty(workspace.Record.ServiceName, workspace.Name)+" · "+workspace.Record.Branch, 11, p.muted).Style(style.Wrap(true))
								label(s.workspaceTagActionLabel(workspace), 11, p.muted).Style(style.Wrap(true))
							})
						})
					})
				})
			})
			ui.Show(func() bool { return message() != "" }, func() {
				ui.Text(message).Style(style.FontSize(12), style.TextColor(p.danger), style.Wrap(true))
			})
			ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
				action("tag-build-cancel", "", "取消", p, false).OnClick(func() { open.Set(false) })
				ui.DynamicOn(func() string {
					changes.Get()
					switch {
					case state.Checking != nil:
						return "预检中…"
					case state.Preview == nil:
						return "开始预检"
					case !state.Preview.Ready:
						return "复检"
					default:
						return "确认构建"
					}
				}, func(title string) {
					if state.Preview != nil && state.Checking == nil {
						action("tag-build-back", "", "返回选择", p, false).OnClick(func() {
							state.Preview, state.RetryOf, state.Error = nil, nil, ""
							s.refreshDesktop()
						})
					}
					reactiveToolButton("tag-build-submit", title, p, true, func() bool {
						changes.Get()
						return len(state.Selected) > 0 && state.Checking == nil && s.tagBuildIdentityCurrent(state) &&
							(state.Preview == nil || state.PreviewScope == s.tagJobScope()) && !s.tagBuildSelectedBusy(state)
					}).OnClick(func() {
						if title == "确认构建" {
							s.submitTagBuildBatch()
							return
						}
						s.previewTagBuildBatch(state)
					})
				})
			})
		})
	})
}

func (s *app) tagBuildSelectedBusy(state *tagBuildViewState) bool {
	for _, workspace := range state.Workspaces {
		if state.Selected[tagBuildWorkspaceKey(workspace)] && s.tagWorkspaceBusy(s.taskUnit.currentTask(), workspace) {
			return true
		}
	}
	return false
}
