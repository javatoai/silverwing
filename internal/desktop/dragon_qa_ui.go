package desktop

import (
	_ "embed"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"silverwing-go/internal/application"
	"silverwing-go/internal/domain"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed assets/dragon-qa.png
var dragonQAIcon []byte

var dragonQAIconBitmap = sync.OnceValue(func() *ui.Bitmap {
	bitmap, _ := ui.DecodeBitmap(dragonQAIcon)
	return bitmap
})

func dragonQAIconButton(p palette) ui.Element {
	button := ui.ButtonBase().Key("task-dragon-qa").Style(
		style.Width(34), style.Height(34), style.Radius(20), style.Align(style.Center), style.Justify(style.Center),
		style.Hover(style.Background(p.soft)),
	).Label("青龙提测").Tooltip("青龙提测")
	if bitmap := dragonQAIconBitmap(); bitmap != nil {
		button.Children(func() {
			ui.Image(bitmap).Fit(ui.Contain).Style(style.Width(28), style.Height(28))
		})
	}
	return button
}

func (s *app) renderDragonQADialog(p palette) {
	state := s.taskUnit.state.dragonQA
	if !s.dragonQACurrent(state) {
		s.taskUnit.state.dragonQA = nil
		return
	}
	c := ui.Current()
	size := c.Size()
	changes := s.desktopState().changes
	open := ui.NewSignal(true)
	ui.Watch(func() bool {
		changes.Get()
		return open.Get() && s.dragonQACurrent(state)
	}, func(visible, _ bool) {
		if !visible && s.taskUnit.state.dragonQA == state {
			open.Set(false)
			state.open = false
			s.taskUnit.state.dragonQA = nil
			s.refreshDesktop()
		}
	})
	job := func() *dragonQARunningJob {
		changes.Get()
		return s.taskUnit.state.dragonQAJobs[state.scope]
	}
	type contentKey struct {
		loaded         bool
		running        *dragonQARunningJob
		result         application.DragonQAState
		mode, originID string
	}
	content := ui.NewMemoFunc(func() contentKey {
		return contentKey{loaded: state.loaded, running: job(), result: state.result, mode: state.followup, originID: state.originID}
	}, func(a, b contentKey) bool { return reflect.DeepEqual(a, b) })
	failure := func() string {
		changes.Get()
		if !state.loaded || state.err != state.result.Message && state.err != state.result.CommentError {
			return state.err
		}
		return ""
	}
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(0, 0, 0, 0.34)))
		panel.Key("dragon-qa-dialog").Style(
			style.Width(func() float32 { return max(1, min(560, size.Get().Width-32)) }),
			style.MaxHeight(func() float32 { return max(1, size.Get().Height-32) }),
			style.Padding(18), style.Gap(14), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(14),
		).Children(func() {
			label("青龙提测", 18, p.text).Style(style.FontWeight(600))
			ui.ScrollView().Style(style.Width(style.Fill), style.MinHeight(0), style.Gap(12),
				style.MaxHeight(func() float32 { return max(96, size.Get().Height-156) }),
			).Children(func() {
				ui.Dynamic(func() { s.renderDragonQAContent(p, state, content.Get().running) })
				ui.Show(func() bool { return job() != nil }, func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Spinner().Style(style.Width(16), style.Height(16), style.TextColor(p.blue))
						ui.Text(func() string {
							if running := job(); running != nil {
								phase := state.result.Phase
								if running.after != "" && running.after == state.result.ApprovalID {
									phase = application.DragonQASubmitting
								}
								return dragonQAProgressLabel(running.kind, phase)
							}
							return ""
						}).Style(style.FontSize(13), style.TextColor(p.muted), style.Wrap(true))
					})
				})
				ui.Show(func() bool { return failure() != "" }, func() {
					ui.Text(failure).Style(style.FontSize(13), style.TextColor(p.danger), style.Wrap(true))
				})
			})
			ui.Row().Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(8), style.Justify(style.End)).Children(func() {
				toolButton("dragon-qa-close", "关闭", p, false).OnClick(func() { open.Set(false) })
				ui.Show(func() bool { return job() == nil }, func() {
					ui.Show(func() bool { changes.Get(); return !state.loaded && state.err != "" }, func() {
						toolButton("dragon-qa-load", "重新读取状态", p, true).OnClick(func() { s.requestDragonQAJob(state, dragonQALoad, "") })
					})
					ui.Show(func() bool { changes.Get(); return state.canEdit() }, func() {
						ui.DynamicOn(func() string { changes.Get(); return state.followup }, func(mode string) {
							text := "提交提测"
							switch mode {
							case application.DragonQASupplement:
								text = "提交补充提测"
							case application.DragonQAReapply:
								text = "重新提交提测"
							}
							reactiveToolButton("dragon-qa-submit", text, p, true, func() bool {
								changes.Get()
								return state.canSubmit()
							}).OnClick(func() { s.requestDragonQAJob(state, dragonQASubmit, "") })
						})
					})
					ui.Show(func() bool { changes.Get(); return state.canCheckApproval() }, func() {
						toolButton("dragon-qa-check", "核查审批", p, true).OnClick(func() { s.requestDragonQAJob(state, dragonQACheck, "") })
					})
				})
			})
		})
	})
}

