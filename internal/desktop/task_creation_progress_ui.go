package desktop

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"silverwing-go/internal/application"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type taskCreationProgressState struct {
	token      string
	generation uint64
	signature  string
	mode       string

	phase          workspace.TaskCreationProgressPhase
	message        string
	finished       bool
	cancelling     bool
	interrupted    bool
	failure        string
	cleanupFailure bool

	services []*taskCreationProgressService
	scroll   *ui.ScrollState
	revision *ui.Signal[uint64]
	lastSeq  uint64
}

type taskCreationProgressService struct {
	id      string
	name    string
	status  workspace.TaskCreationProgressStatus
	message string
	modules []*taskCreationProgressModule
}

type taskCreationProgressModule struct {
	id          string
	name        string
	phase       workspace.TaskCreationProgressPhase
	status      workspace.TaskCreationProgressStatus
	message     string
	active      []taskCreationModulePhase
	failure     string
	cleanup     string
	checked     bool
	prepared    bool
	rolledBack  bool
	cleanupFail bool
}

type taskCreationModulePhase struct {
	phase   workspace.TaskCreationProgressPhase
	message string
}

func (progress *taskCreationProgressState) publish() {
	if progress.revision != nil {
		progress.revision.Update(func(value uint64) uint64 { return value + 1 })
	}
}

type taskCreationProgressRequest struct {
	ctx        context.Context
	window     *mygo.Window
	state      *taskCreationState
	progress   *taskCreationProgressState
	token      string
	generation uint64
	home       string
	configJSON string
	signature  string
	kind       string
	preflight  *taskCreationPreflightRequest
}

func newTaskCreationProgressState(s *app, state *taskCreationState, generation uint64) *taskCreationProgressState {
	if state == nil {
		return nil
	}
	progress := &taskCreationProgressState{
		token: state.token, generation: generation,
		mode:    "create",
		phase:   workspace.TaskCreationPhaseChecking,
		message: "正在检查任务信息与分支状态…",
	}
	if state.preview != nil {
		progress.signature = state.preview.signature
	}
	for _, service := range state.config.ServiceCatalog() {
		if !state.services[service.ID] {
			continue
		}
		serviceProgress := &taskCreationProgressService{id: service.ID, name: taskServiceDisplayName(s, service)}
		for _, moduleID := range state.moduleOrder[service.ID] {
			draft := state.moduleData[service.ID][moduleID]
			if draft == nil {
				continue
			}
			name := strings.TrimSpace(draft.Name)
			if name == "" {
				name = draft.ID
			}
			serviceProgress.modules = append(serviceProgress.modules, &taskCreationProgressModule{id: moduleID, name: name})
		}
		if len(serviceProgress.modules) == 0 {
			serviceProgress.modules = append(serviceProgress.modules, &taskCreationProgressModule{name: "工作区"})
		}
		progress.services = append(progress.services, serviceProgress)
	}
	return progress
}

func (s *app) taskCreationProgressUpdates(ctx context.Context, action application.Action) func(workspace.TaskCreationProgress) {
	if ctx == nil || action.Kind != "task.create" {
		return nil
	}
	state := s.taskUnit.state.taskCreation
	if state == nil || !s.dialogOpen || s.form.mode != "task-create" ||
		payloadString(action.Payload, "taskCreateToken") != state.token || state.phase != "creating" || state.creationProgress == nil {
		return nil
	}
	progress := state.creationProgress
	if progress.token != state.token || progress.generation != state.progressGeneration {
		return nil
	}
	request := &taskCreationProgressRequest{
		ctx: ctx, window: s.win, state: state, progress: progress,
		token: state.token, generation: state.progressGeneration,
		home: s.snapshot.Home, configJSON: s.settingsUnit.state.configJSON, signature: progress.signature, kind: action.Kind,
	}
	return s.taskCreationProgressCallback(request)
}

func (s *app) taskCreationPreflightProgressUpdates(preflight *taskCreationPreflightRequest) func(workspace.TaskCreationProgress) {
	if s == nil || preflight == nil || preflight.ctx == nil || preflight.form == nil || preflight.form.creationProgress == nil {
		return nil
	}
	state := preflight.form
	progress := preflight.form.creationProgress
	if progress.token != state.token || progress.generation != state.progressGeneration || progress.mode != "preflight" {
		return nil
	}
	request := &taskCreationProgressRequest{
		ctx: preflight.ctx, window: s.win, state: state, progress: progress,
		token: preflight.token, generation: state.progressGeneration,
		home: preflight.home, configJSON: s.settingsUnit.state.configJSON, signature: preflight.previewSignature,
		kind: "task.create-preview", preflight: preflight,
	}
	return s.taskCreationProgressCallback(request)
}

