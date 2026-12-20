package desktop

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	"silverwing-go/internal/application"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type requirementProgressDialogContent struct {
	running, loading bool
	steps            map[string]application.RequirementListProgress
	failures         []string
}

func (s *app) currentRequirementListProgressDialog() *requirementListProgressState {
	state := s.requirementUnit.state.requirementListProgress
	if !s.requirementListProgressCurrent(state) || !state.open || s.page != "requirements" {
		return nil
	}
	return state
}

func (s *app) requirementProgressDialogContent(state *requirementListProgressState) requirementProgressDialogContent {
	return requirementProgressDialogContent{
		running: state.running, loading: s.requirementUnit.state.requirementsLoading,
		steps: maps.Clone(state.steps), failures: slices.Clone(state.failures),
	}
}

func (s *app) syncRequirementListProgressDialog() {
	view := s.requirementUnit.state.listProgressDialog
	if view == nil {
		return
	}
	progress := s.currentRequirementListProgressDialog()
	if progress != nil && progress.presentation != nil {
		progress.presentation.Set(s.requirementProgressDialogContent(progress))
	}
	view.Set(progress)
}

func (s *app) renderRequirementListProgressDialog(p palette) {
	c := ui.Current()
	state := &s.requirementUnit.state
	if state.listProgressDialog == nil {
		state.listProgressDialog = ui.NewSignal(s.currentRequirementListProgressDialog())
	}
	ui.DynamicOn(state.listProgressDialog.Get, func(progress *requirementListProgressState) {
		if progress == nil {
			return
		}
		if progress.presentation == nil {
			progress.presentation = ui.NewSignalFunc(s.requirementProgressDialogContent(progress), func(a, b requirementProgressDialogContent) bool {
				return reflect.DeepEqual(a, b)
			})
			progress.scroll = ui.NewScrollState()
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(on, _ bool) {
			if !on {
				progress.open = false
				c.Post(s.refreshRequirementDesktop)
			}
		})
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(style.RGBA(0, 0, 0, .38)))
			panel.Key("requirement-list-progress-dialog").Label("需求刷新进度弹窗").
				Style(style.Width(func() style.Length { return style.Px(max(1, min(600, c.Size().Get().Width-32))) }),
					style.MaxHeight(func() style.Length { return style.Px(max(1, c.Size().Get().Height-32)) }),
					style.Padding(20), style.Gap(16), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(16))
			panel.Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6), style.NoShrink(true)).Children(func() {
					label("刷新需求", 18, p.text).Style(style.FontWeight(600))
					label(progress.sprintTitle, 12, p.muted).Style(style.Width(style.Fill), style.Wrap(true))
				})
				ui.ScrollView().Key("requirement-list-progress-steps").TrackScroll(progress.scroll).
					Style(style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0),
						style.MaxHeight(func() style.Length { return style.Px(max(80, c.Size().Get().Height-220)) }),
						style.Gap(12)).Label("需求刷新阶段").Children(func() {
					for _, phase := range []struct{ key, label string }{
						{"account", "核对账号"}, {"sprints", "读取 Sprint"}, {"items", "查询工作项"}, {"estimates", "读取个人估分"}, {"apply", "更新列表"},
					} {
						s.renderRequirementProgressStep(p, progress, phase.key, phase.label)
						if phase.key == "items" {
							ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Padding(0, 16), style.Gap(6)).Children(func() {
								for _, typ := range []struct{ key, label string }{{"userstory", "需求"}, {"technical", "技术改进"}, {"bug", "缺陷"}, {"othertask", "任务"}} {
									s.renderRequirementProgressStep(p, progress, "items:"+typ.key, typ.label)
								}
							})
						}
					}
					ui.Show(func() bool { return len(progress.presentation.Get().failures) > 0 }, func() {
						ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(6)).Children(func() {
							ui.Dynamic(func() {
								for _, failure := range progress.presentation.Get().failures {
									label(failure, 12, p.danger).Style(style.Width(style.Fill), style.Wrap(true)).Selectable()
								}
							})
						})
					})
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Justify(style.End), style.NoShrink(true)).Children(func() {
					ui.Show(func() bool {
						content := progress.presentation.Get()
						return !content.running && len(content.failures) > 0
					}, func() {
						requirementProgressButton(p, "requirement-list-progress-retry", "重试", false).
							Disabled(func() bool { return progress.presentation.Get().loading }).OnClick(func() {
							s.retryRequirementListProgress(progress)
							s.refreshRequirementDesktop()
						})
					})
					requirementProgressButton(p, "requirement-list-progress-hide", func() string {
						if progress.presentation.Get().running {
							return "收起"
						}
						return "关闭"
					}, false).AutoFocus().OnClick(func() { open.Set(false) })
				})
			})
		})
	})
}

func (s *app) renderRequirementProgressStep(p palette, progress *requirementListProgressState, key, name string) {
	ui.Dynamic(func() { s.renderRequirementListProgressRow(p, name, progress.presentation.Get().steps[key]) })
}

func requirementProgressButton[V ui.StringValue](p palette, key string, text V, disabled bool) ui.Element {
	return ui.ButtonBase().Key(key).
		Style(style.Height(34), style.Padding(0, 16), style.Align(style.Center), style.Justify(style.Center), style.Radius(20),
			style.BorderWidth(1), style.BorderColor(p.line), style.Hover(style.Background(p.soft)),
			style.FocusVisible(style.BorderWidth(2), style.BorderColor(p.blue))).
		Label(text).Disabled(disabled).Children(func() { requirementText(text, 13, p.text).Style(style.NoWrap(true)) })
}

func (s *app) renderRequirementListProgressRow(p palette, name string, event application.RequirementListProgress) {
	status, color := "待执行", p.muted
	switch event.Status {
	case "running":
		status, color = "进行中", p.blue
	case "done":
		status, color = "已完成", p.green
	case "failed":
		status, color = "未完成", p.danger
	}
	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(4)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinWidth(0), style.Gap(12), style.Align(style.Center)).Children(func() {
			label(name, 13, p.text).Style(style.Grow(1), style.MinWidth(0), style.Wrap(true))
			if event.Total > 0 && event.WorkItemType == "" {
				label(fmt.Sprintf("已完成 %d／%d", event.Completed, event.Total), 11, p.muted).Style(style.NoShrink(true), style.NoWrap(true))
			}
			label(status, 12, color).Style(style.NoShrink(true), style.NoWrap(true)).Tooltip(event.Message)
		})
		if event.Status == "running" && event.Message != "" && event.WorkItemType == "" {
			label(event.Message, 11, p.muted).Style(style.Width(style.Fill), style.Wrap(true))
		}
	})
}