func dragonQAProgressLabel(job dragonQAJob, phase string) string {
	if job == dragonQARefresh {
		return "正在读取青龙审批状态…"
	}
	if job == dragonQAComment || (phase == application.DragonQAApproved && (job == dragonQACheck || job == dragonQASubmit)) {
		return "正在处理 Meego 评论…"
	}
	switch job {
	case dragonQASubmit:
		return "正在提交青龙审批…"
	case dragonQACheck:
		return "正在核查审批…"
	default:
		return "正在读取提测状态…"
	}
}

func (s *app) renderDragonQAContent(p palette, state *dragonQAViewState, running *dragonQARunningJob) {
	if !state.loaded {
		return
	}
	switch {
	case running != nil && running.kind == dragonQASubmit:
		if state.result.Phase == application.DragonQAApproved && state.followup == "" {
			s.renderDragonQAReceipt(p, state, true)
		}
	case state.canCheckApproval():
		title := "审批结果待核查"
		if state.result.Phase == application.DragonQASubmitting {
			title = "审批正在提交"
		}
		label(title, 15, p.amber).Style(style.FontWeight(600))
		if state.result.Message != "" {
			label(state.result.Message, 13, p.muted).Style(style.Wrap(true))
		}
		renderDragonQAServiceScope(p, state.result)
		s.renderDragonQACandidates(p, state, running != nil)
	case state.canEdit():
		s.renderDragonQAForm(p, state)
	case state.result.Phase == application.DragonQAApproved:
		s.renderDragonQAReceipt(p, state, running != nil)
	default:
		label("当前提测状态无法识别，请关闭后重新读取。", 13, p.danger).Style(style.Wrap(true))
	}
	s.renderDragonQAPrevious(p, state, running != nil)
}

func (s *app) renderDragonQAForm(p palette, state *dragonQAViewState) {
	if state.followup != "" {
		mode := "补充新增服务"
		if state.followup == application.DragonQAReapply {
			mode = "驳回后重新提测"
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
			label(mode+" · 原审批 "+state.originID, 13, p.text).Style(style.Wrap(true), style.FontWeight(500))
			toolButton("dragon-qa-back-to-receipt", "返回审批", p, false).OnClick(func() {
				state.followup, state.originID, state.choices, state.err = "", "", nil, ""
				s.refreshDesktop()
			})
		})
	}
	if state.result.Phase == application.DragonQAFailed && state.result.Message != "" {
		label(state.result.Message, 13, p.danger).Style(style.Wrap(true))
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
		label("Meego 需求链接", 13, p.text).Style(style.FontWeight(500))
		ui.TextInput(ui.NewSignal(state.result.RequirementURL)).ReadOnly(true).Key("dragon-qa-requirement").
			Style(style.Width(style.Fill), style.Height(34), style.Padding(0, 10), style.Background(p.soft), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7)).Label("Meego 需求链接")
		if domain.ParseFeishuWorkItemLink(state.result.RequirementURL) == nil {
			label("请先在任务中关联有效的 Meego 需求链接。", 12, p.amber).Style(style.Wrap(true))
		}
	})
	ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
		label("提测服务", 13, p.text).Style(style.FontWeight(500))
		if len(state.choices) == 0 {
			label("请先为任务添加服务。", 12, p.amber).Style(style.Wrap(true))
		}
		for i := range state.choices {
			choice := &state.choices[i]
			service := choice.option.Service
			if choice.option.Unavailable != "" {
				ui.Column().Key("dragon-qa-unavailable-"+service.ID).Style(style.Width(style.Fill), style.Gap(4), style.Padding(6, 8), style.Background(p.soft), style.Radius(7)).Children(func() {
					label(service.Name, 13, p.muted).Style(style.Wrap(true))
					label(choice.option.Unavailable, 12, p.muted).Style(style.Wrap(true))
				})
				continue
			}
			checked := ui.NewSignal(choice.selected)
			ui.Checkbox(checked, "").Key("dragon-qa-service-"+service.ID).OnChange(func() {
				choice.selected = checked.Peek()
				s.refreshDesktop()
			}).
				Style(style.Width(style.Fill), style.Padding(6, 8), style.Gap(8), style.Align(style.Center), style.Background(p.soft), style.Radius(7)).Label("提测服务 " + service.Name).
				Children(func() { label(service.Name, 13, p.text).Style(style.Wrap(true)) })
		}
		if len(state.choices) != 0 {
			changes := s.desktopState().changes
			warning := func() string {
				changes.Get()
				return s.dragonQAFormWarning(state)
			}
			ui.Show(func() bool { return warning() != "" }, func() {
				ui.Text(warning).Style(style.FontSize(12), style.TextColor(p.amber), style.Wrap(true))
			})
		}
	})
	ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
		label("备注（可选）", 13, p.text).Style(style.FontWeight(500))
		remark := ui.NewSignal(state.remark)
		ui.TextArea(remark).OnChange(func() { state.remark = remark.Peek() }).Key("dragon-qa-remark").Style(style.Width(style.Fill), style.Height(70), style.Padding(8, 10), style.Background(p.surface), style.BorderWidth(1), style.BorderColor(p.line), style.Radius(7)).Label("提测备注")
	})
	syncComment := ui.NewSignal(state.syncComment)
	ui.Checkbox(syncComment, "同步审批链接到 Meego 需求评论").OnChange(func() { state.syncComment = syncComment.Peek() }).Key("dragon-qa-sync-comment").
		Style(style.Width(style.Fill), style.Padding(4, 0), style.Gap(8), style.Align(style.Center))
}