func (s *app) taskCreationProgressCallback(request *taskCreationProgressRequest) func(workspace.TaskCreationProgress) {
	if request == nil || request.ctx == nil || request.window == nil || request.window.IsDestroyed() {
		return nil
	}
	return func(event workspace.TaskCreationProgress) {
		if request.window == nil || request.window.IsDestroyed() || request.ctx.Err() != nil && !taskCreationProgressAfterCancellation(event) {
			return
		}
		s.postDesktop(request.window, func() { s.applyTaskCreationProgress(request, event) })
	}
}

func (s *app) applyTaskCreationProgress(request *taskCreationProgressRequest, event workspace.TaskCreationProgress) {
	if request == nil || request.ctx == nil || request.window == nil || request.window.IsDestroyed() {
		return
	}
	s.applyTaskCreationProgressEvent(request, event)
}

func taskCreationProgressAfterCancellation(event workspace.TaskCreationProgress) bool {
	return event.Phase == workspace.TaskCreationPhaseRollback || event.Status == workspace.TaskCreationProgressCancelled
}

// applyTaskCreationProgressEvent applies an already-dispatched event on the
// UI thread. Keeping window scheduling outside this reducer lets headless UI
// proofs exercise the same identity and sequence gates as the live callback.
func (s *app) applyTaskCreationProgressEvent(request *taskCreationProgressRequest, event workspace.TaskCreationProgress) {
	if s == nil || request == nil || request.ctx == nil {
		return
	}
	if request.kind == "task.create-preview" {
		if request.preflight == nil || request.preflight.cancelRequested || request.ctx.Err() != nil ||
			!s.taskCreationPreflightIdentityRelevant(request.preflight) || request.state == nil ||
			request.state.creationProgress != request.progress || request.state.progressGeneration != request.generation {
			return
		}
	} else if request.ctx.Err() != nil && (!taskCreationProgressAfterCancellation(event) || !s.operationCancelling) {
		return
	}
	if request.state == nil || s.taskUnit.state.taskCreation != request.state || !s.dialogOpen || s.form.mode != "task-create" ||
		request.kind == "task.create" && (!s.busy || s.operationKind != "task.create" || request.state.phase != "creating") ||
		request.state.token != request.token || request.state.preview == nil ||
		request.state.progressGeneration != request.generation ||
		request.state.creationProgress != request.progress || request.progress.generation != request.generation ||
		s.snapshot.Home != request.home || s.settingsUnit.state.configJSON != request.configJSON ||
		request.state.preview.signature != request.signature || request.state.preview.signature != s.taskCreationSignature() || event.Sequence == 0 || event.Sequence <= request.progress.lastSeq {
		return
	}
	progress := request.progress
	defer progress.publish()
	progress.lastSeq = event.Sequence
	if event.ServiceID == "" && event.ModuleID == "" {
		progress.applyTaskPhase(event)
		return
	}
	service := taskCreationProgressFindService(progress, event.ServiceID)
	if service == nil {
		return
	}
	if event.ModuleID == "" {
		service.status = event.Status
		service.message = strings.TrimSpace(event.Message)
		return
	}
	for _, module := range service.modules {
		if module.id == event.ModuleID {
			module.applyPhase(event)
			return
		}
	}
}

func (progress *taskCreationProgressState) applyTaskPhase(event workspace.TaskCreationProgress) {
	progress.phase = event.Phase
	progress.message = strings.TrimSpace(event.Message)
	if event.Phase == workspace.TaskCreationPhaseRollback && event.Status == workspace.TaskCreationProgressFailed {
		progress.cleanupFailure = true
	}
	if event.Phase == workspace.TaskCreationPhaseCompleted && event.Status == workspace.TaskCreationProgressCompleted {
		progress.finished = true
	}
	if progress.mode == "preflight" && event.Phase == workspace.TaskCreationPhaseChecking {
		switch event.Status {
		case workspace.TaskCreationProgressFailed:
			progress.finished = true
			progress.failure = progress.message
		case workspace.TaskCreationProgressCompleted:
			progress.finished = true
		case workspace.TaskCreationProgressCancelled:
			progress.finished = true
			progress.interrupted = true
		}
	}
}

