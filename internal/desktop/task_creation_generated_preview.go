package desktop

import (
	"slices"

	markdownui "silverwing-go/internal/ui/markdown"
	"silverwing-go/internal/workspace"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type taskCreationGeneratedPreviewState struct {
	reader *markdownui.ReaderState
	error  string
}

func closeTaskCreationGeneratedPreview(state *taskCreationState) {
	if state == nil || state.generatedPreview == nil {
		return
	}
	if state.generatedPreview.reader != nil {
		state.generatedPreview.reader.Close()
	}
	state.generatedPreview = nil
}

func (s *app) openTaskCreationGeneratedPreview(state *taskCreationState) {
	state.generatedPreview = &taskCreationGeneratedPreviewState{}
	s.refreshTaskCreationMaterialsPreview()
	if !state.materialsPreviewPending {
		s.refreshTaskCreationAgentPreview()
	}
}

func (s *app) renderTaskCreationGeneratedPreview(p palette, state *taskCreationState) {
	if state == nil {
		return
	}
	ctx := ui.Current()
	size := ctx.Size()
	observe := func() {
		if state.view != nil {
			_ = state.view.revision.Get()
		}
	}
	ui.DynamicOn(func() *taskCreationGeneratedPreviewState { observe(); return state.generatedPreview }, func(owner *taskCreationGeneratedPreviewState) {
		if owner == nil {
			return
		}
		open := ui.NewSignal(true)
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(style.RGBA(0, 0, 0, .32)))
			panel.Key("task-create-generated-markdown").Label("生成说明只读预览").Style(
				style.Width(func() style.Length { return style.Px(max(1, min(820, size.Get().Width-48))) }),
				style.Height(func() style.Length { return style.Px(max(1, min(760, size.Get().Height-48))) }),
				style.Padding(18), style.Gap(12), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(18),
			)
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				label(workspace.AgentRouterFileName, 18, p.text).Style(style.FontWeight(600), style.Grow(1))
				action("task-create-preview-close", "close", "关闭预览", p, false).OnClick(func() { open.Set(false) })
			})
			waiting := func() bool {
				observe()
				return state.materialsPreviewPending || state.agentPreviewBusy
			}
			ui.Show(waiting, func() {
				label("正在生成任务说明预览…", 12, p.muted)
			}, func() {
				taskCreationDescription(func() string { observe(); return state.materialsPreviewErr }, 11, p.amber)
				ui.Show(func() bool { observe(); return state.agentPreviewErr != "" }, func() {
					taskCreationDescription(func() string { observe(); return "预览失败：" + state.agentPreviewErr }, 12, p.amber)
					action("task-create-preview-retry", "refresh", "重试生成预览", p, false).OnClick(func() {
						state.agentPreviewSig = ""
						s.refreshTaskCreationAgentPreview()
						s.taskCreationViewChanged()
					})
				}, func() {
					ui.DynamicOn(func() *workspace.AgentDocumentPreview {
						observe()
						return state.agentPreview
					}, func(preview *workspace.AgentDocumentPreview) {
						s.renderTaskCreationGeneratedDocument(p, state, owner, preview)
					})
				})
			})
		})
		ui.Watch(open.Get, func(value, _ bool) {
			if !value && state.generatedPreview == owner {
				closeTaskCreationGeneratedPreview(state)
				s.taskCreationViewChanged()
			}
		})
	})
}

func (s *app) renderTaskCreationGeneratedDocument(p palette, state *taskCreationState, owner *taskCreationGeneratedPreviewState, preview *workspace.AgentDocumentPreview) {
	if preview == nil {
		label("尚未生成任务说明预览。", 12, p.muted)
		return
	}
	index := slices.IndexFunc(preview.Files, func(file workspace.AgentDocumentPreviewFile) bool {
		return file.RelativePath == workspace.AgentRouterFileName
	})
	if index < 0 {
		label("尚未生成任务说明预览。", 12, p.muted)
		return
	}
	file := preview.Files[index]
	document := markdownui.Document{ID: "task-create:" + state.token + ":generated:" + file.RelativePath, Source: file.Content}
	if owner.reader == nil {
		owner.reader = markdownui.NewReaderState(document)
	} else {
		owner.reader.SetDocument(document)
	}
	taskCreationDescription(func() string {
		if state.view != nil {
			_ = state.view.revision.Get()
		}
		return owner.error
	}, 11, p.amber)
	markdownui.MarkdownReader(owner.reader, s.transientMarkdownReaderOptions(p, func(err error) {
		if err != nil && s.taskUnit.state.taskCreation == state && state.generatedPreview == owner {
			owner.error = err.Error()
			s.taskCreationViewChanged()
		}
	})).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
}