func (s *app) dragonQAFormWarning(state *dragonQAViewState) string {
	task := s.taskUnit.currentTask()
	var dirty, missingUAT []string
	for _, service := range state.selectedServices() {
		for _, workspace := range task.workspaces {
			if workspace.ServiceID != service.ID {
				continue
			}
			health, ok := s.workspaceDisplayHealth(workspace)
			if (ok && health.DirtyFileCount > 0) || (!ok && workspace.Dirty) {
				dirty = append(dirty, service.Name)
				break
			}
		}
		var latest application.TagRecord
		for _, record := range s.snapshot.TagHistory {
			if record.TaskID == task.id && record.ServiceID == service.ID && domain.TagGenbuProbeEligible(domain.TagOperationState(record.State), record.Tag) &&
				(latest.ID == "" || tagRecordTime(record.CreatedAt).After(tagRecordTime(latest.CreatedAt))) {
				latest = record
			}
		}
		probe := s.tagRecordProbeService(latest)
		status := s.tagHistoryGenbuStatus(task.id, latest.ID, latest.GenbuStatus).ForProbeService(probe)
		if probe == "" || status.ObservationFailed() || status.UAT != domain.GenbuSuccess {
			missingUAT = append(missingUAT, service.Name)
		}
	}
	var warnings []string
	if len(dirty) != 0 {
		warnings = append(warnings, fmt.Sprintf("有本地未提交改动（%s）。", strings.Join(dirty, "、")))
	}
	if len(missingUAT) != 0 {
		warnings = append(warnings, fmt.Sprintf("本机未核实所选服务的 UAT 发布（%s）。", strings.Join(missingUAT, "、")))
	}
	return strings.Join(warnings, " ")
}

func (s *app) renderDragonQACandidates(p palette, state *dragonQAViewState, busy bool) {
	if len(state.result.Candidates) == 0 {
		return
	}
	if state.result.Message == "" {
		label("请查看候选审批，确认它是否由本次提测创建。", 13, p.text).Style(style.Wrap(true))
	}
	for _, item := range state.result.Candidates {
		ui.Column().Key("dragon-qa-candidate-"+item.ApprovalID).Style(style.Width(style.Fill), style.Gap(5), style.Padding(9), style.Background(p.soft), style.Radius(7)).Children(func() {
			label("审批 "+item.ApprovalID, 13, p.text).Style(style.FontWeight(500))
			if item.CreatedAt != "" {
				label("提交于 "+item.CreatedAt, 12, p.muted).Style(style.Wrap(true))
			}
			if len(item.Apps) > 0 {
				label("应用 "+strings.Join(item.Apps, "、"), 12, p.muted).Style(style.Wrap(true))
			}
			ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
				openable := dragonQACanOpenURL(item.ApprovalURL)
				toolButtonWithEnabled("dragon-qa-candidate-open", "打开候选审批", p, false, openable).OnClick(func() {
					s.openDragonQALink(state, item.ApprovalURL)
				})
				toolButtonWithEnabled("dragon-qa-candidate-confirm", "确认为本次审批", p, false, !busy && openable).OnClick(func() {
					s.requestDragonQAJob(state, dragonQACheck, item.ApprovalID)
				})
			})
		})
	}
}