func (module *taskCreationProgressModule) applyPhase(event workspace.TaskCreationProgress) {
	module.phase = event.Phase
	module.status = event.Status
	module.message = strings.TrimSpace(event.Message)
	if event.Phase == workspace.TaskCreationPhaseRollback {
		module.active = nil
		module.prepared = false
		switch event.Status {
		case workspace.TaskCreationProgressCompleted:
			module.rolledBack = true
			module.cleanupFail = false
			module.cleanup = ""
		case workspace.TaskCreationProgressFailed:
			module.cleanupFail = true
			module.cleanup = module.message
		}
		return
	}

	module.active = slices.DeleteFunc(module.active, func(active taskCreationModulePhase) bool { return active.phase == event.Phase })
	switch event.Status {
	case workspace.TaskCreationProgressStarted:
		module.active = append(module.active, taskCreationModulePhase{phase: event.Phase, message: module.message})
	case workspace.TaskCreationProgressFailed:
		module.failure = module.message
	case workspace.TaskCreationProgressCancelled:
		module.active = nil
	case workspace.TaskCreationProgressCompleted:
		switch event.Phase {
		case workspace.TaskCreationPhaseChecking:
			module.checked = true
		case workspace.TaskCreationPhaseInitializingWorkspace:
			module.prepared = true
		}
	}
}

func taskCreationProgressFindService(progress *taskCreationProgressState, serviceID string) *taskCreationProgressService {
	if progress == nil || serviceID == "" {
		return nil
	}
	for _, service := range progress.services {
		if service.id == serviceID {
			return service
		}
	}
	return nil
}

func (s *app) failTaskCreationProgress(state *taskCreationState, cause error) {
	if state == nil || state.creationProgress == nil {
		return
	}
	progress := state.creationProgress
	defer progress.publish()
	progress.finished = true
	progress.cancelling = false
	if cause == context.Canceled && !taskCreationProgressHasCleanupFailure(progress) {
		progress.interrupted = true
		progress.message = "已中断任务创建。"
		if progress.mode == "preflight" {
			progress.message = "已中断任务预检。"
		}
		return
	}
	progress.failure = strings.TrimSpace(cause.Error())
}