func (s *app) renderDragonQAReceipt(p palette, state *dragonQAViewState, busy bool) {
	c := ui.Current()
	label("提测审批已创建", 15, p.green).Style(style.FontWeight(600))
	ui.Column().Style(style.Width(style.Fill), style.Gap(7), style.Padding(11), style.Background(p.soft), style.Radius(8)).Children(func() {
		link := state.result.ApprovalURL
		if link == "" {
			label("暂未读取到审批链接。", 13, p.muted).Style(style.Wrap(true))
			return
		}
		label(link, 13, p.text).Style(style.Wrap(true))
		if status := state.result.ApprovalStatus; status != "" {
			label("审批状态 · "+status, 13, p.text).Style(style.Wrap(true))
		}
		if names := state.result.ApprovalHandlers; len(names) != 0 {
			label("当前处理人 · "+strings.Join(names, "、"), 13, p.text).Style(style.Wrap(true))
		}
		if checked := state.result.ApprovalCheckedAt; !checked.IsZero() {
			label("最近核对 · "+checked.Local().Format("01-02 15:04"), 12, p.muted).Style(style.Wrap(true))
		}
		ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
			toolButtonWithEnabled("dragon-qa-open-link", "打开审批", p, false, dragonQACanOpenURL(link)).OnClick(func() {
				s.openDragonQALink(state, link)
			})
			toolButtonWithEnabled("dragon-qa-copy-link", "复制链接", p, false, true).OnClick(func() {
				s.copyTextToClipboard(c, link, "已复制提测审批链接")
				s.refreshDesktop()
			})
			if _, ok := s.backend.(application.DragonQAApprovalReader); ok {
				toolButtonWithEnabled("dragon-qa-refresh-approval", "刷新审批状态", p, false, !busy).OnClick(func() {
					s.requestDragonQAJob(state, dragonQARefresh, "")
				})
			}
		})
	})
	renderDragonQAServiceScope(p, state.result)
	if len(state.result.Supplement)+len(state.result.Reapply) != 0 {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true)).Children(func() {
			if len(state.result.Supplement) != 0 {
				toolButtonWithEnabled("dragon-qa-supplement", "补充新增服务", p, false, !busy).OnClick(func() {
					s.editDragonQAFollowup(state, application.DragonQASupplement, state.result.ApprovalID)
				})
			}
			if len(state.result.Reapply) != 0 {
				toolButtonWithEnabled("dragon-qa-reapply", "驳回后重新提测", p, false, !busy).OnClick(func() {
					s.editDragonQAFollowup(state, application.DragonQAReapply, state.result.ApprovalID)
				})
			}
		})
	}
	if state.result.FollowupNotice != "" {
		label(state.result.FollowupNotice, 12, p.muted).Style(style.Wrap(true))
	}
	status, color := "未同步", p.muted
	switch state.result.CommentStatus {
	case application.DragonQACommentSynced:
		status, color = "已同步", p.green
	case application.DragonQACommentPending:
		status = "待同步"
	case application.DragonQACommentFailed:
		status, color = "同步失败", p.danger
	case application.DragonQACommentUnknown:
		status, color = "发送结果待核对", p.amber
	}
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
		label("Meego 评论", 13, p.text).Style(style.FontWeight(500))
		label(status, 13, color)
		if state.canRetryComment() {
			actionLabel := "补发评论"
			if state.result.CommentStatus == application.DragonQACommentUnknown {
				actionLabel = "核对评论"
			}
			toolButtonWithEnabled("dragon-qa-retry-comment", actionLabel, p, false, !busy).OnClick(func() {
				s.requestDragonQAJob(state, dragonQAComment, "")
			})
		}
	})
	if state.result.CommentError != "" {
		label(state.result.CommentError, 13, color).Style(style.Wrap(true))
	}
}

func (s *app) renderDragonQAPrevious(p palette, state *dragonQAViewState, busy bool) {
	if len(state.result.Previous) == 0 {
		return
	}
	label("历史提测", 14, p.text).Style(style.FontWeight(500))
	_, canRead := s.backend.(application.DragonQAApprovalReader)
	canAct := !busy && state.followup == ""
	for _, previous := range state.result.Previous {
		title := fmt.Sprintf("审批 %s · %s", previous.ID, previous.AttemptedAt.Local().Format("01-02 15:04"))
		if previous.Status != "" {
			title += " · " + previous.Status
		}
		ui.Column().Key("dragon-qa-prior-"+previous.ID).Style(style.Width(style.Fill), style.Padding(8), style.Gap(5), style.Background(p.soft), style.Radius(7)).Children(func() {
			label(title, 13, p.text).Style(style.Wrap(true))
			names := make([]string, 0, len(previous.Services))
			for _, service := range previous.Services {
				names = append(names, service.Name)
			}
			if len(names) != 0 {
				label(strings.Join(names, "、"), 12, p.muted).Style(style.Wrap(true))
			}
			if len(previous.Handlers) != 0 {
				label("当前处理人 · "+strings.Join(previous.Handlers, "、"), 12, p.muted).Style(style.Wrap(true))
			}
			if !previous.CheckedAt.IsZero() {
				label("最近核对 · "+previous.CheckedAt.Local().Format("01-02 15:04"), 12, p.muted)
			}
			ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
				toolButtonWithEnabled("dragon-qa-prior-open", "打开历史审批", p, false, dragonQACanOpenURL(previous.URL)).
					Label("打开历史审批 " + previous.ID).OnClick(func() { s.openDragonQALink(state, previous.URL) })
				if canRead {
					toolButtonWithEnabled("dragon-qa-prior-refresh", "刷新状态", p, false, canAct).
						Label("刷新历史审批 " + previous.ID).OnClick(func() { s.requestDragonQAJob(state, dragonQARefresh, previous.ID) })
				}
				if len(previous.Reapply) != 0 && state.result.Phase == application.DragonQAApproved {
					toolButtonWithEnabled("dragon-qa-prior-reapply", "驳回后重新提测", p, false, canAct).
						Label("重新提测历史审批 " + previous.ID).
						OnClick(func() { s.editDragonQAFollowup(state, application.DragonQAReapply, previous.ID) })
				}
			})
		})
	}
}

func renderDragonQAServiceScope(p palette, result application.DragonQAState) {
	changes := result.ServiceChanges
	if len(result.Services) == 0 && !changes.Unavailable &&
		len(changes.Added)+len(changes.Removed)+len(changes.Unselected)+len(changes.LegacyCurrentOnly)+len(changes.Renamed) == 0 {
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
		for _, row := range []struct {
			label    string
			services []application.DragonQAService
			color    style.Color
		}{
			{"提交时所选服务", result.Services, p.text},
			{"任务新增服务", changes.Added, p.amber},
			{"已从任务移除的提测服务", changes.Removed, p.amber},
			{"提交时未勾选的服务", changes.Unselected, p.muted},
			{"旧回执之外的当前服务", changes.LegacyCurrentOnly, p.amber},
		} {
			if len(row.services) == 0 {
				continue
			}
			names := make([]string, 0, len(row.services))
			for _, service := range row.services {
				names = append(names, service.Name)
			}
			label(row.label+" · "+strings.Join(names, "、"), 13, row.color).Style(style.Wrap(true))
		}
		if changes.Unavailable {
			label("当前任务服务清单无法核对", 13, p.amber).Style(style.Wrap(true))
		}
		if len(changes.Renamed) > 0 {
			renames := make([]string, 0, len(changes.Renamed))
			for _, rename := range changes.Renamed {
				renames = append(renames, rename.Before.Name+" → "+rename.After.Name)
			}
			label("任务服务已改名 · "+strings.Join(renames, "、"), 13, p.amber).Style(style.Wrap(true))
		}
		if len(changes.LegacyCurrentOnly) > 0 {
			label("旧回执仅保存了当时所选服务，无法判断这些服务何时加入。", 12, p.muted).Style(style.Wrap(true))
		}
	})
}

func dragonQACanOpenURL(link string) bool {
	return ui.SafeToOpen(link) && domain.IsHTTPURL(link)
}

func (s *app) openDragonQALink(state *dragonQAViewState, link string) {
	c := ui.Current()
	c.OpenURLThen(link, func(err error) {
		if err != nil && s.dragonQACurrent(state) {
			state.err = "浏览器未能打开审批链接。"
			s.refreshDesktop()
		}
	})
}