func (s *app) renderTaskCreationProgress(p palette, progress *taskCreationProgressState) {
	size := ui.Current().Size()
	if progress == nil {
		return
	}
	preflight := progress.mode == "preflight"
	state := s.taskUnit.state.taskCreation
	if progress.scroll == nil {
		progress.scroll = ui.NewScrollState()
	}
	if progress.revision == nil {
		progress.revision = ui.NewSignal(uint64(0))
	}
	observe := func() {
		_ = progress.revision.Get()
		if state != nil && state.view != nil {
			_ = state.view.revision.Get()
		}
	}
	counts := func() (int, int) {
		observe()
		total, done := 0, 0
		for _, service := range progress.services {
			total += len(service.modules)
			done += completedTaskCreationModules(service.modules, preflight)
		}
		return total, done
	}
	cancelling := func() bool {
		observe()
		return progress.cancelling || !preflight && s.operationCancelling
	}
	message := func() string {
		observe()
		if progress.failure != "" {
			return taskCreationProgressFailureSummary(progress)
		}
		return strings.TrimSpace(progress.message)
	}
	progressMaxHeight := func() style.Length { return style.Px(min(280, max(210, size.Get().Height*0.32))) }
	ui.Column().Key("task-create-progress").Style(style.Width(style.Fill), style.MaxHeight(progressMaxHeight), style.NoShrink(true), style.MinWidth(0), style.Padding(8, 10), style.Gap(5), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(9)).Label("任务创建进度").Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			title := "创建进度"
			if preflight {
				title = "预检进度"
			}
			label(title, 12, p.text).Style(style.FontWeight(600), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			taskCreationText(func() string {
				total, done := counts()
				if total > 0 {
					return fmt.Sprintf("已完成 %d/%d 个模块", done, total)
				}
				return ""
			}, 10, p.muted).Style(style.NoShrink(true), style.SingleLine(true))
		})
		phase := func() (string, style.Color) {
			observe()
			switch {
			case taskCreationProgressHasCleanupFailure(progress):
				return "创建未完成，清理结果需检查", p.amber
			case progress.failure != "":
				if preflight {
					return "预检未完成", p.amber
				}
				return "创建未完成", p.amber
			case progress.interrupted:
				return "已中断", p.muted
			case progress.finished:
				if preflight {
					return "预检已完成", p.green
				}
				return "创建流程已完成", p.green
			case cancelling() && progress.phase != workspace.TaskCreationPhaseRollback:
				return "正在中断", p.blue
			default:
				return taskCreationProgressPhaseText(progress.phase), p.blue
			}
		}
		ui.Text(func() string { text, _ := phase(); return text }).Style(style.FontSize(10),
			style.TextColor(func() style.Color { _, color := phase(); return color }), style.Width(style.Fill), style.SingleLine(true))
		ui.Show(func() bool { return message() != "" && progress.failure == "" }, func() {
			taskCreationText(message, 9, p.muted).Style(style.Width(style.Fill), style.SingleLine(true)).Tooltip(message)
		})
		ui.ScrollView().Key("task-create-progress-list").TrackScroll(progress.scroll).Style(style.Width(style.Fill), style.Shrink(1), style.MinHeight(0), style.Gap(3)).Label("创建服务工作区进度").Children(func() {
			ui.Show(func() bool { return message() != "" && progress.failure != "" }, func() {
				taskCreationText(message, 11, p.amber).Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true)).Selectable()
			})
			ui.For(func() []*taskCreationProgressService {
				observe()
				return progress.services
			}, func(service *taskCreationProgressService) string { return service.id }, func(service *taskCreationProgressService) {
				ui.Column().Key("task-create-progress-service-"+service.id).Style(style.Width(style.Fill), style.Padding(6, 7), style.Gap(2), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7)).Label("服务进度：" + service.name).Children(func() {
					ui.Row().Key("task-create-progress-service-header-"+service.id).Style(style.Width(style.Fill), style.MinWidth(0), style.Height(20), style.Gap(6), style.Align(style.Center)).Children(func() {
						label(service.name, 10, p.text).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(service.name)
						serviceStatus := func() string {
							observe()
							switch service.status {
							case workspace.TaskCreationProgressFailed:
								return "失败"
							case workspace.TaskCreationProgressCancelled:
								return "已中断"
							default:
								return ""
							}
						}
						ui.Show(func() bool { return serviceStatus() != "" }, func() {
							ui.Text(serviceStatus).Style(style.FontSize(9), style.NoShrink(true), style.SingleLine(true),
								style.TextColor(func() style.Color {
									observe()
									if service.status == workspace.TaskCreationProgressFailed {
										return p.amber
									}
									return p.muted
								})).Tooltip(func() string { observe(); return service.message })
						})
						taskCreationText(func() string {
							observe()
							return fmt.Sprintf("%d/%d", completedTaskCreationModules(service.modules, preflight), len(service.modules))
						}, 9, p.muted).Style(style.NoShrink(true), style.SingleLine(true))
					})
					ui.For(func() []*taskCreationProgressModule {
						observe()
						return service.modules
					}, func(module *taskCreationProgressModule) string { return module.id }, func(module *taskCreationProgressModule) {
						name := module.name
						if name == "" {
							name = module.id
						}
						row := ui.Row().Key("task-create-progress-module-"+service.id+"-"+module.id).Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(19), style.Gap(6), style.Padding(0, 8), style.Align(style.Center)).Label("模块进度：" + service.id + "/" + module.id)
						row.Children(func() {
							label(name, 9, p.muted).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true)).Tooltip(name)
							status := func() (string, style.Color) {
								return taskCreationProgressModuleStatus(module, progress, cancelling(), p)
							}
							ui.Text(func() string { text, _ := status(); return text }).Style(style.FontSize(9),
								style.TextColor(func() style.Color { _, color := status(); return color }), style.NoShrink(true), style.SingleLine(true),
							).Tooltip(func() string {
								observe()
								if module.failure != "" || module.cleanupFail {
									return ""
								}
								if len(module.active) > 0 {
									return module.active[len(module.active)-1].message
								}
								return module.message
							})
							ui.Show(func() bool {
								observe()
								return module.failure != "" && state != nil && state.creationProgress == progress &&
									state.phase == "editing" && !state.pendingPreflight && !s.busy &&
									state.services[service.id] && state.moduleData[service.id][module.id] != nil
							}, func() {
								ui.Button("定位到模块").Key("task-create-progress-locate-"+service.id+"-"+module.id).
									Label("定位到模块："+service.name+" · "+name).Style(style.Height(24), style.Padding(0, 8)).OnClick(func() {
									s.focusTaskCreationWorkspaceModule(state, service.id, module.id)
									s.taskCreationViewChanged()
								})
							})
						})
						taskCreationDescription(func() string { observe(); return module.failure }, 11, p.amber)
						taskCreationDescription(func() string {
							observe()
							if module.cleanupFail {
								return module.cleanup
							}
							return ""
						}, 11, p.amber)
					})
				})
			})
		})
	})
}

func taskCreationProgressFailureSummary(progress *taskCreationProgressState) string {
	// Joined failures can repeat the reasons already attached to each module.
	message := "\n" + progress.failure + "\n"
	for _, service := range progress.services {
		for _, module := range service.modules {
			for _, detail := range []string{module.failure, module.cleanup} {
				if detail != "" {
					message = strings.ReplaceAll(message, "\n"+detail+"\n", "\n")
				}
			}
		}
	}
	return strings.TrimSpace(message)
}

func completedTaskCreationModules(modules []*taskCreationProgressModule, preflight bool) int {
	done := 0
	for _, module := range modules {
		if preflight && module.checked || !preflight && module.prepared {
			done++
		}
	}
	return done
}

func taskCreationProgressHasCleanupFailure(progress *taskCreationProgressState) bool {
	if progress == nil {
		return false
	}
	if progress.cleanupFailure {
		return true
	}
	for _, service := range progress.services {
		for _, module := range service.modules {
			if module.cleanupFail {
				return true
			}
		}
	}
	return false
}

func taskCreationProgressModuleStatus(module *taskCreationProgressModule, progress *taskCreationProgressState, cancelling bool, p palette) (string, style.Color) {
	switch {
	case module.cleanupFail:
		return "清理需检查", p.amber
	case module.rolledBack:
		if module.failure != "" {
			return "失败，已回滚", p.amber
		}
		return "已回滚", p.muted
	case module.phase == workspace.TaskCreationPhaseRollback && module.status == workspace.TaskCreationProgressStarted:
		return "回滚中", p.blue
	case module.failure != "" || module.status == workspace.TaskCreationProgressFailed:
		return "失败", p.amber
	case module.prepared:
		return "已准备", p.green
	case progress.mode == "preflight" && module.checked:
		return "已检查", p.green
	case module.status == workspace.TaskCreationProgressCancelled:
		return "已中断", p.muted
	case len(module.active) > 0:
		if progress.finished {
			return "已中断", p.muted
		}
		if cancelling {
			return "正在中断", p.muted
		}
		return taskCreationProgressPhaseShort(module.active[len(module.active)-1].phase), p.blue
	case progress.finished:
		return "未执行", p.muted
	case module.status == workspace.TaskCreationProgressCompleted:
		switch module.phase {
		case workspace.TaskCreationPhaseChecking, workspace.TaskCreationPhaseRefreshingRemote:
			return "已检查", p.muted
		case workspace.TaskCreationPhasePreparingWorktree, workspace.TaskCreationPhaseCloningRepository:
			return "待初始化", p.muted
		}
	}
	return "等待开始", p.muted
}

func taskCreationProgressPhaseText(phase workspace.TaskCreationProgressPhase) string {
	switch phase {
	case workspace.TaskCreationPhaseChecking:
		return "检查配置与分支"
	case workspace.TaskCreationPhasePreparingMaterials:
		return "准备需求资料"
	case workspace.TaskCreationPhaseRefreshingRemote:
		return "检查远程分支"
	case workspace.TaskCreationPhasePreparingWorktree, workspace.TaskCreationPhaseProvisioningWorkspaces:
		return "准备任务工作区"
	case workspace.TaskCreationPhaseCloningRepository:
		return "克隆仓库"
	case workspace.TaskCreationPhaseInitializingWorkspace:
		return "初始化工作区"
	case workspace.TaskCreationPhaseSavingManifest:
		return "保存任务清单"
	case workspace.TaskCreationPhaseWritingDocuments:
		return "写入任务资料"
	case workspace.TaskCreationPhaseLaunchingTools:
		return "启动工作区工具"
	case workspace.TaskCreationPhaseRollback:
		return "回滚本次创建"
	case workspace.TaskCreationPhaseCompleted:
		return "创建流程完成"
	default:
		return "创建任务"
	}
}

func taskCreationProgressPhaseShort(phase workspace.TaskCreationProgressPhase) string {
	switch phase {
	case workspace.TaskCreationPhaseChecking:
		return "检查中"
	case workspace.TaskCreationPhaseRefreshingRemote:
		return "检查远程中"
	case workspace.TaskCreationPhasePreparingWorktree:
		return "准备中"
	case workspace.TaskCreationPhaseCloningRepository:
		return "克隆中"
	case workspace.TaskCreationPhaseInitializingWorkspace:
		return "初始化中"
	case workspace.TaskCreationPhaseRollback:
		return "回滚中"
	default:
		return "处理中"
	}
}
